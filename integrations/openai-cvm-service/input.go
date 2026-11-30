package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path"
	"regexp"
	"strings"
)

const maxBodyBytes = 20 << 20

type requestError struct {
	Status  int
	Code    string
	Message string
}

func (e requestError) Error() string     { return e.Message }
func invalid(code, message string) error { return requestError{400, code, message} }

type File struct {
	Name string
	MIME string
	Data []byte
}

type Input struct {
	MaxOutputTokens                              int
	Prompt, Model, Instructions, ReasoningEffort string
	Format                                       json.RawMessage
	Files                                        []File
}

var fileTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".pdf": "application/pdf", ".mp3": "audio/mpeg", ".wav": "audio/wav", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".flac": "audio/flac", ".webm": "audio/webm"}
var schemaName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func readInput(w http.ResponseWriter, r *http.Request) (Input, error) {
	var input Input
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return input, requestError{413, "body_too_large", "请求超过 20 MiB，请压缩附件或分次发送。"}
	}
	kind, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return input, requestError{415, "unsupported_media_type", "请使用 JSON 或 multipart/form-data 发送请求。"}
	}
	fields := map[string]json.RawMessage{}
	switch kind {
	case "application/json":
		if json.Unmarshal(body, &fields) != nil || fields == nil {
			return input, invalid("invalid_json", "请求中的 JSON 格式有误。")
		}
	case "multipart/form-data":
		reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		for {
			part, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return input, invalid("invalid_form", "附件表单格式有误，请重新选择文件并发送。")
			}
			data, err := io.ReadAll(part)
			if err != nil {
				return input, invalid("invalid_form", "附件表单无法读取。")
			}
			name := part.FormName()
			if name == "files" {
				filename := path.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
				mime := fileTypes[strings.ToLower(path.Ext(filename))]
				if filename == "" || mime == "" {
					return input, requestError{415, "unsupported_file", "附件格式不受支持，请选择图片、PDF 或音频文件。"}
				}
				if len(data) == 0 {
					return input, invalid("empty_file", "请选择有内容的附件。")
				}
				input.Files = append(input.Files, File{filename, mime, data})
				if len(input.Files) > 8 {
					return input, invalid("too_many_files", "每次最多发送 8 个附件。")
				}
			} else {
				if part.FileName() != "" {
					return input, invalid("invalid_fields", "文件请放在 files 字段中。")
				}
				if _, exists := fields[name]; exists {
					return input, invalid("invalid_fields", "表单中的文本字段不能重复。")
				}
				if name == "format" {
					fields[name] = data
				} else {
					fields[name], _ = json.Marshal(string(data))
				}
			}
		}
	default:
		return input, requestError{415, "unsupported_media_type", "请使用 JSON 或 multipart/form-data 发送请求。"}
	}
	for key, value := range fields {
		var target *string
		switch key {
		case "prompt":
			target = &input.Prompt
		case "model":
			target = &input.Model
		case "instructions":
			target = &input.Instructions
		case "reasoningEffort", "reasoning_effort":
			if input.ReasoningEffort != "" {
				return input, invalid("invalid_reasoning", "思考强度不能重复设置。")
			}
			target = &input.ReasoningEffort
		case "max_output_tokens":
			if len(value) > 0 && value[0] == '"' {
				var text string
				if json.Unmarshal(value, &text) != nil {
					return input, invalid("invalid_limit", "输出预算无效。")
				}
				value = []byte(text)
			}
			if json.Unmarshal(value, &input.MaxOutputTokens) != nil || input.MaxOutputTokens < 1 || input.MaxOutputTokens > 1048576 {
				return input, invalid("invalid_limit", "输出预算无效。")
			}
			continue
		case "format":
			input.Format = value
			continue
		default:
			return input, invalid("invalid_fields", "请求包含不支持的字段。")
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || json.Unmarshal(value, target) != nil {
			return input, invalid("invalid_fields", "问题、模型、规则和思考强度必须是文本。")
		}
	}
	if len(input.Instructions) > maxBodyBytes {
		return input, invalid("invalid_instructions", "规则内容超过请求大小限制。")
	}
	input.Prompt = strings.TrimSpace(input.Prompt)
	if input.Prompt == "" && len(input.Files) == 0 {
		return input, invalid("empty_input", "请输入问题或添加附件。")
	}
	if input.ReasoningEffort != "" {
		allowed := map[string]bool{"none": true, "minimal": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true}
		if !allowed[input.ReasoningEffort] || input.ReasoningEffort == "max" && !strings.HasPrefix(input.Model, "deepseek-") {
			return input, invalid("invalid_reasoning", "所选 OpenAI 思考强度不受支持。")
		}
	}
	if input.Format != nil {
		var format struct {
			Type   string         `json:"type"`
			Name   string         `json:"name"`
			Strict bool           `json:"strict"`
			Schema map[string]any `json:"schema"`
		}
		decoder := json.NewDecoder(bytes.NewReader(input.Format))
		decoder.DisallowUnknownFields()
		if len(input.Format) > 64000 || decoder.Decode(&format) != nil || decoder.Decode(new(any)) != io.EOF || format.Type != "json_schema" || !schemaName.MatchString(format.Name) || !format.Strict || format.Schema["type"] != "object" || format.Schema["additionalProperties"] != false {
			return input, invalid("invalid_format", "format 必须是有效的严格 JSON Schema 对象。")
		}
	}
	return input, nil
}

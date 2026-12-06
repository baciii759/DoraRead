package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Service struct {
	compatibleClient *http.Client
	gateway          *gatewaySettings
	config           Config
	key              string
	client           *http.Client
	models           []string
	slots            chan struct{}
	active           atomic.Int32
	cacheMu          sync.Mutex
	transcripts      map[string]string
	cacheOrder       []string
}

var appVersion = "dev"
var buildCommit = "dev"

func newService(config Config, key string, client *http.Client) *Service {
	models := []string{config.DefaultModel}
	seen := map[string]bool{config.DefaultModel: true}
	for _, model := range config.Models {
		if model != "" && !seen[model] {
			models = append(models, model)
			seen[model] = true
		}
	}
	direct := *client
	transport := client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	if original, ok := transport.(*http.Transport); ok {
		copy := original.Clone()
		copy.Proxy = nil
		direct.Transport = copy
	}
	return &Service{compatibleClient: &direct, config: config, key: key, client: client, models: models, slots: make(chan struct{}, 2), transcripts: map[string]string{}}
}

// Called before serving traffic. Catalog failures retain the configured choices.
func (s *Service) refreshModels(ctx context.Context) error {
	response, err := s.upstream(ctx, "GET", "/models", "", nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return upstreamError(response)
	}
	var catalog struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&catalog); err != nil {
		return err
	}
	available := map[string]bool{s.config.DefaultModel: true}
	for _, model := range catalog.Data {
		available[model.ID] = true
	}
	models := []string{}
	for _, model := range s.models {
		if available[model] {
			models = append(models, model)
		}
	}
	s.models = models
	return nil
}

func (s *Service) upstream(ctx context.Context, method, route, contentType string, body io.Reader) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, s.config.APIBaseURL+route, body)
	if err != nil {
		return nil, requestError{502, "upstream_error", "无法创建 OpenAI 请求。"}
	}
	request.Header.Set("Authorization", "Bearer "+s.key)
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	request.Header.Set("User-Agent", "DoraRead-OpenAI-CVM/1.0")
	return s.client.Do(request)
}

func jsonResponse(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func publicError(err error) requestError {
	var known requestError
	if errors.As(err, &known) {
		return known
	}
	var timeout net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
		return requestError{504, "upstream_timeout", "等待 OpenAI 超时，请稍后重试。"}
	}
	return requestError{502, "upstream_error", "与 OpenAI 的连接失败，请稍后重试。"}
}
func upstreamError(response *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	var payload struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &payload)
	public := requestError{response.StatusCode, "upstream_error", "模型供应商未能完成本次请求，请稍后重试。"}
	messages := map[int]string{400: "OpenAI 无法处理这次输入，请检查模型、思考强度和附件。", 401: "OpenAI 未接受服务端的 API Key，请检查密钥。", 403: "当前项目或网络出口没有权限执行这次 OpenAI 调用。", 404: "当前项目无法访问所配置的 OpenAI 模型。", 413: "OpenAI 拒绝了过大的输入，请缩小附件。", 429: "OpenAI 达到调用限制，请稍后重试。"}
	if message := messages[response.StatusCode]; message != "" {
		public.Message = message
	} else {
		public.Status = 502
	}
	if payload.Error.Code == "insufficient_quota" {
		public = requestError{429, "insufficient_quota", "OpenAI 项目额度不足，请检查 API 账单和额度。"}
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		value = string(raw)
	}
	return &diagnosticError{Public: public, Details: map[string]any{"httpStatus": response.StatusCode, "requestId": response.Header.Get("X-Request-ID"), "response": value}}
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("X-DoraRead-Diagnostics") == "1" {
		w.Header().Set("X-DoraRead-Diagnostics", "1")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	host := r.Host
	if split, _, err := net.SplitHostPort(host); err == nil {
		host = split
	}
	if host != "localhost" && (net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback()) || r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+r.Host {
		writeError(w, requestError{403, "invalid_origin", "请从本机服务地址发起请求。"})
		return
	}
	if r.Method == "GET" && r.URL.Path == "/health" {
		jsonResponse(w, 200, map[string]any{"status": "ok", "version": appVersion, "commit": buildCommit, "provider": "openai", "model": s.config.DefaultModel, "transcription_model": s.config.TranscriptionModel, "active_requests": s.active.Load(), "compatible_context": s.gateway != nil})
		return
	}
	if r.Method == "POST" && r.URL.Path == "/api/tokens" {
		s.countTokens(w, r)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/api/models" {
		jsonResponse(w, 200, map[string]any{"default_model": s.config.DefaultModel, "models": s.models})
		return
	}
	if r.Method != "POST" || r.URL.Path != "/api/chat" {
		writeError(w, requestError{404, "not_found", "未找到该接口。"})
		return
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		writeError(w, requestError{429, "busy", "当前有其他回答正在生成，请稍后重试。"})
		return
	}
	s.active.Add(1)
	defer s.active.Add(-1)
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Minute)
	defer cancel()
	ctx, preprocessing := preprocessingContext(ctx)
	input, err := readInput(w, r)
	if err != nil {
		writeError(w, err)
		return
	}
	if input.Model == "" {
		input.Model = s.config.DefaultModel
	}
	allowed := false
	for _, model := range s.models {
		allowed = allowed || input.Model == model
	}
	if !allowed {
		writeError(w, invalid("invalid_model", "请选择模型列表中的回复模型。"))
		return
	}
	content, err := s.makeContent(ctx, input)
	if err != nil {
		writeError(w, withPrivateRequest(err, map[string]any{"preprocessing": preprocessing.Events}, time.Now().UTC()))
		return
	}
	payload := map[string]any{"model": input.Model, "stream": true, "store": false, "input": []any{map[string]any{"role": "user", "content": content}}}
	if input.MaxOutputTokens > 0 {
		payload["max_output_tokens"] = input.MaxOutputTokens
	}
	if input.Instructions != "" {
		payload["instructions"] = input.Instructions
	}
	if input.Format != nil {
		payload["text"] = map[string]any{"format": input.Format}
	}
	if input.ReasoningEffort != "" {
		payload["reasoning"] = map[string]any{"effort": input.ReasoningEffort, "summary": "auto"}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		writeError(w, err)
		return
	}
	started := time.Now().UTC()
	response, err := s.upstream(ctx, "POST", "/responses", "application/json", bytes.NewReader(body))
	if err != nil {
		writeError(w, withPrivateRequest(err, payload, started))
		return
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		writeError(w, withPrivateRequest(upstreamError(response), payload, started))
		return
	}
	if !strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "text/event-stream") {
		writeError(w, requestError{502, "invalid_stream", "OpenAI 未返回有效的流式回答。"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.WriteHeader(200)
	controller := http.NewResponseController(w)
	_ = controller.Flush()
	writeDiagnostic(w, "preprocessing", preprocessing.Events)
	writeDiagnostic(w, "provider.request", map[string]any{"provider": "OpenAI", "request": payload, "startedAt": started, "requestId": response.Header.Get("X-Request-ID"), "httpStatus": response.StatusCode})
	if err := relayResponse(ctx, w, response.Body, input.Model); err != nil && ctx.Err() == nil {
		var diagnostic *diagnosticError
		if errors.As(err, &diagnostic) {
			writeDiagnostic(w, "provider.error", diagnostic.Details)
		}
		_ = writeEvent(w, "error", errorPayload(publicError(err)))
	}
}

func errorPayload(err requestError) map[string]any {
	return map[string]any{"code": err.Code, "message": err.Message}
}
func writeError(w http.ResponseWriter, err error) {
	public := publicError(err)
	payload := map[string]any{"error": errorPayload(public)}
	var diagnostic *diagnosticError
	if w.Header().Get("X-DoraRead-Diagnostics") == "1" && errors.As(err, &diagnostic) {
		payload["diagnostics"] = diagnosticPayload(diagnostic.Details)
	}
	jsonResponse(w, public.Status, payload)
}
func writeEvent(w http.ResponseWriter, event string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
		return err
	}
	return http.NewResponseController(w).Flush()
}

type responseUsage struct {
	InputTokens        int `json:"input_tokens"`
	OutputTokens       int `json:"output_tokens"`
	TotalTokens        int `json:"total_tokens"`
	PromptTokens       int `json:"prompt_tokens"`
	CompletionTokens   int `json:"completion_tokens"`
	CachedTokens       int `json:"cached_tokens"`
	ReasoningTokens    int `json:"reasoning_tokens"`
	InputTokensDetails struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"input_tokens_details"`
	OutputTokensDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"output_tokens_details"`
	PromptCacheHitTokens int `json:"prompt_cache_hit_tokens"`
	PromptTokensDetails  struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

func (u responseUsage) payload() map[string]any {
	input, output := u.InputTokens, u.OutputTokens
	if input == 0 {
		input = u.PromptTokens
	}
	if output == 0 {
		output = u.CompletionTokens
	}
	total := u.TotalTokens
	if total == 0 {
		total = input + output
	}
	cached := u.CachedTokens
	if cached == 0 {
		cached = u.InputTokensDetails.CachedTokens
	}
	if cached == 0 {
		cached = max(u.PromptCacheHitTokens, u.PromptTokensDetails.CachedTokens)
	}
	reasoning := u.ReasoningTokens
	if reasoning == 0 {
		reasoning = u.OutputTokensDetails.ReasoningTokens
	}
	if reasoning == 0 {
		reasoning = u.CompletionTokensDetails.ReasoningTokens
	}
	if input == 0 && output == 0 && total == 0 && cached == 0 && reasoning == 0 {
		return nil
	}
	value := map[string]any{}
	if input > 0 {
		value["input_tokens"] = input
	}
	if output > 0 {
		value["output_tokens"] = output
	}
	if total > 0 {
		value["total_tokens"] = total
	}
	if cached > 0 {
		value["cached_tokens"] = cached
	}
	if reasoning > 0 {
		value["reasoning_tokens"] = reasoning
	}
	return value
}

func relayResponse(ctx context.Context, w http.ResponseWriter, body io.Reader, model string) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 16<<10), 4<<20)
	data := []string{}
	dataSize := 0
	handle := func() (bool, error) {
		if len(data) == 0 {
			return false, nil
		}
		var event struct {
			Type     string `json:"type"`
			Delta    string `json:"delta"`
			Response struct {
				Model string `json:"model"`
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
				Usage responseUsage `json:"usage"`
			} `json:"response"`
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
			Code string `json:"code"`
		}
		if json.Unmarshal([]byte(strings.Join(data, "\n")), &event) != nil {
			return false, requestError{502, "invalid_stream", "OpenAI 返回了无法读取的流式事件。"}
		}
		rawEvent := strings.Join(data, "\n")
		data = nil
		dataSize = 0
		switch event.Type {
		case "response.output_text.delta", "response.refusal.delta":
			return false, writeEvent(w, "delta", map[string]string{"text": event.Delta})
		case "response.reasoning_summary_text.delta":
			return false, writeEvent(w, "reasoning", map[string]string{"text": event.Delta})
		case "response.completed":
			if event.Response.Model != "" {
				model = event.Response.Model
			}
			done := map[string]any{"model": model}
			if usage := event.Response.Usage.payload(); usage != nil {
				done["usage"] = usage
			}
			return true, writeEvent(w, "done", done)
		case "response.failed", "error":
			if event.Response.Error.Code == "insufficient_quota" || event.Error.Code == "insufficient_quota" || event.Code == "insufficient_quota" {
				return false, &diagnosticError{Public: requestError{429, "insufficient_quota", "OpenAI 项目额度不足，请检查 API 账单和额度。"}, Details: rawEvent}
			}
			return false, &diagnosticError{Public: requestError{502, "upstream_error", "OpenAI 生成失败，已保留收到的内容。"}, Details: rawEvent}
		case "response.incomplete":
			return false, &diagnosticError{Public: requestError{502, "incomplete_response", "OpenAI 提前结束了回复，已保留收到的内容。"}, Details: rawEvent}
		}
		return false, nil
	}
	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			done, err := handle()
			if done || err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataSize += len(line)
			if dataSize > 4<<20 {
				return requestError{502, "invalid_stream", "OpenAI 返回的单个流式事件过大。"}
			}
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if len(data) > 0 {
		done, err := handle()
		if done || err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return requestError{502, "stream_interrupted", "回复流已中断，已保留收到的内容。"}
}

func (s *Service) makeContent(ctx context.Context, input Input) ([]any, error) {
	content := []any{}
	if input.Prompt != "" {
		content = append(content, map[string]string{"type": "input_text", "text": input.Prompt})
	}
	for _, file := range input.Files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if strings.HasPrefix(file.MIME, "audio/") {
			text, err := s.transcribe(ctx, file)
			if err != nil {
				return nil, err
			}
			content = append(content, map[string]string{"type": "input_text", "text": "语音附件「" + file.Name + "」的转写\n" + text})
			continue
		}
		data := "data:" + file.MIME + ";base64," + base64.StdEncoding.EncodeToString(file.Data)
		if file.MIME == "application/pdf" {
			content = append(content, map[string]string{"type": "input_file", "filename": file.Name, "file_data": data})
		} else {
			content = append(content, map[string]string{"type": "input_text", "text": "图片附件「" + file.Name + "」"}, map[string]string{"type": "input_image", "image_url": data, "detail": "auto"})
		}
	}
	return content, nil
}

func (s *Service) transcribe(ctx context.Context, file File) (result string, failure error) {
	started := time.Now().UTC()
	requestMeta := map[string]any{"operation": "audio.transcription", "model": s.config.TranscriptionModel, "filename": file.Name, "mime": file.MIME, "bytes": len(file.Data)}
	defer func() { recordPreprocessing(ctx, requestMeta, map[string]any{"text": result}, started, failure) }()
	hash := sha256.Sum256(file.Data)
	cacheKey := s.config.TranscriptionModel + ":" + hex.EncodeToString(hash[:])
	s.cacheMu.Lock()
	text := s.transcripts[cacheKey]
	s.cacheMu.Unlock()
	if text != "" {
		requestMeta["cacheHit"] = true
		return text, nil
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("model", s.config.TranscriptionModel)
	_ = writer.WriteField("response_format", "json")
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", mimeDisposition(file.Name))
	header.Set("Content-Type", file.MIME)
	part, err := writer.CreatePart(header)
	if err != nil {
		return "", err
	}
	if _, err = part.Write(file.Data); err != nil {
		return "", err
	}
	if err = writer.Close(); err != nil {
		return "", err
	}
	response, err := s.upstream(ctx, "POST", "/audio/transcriptions", writer.FormDataContentType(), &body)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return "", upstreamError(response)
	}
	var transcript struct {
		Text string `json:"text"`
	}
	if err = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&transcript); err != nil {
		return "", requestError{502, "invalid_transcript", "无法读取 OpenAI 语音转写结果。"}
	}
	text = strings.TrimSpace(transcript.Text)
	if text == "" {
		return "", requestError{422, "empty_transcript", "未识别到语音，请检查录音内容后重试。"}
	}
	if ctx.Err() == nil {
		s.cacheMu.Lock()
		if _, exists := s.transcripts[cacheKey]; !exists {
			s.cacheOrder = append(s.cacheOrder, cacheKey)
		}
		s.transcripts[cacheKey] = text
		for len(s.cacheOrder) > 32 {
			delete(s.transcripts, s.cacheOrder[0])
			s.cacheOrder = s.cacheOrder[1:]
		}
		s.cacheMu.Unlock()
	}
	return text, nil
}

func mimeDisposition(name string) string {
	return `form-data; name="file"; filename="` + strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\r", "", "\n", "").Replace(name) + `"`
}

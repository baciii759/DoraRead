package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/baciii759/DoraEval/sdk/go/doraeval"
)

type compatibleProvider struct {
	Name    string   `json:"name"`
	BaseURL string   `json:"baseURL"`
	Models  []string `json:"models"`
	APIKey  string   `json:"apiKey"`
}
type gatewaySettings struct {
	DeepseekKey     string               `json:"deepseekKey"`
	DeepseekBaseURL string               `json:"deepseekBaseURL"`
	Upstreams       []compatibleProvider `json:"upstreams"`
}

func loadGatewaySettings(configFile string) *gatewaySettings {
	data, err := os.ReadFile(filepath.Join(filepath.Dir(configFile), "ai-gateway.json"))
	if err != nil {
		return nil
	}
	var settings gatewaySettings
	if json.Unmarshal(data, &settings) != nil {
		return nil
	}
	return &settings
}
func (g *gatewaySettings) provider(model string) *compatibleProvider {
	if g == nil {
		return nil
	}
	for _, provider := range g.Upstreams {
		for _, id := range provider.Models {
			if id == model {
				copy := provider
				return &copy
			}
		}
	}
	if strings.HasPrefix(model, "deepseek-") && g.DeepseekKey != "" {
		base := g.DeepseekBaseURL
		if base == "" {
			base = "https://api.deepseek.com"
		}
		return &compatibleProvider{Name: "DeepSeek", BaseURL: base, APIKey: g.DeepseekKey}
	}
	return nil
}

type diagnosticError struct {
	Public  requestError
	Details any
}

func withPrivateRequest(err error, request any, started time.Time, provider ...string) error {
	var known *diagnosticError
	var details any
	if errors.As(err, &known) {
		details = known.Details
	} else {
		details = map[string]any{"cause": err.Error()}
	}
	name := "OpenAI"
	if len(provider) > 0 {
		name = provider[0]
	}
	return &diagnosticError{Public: publicError(err), Details: map[string]any{"provider": name, "request": diagnosticPayload(request), "response": details, "stacktrace": string(debug.Stack()), "startedAt": started, "endedAt": time.Now().UTC()}}
}

func (e *diagnosticError) Error() string { return e.Public.Message }
func (e *diagnosticError) Unwrap() error { return e.Public }
func providerFailure(response *http.Response, public requestError) error {
	data, _ := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	var value any
	if json.Unmarshal(data, &value) != nil {
		value = string(data)
	}
	return &diagnosticError{Public: public, Details: doraeval.Redact(map[string]any{"httpStatus": response.StatusCode, "requestId": response.Header.Get("X-Request-ID"), "response": value})}
}
func diagnosticPayload(value any) any {
	var scrub func(any) any
	scrub = func(item any) any {
		switch v := item.(type) {
		case map[string]string:
			out := map[string]any{}
			for key, value := range v {
				out[key] = scrub(value)
			}
			return out
		case map[string]any:
			out := map[string]any{}
			for key, value := range v {
				out[key] = scrub(value)
			}
			return out
		case []any:
			out := make([]any, 0, len(v))
			for _, value := range v {
				out = append(out, scrub(value))
			}
			return out
		case string:
			if strings.HasPrefix(v, "data:") {
				hash := sha256.Sum256([]byte(v))
				return map[string]any{"binaryAttachment": true, "sha256": hex.EncodeToString(hash[:]), "encodedBytes": len(v)}
			}
		}
		return item
	}
	return doraeval.Redact(scrub(value))
}
func writeDiagnostic(w http.ResponseWriter, stage string, payload any) {
	if w.Header().Get("X-DoraRead-Diagnostics") == "1" {
		_ = writeEvent(w, "diagnostic", map[string]any{"stage": stage, "payload": diagnosticPayload(payload), "time": time.Now().UTC()})
	}
}

// Only the context-aware protocol takes this path. Legacy callers retain their
// gateway behavior. Provider credentials continue to live in the existing CVM
// configuration and never enter a context snapshot.
func (s *Service) tryContextRequest(w http.ResponseWriter, r *http.Request, body []byte) bool {
	if r.Method != http.MethodPost {
		return false
	}
	if r.Header.Get("X-DoraRead-Diagnostics") == "1" {
		w.Header().Set("X-DoraRead-Diagnostics", "1")
	}
	if r.URL.Path == "/api/tokens" {
		r.Body = io.NopCloser(bytes.NewReader(body))
		s.countTokens(w, r)
		return true
	}
	if r.URL.Path != "/api/chat" {
		return false
	}
	if !bytes.Contains(body, []byte("max_output_tokens")) {
		return false
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var fields map[string]json.RawMessage
		if json.Unmarshal(body, &fields) != nil {
			return false
		}
		if _, ok := fields["max_output_tokens"]; !ok {
			return false
		}
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	input, err := readInput(w, r)
	if err != nil {
		writeError(w, err)
		return true
	}
	if input.MaxOutputTokens <= 0 {
		return false
	}
	provider := s.gateway.provider(input.Model)
	if provider == nil {
		for _, id := range s.models {
			if id == input.Model {
				r.Body = io.NopCloser(bytes.NewReader(body))
				s.ServeHTTP(w, r)
				return true
			}
		}
		return false
	}
	if r.Header.Get("X-DoraRead-Diagnostics") == "1" {
		w.Header().Set("X-DoraRead-Diagnostics", "1")
	}
	s.serveCompatible(w, r, input, *provider)
	return true
}
func (s *Service) serveCompatible(w http.ResponseWriter, r *http.Request, input Input, provider compatibleProvider) {
	parsed, err := url.Parse(provider.BaseURL)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Scheme != "https" && !(parsed.Scheme == "http" && (parsed.Hostname() == "127.0.0.1" || parsed.Hostname() == "localhost"))) {
		writeError(w, invalid("invalid_provider", "模型供应商配置无效。"))
		return
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		writeError(w, requestError{429, "busy", "当前有其他回答正在生成，请稍后重试。"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Minute)
	defer cancel()
	ctx, preprocessing := preprocessingContext(ctx)
	content, err := s.makeContent(ctx, input)
	if err != nil {
		writeError(w, withPrivateRequest(err, map[string]any{"preprocessing": preprocessing.Events}, time.Now().UTC(), provider.Name))
		return
	}
	chatContent := []any{}
	for _, part := range content {
		value, ok := part.(map[string]any)
		if !ok {
			if stringsMap, yes := part.(map[string]string); yes {
				value = map[string]any{}
				for key, text := range stringsMap {
					value[key] = text
				}
			} else {
				continue
			}
		}
		switch value["type"] {
		case "input_text":
			chatContent = append(chatContent, map[string]any{"type": "text", "text": value["text"]})
		case "input_image":
			chatContent = append(chatContent, map[string]any{"type": "image_url", "image_url": map[string]any{"url": value["image_url"]}})
		case "input_file":
			chatContent = append(chatContent, map[string]any{"type": "file", "file": map[string]any{"filename": value["filename"], "file_data": value["file_data"]}})
		}
	}
	if input.ReasoningEffort == "" && input.Format != nil && strings.HasPrefix(input.Model, "deepseek-") {
		input.ReasoningEffort = "none"
	}
	instructions := input.Instructions
	payload := map[string]any{"model": input.Model, "stream": true, "stream_options": map[string]any{"include_usage": true}, "max_tokens": input.MaxOutputTokens}
	if input.ReasoningEffort != "" {
		payload["reasoning_effort"] = input.ReasoningEffort
	}
	if input.Format != nil {
		var format map[string]any
		_ = json.Unmarshal(input.Format, &format)
		if strings.HasPrefix(input.Model, "deepseek-") {
			payload["response_format"] = map[string]any{"type": "json_object"}
		} else {
			payload["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": format["name"], "strict": format["strict"], "schema": format["schema"]}}
		}
		instructions += "\n输出必须严格满足以下 JSON Schema（只输出单个纯 JSON 对象，不要使用 Markdown 代码块）：\n" + string(input.Format)
	}
	messages := []any{}
	if instructions != "" {
		messages = append(messages, map[string]any{"role": "system", "content": instructions})
	}
	var userContent any = chatContent
	if len(chatContent) == 1 {
		if text, ok := chatContent[0].(map[string]any); ok && text["type"] == "text" {
			userContent = text["text"]
		}
	}
	messages = append(messages, map[string]any{"role": "user", "content": userContent})
	payload["messages"] = messages
	encoded, _ := json.Marshal(payload)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(provider.BaseURL, "/")+"/chat/completions", bytes.NewReader(encoded))
	if err != nil {
		writeError(w, err)
		return
	}
	request.Header.Set("Content-Type", "application/json")
	if provider.APIKey != "" {
		request.Header.Set("Authorization", "Bearer "+provider.APIKey)
	}
	started := time.Now().UTC()
	response, err := s.compatibleClient.Do(request)
	if err != nil {
		writeError(w, withPrivateRequest(err, payload, started, provider.Name))
		return
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		writeError(w, withPrivateRequest(providerFailure(response, requestError{response.StatusCode, "upstream_error", "模型供应商未能完成本次请求，请稍后重试。"}), payload, started, provider.Name))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	writeDiagnostic(w, "preprocessing", preprocessing.Events)
	writeDiagnostic(w, "provider.request", map[string]any{"provider": provider.Name, "request": payload, "startedAt": started, "httpStatus": response.StatusCode, "requestId": response.Header.Get("X-Request-ID")})
	if err = s.relayCompatible(ctx, w, response.Body, input.Model); err != nil && ctx.Err() == nil {
		var diagnostic *diagnosticError
		if errors.As(err, &diagnostic) {
			writeDiagnostic(w, "provider.error", diagnostic.Details)
		}
		_ = writeEvent(w, "error", errorPayload(publicError(err)))
	}
}
func (s *Service) relayCompatible(ctx context.Context, w http.ResponseWriter, body io.Reader, model string) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 4096), 8<<20)
	var usage responseUsage
	finished := false
	incomplete := false
	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			finished = true
			break
		}
		var event struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					Reasoning string `json:"reasoning_content"`
				} `json:"delta"`
				Finish string `json:"finish_reason"`
			} `json:"choices"`
			Usage responseUsage `json:"usage"`
			Error any           `json:"error"`
		}
		if json.Unmarshal([]byte(data), &event) != nil {
			return requestError{502, "invalid_stream", "模型供应商返回了无效事件。"}
		}
		if event.Error != nil {
			return &diagnosticError{Public: requestError{502, "upstream_error", "模型供应商生成失败。"}, Details: event.Error}
		}
		if event.Usage.InputTokens > 0 || event.Usage.PromptTokens > 0 {
			usage = event.Usage
		}
		for _, choice := range event.Choices {
			if choice.Delta.Content != "" {
				if err := writeEvent(w, "delta", map[string]string{"text": choice.Delta.Content}); err != nil {
					return err
				}
			}
			if choice.Delta.Reasoning != "" {
				if err := writeEvent(w, "reasoning", map[string]string{"text": choice.Delta.Reasoning}); err != nil {
					return err
				}
			}
			if choice.Finish == "length" {
				incomplete = true
			}
		}
	}
	if scanner.Err() != nil {
		return scanner.Err()
	}
	if !finished {
		return io.ErrUnexpectedEOF
	}
	if incomplete {
		return &diagnosticError{Public: requestError{502, "incomplete_response", "回复达到输出上限，已保留收到的内容。"}, Details: map[string]any{"finishReason": "length", "usage": usage.payload()}}
	}
	done := map[string]any{"model": model}
	if payload := usage.payload(); payload != nil {
		done["usage"] = payload
	}
	return writeEvent(w, "done", done)
}
func (s *Service) countTokens(w http.ResponseWriter, r *http.Request) {
	input, err := readInput(w, r)
	if err != nil {
		writeError(w, err)
		return
	}
	allowed := false
	for _, id := range s.models {
		if id == input.Model {
			allowed = true
		}
	}
	if !allowed || s.gateway.provider(input.Model) != nil || len(input.Files) > 0 {
		writeError(w, requestError{404, "count_unavailable", "该模型暂不支持精确计数。"})
		return
	}
	payload := map[string]any{"model": input.Model, "instructions": input.Instructions, "input": []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "input_text", "text": input.Prompt}}}}}
	if input.Format != nil {
		payload["text"] = map[string]any{"format": input.Format}
	}
	encoded, _ := json.Marshal(payload)
	started := time.Now().UTC()
	response, err := s.upstream(r.Context(), "POST", "/responses/input_tokens", "application/json", bytes.NewReader(encoded))
	if err != nil {
		writeError(w, withPrivateRequest(err, payload, started))
		return
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		writeError(w, withPrivateRequest(upstreamError(response), payload, started))
		return
	}
	var count struct {
		InputTokens int `json:"input_tokens"`
	}
	if json.NewDecoder(response.Body).Decode(&count) != nil || count.InputTokens < 0 {
		writeError(w, invalid("invalid_count", "模型计数结果无效。"))
		return
	}
	jsonResponse(w, 200, map[string]any{"input_tokens": count.InputTokens, "method": "provider"})
}

func (s *Service) augmentCatalog(response *http.Response) error {
	if response.Request == nil || response.Request.URL.Path != "/api/models" || response.StatusCode != 200 {
		return nil
	}
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	response.Body.Close()
	var catalog map[string]any
	if json.Unmarshal(data, &catalog) != nil {
		response.Body = io.NopCloser(bytes.NewReader(data))
		return nil
	}
	details, _ := catalog["model_details"].(map[string]any)
	if details == nil {
		details = map[string]any{}
		catalog["model_details"] = details
	}
	for _, id := range s.models {
		if s.gateway.provider(id) != nil {
			continue
		}
		detail, _ := details[id].(map[string]any)
		if detail == nil {
			detail = map[string]any{}
			details[id] = detail
		}
		detail["token_counting"] = true
	}
	encoded, _ := json.Marshal(catalog)
	response.Body = io.NopCloser(bytes.NewReader(encoded))
	response.ContentLength = int64(len(encoded))
	response.Header.Set("Content-Length", fmt.Sprint(len(encoded)))
	return nil
}

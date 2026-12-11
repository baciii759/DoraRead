package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestContextCompatibleRequestEnforcesOutputLimitAndRecordsTranslatedPayload(t *testing.T) {
	var wire map[string]any
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Error("provider path changed", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer fixture-provider-key" {
			t.Error("provider credential missing")
		}
		_ = json.NewDecoder(r.Body).Decode(&wire)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"answer\"}}]}\n\ndata: {\"choices\":[],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":10}}\n\ndata: [DONE]\n\n"))
	}))
	defer provider.Close()
	service := newService(Config{DefaultModel: "other", GatewayURL: provider.URL}, "unused-native-key", provider.Client())
	service.gateway = &gatewaySettings{Upstreams: []compatibleProvider{{Name: "fixture", BaseURL: provider.URL + "/v1", APIKey: "fixture-provider-key", Models: []string{"fixture-model"}}}}
	body := `{"prompt":"full context","model":"fixture-model","instructions":"system rules","max_output_tokens":513}`
	r := httptest.NewRequest("POST", "http://127.0.0.1/api/chat", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-DoraRead-Diagnostics", "1")
	w := httptest.NewRecorder()
	service.dispatcher().ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "event: done") || !strings.Contains(w.Body.String(), "event: diagnostic") {
		t.Fatal(w.Code, w.Body.String())
	}
	if wire["max_tokens"] != float64(513) {
		t.Fatal("output reserve did not reach provider", wire)
	}
	messages := wire["messages"].([]any)
	if len(messages) != 2 || messages[0].(map[string]any)["content"] != "system rules" || messages[1].(map[string]any)["content"] != "full context" {
		t.Fatal("logical context was lost during protocol translation", wire)
	}
	if strings.Contains(w.Body.String(), "fixture-provider-key") || strings.Contains(w.Body.String(), "unused-native-key") {
		t.Fatal("credential entered diagnostics")
	}
}

func TestContextCompatibleRequestEmbedsJSONSchemaInSystemPromptForAllModels(t *testing.T) {
	var wire map[string]any
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&wire)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"action\\\":\\\"finish\\\",\\\"tool\\\":\\\"\\\",\\\"arguments\\\":\\\"{}\\\",\\\"reason\\\":\\\"ok\\\"}\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer provider.Close()
	service := newService(Config{DefaultModel: "other", GatewayURL: provider.URL}, "unused-native-key", provider.Client())
	service.gateway = &gatewaySettings{Upstreams: []compatibleProvider{{Name: "ZeroCat", BaseURL: provider.URL + "/v1", APIKey: "fixture-provider-key", Models: []string{"claude-opus-5-5"}}}}
	body := `{"prompt":"plan","model":"claude-opus-5-5","instructions":"system rules","max_output_tokens":512,"format":{"type":"json_schema","name":"mcp_tool_decision","strict":true,"schema":{"type":"object","additionalProperties":false,"properties":{"action":{"type":"string","enum":["call","finish"]}},"required":["action"]}}}`
	r := httptest.NewRequest("POST", "http://127.0.0.1/api/chat", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	service.dispatcher().ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	messages := wire["messages"].([]any)
	sysContent := messages[0].(map[string]any)["content"].(string)
	if !strings.Contains(sysContent, "mcp_tool_decision") || !strings.Contains(sysContent, `"enum":["call","finish"]`) {
		t.Fatalf("system prompt did not embed JSON schema for non-deepseek model: %s", sysContent)
	}
	rf, _ := wire["response_format"].(map[string]any)
	if rf["type"] != "json_schema" {
		t.Fatalf("expected json_schema response_format to remain set: %+v", rf)
	}
}
func TestPrivateNativeFailuresContainRequestAndRawErrorOnlyWhenOptedIn(t *testing.T) {
	service := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-ID", "req-native-failed")
		w.WriteHeader(429)
		w.Write([]byte(`{"error":{"message":"original provider failure","api_key":"hidden-key"}}`))
	})
	body := `{"prompt":"original input","instructions":"original system rules","model":"test-model","max_output_tokens":2048}`
	r := httptest.NewRequest("POST", "http://127.0.0.1/api/chat", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-DoraRead-Diagnostics", "1")
	w := httptest.NewRecorder()
	service.ServeHTTP(w, r)
	for _, field := range []string{"original input", "original system rules", "original provider failure", "req-native-failed", "stacktrace"} {
		if !strings.Contains(w.Body.String(), field) {
			t.Fatal("missing error call field", field, w.Body.String())
		}
	}
	if strings.Contains(w.Body.String(), "hidden-key") {
		t.Fatal("provider credential leaked")
	}
	public := post(t, service, body, "application/json")
	if strings.Contains(public.Body.String(), "original provider failure") || strings.Contains(public.Body.String(), "original system rules") {
		t.Fatal("internal diagnostics leaked to legacy caller")
	}
}
func TestDiagnosticBinaryReferencesAndNativeTokenCounting(t *testing.T) {
	scrubbed, _ := json.Marshal(diagnosticPayload(map[string]any{"content": []any{map[string]string{"image_url": "data:image/png;base64,AAABBB", "text": "keep text"}}}))
	if strings.Contains(string(scrubbed), "AAABBB") || !strings.Contains(string(scrubbed), "binaryAttachment") || !strings.Contains(string(scrubbed), "keep text") {
		t.Fatal("binary was duplicated or text lost", string(scrubbed))
	}
	service := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses/input_tokens" {
			t.Error("wrong counting endpoint", r.URL.Path)
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["instructions"] != "system" {
			t.Error("system instructions excluded from token counting")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"input_tokens":1234}`))
	})
	r := httptest.NewRequest("POST", "http://127.0.0.1/api/tokens", strings.NewReader(`{"prompt":"context","model":"test-model","instructions":"system"}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	service.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "1234") {
		t.Fatal(w.Code, w.Body.String())
	}
}

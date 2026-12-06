package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAIModelsMetadataAndReasoningValidation(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, 200, AIModels{
			Default: "meta-model",
			Models:  []string{"meta-model"},
			ModelDetails: map[string]AIModelDetail{
				"meta-model": {ID: "meta-model", Label: "Meta Model", Multimodal: true, ContextWindow: 400000, ContextLabel: "400K", ReasoningEffort: []string{"low", "high"}},
			},
		})
	}))
	defer upstream.Close()
	bridge := &AIBridge{URL: upstream.URL, Client: upstream.Client()}
	catalog, err := bridge.models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if catalog.ModelDetails["meta-model"].ContextLabel != "400K" || !catalog.ModelDetails["meta-model"].Multimodal {
		t.Fatal("model metadata was not passed through")
	}
	s := &Server{ai: bridge}
	if err := s.checkAIModel(context.Background(), "meta-model", "high"); err != nil {
		t.Fatal(err)
	}
	if err := s.checkAIModel(context.Background(), "meta-model", "max"); err == nil {
		t.Fatal("unsupported reasoning effort was accepted")
	}
}

func setupAI(t *testing.T, handler http.HandlerFunc) (*Server, Object) {
	return setupAIWithPlanner(t, handler, nil)
}

func setupAIWithPlanner(t *testing.T, handler, planner http.HandlerFunc) (*Server, Object) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/models" {
			jsonResponse(w, 200, AIModels{Default: "test-model", Models: []string{"test-model", "other-model"}})
			return
		}
		if aiRequestFormatName(r) == "mcp_tool_decision" {
			if planner != nil {
				planner(w, r)
			} else {
				writeMCPDecision(w, mcpDecision{Action: "finish", Arguments: "{}", Reason: "无需工具"})
			}
			return
		}
		handler(w, r)
	}))
	t.Cleanup(upstream.Close)
	s := testServer(t)
	s.ai = &AIBridge{URL: upstream.URL, Client: upstream.Client(), slots: make(chan struct{}, 2)}
	doc, err := s.importDocument(Import{Name: "note.md", Content: "# Title\n\nSelected passage.\n\nUnrelated private paragraph."})
	if err != nil {
		t.Fatal(err)
	}
	return s, Object{"path": "cloud:" + doc.ID, "version": doc.Version, "model": "test-model", "question": "Explain this passage", "anchor": Object{"quote": "Selected passage.", "prefix": "", "suffix": ""}, "history": []any{}}
}

func aiRequestFormatName(r *http.Request) string {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		return jsonFormatName(r.FormValue("format"))
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return ""
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var payload struct {
		Format map[string]any `json:"format"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return ""
	}
	name, _ := payload.Format["name"].(string)
	return name
}

func jsonFormatName(raw string) string {
	var payload struct {
		Name string `json:"name"`
	}
	if json.Unmarshal([]byte(raw), &payload) != nil {
		return ""
	}
	return payload.Name
}
func TestAIRequiresAuthenticationAndValidSelection(t *testing.T) {
	calls := 0
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) { calls++ })
	if w := call(t, s, "POST", "/api/ai/ask", input, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	for _, change := range []Object{{"model": "unavailable"}, {"version": "old"}, {"question": ""}} {
		value := clone(input)
		for key, next := range change {
			value[key] = next
		}
		if w := call(t, s, "POST", "/api/ai/ask", value, true); w.Code < 400 {
			t.Fatal("invalid AI request accepted")
		}
	}
	if calls != 0 {
		t.Fatal("invalid requests invoked upstream")
	}
	w := call(t, s, "GET", "/api/ai/models", nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "test-model") {
		t.Fatal(w.Body.String())
	}
}
func TestAIStreamsSelectionWithoutSendingWholeDocument(t *testing.T) {
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		prompt, _ := body["prompt"].(string)
		if body["model"] != "test-model" || !strings.Contains(prompt, "Selected passage") || strings.Contains(prompt, "Unrelated private paragraph") {
			t.Error("incorrect AI context")
		}
		instructions, _ := body["instructions"].(string)
		if !strings.Contains(instructions, "文档未涉及此内容，以下为通用知识") || !strings.Contains(instructions, "不要拒答") || !strings.Contains(instructions, "不得虚构文档原文") || !strings.Contains(instructions, "超出你的可靠知识范围") || !strings.Contains(instructions, "search_web") || !strings.Contains(instructions, "fetch_web_page") || !strings.Contains(instructions, "默认提供") || !strings.Contains(instructions, "不得只凭搜索摘要") {
			t.Error("general-knowledge fallback is missing from instructions")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: delta\ndata: {\"text\":\"A useful explanation.\"}\n\nevent: done\ndata: {}\n\n")
	})
	w := call(t, s, "POST", "/api/ai/ask", input, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "event: delta") || !strings.Contains(w.Body.String(), "event: done") {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestAIErrorDoesNotExposeUpstreamDetails(t *testing.T) {
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "secret-token-and-private-input", 429) })
	w := call(t, s, "POST", "/api/ai/ask", input, true)
	if w.Code != 502 || strings.Contains(w.Body.String(), "secret-token") {
		t.Fatal(w.Body.String())
	}
}
func TestAICancellationReachesUpstreamWithoutLockingLibrary(t *testing.T) {
	canceled := make(chan struct{})
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: delta\ndata: {\"text\":\"partial\"}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(canceled)
	})
	server := httptest.NewServer(s)
	defer server.Close()
	body, _ := json.Marshal(input)
	req, _ := http.NewRequest("POST", server.URL+"/api/ai/ask", bytes.NewReader(body))
	req.Header.Set("X-DoraRead-Request", "1")
	req.AddCookie(&http.Cookie{Name: "doraread_session", Value: s.sessionCookie()})
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 1024)
	if _, err := response.Body.Read(buffer); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); call(t, s, "GET", "/api/bootstrap", nil, true) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("generation blocked document reads")
	}
	_ = response.Body.Close()
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("upstream did not cancel")
	}
}

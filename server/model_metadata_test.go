package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestModelMetadataAndReasoningEffortSurviveTheBridge(t *testing.T) {
	calls := 0
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		var data Object
		if json.NewDecoder(r.Body).Decode(&data) != nil || data["reasoning_effort"] != "high" {
			t.Error("reasoning effort was not sent in the gateway protocol")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: reasoning\ndata: {\"text\":\"fixture reasoning\"}\n\nevent: delta\ndata: {\"text\":\"fixture answer\"}\n\nevent: done\ndata: {}\n\n")
	})
	s.ai.catalog = AIModels{
		Default: "test-model", Models: []string{"test-model"}, Available: true,
		ModelDetails: map[string]AIModelDetail{"test-model": {
			ID: "test-model", Label: "Fixture model", ContextWindow: 1048576, ContextLabel: "1M", ReasoningEffort: []string{"low", "high"},
		}},
	}
	s.ai.checked = time.Now()
	w := call(t, s, "GET", "/api/ai/models", nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "1048576") {
		t.Fatal("gateway metadata was discarded", w.Body.String())
	}
	input["reasoningEffort"] = "high"
	w = call(t, s, "POST", "/api/ai/ask", input, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "event: reasoning") {
		t.Fatal(w.Code, w.Body.String())
	}
	input["reasoningEffort"] = "max"
	w = call(t, s, "POST", "/api/ai/ask", input, true)
	if w.Code != 400 || calls != 1 {
		t.Fatal("unsupported effort reached upstream")
	}
}
func TestChatReasoningIsRetainedAcrossSaveAndRead(t *testing.T) {
	s := testServer(t)
	turn := chatFixture(t, s)
	turn.Reasoning = "Preserved fixture reasoning."
	w := call(t, s, "POST", "/api/ai/conversations", Object{"path": turn.Context.Path, "turn": turn}, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	w = call(t, s, "GET", "/api/ai/conversations/"+turn.ID, nil, true)
	var saved ChatTurn
	if json.Unmarshal(w.Body.Bytes(), &saved) != nil || saved.Reasoning != turn.Reasoning {
		t.Fatal("reasoning was lost")
	}
}

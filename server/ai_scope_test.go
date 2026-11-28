package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAIWithoutDocumentScopeSkipsDocumentContext(t *testing.T) {
	var prompt string
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		var body Object
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		prompt, _ = body["prompt"].(string)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: delta\ndata: {\"text\":\"通用回答\"}\n\nevent: done\ndata: {}\n\n")
	})
	input["scope"] = "none"
	input["anchor"] = Object{"quote": "", "prefix": "", "suffix": ""}
	w := call(t, s, "POST", "/api/ai/ask", input, true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, leaked := range []string{"Selected passage", "Unrelated private paragraph", "documentContent", "selectedText"} {
		if strings.Contains(prompt, leaked) {
			t.Fatalf("document context leaked: %s", leaked)
		}
	}
	if !strings.Contains(prompt, "Explain this passage") {
		t.Fatal("question missing from prompt")
	}
}

func TestAgentWithoutDocumentScopeSkipsRoutingModel(t *testing.T) {
	calls := 0
	var prompt string
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body Object
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		prompt, _ = body["prompt"].(string)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: delta\ndata: {\"text\":\"通用回答\"}\n\nevent: done\ndata: {}\n\n")
	})
	input["scope"] = "none"
	input["anchor"] = Object{"quote": "", "prefix": "", "suffix": ""}
	w := call(t, s, "POST", "/api/ai/agent", input, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"action":"answer"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if calls != 1 {
		t.Fatalf("expected only the answer model call, got %d", calls)
	}
	if strings.Contains(prompt, "判断以下 Agent 请求") {
		t.Fatal("routing prompt was used")
	}
	if strings.Contains(prompt, "Unrelated private paragraph") {
		t.Fatal("document context leaked")
	}
}

func TestChatTurnWithoutDocumentScopeCanBeSaved(t *testing.T) {
	s := testServer(t)
	turn := chatFixture(t, s)
	turn.Context.Scope = "none"
	turn.Context.Anchor.Quote = ""
	w := call(t, s, "POST", "/api/ai/conversations", Object{"path": turn.Context.Path, "turn": turn}, true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
}

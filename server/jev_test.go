package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func agentInputForTest(t *testing.T, value Object) AIInput {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var input AIInput
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	return input
}

func TestJevRouteDecidesAgentTool(t *testing.T) {
	var received jevRequest
	jevServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("missing Jev authorization")
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Error(err)
			return
		}
		jsonResponse(w, 200, jevResponse{
			Model:   "jev-1.14.0",
			Answers: map[string]jevAnswer{"action": {Type: "choice", Choice: "edit", Confidence: 0.92}},
			Usage:   aiUsage{InputTokens: 352, OutputTokens: 31},
		})
	}))
	defer jevServer.Close()

	s, value := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("LLM route should not be called when Jev succeeds")
	})
	s.jev = &JevClient{URL: jevServer.URL, APIKey: "test-key", Model: "@makers/jev", Client: jevServer.Client()}
	action, err := s.decideAgentRoute(context.Background(), nil, agentInputForTest(t, value))
	if err != nil || action != "edit" {
		t.Fatal(action, err)
	}
	if received.Model != "@makers/jev" || received.Questions["action"].Type != "choice" {
		t.Fatal("Jev route request is incomplete")
	}
	state, _ := received.State.(map[string]any)
	if state["question"] != "Explain this passage" || state["selectedText"] != "Selected passage." {
		t.Fatal("Jev route state lost the question context")
	}
}

func TestJevRouteFailureFallsBackToLLM(t *testing.T) {
	jevServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer jevServer.Close()

	s, value := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		writeAgentRouteDecision(w, "answer")
	})
	s.jev = &JevClient{URL: jevServer.URL, APIKey: "test-key", Model: "@makers/jev", Client: jevServer.Client()}
	action, err := s.decideAgentRoute(context.Background(), nil, agentInputForTest(t, value))
	if err != nil || action != "answer" {
		t.Fatal(action, err)
	}
}

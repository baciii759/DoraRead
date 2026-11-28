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
			Answers: map[string]jevAnswer{"action": {Type: "choice", Choice: "edit", Confidence: 0.92, Probabilities: map[string]float64{"answer": 0.08, "edit": 0.92}}},
			Usage:   aiUsage{InputTokens: 352, OutputTokens: 31},
		})
	}))
	defer jevServer.Close()

	s, value := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("LLM route should not be called when Jev succeeds")
	})
	s.jev = &JevClient{URL: jevServer.URL, APIKey: "test-key", Model: "@makers/jev", Client: jevServer.Client()}
	input := agentInputForTest(t, value)
	action, err := s.decideAgentRoute(context.Background(), nil, input)
	if err != nil || action != "edit" {
		t.Fatal(action, err)
	}
	decision, err := s.jev.route(context.Background(), input, "Test document")
	if err != nil || decision.Probabilities["answer"] != 0.08 || decision.Probabilities["edit"] != 0.92 {
		t.Fatalf("Jev probabilities were not preserved: %+v %v", decision.Probabilities, err)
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

func TestJevRouteReportsChoiceProbabilities(t *testing.T) {
	jevServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, 200, jevResponse{
			Model:   "jev-1.14.0",
			Answers: map[string]jevAnswer{"action": {Type: "choice", Choice: "answer", Confidence: 0.81, Probabilities: map[string]float64{"answer": 0.81, "edit": 0.19}}},
		})
	}))
	defer jevServer.Close()

	s, value := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("LLM route should not be called when Jev succeeds")
	})
	s.jev = &JevClient{URL: jevServer.URL, APIKey: "test-key", Model: "@makers/jev", Client: jevServer.Client()}
	fixture := newDoraFixture()
	dora := httptest.NewServer(fixture)
	defer dora.Close()
	s.dora = doraServiceForTest(t, dora)

	trace := s.startAITrace("FolioReaderAgent", "probability test", "")
	action, err := s.decideAgentRoute(context.Background(), trace, agentInputForTest(t, value))
	trace.finish(action, err)
	if err != nil || action != "answer" {
		t.Fatal(action, err)
	}

	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if len(fixture.traces) != 1 {
		t.Fatalf("expected one trace, got %d", len(fixture.traces))
	}
	resourceSpans, _ := fixture.traces[0]["resourceSpans"].([]any)
	scopeSpans, _ := resourceSpans[0].(map[string]any)["scopeSpans"].([]any)
	spans, _ := scopeSpans[0].(map[string]any)["spans"].([]any)
	probabilities := map[string]float64{}
	for _, raw := range spans {
		span := raw.(map[string]any)
		if span["name"] != "route_question" {
			continue
		}
		attributes, _ := span["attributes"].([]any)
		for _, rawAttribute := range attributes {
			attribute := rawAttribute.(map[string]any)
			key, _ := attribute["key"].(string)
			value, _ := attribute["value"].(map[string]any)
			if number, ok := value["doubleValue"].(float64); ok {
				probabilities[key] = number
			}
		}
	}
	if probabilities["agent.route.probability.answer"] != 0.81 || probabilities["agent.route.probability.edit"] != 0.19 {
		t.Fatalf("route probabilities were not reported: %#v", probabilities)
	}
}

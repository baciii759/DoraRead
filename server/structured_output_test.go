package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestAgentRouteRepairsCompletedInvalidDecisions(t *testing.T) {
	attempts := 0
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		attempts++
		switch attempts {
		case 1:
			streamFixture(w, "围栏外说明 "+agentRouteEditExample)
		case 2:
			if !strings.Contains(body["prompt"].(string), "上一轮输出未通过校验") {
				t.Error("repair omitted validation feedback")
			}
			streamFixture(w, `{"action":"edit","action":"answer"}`)
		default:
			if !strings.Contains(body["prompt"].(string), "重复") {
				t.Error("duplicate field not reported")
			}
			writeAgentRouteDecision(w, "answer")
		}
	})
	decision, err := s.decideAgentRoute(context.Background(), nil, agentInputForTest(t, input))
	if err != nil || decision != "answer" || attempts != 3 {
		t.Fatal(decision, err, attempts)
	}
}

func TestCheckedOutputStopsOnInterruptedStream(t *testing.T) {
	calls := 0
	s, _ := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: delta\ndata: {\"text\":\"{}\"}\n\n"))
	})
	err := s.checkedOutput(t.Context(), structuredRequest{model: "test-model", prompt: "fixture", format: agentRouteFormat(), maxBytes: 4096}, func([]byte) error { t.Fatal("partial stream reached validator"); return nil })
	if err == nil || calls != 1 {
		t.Fatal(err, calls)
	}
}

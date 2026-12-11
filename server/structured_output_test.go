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

func TestUnwrapJSONFenceAndNormalizeMCPDecision(t *testing.T) {
	fenced := "```json\n{\"action\":\"call\",\"tool\":\"search_web\",\"arguments\":{\"query\":\"superpowers\"},\"reason\":\"检索资料\"}\n```"
	unwrapped := unwrapJSONFence([]byte(fenced))
	normalized := normalizeMCPDecisionRaw(unwrapped)
	if err := validateJSONSchema(normalized, mcpDecisionFormat()["schema"]); err != nil {
		t.Fatalf("fenced object-arguments decision failed validation: %v (%s)", err, normalized)
	}
	var decision mcpDecision
	if err := decodeSingleJSON(normalized, &decision); err != nil {
		t.Fatal(err)
	}
	if decision.Arguments != `{"query":"superpowers"}` {
		t.Fatalf("unexpected arguments: %q", decision.Arguments)
	}

	// Prose outside a fence must NOT be unwrapped.
	prose := "说明如下：\n```json\n{\"action\":\"answer\"}\n```"
	if string(unwrapJSONFence([]byte(prose))) != prose {
		t.Fatal("prose outside fence was unexpectedly unwrapped")
	}

	// Tool resolution falls back to unique Name and rejects ambiguous duplicate Names.
	bindings := []mcpBoundTool{
		{Key: webSearchToolKey, MCPToolDescription: webSearchTool},
		{Key: "srv1:dup", MCPToolDescription: MCPToolDescription{Name: "dup"}},
		{Key: "srv2:dup", MCPToolDescription: MCPToolDescription{Name: "dup"}},
	}
	if got := resolveMCPBoundTool(bindings, "search_web"); got == nil || got.Key != webSearchToolKey {
		t.Fatalf("unique name fallback failed: %+v", got)
	}
	if got := resolveMCPBoundTool(bindings, "dup"); got != nil {
		t.Fatalf("ambiguous duplicate name should not resolve: %+v", got)
	}
	if got := resolveMCPBoundTool(bindings, "srv2:dup"); got == nil || got.Key != "srv2:dup" {
		t.Fatalf("exact key match failed: %+v", got)
	}
}

func TestCheckedOutputIncludesSchemaOnRetryAndAcceptsFencedMCPDecision(t *testing.T) {
	attempts := 0
	var got mcpDecision
	handler := func(w http.ResponseWriter, r *http.Request) {
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		attempts++
		switch attempts {
		case 1:
			// Simulate proxy ignoring response_format and returning invalid action + missing reason.
			streamFixture(w, "```json\n{\"action\":\"call_tool\",\"tool\":\"search_web\",\"arguments\":{\"query\":\"superpowers\"}}\n```")
		default:
			prompt, _ := body["prompt"].(string)
			if !strings.Contains(prompt, `"schema"`) || !strings.Contains(prompt, `"enum":["call","finish"]`) {
				t.Errorf("retry feedback did not include JSON schema: %s", prompt)
			}
			streamFixture(w, "```json\n{\"action\":\"call\",\"tool\":\"search_web\",\"arguments\":{\"query\":\"superpowers\"},\"reason\":\"检索公开资料\"}\n```")
		}
	}
	s, _ := setupAIWithPlanner(t, handler, handler)
	err := s.checkedOutput(t.Context(), structuredRequest{
		model:     "test-model",
		prompt:    "fixture",
		format:    mcpDecisionFormat(),
		maxBytes:  4096,
		normalize: normalizeMCPDecisionRaw,
	}, func(raw []byte) error {
		return decodeSingleJSON(raw, &got)
	})
	if err != nil || attempts != 2 || got.Action != "call" || got.Arguments != `{"query":"superpowers"}` {
		t.Fatalf("unexpected result: err=%v attempts=%d got=%+v", err, attempts, got)
	}
}

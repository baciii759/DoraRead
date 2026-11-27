package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func writeAgentRouteDecision(w http.ResponseWriter, action string) {
	encoded, _ := json.Marshal(AgentRouteDecision{Action: action})
	delta, _ := json.Marshal(Object{"text": string(encoded)})
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(w, "event: delta\ndata: %s\n\nevent: done\ndata: {}\n\n", delta)
}

func TestAgentRouteUsesModelDecision(t *testing.T) {
	for _, action := range []string{"answer", "edit"} {
		t.Run(action, func(t *testing.T) {
			s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
				var body Object
				_ = json.NewDecoder(r.Body).Decode(&body)
				prompt, _ := body["prompt"].(string)
				instructions, _ := body["instructions"].(string)
				format, _ := body["format"].(map[string]any)
				schema, _ := format["schema"].(map[string]any)
				properties, _ := schema["properties"].(map[string]any)
				field, _ := properties["action"].(map[string]any)
				values, _ := field["enum"].([]any)
				if format["strict"] != true || len(values) != 2 || !strings.Contains(prompt, "新建一个二级标题") || !strings.Contains(prompt, "Selected passage") {
					t.Error("route prompt or schema missing")
				}
				if strings.Contains(prompt, "Unrelated private paragraph") {
					t.Error("route prompt sent unrelated document content")
				}
				if !strings.Contains(instructions, "无法确定时选择 answer") || !strings.Contains(instructions, "edit") || !strings.Contains(instructions, "answer") {
					t.Error("route instructions are incomplete")
				}
				writeAgentRouteDecision(w, action)
			})
			input["question"] = "帮我新建一个二级标题"
			result := call(t, s, "POST", "/api/ai/route", input, true)
			if result.Code != 200 || !strings.Contains(result.Body.String(), `"action":"`+action+`"`) {
				t.Fatal(result.Code, result.Body.String())
			}
		})
	}
}

func TestAgentRouteRejectsInvalidModelDecision(t *testing.T) {
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		writeAgentRouteDecision(w, "delete")
	})
	result := call(t, s, "POST", "/api/ai/route", input, true)
	if result.Code != 502 || !strings.Contains(result.Body.String(), "无效操作") {
		t.Fatal(result.Code, result.Body.String())
	}
}

func TestAgentRouteIncludesPendingEditContext(t *testing.T) {
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		prompt, _ := body["prompt"].(string)
		if !strings.Contains(prompt, "pendingEdit") || !strings.Contains(prompt, "新增二级标题 MCP") || !strings.Contains(prompt, "把这一版再短一点") {
			t.Error("pending edit context was not forwarded")
		}
		writeAgentRouteDecision(w, "edit")
	})
	input["question"] = "把这一版再短一点"
	input["pendingEdit"] = Object{"instruction": "新增二级标题 MCP", "summary": "新增了 MCP 标题"}
	result := call(t, s, "POST", "/api/ai/route", input, true)
	if result.Code != 200 || !strings.Contains(result.Body.String(), `"action":"edit"`) {
		t.Fatal(result.Code, result.Body.String())
	}
}

func TestAgentRouteRequiresAuthenticationAndValidSelection(t *testing.T) {
	calls := 0
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		writeAgentRouteDecision(w, "answer")
	})
	if result := call(t, s, "POST", "/api/ai/route", input, false); result.Code != 401 {
		t.Fatal(result.Code)
	}
	invalid := clone(input)
	invalid["version"] = "old"
	if result := call(t, s, "POST", "/api/ai/route", invalid, true); result.Code != 409 {
		t.Fatal(result.Code, result.Body.String())
	}
	if calls != 0 {
		t.Fatal("invalid route request invoked upstream")
	}
}

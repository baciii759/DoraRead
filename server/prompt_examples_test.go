package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestJSONPromptExamplesAreValidAndCompatible(t *testing.T) {
	for name, value := range map[string]string{
		"agent answer":     agentRouteAnswerExample,
		"agent edit":       agentRouteEditExample,
		"document edit":    documentEditJSONExample,
		"supplement new":   supplementNewJSONExample,
		"supplement reuse": supplementExistingJSONExample,
		"mcp call":         mcpDecisionCallExample,
		"mcp finish":       mcpDecisionFinishExample,
	} {
		if !json.Valid([]byte(value)) {
			t.Errorf("%s example is not valid JSON: %s", name, value)
		}
	}

	for name, value := range map[string]string{
		"mcp call":   mcpDecisionCallExample,
		"mcp finish": mcpDecisionFinishExample,
	} {
		if err := validateJSONSchema([]byte(value), mcpDecisionFormat()["schema"]); err != nil {
			t.Errorf("%s example failed schema validation: %v", name, err)
		}
	}

	for _, action := range []string{agentRouteAnswerExample, agentRouteEditExample} {
		decoded, err := decodeAgentRouteDecision([]byte(action))
		if err != nil || decoded == "" {
			t.Errorf("route example rejected: %s: %v", action, err)
		}
	}

	editPlan, issues := decodeDocumentEditPlan([]byte(documentEditJSONExample))
	if len(issues) != 0 || len(editPlan.Edits) != 2 {
		t.Errorf("document edit example rejected: %+v %+v", editPlan, issues)
	}

	for name, value := range map[string]string{
		"new":      supplementNewJSONExample,
		"existing": supplementExistingJSONExample,
	} {
		plan, issues := decodeSupplementPlan([]byte(value))
		if len(issues) != 0 || plan.Action != name {
			t.Errorf("%s supplement example rejected: %+v %+v", name, plan, issues)
		}
	}
}

func TestJSONPromptsEmbedExamples(t *testing.T) {
	cases := []struct {
		name         string
		prompt       string
		requiredText []string
	}{
		{
			name:         "route",
			prompt:       agentRouteInstructions,
			requiredText: []string{"输出格式示例", agentRouteAnswerExample, agentRouteEditExample},
		},
		{
			name:         "edit",
			prompt:       fallbackPrompt(doraPromptEdit),
			requiredText: []string{"输出格式示例", documentEditJSONExample},
		},
		{
			name:         "supplement",
			prompt:       fallbackPrompt(doraPromptSupplement),
			requiredText: []string{"输出格式示例", supplementNewJSONExample, supplementExistingJSONExample},
		},
		{
			name:         "mcp planner",
			prompt:       mcpPlannerRules,
			requiredText: []string{"输出格式示例", mcpDecisionCallExample, mcpDecisionFinishExample, `action="call"`, `action="finish"`},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			for _, required := range test.requiredText {
				if !strings.Contains(test.prompt, required) {
					t.Errorf("prompt does not contain required example text: %q", required)
				}
			}
		})
	}
}

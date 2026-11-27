package main

import (
	"strings"
	"testing"
)

func TestExtractJSONValueUnwrapsModelOutput(t *testing.T) {
	cases := map[string]string{
		`{"action":"new"}`: "{\"action\":\"new\"}",
		"```json\n{\"action\":\"new\",\"title\":\"t\"}\n```": "{\"action\":\"new\",\"title\":\"t\"}",
		"已根据对话内容整理为文档补充。\n```json\n{\"action\":\"existing\",\"targetId\":\"h2\"}\n```\n如需调整请告诉我。": "{\"action\":\"existing\",\"targetId\":\"h2\"}",
	}
	for input, want := range cases {
		if got := string(extractJSONValue(input)); got != want {
			t.Fatalf("extractJSONValue(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestCollectAIJSONObservedPreservesDeltaText(t *testing.T) {
	stream := "event: reasoning\ndata: {\"text\":\"先判断结构\"}\n\n" +
		"event: delta\ndata: {\"text\":\"{\\\"action\\\":\\\"new\\\"\"}\n\n" +
		"event: delta\ndata: {\"text\":\",\\\"title\\\":\\\"t\\\"}\"}\n\n" +
		"event: done\ndata: {\"model\":\"test-model\",\"usage\":{\"input_tokens\":50,\"output_tokens\":10,\"total_tokens\":60}}\n\n"
	var captured captureObserver
	value, err := collectAIJSONObserved(strings.NewReader(stream), func(progress supplementProgress) error {
		return captured.Observe(progress)
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(value) != `{"action":"new","title":"t"}` {
		t.Fatalf("unexpected JSON: %s", value)
	}
	if captured.output.String() != string(value) {
		t.Fatalf("delta text was not captured: %q", captured.output.String())
	}
	if captured.reasoning.String() != "先判断结构" {
		t.Fatalf("reasoning text was not captured: %q", captured.reasoning.String())
	}
	usage := captured.usage.normalized()
	if usage.InputTokens != 50 || usage.OutputTokens != 10 || captured.model != "test-model" {
		t.Fatalf("usage was not captured: %#v model=%q", usage, captured.model)
	}
}

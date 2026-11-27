package main

import "testing"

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

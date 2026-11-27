package main

import "testing"

func TestAIUsageNormalizesProviderFields(t *testing.T) {
	usage := aiUsage{PromptTokens: 12, CompletionTokens: 5, TotalTokens: 17}
	usage.InputTokensDetails.CachedTokens = 4
	usage.OutputTokensDetails.ReasoningTokens = 2
	usage = usage.normalized()
	if usage.InputTokens != 12 || usage.OutputTokens != 5 || usage.CachedTokens != 4 || usage.ReasoningTokens != 2 {
		t.Fatalf("unexpected normalized usage: %#v", usage)
	}
	if onlyTotal := (aiUsage{TotalTokens: 100}).normalized(); onlyTotal.InputTokens != 0 || onlyTotal.OutputTokens != 0 {
		t.Fatalf("total-only usage must not invent a provider split: %#v", onlyTotal)
	}
}

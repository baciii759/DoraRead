package main

import "strings"

type aiUsage struct {
	InputTokens        int `json:"input_tokens"`
	OutputTokens       int `json:"output_tokens"`
	TotalTokens        int `json:"total_tokens"`
	PromptTokens       int `json:"prompt_tokens"`
	CompletionTokens   int `json:"completion_tokens"`
	CachedTokens       int `json:"cached_tokens"`
	ReasoningTokens    int `json:"reasoning_tokens"`
	InputTokensDetails struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"input_tokens_details"`
	OutputTokensDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"output_tokens_details"`
}

func (u aiUsage) normalized() aiUsage {
	if u.InputTokens == 0 {
		u.InputTokens = u.PromptTokens
	}
	if u.OutputTokens == 0 {
		u.OutputTokens = u.CompletionTokens
	}
	if u.TotalTokens > 0 && u.InputTokens == 0 && u.OutputTokens > 0 {
		u.InputTokens = u.TotalTokens - u.OutputTokens
	}
	if u.TotalTokens > 0 && u.OutputTokens == 0 && u.InputTokens > 0 {
		u.OutputTokens = u.TotalTokens - u.InputTokens
	}
	if u.CachedTokens == 0 {
		u.CachedTokens = u.InputTokensDetails.CachedTokens
	}
	if u.ReasoningTokens == 0 {
		u.ReasoningTokens = u.OutputTokensDetails.ReasoningTokens
	}
	return u
}

func (u aiUsage) apply(span *aiTraceSpan, model string) {
	if span == nil || span.span == nil {
		return
	}
	usage := u.normalized()
	if usage.InputTokens > 0 {
		span.span.InputTokens = usage.InputTokens
	}
	if usage.OutputTokens > 0 {
		span.span.OutputTokens = usage.OutputTokens
	}
	if usage.CachedTokens > 0 {
		span.span.Attributes["gen_ai.usage.cached_input_tokens"] = usage.CachedTokens
	}
	if usage.ReasoningTokens > 0 {
		span.span.Attributes["gen_ai.usage.reasoning_tokens"] = usage.ReasoningTokens
	}
	if model = strings.TrimSpace(model); model != "" {
		span.span.Model = model
	}
}

func (u aiUsage) clientPayload() (Object, bool) {
	usage := u.normalized()
	if usage.InputTokens <= 0 && usage.CachedTokens <= 0 && usage.OutputTokens <= 0 && usage.TotalTokens <= 0 && usage.ReasoningTokens <= 0 {
		return nil, false
	}
	return Object{
		"inputTokens":     usage.InputTokens,
		"cachedTokens":    usage.CachedTokens,
		"outputTokens":    usage.OutputTokens,
		"totalTokens":     usage.TotalTokens,
		"reasoningTokens": usage.ReasoningTokens,
	}, true
}

type aiStreamEvent struct {
	Text    string   `json:"text"`
	Message string   `json:"message"`
	Model   string   `json:"model"`
	Usage   *aiUsage `json:"usage"`
}

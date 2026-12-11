package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/baciii759/DoraEval/sdk/go/doraeval"
	"github.com/google/jsonschema-go/jsonschema"
)

type structuredRequest struct {
	name, model, prompt, instructions, reasoning string
	format                                       Object
	files                                        []attachmentBlob
	maxBytes                                     int
	normalize                                    func([]byte) []byte
}

// unwrapJSONFence strips a single surrounding Markdown code fence (``` or ```json)
// when an upstream OpenAI-compatible proxy ignores response_format and wraps a
// pure JSON object in a fenced block. Outputs with prose outside the fence are
// left untouched so validation still rejects and repairs them.
func unwrapJSONFence(raw []byte) []byte {
	trimmed := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(trimmed, "```") {
		return raw
	}
	newline := strings.IndexByte(trimmed, '\n')
	if newline < 0 {
		return raw
	}
	header := strings.TrimSpace(trimmed[3:newline])
	if header != "" && !strings.EqualFold(header, "json") {
		return raw
	}
	rest := trimmed[newline+1:]
	if !strings.HasSuffix(rest, "```") {
		return raw
	}
	body := rest[:len(rest)-3]
	if body != "" && !strings.HasSuffix(body, "\n") {
		return raw
	}
	inner := strings.TrimSpace(body)
	if !strings.HasPrefix(inner, "{") || !strings.HasSuffix(inner, "}") {
		return raw
	}
	return []byte(inner)
}

func validateSingleJSON(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := uniqueJSON(dec, 0); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("只允许输出一个完整 JSON 对象")
	}
	return nil
}

// Validate the JSON document before handing it to a Go struct decoder, which
// would otherwise accept duplicate keys and silently replace earlier values.
func uniqueJSON(dec *json.Decoder, depth int) error {
	if depth > 100 {
		return fmt.Errorf("JSON 嵌套过深")
	}
	token, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	names := map[string]bool{}
	for dec.More() {
		if delim == '{' {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok || names[name] {
				return fmt.Errorf("字段 %q 重复或无效", key)
			}
			names[name] = true
		}
		if err := uniqueJSON(dec, depth+1); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}

func validateJSONSchema(raw []byte, schema any) error {
	if err := validateSingleJSON(raw); err != nil {
		return err
	}
	var definition jsonschema.Schema
	data, err := json.Marshal(schema)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, &definition); err != nil {
		return err
	}
	resolved, err := definition.Resolve(nil)
	if err != nil {
		return err
	}
	var value any
	if err = json.Unmarshal(raw, &value); err != nil {
		return err
	}
	return resolved.Validate(value)
}

// Retry only a completed, invalid model decision. No tool or document write is
// performed here, and a transport failure or a cancelled stream exits at once.
func (s *Server) checkedOutput(ctx context.Context, req structuredRequest, check func([]byte) error) error {
	state, _ := ctx.Value(contextCallKey{}).(contextCall)
	prompt := req.prompt
	for attempt := 1; attempt <= 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		span := state.Span
		if span == nil || attempt > 1 {
			span = state.Trace.startSpan(doraeval.SpanLLM, req.name, prompt)
		}
		if span != nil {
			span.span.Attributes["format.attempt"] = attempt
		}
		callCtx := withContextOutput(withCallTrace(ctx, state.Trace, span, state.Stage, state.Plan), state.Output)
		response, err := s.ai.streamMedia(callCtx, req.model, prompt, req.instructions, req.reasoning, req.format, req.files)
		if err != nil {
			span.End("", err)
			return err
		}
		var capture captureObserver
		raw, err := collectAIJSONLimited(response.Body, capture.Observe, req.maxBytes)
		_ = response.Body.Close()
		capture.apply(span)
		if err != nil {
			span.End("", err)
			return err
		}
		candidate := unwrapJSONFence(raw)
		err = validateSingleJSON(candidate)
		if err == nil && req.normalize != nil {
			candidate = req.normalize(candidate)
		}
		if err == nil {
			err = validateJSONSchema(candidate, req.format["schema"])
		}
		if err == nil {
			err = check(candidate)
		}
		if err != nil && span != nil {
			span.span.AddEvent("结构化输出校验失败", Object{"attempt": attempt, "error": err.Error(), "retry": attempt < 3})
		}
		span.End(string(raw), err)
		if err == nil {
			return nil
		}
		if attempt == 3 {
			return fail(502, "模型连续三次返回无效操作或输出格式，本次生成已停止")
		}
		feedbackObj := Object{"error": limitTextBytes(err.Error(), 900), "previousOutput": limitTextBytes(string(raw), 1800)}
		if schema := req.format["schema"]; schema != nil {
			feedbackObj["schema"] = schema
		}
		feedback, _ := json.Marshal(feedbackObj)
		suffix := "\n\n上一轮输出未通过校验。依据原始任务和 JSON Schema 重新输出单个纯 JSON 对象（不要使用 Markdown 代码块），仅修正错误。以下 JSON 是校验资料：\n" + string(feedback)
		if state.Plan != nil && estimateContextTokens(suffix) > state.Plan.InputBudget-state.Plan.InputTokens {
			delete(feedbackObj, "schema")
			feedback, _ = json.Marshal(feedbackObj)
			suffix = "\n\n上一轮输出未通过校验。依据原始任务和 JSON Schema 重新输出完整对象，仅修正错误。以下 JSON 是校验资料：\n" + string(feedback)
		}
		if state.Plan != nil && estimateContextTokens(suffix) > state.Plan.InputBudget-state.Plan.InputTokens {
			suffix = "\n请修正上次错误并只输出符合 Schema 的对象。" + limitTextBytes(err.Error(), 180)
			if estimateContextTokens(suffix) > state.Plan.InputBudget-state.Plan.InputTokens {
				return fail(413, "格式修正反馈超出当前上下文预算，请缩小范围后重试")
			}
		}
		prompt = strings.TrimSpace(req.prompt) + suffix
	}
	return nil
}

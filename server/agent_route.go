package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"time"

	"github.com/baciii759/DoraEval/sdk/go/doraeval"
)

type AgentRouteDecision struct {
	Action string `json:"action"`
}

type AgentPendingEdit struct {
	Instruction string `json:"instruction"`
	Summary     string `json:"summary"`
}

const (
	agentRouteAnswerExample = `{"action":"answer"}`
	agentRouteEditExample   = `{"action":"edit"}`
)

const agentRouteInstructions = `你是 Folio 文档操作代理，只判断用户最新消息应该走哪条路径，不直接回答问题，也不执行编辑。

可选动作只有：
- answer：解释、分析、总结、翻译、举例、比较、头脑风暴、询问建议，或用户只是想知道某件事。回答内容本身不需要持久写入文档时选择 answer。
- edit：用户明确要求修改当前文档并希望结果保存到文档中，例如新增、删除、替换、改写、润色、优化、移动、重排、补充或更新标题、段落、章节和正文。

结合最近对话理解“继续改”“把刚才那段删掉”“再短一点”等指代。仅当用户的最新意图是持久修改文档时选择 edit；如果主要是在咨询怎么做、请求示例或只想得到回答，选择 answer。无法确定时选择 answer，避免误改文档。

如果 pendingEdit 存在，表示当前文档已有一份等待用户确认的修改提案。用户的新消息可能是在继续调整这份提案（选择 edit），也可能是在问一个与提案无关的问题（选择 answer），按最新消息的主要意图判断。

严格输出指定 JSON，不要回答用户问题，不要输出解释。

输出格式示例（只能输出其中一个 JSON 对象，不要输出代码围栏、解释或其他字段）：
answer：` + agentRouteAnswerExample + `
edit：` + agentRouteEditExample

func agentRouteFormat() Object {
	return Object{
		"type":   "json_schema",
		"name":   "agent_route",
		"strict": true,
		"schema": Object{
			"type":                 "object",
			"additionalProperties": false,
			"properties": Object{
				"action": Object{"type": "string", "enum": []string{"answer", "edit"}},
			},
			"required": []string{"action"},
		},
	}
}

func decodeAgentRouteDecision(value []byte) (string, error) {
	decoder := json.NewDecoder(bytes.NewReader(value))
	decoder.DisallowUnknownFields()
	var decision AgentRouteDecision
	if err := decoder.Decode(&decision); err != nil {
		return "", fail(502, "Agent 判断格式无效，请重新发送")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return "", fail(502, "Agent 判断格式无效，请重新发送")
	}
	if decision.Action != "answer" && decision.Action != "edit" {
		return "", fail(502, "Agent 返回了无效操作，请重新发送")
	}
	return decision.Action, nil
}

// decideAgentRoute is the model-backed route_question Tool used by the main
// Agent loop. It records a TOOL Span inside the caller's trace and never starts
// or flushes a trace of its own.
func (s *Server) decideAgentRoute(ctx context.Context, trace *aiTrace, input AIInput) (string, error) {
	if input.Scope == "none" {
		span := trace.startSpan(doraeval.SpanTool, "route_question", input.Question)
		span.End(agentRouteAnswerExample, nil)
		return "answer", nil
	}
	s.mu.Lock()
	doc, err := s.document(input.Path)
	title := ""
	if err == nil {
		title = doc.Title
		if doc.Version != input.Version {
			err = fail(409, "原文已更新，请重新选择文字后再发送")
		}
	}
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	span := trace.startSpan(doraeval.SpanTool, "route_question", input.Question)
	if s.jev != nil {
		decision, jevErr := s.jev.route(withCallTrace(ctx, trace, span, "route_jev", nil), input, title)
		if jevErr == nil {
			if span != nil && span.span != nil {
				span.span.Provider = "edgeone"
				span.span.Attributes["agent.route.decider"] = "jev"
				span.span.Attributes["agent.route.confidence"] = decision.Confidence
				for option, probability := range decision.Probabilities {
					span.span.Attributes["agent.route.probability."+option] = probability
				}
			}
			decision.Usage.apply(span, decision.Model)
			output, _ := json.Marshal(Object{"action": decision.Action})
			span.End(string(output), nil)
			return decision.Action, nil
		}
		if span != nil && span.span != nil {
			span.span.Attributes["agent.route.decider"] = "llm-fallback"
			span.span.Attributes["agent.route.jev_error"] = jevErr.Error()
		}
		log.Printf("Jev route unavailable, falling back to LLM: %v", jevErr)
	}
	if err := s.checkAIModel(ctx, input.Model, ""); err != nil {
		span.End("", err)
		return "", err
	}
	data := Object{
		"documentTitle":   title,
		"scope":           input.Scope,
		"selectedText":    input.Anchor.Quote,
		"before":          input.Anchor.Prefix,
		"after":           input.Anchor.Suffix,
		"recentChat":      input.History,
		"question":        input.Question,
		"attachmentCount": len(input.AttachmentIDs),
	}
	if input.PendingEdit != nil {
		data["pendingEdit"] = input.PendingEdit
	}
	var prompt bytes.Buffer
	encoder := json.NewEncoder(&prompt)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(data)

	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	routePrompt := "判断以下 Agent 请求应走 answer 还是 edit：\n" + prompt.String()
	if span != nil && span.span != nil {
		span.span.Model = input.Model
		span.span.Provider = "openai-compatible"
		if s.dora != nil {
			span.span.Attributes["agent.route.prompt"] = s.dora.promptSlugs[doraPromptRoute]
		}
	}
	instructions := s.promptFor(ctx, doraPromptRoute, nil)
	ctx = withContextOutput(withCallTrace(ctx, trace, span, "route", nil), 1024)
	response, err := s.ai.streamMedia(ctx, input.Model, routePrompt, instructions, s.lightReasoningEffort(ctx, input.Model), agentRouteFormat(), nil)
	if err != nil {
		span.End("", err)
		return "", err
	}
	defer response.Body.Close()
	var captured captureObserver
	value, err := collectAIJSONLimited(response.Body, captured.Observe, 4096)
	captured.apply(span)
	if err != nil {
		span.End("", err)
		return "", err
	}
	action, err := decodeAgentRouteDecision(value)
	span.End(string(value), err)
	if err != nil {
		return "", err
	}
	return action, nil
}

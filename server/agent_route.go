package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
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

const agentRouteInstructions = `你是 Folio 文档操作代理，只判断用户最新消息应该走哪条路径，不直接回答问题，也不执行编辑。

可选动作只有：
- answer：解释、分析、总结、翻译、举例、比较、头脑风暴、询问建议，或用户只是想知道某件事。回答内容本身不需要持久写入文档时选择 answer。
- edit：用户明确要求修改当前文档并希望结果保存到文档中，例如新增、删除、替换、改写、润色、优化、移动、重排、补充或更新标题、段落、章节和正文。

结合最近对话理解“继续改”“把刚才那段删掉”“再短一点”等指代。仅当用户的最新意图是持久修改文档时选择 edit；如果主要是在咨询怎么做、请求示例或只想得到回答，选择 answer。无法确定时选择 answer，避免误改文档。

如果 pendingEdit 存在，表示当前文档已有一份等待用户确认的修改提案。用户的新消息可能是在继续调整这份提案（选择 edit），也可能是在问一个与提案无关的问题（选择 answer），按最新消息的主要意图判断。

严格输出指定 JSON，不要回答用户问题，不要输出解释。`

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

func (s *Server) serveAgentRoute(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		aiError(w, fail(405, "请求方法不支持"))
		return
	}
	var input AIInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&input); err != nil {
		aiError(w, fail(400, "Agent 请求无效或过长"))
		return
	}
	input.Question = strings.TrimSpace(input.Question)
	if input.Scope == "" {
		input.Scope = "selection"
	}
	if input.Scope != "selection" && input.Scope != "document" {
		aiError(w, fail(400, "请选择有效的提问范围"))
		return
	}
	if input.Question == "" || len(input.Question) > 12000 || len(input.Anchor.Quote) > 24000 || len(input.Anchor.Prefix) > 2000 || len(input.Anchor.Suffix) > 2000 || len(input.History) > 8 {
		aiError(w, fail(400, "问题与选区请保持在允许长度内"))
		return
	}
	if input.PendingEdit != nil {
		input.PendingEdit.Instruction = strings.TrimSpace(input.PendingEdit.Instruction)
		input.PendingEdit.Summary = strings.TrimSpace(input.PendingEdit.Summary)
		if len(input.PendingEdit.Instruction) > 12000 || len(input.PendingEdit.Summary) > 2000 {
			aiError(w, fail(400, "待确认的修改提案信息过长"))
			return
		}
	}
	historyBytes := 0
	for _, turn := range input.History {
		historyBytes += len(turn.Question) + len(turn.Answer)
	}
	if historyBytes > 60000 {
		aiError(w, fail(400, "最近对话过长，请开始新的会话"))
		return
	}

	trace := s.startAITrace("FolioAgentRoute", input.Question, input.SessionID)
	failTrace := func(err error) {
		trace.finish("", err)
		aiError(w, err)
	}
	documentSpan := trace.startSpan(doraeval.SpanRetriever, "read document context", input.Path)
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
	if err == nil {
		documentSpan.End(title, nil)
	} else {
		documentSpan.End("", err)
	}
	if err != nil {
		failTrace(err)
		return
	}
	if err := s.checkAIModel(r.Context(), input.Model, ""); err != nil {
		failTrace(err)
		return
	}
	select {
	case s.ai.slots <- struct{}{}:
		defer func() { <-s.ai.slots }()
	default:
		failTrace(fail(429, "已有生成任务正在运行，请稍后再试"))
		return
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

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	routePrompt := "判断以下 Agent 请求应走 answer 还是 edit：\n" + prompt.String()
	instructions := s.promptFor(ctx, doraPromptRoute, trace)
	llmSpan := trace.startSpan(doraeval.SpanLLM, "chat "+input.Model, routePrompt)
	if llmSpan != nil && llmSpan.span != nil {
		llmSpan.span.Model = input.Model
		llmSpan.span.Provider = "openai-compatible"
	}
	response, err := s.ai.stream(ctx, input.Model, routePrompt, instructions, agentRouteFormat())
	if err != nil {
		llmSpan.End("", err)
		failTrace(err)
		return
	}
	defer response.Body.Close()
	var captured captureObserver
	value, err := collectAIJSONLimited(response.Body, captured.Observe, 4096)
	llmSpan.End(captured.output.String(), err)
	if err != nil {
		failTrace(err)
		return
	}
	action, err := decodeAgentRouteDecision(value)
	if err != nil {
		failTrace(err)
		return
	}
	trace.finish(action, nil)
	jsonResponse(w, 200, Object{"action": action})
}

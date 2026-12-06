package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func readAIInput(w http.ResponseWriter, r *http.Request, limit int64) (AIInput, error) {
	var input AIInput
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if err := decoder.Decode(&input); err != nil {
		return input, fail(400, "提问内容无效或过长")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return input, fail(400, "请求格式无效")
	}
	return input, nil
}

func validateAIInput(input *AIInput) error {
	if err := input.normalizeEffort(); err != nil {
		return err
	}
	input.Question = strings.TrimSpace(input.Question)
	if input.Scope == "" {
		input.Scope = "selection"
	}
	if !validAIScope(input.Scope) {
		return fail(400, "请选择有效的提问范围")
	}
	if len(input.MCPIDs) > 8 {
		return fail(400, "每次最多选择 8 个 MCP 服务")
	}
	if input.Question == "" || len(input.Question) > 12000 || (input.Scope != "none" && strings.TrimSpace(input.Anchor.Quote) == "") ||
		len(input.Anchor.Quote) > 24000 || len(input.Anchor.Prefix) > 2000 || len(input.Anchor.Suffix) > 2000 {
		return fail(400, "请选择一段文字，问题与选区请保持在允许长度内")
	}
	total := 0
	for _, turn := range input.History {
		total += len(turn.Question) + len(turn.Answer)
	}
	if total > 2<<20 {
		return fail(400, "历史问答过长，请开始新的提问")
	}
	if input.ContextMode != "" && input.ContextMode != "session" {
		return fail(400, "上下文模式无效")
	}
	if len(input.PendingTurns) > 20 {
		return fail(413, "待同步消息过多，请先同步会话")
	}
	if input.TurnID != "" && !hexLength(strings.ReplaceAll(input.TurnID, "-", ""), 16) {
		return fail(400, "对话标识无效")
	}
	if input.PendingEdit != nil {
		input.PendingEdit.Instruction = strings.TrimSpace(input.PendingEdit.Instruction)
		input.PendingEdit.Summary = strings.TrimSpace(input.PendingEdit.Summary)
		if input.PendingEdit.Instruction == "" || len(input.PendingEdit.Instruction) > 12000 || len(input.PendingEdit.Summary) > 2000 {
			return fail(400, "待确认的修改提案信息过长")
		}
	}
	if input.EditContext != nil {
		context := input.EditContext
		context.PreviousSummary = strings.TrimSpace(context.PreviousSummary)
		if len(context.PreviousContent) > maxDocumentEditBytes || len(context.PreviousSummary) > 2000 || len(context.Feedback) > maxDocumentEditFeedback {
			return fail(413, "上一版修改稿或连续修改要求过长")
		}
		for index := range context.Feedback {
			context.Feedback[index] = strings.TrimSpace(context.Feedback[index])
			if context.Feedback[index] == "" || len(context.Feedback[index]) > 12000 {
				return fail(400, "每轮补充要求必须非空且不超过 12000 字节")
			}
		}
	}
	return nil
}

func agentDocumentEditInput(input AIInput) DocumentEditInput {
	version := input.DocumentVersion
	if version == "" {
		version = input.Version
	}
	instruction := input.Question
	feedback := []string{}
	previousContent, previousSummary := "", ""
	if input.EditContext != nil {
		previousContent = input.EditContext.PreviousContent
		previousSummary = input.EditContext.PreviousSummary
		feedback = append(feedback, input.EditContext.Feedback...)
	}
	if input.PendingEdit != nil {
		instruction = input.PendingEdit.Instruction
		feedback = append(feedback, input.Question)
	}
	sourceText := ""
	sourceFetched := false
	if input.prepared != nil {
		sourceText, sourceFetched = researchSourceText(input.prepared.MCPData)
	}
	history := make([]SupplementTurn, 0, len(input.History))
	for _, turn := range input.History {
		history = append(history, SupplementTurn{Question: turn.Question, Answer: turn.Answer})
	}
	return DocumentEditInput{
		ContextInput:    &input,
		Path:            input.Path,
		Version:         version,
		Instruction:     instruction,
		PreviousContent: previousContent,
		PreviousSummary: previousSummary,
		Feedback:        feedback,
		History:         history,
		Model:           input.Model,
		SkillIDs:        input.SkillIDs,
		Anchor:          input.Anchor,
		Stream:          true,
		SourceText:      sourceText,
		RequireSource:   sourceFetched && requiresSourceVerbatim(input.Question),
	}
}

func startAgentStream(w http.ResponseWriter, action string) error {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := fmt.Fprintf(w, "event: route\ndata: {\"action\":%q,\"tool\":\"route_question\"}\n\n", action); err != nil {
		return err
	}
	return http.NewResponseController(w).Flush()
}

func sendAIStreamError(w http.ResponseWriter, err error) {
	_, message := aiErrorDetails(err)
	payload, _ := json.Marshal(Object{"message": message})
	_, _ = fmt.Fprintf(w, "event: error\ndata: %s\n\n", payload)
	_ = http.NewResponseController(w).Flush()
}

func (s *Server) serveAgent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		aiError(w, fail(405, "请求方法不支持"))
		return
	}
	if s.ai == nil {
		aiError(w, fail(503, "AI 服务尚未配置"))
		return
	}
	input, err := readAIInput(w, r, 2<<20)
	if err != nil {
		aiError(w, err)
		return
	}
	if err = validateAIInput(&input); err != nil {
		aiError(w, err)
		return
	}
	select {
	case s.ai.slots <- struct{}{}:
		defer func() { <-s.ai.slots }()
	default:
		aiError(w, fail(429, "已有生成任务正在运行，请稍后再试"))
		return
	}

	unlock, lockErr := s.lockContextSession(&input)
	if lockErr != nil {
		aiError(w, lockErr)
		return
	}
	defer unlock()
	trace := s.traceInput(w, doraTraceAgent, input)
	r = r.WithContext(withCallTrace(r.Context(), trace, nil, "answer", nil))
	prepared, prepareErr := s.prepareAnswerContext(r.Context(), input, trace, false)
	if prepareErr != nil {
		trace.finish("", prepareErr)
		aiError(w, prepareErr)
		return
	}
	input = prepared.Input
	input.prepared = prepared
	action, err := s.decideAgentRoute(r.Context(), trace, input)
	if err != nil {
		trace.finish("", err)
		aiError(w, err)
		return
	}
	if action == "edit" && input.EditorDirty {
		err = fail(409, "源文有未保存的修改，请先保存后再让 AI 修改文档")
		trace.finish("", err)
		aiError(w, err)
		return
	}
	if err = startAgentStream(w, action); err != nil {
		if !errors.Is(err, r.Context().Err()) {
			trace.finish("", err)
		}
		return
	}
	if action == "edit" {
		ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
		defer cancel()
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(490 * time.Second))
		prepared, err = s.prepareMCPAnswer(ctx, prepared, trace, func(activity MCPActivity) error {
			return supplementEvent(w, http.NewResponseController(w), "tool", activity)
		})
		if err != nil {
			trace.finish("", err)
			sendAIStreamError(w, err)
			return
		}
		input.prepared = prepared
		s.serveDocumentEditWithTrace(w, r, agentDocumentEditInput(input), trace, true, true)
		return
	}
	s.serveAnswerWithTrace(w, r, input, trace, true, true)
}

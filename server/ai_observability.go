package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/baciii759/DoraEval/sdk/go/doraeval"
)

type contextCallKey struct{}
type contextCall struct {
	Trace  *aiTrace
	Span   *aiTraceSpan
	Plan   *ContextPlan
	Stage  string
	Output int
}

func withContextOutput(ctx context.Context, output int) context.Context {
	state, _ := ctx.Value(contextCallKey{}).(contextCall)
	state.Output = output
	return context.WithValue(ctx, contextCallKey{}, state)
}
func withCallTrace(ctx context.Context, trace *aiTrace, span *aiTraceSpan, stage string, plan *ContextPlan) context.Context {
	state, _ := ctx.Value(contextCallKey{}).(contextCall)
	state.Trace = trace
	state.Span = span
	state.Stage = stage
	state.Plan = plan
	if plan != nil {
		state.Output = plan.OutputReserve
	}
	return context.WithValue(ctx, contextCallKey{}, state)
}
func (s *Server) traceInput(w http.ResponseWriter, name string, input AIInput) *aiTrace {
	trace := s.startAITrace(name, input.Question, input.SessionID)
	if trace != nil && trace.trace != nil {
		trace.trace.Attributes["folio.turn_id"] = input.TurnID
		trace.trace.Attributes["doraeval.call.request"] = input
		trace.trace.Attributes["folio.document_path"] = input.Path
		trace.trace.Attributes["folio.document_version"] = input.Version
		trace.trace.Attributes["context.policy_version"] = contextPolicyVersion
		w.Header().Set("X-Folio-Trace-ID", trace.trace.ID)
	}
	return trace
}
func contextPlanMetadata(plan *ContextPlan) *ContextPlan {
	if plan == nil {
		return nil
	}
	copy := *plan
	copy.Sections = append([]ContextSection{}, plan.Sections...)
	for index := range copy.Sections {
		copy.Sections[index].Content = ""
	}
	if copy.Summary != nil {
		summary := *copy.Summary
		summary.Content = ""
		copy.Summary = &summary
	}
	return &copy
}

type upstreamCallError struct {
	Status    int
	Message   string
	RequestID string
	Body      string
	Cause     error
}

func (e *upstreamCallError) Error() string { return e.Message }
func (e *upstreamCallError) Unwrap() error { return e.Cause }
func (e *upstreamCallError) Diagnostics() any {
	var body any
	if json.Unmarshal([]byte(e.Body), &body) != nil {
		body = e.Body
	}
	return Object{"stage": "ai-bridge", "httpStatus": e.Status, "requestId": e.RequestID, "upstreamResponse": body}
}

// Diagnostics emitted by a private bridge are recorded through the SDK and
// removed before any SSE reaches a browser. No error/context log is stored in
// the Folio database.
type diagnosticBody struct {
	body             io.ReadCloser
	reader           *bufio.Reader
	pending          []byte
	span             *aiTraceSpan
	err              error
	output           strings.Builder
	reasoning        strings.Builder
	done             bool
	usage            aiUsage
	finished         bool
	transport        *aiTraceSpan
	provider         *aiTraceSpan
	providerResponse Object
}

func newDiagnosticBody(body io.ReadCloser, span *aiTraceSpan, transport ...*aiTraceSpan) *diagnosticBody {
	result := &diagnosticBody{body: body, reader: bufio.NewReader(body), span: span}
	if len(transport) > 0 {
		result.transport = transport[0]
	}
	return result
}
func (b *diagnosticBody) Read(dst []byte) (int, error) {
	for len(b.pending) == 0 {
		var frame strings.Builder
		for {
			line, err := b.reader.ReadString('\n')
			frame.WriteString(line)
			if err != nil {
				if frame.Len() == 0 {
					b.finish(err)
					return 0, err
				}
				break
			}
			if line == "\n" || line == "\r\n" {
				break
			}
			if frame.Len() > 32<<20 {
				err = fmt.Errorf("upstream event exceeds diagnostic limit")
				b.finish(err)
				return 0, err
			}
		}
		text := frame.String()
		event, data := "", ""
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(line, "event:") {
				event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			}
			if strings.HasPrefix(line, "data:") {
				data += strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			}
		}
		if event == "diagnostic" {
			var value any
			if json.Unmarshal([]byte(data), &value) == nil {
				b.recordDiagnostic(value)
			}
			continue
		}
		var value aiStreamEvent
		if json.Unmarshal([]byte(data), &value) == nil {
			if event == "delta" {
				b.output.WriteString(value.Text)
			}
			if event == "reasoning" {
				b.reasoning.WriteString(value.Text)
			}
			if event == "done" {
				b.done = true
			}
			if event == "done" && value.Usage != nil {
				b.usage = *value.Usage
			}
			if event == "error" {
				b.err = fmt.Errorf("%s", value.Message)
			}
		}
		b.pending = []byte(text)
	}
	n := copy(dst, b.pending)
	b.pending = b.pending[n:]
	return n, nil
}
func (b *diagnosticBody) finish(err error) {
	if b.finished {
		return
	}
	b.finished = true
	if b.err == nil && err != io.EOF {
		b.err = err
	}
	if b.err == nil && !b.done {
		b.err = io.ErrUnexpectedEOF
	}
	if b.span != nil {
		if b.span.span != nil {
			b.span.span.SetResponse(Object{"answer": b.output.String(), "reasoning": b.reasoning.String(), "usage": b.usage})
		}
		b.usage.apply(b.span, "")
		b.span.End(b.output.String(), b.err)
	}
	if b.provider != nil {
		response := b.providerResponse
		if response == nil {
			response = Object{}
		}
		response["answer"] = b.output.String()
		response["reasoning"] = b.reasoning.String()
		response["usage"] = b.usage
		b.provider.span.SetResponse(response)
		b.provider.End(b.output.String(), b.err)
	}
	b.transport.End("stream finished", b.err)
}
func (b *diagnosticBody) Close() error { err := b.body.Close(); b.finish(err); return err }

func (s *Server) serveTurnContext(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		aiError(w, fail(405, "请求方法不支持"))
		return
	}
	value, err := s.loadTurnContext(r.Context(), r.URL.Query().Get("path"), r.URL.Query().Get("sessionId"), r.URL.Query().Get("turnId"))
	if err != nil {
		aiError(w, err)
		return
	}
	jsonResponse(w, 200, value)
}
func (s *Server) loadTurnContext(ctx context.Context, path, sessionID, turnID string) (Object, error) {
	if s.dora == nil {
		return Object{"configured": false, "traces": []any{}}, nil
	}
	if !hexLength(strings.ReplaceAll(turnID, "-", ""), 16) {
		return nil, fail(400, "对话标识无效")
	}
	s.mu.Lock()
	doc, err := s.document(path)
	var session ChatSession
	if err == nil {
		session, err = s.resolveChatSession(doc.ID, sessionID)
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	page, err := s.dora.client.ListTraces(ctx, doraeval.TraceQuery{SessionID: session.ID, TurnID: turnID, Limit: 20})
	if err != nil {
		return nil, fail(503, "DoraEval 调用日志暂时无法读取，请重试")
	}
	logs := []*doraeval.TraceLogs{}
	for _, trace := range page.Items {
		record, err := s.dora.client.GetTraceLogs(ctx, trace.ID)
		if err != nil {
			return nil, fail(503, "DoraEval 调用详情读取失败，请重试")
		}
		if record.Trace.SessionID != "" && record.Trace.SessionID != session.ID {
			continue
		}
		if value, ok := record.Trace.Metadata["folio.document_path"].(string); ok && value != "cloud:"+doc.ID {
			continue
		}
		logs = append(logs, record)
	}
	return Object{"configured": true, "traces": logs}, nil
}

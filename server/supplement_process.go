package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/baciii759/DoraEval/sdk/go/doraeval"
)

// A request owns one process span. Both the streaming UI and the trace observe
// the same stages. Only milestones go to DoraEval; the LLM span owns the text.
type supplementProcess struct {
	w                                http.ResponseWriter
	controller                       *http.ResponseController
	span                             *aiTraceSpan
	streaming                        bool
	writeErr                         error
	attempt, generated, lastRecorded int
	lastProgress                     time.Time
}

func (p *supplementProcess) event(stage, text string, fields Object) {
	if p.span == nil {
		return
	}
	if fields == nil {
		fields = Object{}
	}
	fields["stage"] = stage
	fields["attempt"] = p.attempt
	fields["generatedChars"] = p.generated
	p.span.span.AddEvent(text, fields)
}

func (p *supplementProcess) send(event string, value any) error {
	if p.streaming && p.writeErr == nil {
		p.writeErr = supplementEvent(p.w, p.controller, event, value)
	}
	return p.writeErr
}

func (p *supplementProcess) stage(stage, text string, fields Object) error {
	p.event(stage, text, fields)
	return p.send("stage", Object{"text": text})
}

func (p *supplementProcess) observe(progress supplementProgress) error {
	switch progress.Event {
	case "reasoning":
		return p.send("reasoning", Object{"text": progress.Text})
	case "delta":
		if progress.Text == "" {
			return nil
		}
		first := p.generated == 0
		p.generated += utf8.RuneCountInString(progress.Text)
		if first {
			if err := p.stage("receiving", supplementAttemptText("正在接收模型输出", p.attempt), nil); err != nil {
				return err
			}
		}
		if p.generated-p.lastRecorded >= 4096 {
			p.event("progress", "接收模型输出", nil)
			p.lastRecorded = p.generated
		}
		if time.Since(p.lastProgress) >= 120*time.Millisecond {
			p.lastProgress = time.Now()
			return p.send("progress", Object{"generated": p.generated})
		}
	case "done":
		p.event("received", "已接收完整模型输出", nil)
		return p.send("progress", Object{"generated": p.generated})
	}
	return nil
}

func (s *Server) reportSupplement(w http.ResponseWriter, r *http.Request, input SupplementInput) {
	trace := s.traceInput(w, "FolioDocumentSupplement", AIInput{Path: input.Path, Version: input.Version, Model: input.Model, Question: input.Question, SessionID: input.SessionID, TurnID: input.TurnID})
	p := supplementProcess{w: w, controller: http.NewResponseController(w), span: trace.startSpan(doraeval.SpanPlan, "整理过程", input.ConversationScope)}
	if p.span != nil {
		p.span.span.SetRequest(Object{"scope": input.ConversationScope, "mode": input.Mode, "targetId": input.TargetID, "model": input.Model, "maxAttempts": maxSupplementAttempts})
	}
	ctx, cancel := context.WithTimeout(r.Context(), 300*time.Second)
	defer cancel()
	_ = p.controller.SetWriteDeadline(time.Now().Add(310 * time.Second))
	preview, err := s.generateSupplement(ctx, input, trace, &p)
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		if p.streaming {
			err = p.send("done", preview)
		} else {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			err = json.NewEncoder(w).Encode(preview)
			p.writeErr = err
		}
	}
	if err == nil {
		summary, _ := preview["summary"].(string)
		changes, _ := preview["changes"].([]Object)
		destinations := make([]Object, 0, len(changes))
		for _, change := range changes {
			destinations = append(destinations, Object{"action": change["action"], "targetId": change["targetId"], "targetTitle": change["targetTitle"], "title": change["title"]})
		}
		p.event("completed", "补充预览已生成", Object{"action": preview["action"], "targetTitle": preview["targetTitle"], "summary": summary, "changeCount": len(changes), "destinations": destinations})
		p.span.End(summary, nil)
		trace.finish(summary, nil)
		return
	}
	stage, message := "failed", "整理失败"
	clientErr := err
	switch ctx.Err() {
	case context.Canceled:
		stage, message, err = "cancelled", "整理请求已取消", context.Canceled
	case context.DeadlineExceeded:
		stage, message, err = "timeout", "整理超时", context.DeadlineExceeded
		clientErr = fail(504, "补充整理超时，请缩小本次范围后重试")
	}
	p.event(stage, message, Object{"error": err.Error()})
	p.span.End(message, err)
	trace.finish(message, err)
	if p.writeErr != nil || errors.Is(err, context.Canceled) {
		return
	}
	if !p.streaming {
		aiError(w, clientErr)
		return
	}
	_, detail := aiErrorDetails(clientErr)
	_ = p.send("error", Object{"message": detail})
}

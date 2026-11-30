package main

import (
	"encoding/json"
	"time"

	"github.com/baciii759/DoraEval/sdk/go/doraeval"
)

type recordedProviderError struct{ Detail any }

func (e recordedProviderError) Error() string    { return "供应商调用失败" }
func (e recordedProviderError) Diagnostics() any { return e.Detail }
func diagnosticTime(value any) time.Time {
	if text, ok := value.(string); ok {
		parsed, _ := time.Parse(time.RFC3339Nano, text)
		return parsed
	}
	return time.Time{}
}
func (b *diagnosticBody) child(name string) *aiTraceSpan {
	parent := b.transport
	if parent == nil {
		parent = b.span
	}
	if parent == nil || parent.span == nil || parent.trace == nil || parent.trace.trace == nil {
		return nil
	}
	return &aiTraceSpan{trace: parent.trace, span: parent.trace.trace.StartChildSpan(parent.span.ID, doraeval.SpanTool, name, "")}
}
func (b *diagnosticBody) recordDiagnostic(value any) {
	if b.span != nil && b.span.span != nil {
		b.span.span.AddEvent("provider diagnostic", value)
	}
	event, ok := value.(map[string]any)
	if !ok {
		return
	}
	stage, _ := event["stage"].(string)
	if stage == "provider.request" {
		payload, _ := event["payload"].(map[string]any)
		if payload["request"] == nil {
			return
		}
		b.provider = b.child("provider HTTP")
		if b.provider != nil {
			b.provider.span.SetRequest(Object{"captureLevel": "provider", "payload": payload["request"]})
			b.providerResponse = Object{}
			for key, value := range payload {
				if key != "request" {
					b.providerResponse[key] = value
				}
			}
			b.provider.span.SetResponse(b.providerResponse)
			if started := diagnosticTime(payload["startedAt"]); !started.IsZero() {
				b.provider.span.StartTime = started
			}
			if provider, ok := payload["provider"].(string); ok {
				b.provider.span.Provider = provider
			}
		}
	} else if stage == "provider.error" {
		if b.provider != nil {
			b.provider.span.RecordError(recordedProviderError{event["payload"]})
		}
	} else if stage == "preprocessing" {
		items, _ := event["payload"].([]any)
		for _, item := range items {
			payload, _ := item.(map[string]any)
			child := b.child("audio transcription")
			if child == nil {
				continue
			}
			child.span.SetRequest(payload["request"])
			child.span.SetResponse(payload["response"])
			if started := diagnosticTime(payload["startedAt"]); !started.IsZero() {
				child.span.StartTime = started
			}
			var err error
			if payload["error"] != nil {
				err = recordedProviderError{payload}
			}
			child.End("", err)
			if ended := diagnosticTime(payload["endedAt"]); !ended.IsZero() {
				child.span.EndTime = ended
			}
		}
	}
}
func recordRejectedProvider(span, transport *aiTraceSpan, body []byte) {
	var value map[string]any
	if json.Unmarshal(body, &value) != nil {
		return
	}
	details, _ := value["diagnostics"].(map[string]any)
	if details == nil {
		return
	}
	request, _ := details["request"].(map[string]any)
	if request == nil {
		return
	}
	recorder := &diagnosticBody{span: span, transport: transport}
	if events, ok := request["preprocessing"]; ok {
		recorder.recordDiagnostic(Object{"stage": "preprocessing", "payload": events})
		return
	}
	child := recorder.child("provider HTTP failure")
	if child == nil {
		return
	}
	child.span.SetRequest(Object{"captureLevel": "provider", "payload": request})
	child.span.SetResponse(details["response"])
	if started := diagnosticTime(details["startedAt"]); !started.IsZero() {
		child.span.StartTime = started
	}
	if provider, ok := details["provider"].(string); ok {
		child.span.Provider = provider
	}
	child.End("", recordedProviderError{details})
}

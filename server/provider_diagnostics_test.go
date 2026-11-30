package main

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/baciii759/DoraEval/sdk/go/doraeval"
)

func TestProviderStreamPreservesHTTPMetadataAndOriginalFailure(t *testing.T) {
	raw := doraeval.NewClient(doraeval.Options{BaseURL: "http://127.0.0.1:1"}).StartTrace("fixture", "question")
	trace := &aiTrace{trace: raw}
	span := &aiTraceSpan{trace: trace, span: raw.StartSpan(doraeval.SpanLLM, "answer", "question")}
	transport := &aiTraceSpan{trace: trace, span: raw.StartChildSpan(span.span.ID, doraeval.SpanTool, "bridge", "")}
	var stream strings.Builder
	frame := func(event string, value any) {
		data, _ := json.Marshal(value)
		stream.WriteString("event: " + event + "\ndata: " + string(data) + "\n\n")
	}
	frame("diagnostic", Object{"stage": "provider.request", "payload": Object{"provider": "fixture", "httpStatus": 200, "requestId": "req-original", "request": Object{"prompt": "complete provider context", "Authorization": "Bearer hidden-credential"}}})
	frame("delta", Object{"text": strings.Repeat("untruncated output ", 8000)})
	frame("diagnostic", Object{"stage": "provider.error", "payload": Object{"rawError": "original supplier failure", "finishReason": "length"}})
	frame("error", Object{"message": "public failure"})
	body := newDiagnosticBody(io.NopCloser(strings.NewReader(stream.String())), span, transport)
	visible, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	body.Close()
	if strings.Contains(string(visible), "event: diagnostic") {
		t.Fatal("private diagnostic frame reached browser")
	}
	if body.provider == nil {
		t.Fatal("provider span missing")
	}
	encoded, _ := json.Marshal(body.provider.span.Attributes)
	for _, required := range []string{"req-original", "httpStatus", "original supplier failure", "complete provider context", strings.Repeat("untruncated output ", 7000)} {
		if !strings.Contains(string(encoded), required) {
			t.Fatal("lost provider diagnostic", required[:min(40, len(required))])
		}
	}
	if strings.Contains(string(encoded), "hidden-credential") {
		t.Fatal("provider authentication leaked")
	}
}

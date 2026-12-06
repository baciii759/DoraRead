package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

type recordedSupplementEvent struct {
	Name       string
	Attributes struct {
		Stage                   string
		Attempt, GeneratedChars int
		Issues                  []supplementValidationIssue
	}
}

func supplementTraceEvents(t *testing.T, fixture *doraFixture, traceID string, wantStatus float64) []recordedSupplementEvent {
	t.Helper()
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if traceID == "" || len(fixture.traces) != 1 {
		t.Fatalf("trace ID=%q, uploads=%d", traceID, len(fixture.traces))
	}
	scope := fixture.traces[0]["resourceSpans"].([]any)[0].(map[string]any)["scopeSpans"].([]any)[0].(map[string]any)
	for _, raw := range scope["spans"].([]any) {
		span := raw.(map[string]any)
		if span["name"] != "整理过程" {
			continue
		}
		if span["traceId"] != traceID || span["status"].(map[string]any)["code"] != wantStatus {
			t.Fatalf("unexpected process trace or status: %v", span["status"])
		}
		for _, raw := range span["attributes"].([]any) {
			attr := raw.(map[string]any)
			if attr["key"] != "doraeval.events" {
				continue
			}
			var events []recordedSupplementEvent
			if err := json.Unmarshal([]byte(attr["value"].(map[string]any)["stringValue"].(string)), &events); err != nil {
				t.Fatal(err)
			}
			return events
		}
	}
	t.Fatal("uploaded trace missing process events")
	return nil
}

func TestSupplementProcessReportsRepairAndPreview(t *testing.T) {
	fixture := newDoraFixture()
	dora := httptest.NewServer(fixture)
	defer dora.Close()
	attempt, chars := 0, 0
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			http.NotFound(w, r)
			return
		}
		attempt++
		plan := SupplementPlan{Action: "new", TargetID: "root", Title: "标题", Markdown: strings.Repeat("例", 4100)}
		if attempt == 2 {
			plan.Summary = "补充示例"
		}
		content, _ := marshalSupplementChanges(plan)
		chars = utf8.RuneCount(content)
		delta, _ := json.Marshal(Object{"text": string(content)})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: delta\ndata: %s\n\nevent: done\ndata: {}\n\n", delta)
	})
	s.dora = doraServiceForTest(t, dora)
	input["mode"], input["answer"], input["stream"] = "auto", "answer", true
	resp := call(t, s, "POST", "/api/ai/supplement", input, true)
	if !strings.Contains(resp.Body.String(), "event: done") {
		t.Fatal(resp.Body.String())
	}
	events := supplementTraceEvents(t, fixture, resp.Header().Get("X-DoraRead-Trace-ID"), 1)
	var stages []string
	for _, e := range events {
		stages = append(stages, e.Attributes.Stage)
		switch e.Attributes.Stage {
		case "invalid":
			if e.Attributes.Attempt != 1 || len(e.Attributes.Issues) == 0 || e.Attributes.Issues[0].Field != "changes[0].summary" {
				t.Fatalf("missing repair cause: %+v", e)
			}
		case "completed":
			if e.Attributes.Attempt != 2 || e.Attributes.GeneratedChars != chars || !strings.Contains(resp.Body.String(), fmt.Sprintf(`"generated":%d`, chars)) {
				t.Fatalf("incorrect final progress %+v", e)
			}
		}
	}
	if strings.Join(stages, " ") != "preparing loaded context_ready generating receiving progress received invalid generating receiving progress received validated completed" {
		t.Fatal(stages)
	}
}

type interruptedSupplementWriter struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
	stopOn string
}

func (w *interruptedSupplementWriter) Write(data []byte) (int, error) {
	if strings.HasPrefix(string(data), "event: "+w.stopOn+"\n") {
		if w.cancel != nil {
			w.cancel()
		}
		return 0, io.ErrClosedPipe
	}
	return w.ResponseRecorder.Write(data)
}

func TestSupplementProcessReportsInterruptedDelivery(t *testing.T) {
	for _, tc := range []struct {
		stopOn, outcome string
		cancel          bool
		calls           int
	}{
		{"stage", "failed", false, 0},
		{"progress", "cancelled", true, 1},
		{"done", "failed", false, 1},
	} {
		t.Run(tc.stopOn, func(t *testing.T) {
			fixture := newDoraFixture()
			dora := httptest.NewServer(fixture)
			defer dora.Close()
			calls := 0
			s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/chat" {
					http.NotFound(w, r)
					return
				}
				calls++
				plan, _ := marshalSupplementChanges(SupplementPlan{Action: "new", TargetID: "root", Title: "标题", Markdown: "正文", Summary: "摘要"})
				delta, _ := json.Marshal(Object{"text": string(plan)})
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "event: delta\ndata: %s\n\nevent: done\ndata: {}\n\n", delta)
			})
			s.dora = doraServiceForTest(t, dora)
			input["mode"], input["answer"], input["stream"] = "auto", "answer", true
			data, _ := json.Marshal(input)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r := httptest.NewRequestWithContext(ctx, "POST", "/api/ai/supplement", strings.NewReader(string(data)))
			w := &interruptedSupplementWriter{ResponseRecorder: httptest.NewRecorder(), stopOn: tc.stopOn}
			if tc.cancel {
				w.cancel = cancel
			}
			s.serveSupplement(w, r)
			events := supplementTraceEvents(t, fixture, w.Header().Get("X-DoraRead-Trace-ID"), 2)
			if last := events[len(events)-1].Attributes; last.Stage != tc.outcome || calls != tc.calls || (tc.cancel && last.GeneratedChars == 0) {
				t.Fatalf("terminal stage=%+v, calls=%d", last, calls)
			}
		})
	}
}

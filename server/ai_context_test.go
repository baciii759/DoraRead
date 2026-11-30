package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/baciii759/DoraEval/sdk/go/doraeval"
)

func TestContextPreviewMatchesSelectedScopeWithoutCallingModel(t *testing.T) {
	calls := 0
	s, body := setupAI(t, func(w http.ResponseWriter, r *http.Request) { calls++ })
	encoded, _ := json.Marshal(body)
	var input AIInput
	_ = json.Unmarshal(encoded, &input)
	prepared, err := s.prepareAnswerContext(context.Background(), input, nil, true)
	if err != nil {
		t.Fatalf("prepare context: %T %v", err, err)
	}
	if !strings.Contains(prepared.Prompt, "Selected passage") || strings.Contains(prepared.Prompt, "Unrelated private paragraph") {
		t.Fatal("scope preview does not match the actual prompt")
	}
	if prepared.Plan.HistoryCount != 0 || prepared.Plan.InputTokens <= 0 || calls != 0 {
		t.Fatal("preview invoked model or lost usage metadata")
	}
}

func contextModel(s *Server, window int) {
	s.ai.catalog = AIModels{Models: []string{"test-model", "other-model"}, Default: "test-model", Available: true, ModelDetails: map[string]AIModelDetail{"test-model": {ContextWindow: window}, "other-model": {ContextWindow: 500000}}}
	s.ai.checked = time.Now()
}
func contextInput(t *testing.T, body Object) AIInput {
	t.Helper()
	encoded, _ := json.Marshal(body)
	var input AIInput
	if json.Unmarshal(encoded, &input) != nil {
		t.Fatal("input fixture")
	}
	return input
}
func saveContextHistory(t *testing.T, s *Server, input *AIInput, count int, answer string) []ChatTurn {
	t.Helper()
	if err := s.persist(); err != nil {
		t.Fatal(err)
	}
	session, err := s.resolveChatSession(strings.TrimPrefix(input.Path, "cloud:"), "")
	if err != nil {
		t.Fatal(err)
	}
	input.SessionID = session.ID
	input.ContextMode = "session"
	turns := []ChatTurn{}
	for index := 0; index < count; index++ {
		turn := ChatTurn{ID: fmt.Sprintf("%032x", index+1), SessionID: session.ID, Question: fmt.Sprintf("历史问题 %03d", index), Answer: fmt.Sprintf("历史答案 %03d：%s", index, answer), Status: "done", Model: input.Model, CreatedAt: int64(index + 1), Context: ChatContext{Path: input.Path, Version: input.Version, Scope: "none", Title: "note.md"}}
		stored := turn
		stored.SessionID = ""
		raw, _ := json.Marshal(stored)
		if _, err = s.db.Exec("INSERT INTO ai_chat_turns(id,document_id,created_at,metadata,session_id) VALUES(?,?,?,?,?)", turn.ID, strings.TrimPrefix(input.Path, "cloud:"), turn.CreatedAt, string(raw), session.ID); err != nil {
			t.Fatal(err)
		}
		turns = append(turns, turn)
	}
	return turns
}
func streamFixture(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	encoded, _ := json.Marshal(Object{"text": text})
	fmt.Fprintf(w, "event: delta\ndata: %s\n\nevent: done\ndata: {}\n\n", encoded)
}

func TestContextIncludesAllStoredHistoryBeyondUIPaginationAndDeduplicatesOutbox(t *testing.T) {
	var sent Object
	calls := 0
	s, body := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		_ = json.NewDecoder(r.Body).Decode(&sent)
		streamFixture(w, "回答")
	})
	contextModel(s, 400000)
	input := contextInput(t, body)
	turns := saveContextHistory(t, s, &input, 120, "完整内容")
	input.PendingTurns = []ChatTurn{turns[119]}
	input.History = []AITurn{{Question: "FORGED_CLIENT_HISTORY", Answer: "should not be sent"}}
	prepared, err := s.prepareAnswerContext(context.Background(), input, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Plan.HistoryCount != 120 || len(prepared.Input.History) != 120 || calls != 0 {
		t.Fatal("history was clipped by a UI page or duplicated", prepared.Plan.HistoryCount, len(prepared.Input.History))
	}
	if !strings.Contains(prepared.Prompt, "历史问题 000") || !strings.Contains(prepared.Prompt, "历史问题 119") || strings.Contains(prepared.Prompt, "FORGED_CLIENT_HISTORY") {
		t.Fatal("server history was not authoritative")
	}
	encoded, _ := json.Marshal(input)
	var payload Object
	_ = json.Unmarshal(encoded, &payload)
	w := call(t, s, "POST", "/api/ai/ask", payload, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "event: context") || calls != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	if !strings.Contains(sent["prompt"].(string), "历史问题 000") || sent["max_output_tokens"] != float64(8192) {
		t.Fatal("preview and dispatched request differ")
	}
	var count int
	_ = s.db.QueryRow("SELECT COUNT(*) FROM ai_chat_turns").Scan(&count)
	if count != 120 {
		t.Fatal("context preparation changed original history")
	}
}
func summaryFixture(w http.ResponseWriter, r *http.Request, calls *int) {
	*calls++
	var request struct {
		Prompt string `json:"prompt"`
	}
	_ = json.NewDecoder(r.Body).Decode(&request)
	var parts []summaryPart
	_ = json.Unmarshal([]byte(strings.TrimPrefix(request.Prompt, "历史资料：\n")), &parts)
	if len(parts) == 0 {
		streamFixture(w, "invalid summary")
		return
	}
	value := Object{}
	for _, category := range memoryCategories {
		value[category] = []any{}
	}
	value["confirmed_facts"] = []memoryItem{{Text: "保留已确认结论，数值为 42。", Sources: parts[0].IDs[:1]}}
	encoded, _ := json.Marshal(value)
	streamFixture(w, string(encoded))
}
func TestContextSummaryCacheModelSwitchAndSourceInvalidation(t *testing.T) {
	calls := 0
	s, body := setupAI(t, func(w http.ResponseWriter, r *http.Request) { summaryFixture(w, r, &calls) })
	contextModel(s, 20000)
	input := contextInput(t, body)
	turns := saveContextHistory(t, s, &input, 12, strings.Repeat("已确认事实。", 500))
	prepared, err := s.prepareAnswerContext(context.Background(), input, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Plan.Summary == nil || calls == 0 || len(prepared.Plan.IncludedIDs) < 2 || prepared.Plan.InputTokens > prepared.Plan.InputBudget {
		t.Fatal("summary did not preserve a bounded recent suffix")
	}
	if !strings.Contains(prepared.Prompt, "数值为 42") || strings.Contains(prepared.Prompt, "历史问题 000") {
		t.Fatal("old prefix was not replaced by its summary")
	}
	first := prepared.Plan.Summary.ID
	before := calls
	if _, err = s.prepareAnswerContext(context.Background(), input, nil, false); err != nil || calls != before {
		t.Fatal("unchanged prefix was summarized again", err, calls, before)
	}
	larger := input
	larger.Model = "other-model"
	expanded, err := s.prepareAnswerContext(context.Background(), larger, nil, false)
	if err != nil || expanded.Plan.Summary != nil || len(expanded.Plan.IncludedIDs) != 12 || calls != before {
		t.Fatal("larger window did not restore full raw history", err)
	}
	changed := turns[0]
	changed.SessionID = ""
	changed.Answer += "\n用户后续更正：新的事实。"
	raw, _ := json.Marshal(changed)
	_, err = s.db.Exec("UPDATE ai_chat_turns SET metadata=? WHERE id=?", string(raw), changed.ID)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := s.prepareAnswerContext(context.Background(), input, nil, false)
	if err != nil || updated.Plan.Summary.ID == first || calls <= before {
		t.Fatal("edited source reused stale summary", err)
	}
	var count int
	_ = s.db.QueryRow("SELECT COUNT(*) FROM ai_chat_turns").Scan(&count)
	if count != 12 {
		t.Fatal("summary overwrote source messages")
	}
}
func TestContextSummaryFailureDoesNotSilentlyDiscardHistory(t *testing.T) {
	calls := 0
	s, _ := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		streamFixture(w, "not a valid structured summary")
	})
	contextModel(s, 10000)
	input := AIInput{Model: "test-model"}
	turns := []contextTurn{}
	for i := 0; i < 8; i++ {
		turns = append(turns, contextTurn{ID: fmt.Sprint(i), Turn: AITurn{Question: "question", Answer: strings.Repeat("a", 2500)}})
	}
	render := func(history []AITurn) string { return historyText(history) }
	request := contextRequest{Input: input, History: turns, Render: render}
	history, plan, err := s.budgetContext(context.Background(), request, false)
	if err != nil || len(history) != 8 || len(plan.ExcludedIDs) != 0 || calls == 0 {
		t.Fatal("fitting full history was discarded after summary failure", err)
	}
	for i := range turns {
		turns[i].Turn.Answer = strings.Repeat("a", 8000)
	}
	request.History = turns
	if _, _, err = s.budgetContext(context.Background(), request, false); err == nil {
		t.Fatal("oversized history was silently clipped")
	}
	request.Input.TruncateHistory = true
	before := calls
	history, plan, err = s.budgetContext(context.Background(), request, false)
	if err != nil || len(history) < 2 || len(plan.ExcludedIDs) == 0 || calls != before || plan.InputTokens > plan.InputBudget {
		t.Fatal("explicit clipping did not respect the budget", err)
	}
	request.Render = func([]AITurn) string { return strings.Repeat("必须保留的正文", 10000) }
	before = calls
	if _, _, err = s.budgetContext(context.Background(), request, false); err == nil || calls != before {
		t.Fatal("oversized protected input invoked summarization")
	}
}
func TestContextProviderCountCanKeepFullHistoryThatAnEstimateWouldCompress(t *testing.T) {
	counts, models := 0, 0
	s, _ := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tokens" {
			counts++
			if counts > 1 {
				http.Error(w, "token counter unavailable", 502)
				return
			}
			jsonResponse(w, 200, Object{"input_tokens": 100})
			return
		}
		models++
		streamFixture(w, "unexpected")
	})
	contextModel(s, 10000)
	detail := s.ai.catalog.ModelDetails["test-model"]
	detail.TokenCounting = true
	s.ai.catalog.ModelDetails["test-model"] = detail
	turns := []contextTurn{}
	for i := 0; i < 10; i++ {
		turns = append(turns, contextTurn{ID: fmt.Sprint(i), Turn: AITurn{Question: "q", Answer: strings.Repeat("a", 3000)}})
	}
	history, plan, err := s.budgetContext(context.Background(), contextRequest{Input: AIInput{Model: "test-model"}, History: turns, Render: historyText}, false)
	if err != nil || len(history) != 10 || plan.CountMethod != "provider" || plan.InputTokens != 100 || models != 0 || counts != 1 {
		t.Fatal("exact counting was ignored", err, plan)
	}
}

func TestTurnContextAndFailuresAreReadFromDoraSDKWithoutLocalLogTables(t *testing.T) {
	var recorded *doraeval.TraceData
	reads := 0
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "prompts/by-slug") {
			jsonResponse(w, 200, Object{"content": "SYSTEM_BEGIN " + strings.Repeat("system rule ", 12000) + " SYSTEM_END"})
			return
		}
		if r.Method == "POST" && r.URL.Path == "/api/v1/ingest/batch" {
			var value struct {
				Traces []doraeval.TraceData `json:"traces"`
			}
			_ = json.NewDecoder(r.Body).Decode(&value)
			if len(value.Traces) != 1 {
				t.Error("missing trace")
			}
			recorded = &value.Traces[0]
			jsonResponse(w, 200, Object{})
			return
		}
		if r.URL.Path == "/api/v1/traces" {
			if r.URL.Query().Get("turn_id") != "00000000-0000-0000-0000-000000000123" {
				t.Error("SDK did not filter turn")
			}
			jsonResponse(w, 200, doraeval.TracePage{Items: []doraeval.TraceData{*recorded}, Total: 1})
			return
		}
		if strings.HasSuffix(r.URL.Path, "/logs") {
			reads++
			copy := *recorded
			entries := copy.Observations
			copy.Observations = nil
			jsonResponse(w, 200, doraeval.TraceLogs{Trace: copy, Entries: entries})
			return
		}
		t.Error("unexpected Dora request", r.URL.Path)
		http.NotFound(w, r)
	}))
	defer platform.Close()
	s, body := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-ID", "req-failed-1")
		jsonResponse(w, 429, Object{"error": Object{"message": "provider raw quota error", "api_key": "must-not-leak"}})
	})
	contextModel(s, 1000000)
	input := contextInput(t, body)
	saveContextHistory(t, s, &input, 0, "")
	input.TurnID = "00000000-0000-0000-0000-000000000123"
	input.Scope = "document"
	doc, err := s.document(input.Path)
	if err != nil {
		t.Fatal(err)
	}
	content := "# Document\n" + strings.Repeat("original context ", 14000) + " DOCUMENT_END"
	updated := call(t, s, "PUT", "/api/documents/"+doc.ID, Object{"content": content, "version": doc.Version}, true)
	if updated.Code != 200 {
		t.Fatal(updated.Body.String())
	}
	input.Version = digest([]byte(content))
	s.dora = &DoraEvalService{client: doraeval.NewClient(doraeval.Options{BaseURL: platform.URL, ProjectID: "proj_default", Transport: doraeval.TransportBatch}), promptSlugs: map[doraPromptKind]string{doraPromptReader: "reader"}, traceAsync: false}
	raw, _ := json.Marshal(input)
	var payload Object
	_ = json.Unmarshal(raw, &payload)
	w := call(t, s, "POST", "/api/ai/ask", payload, true)
	if w.Code != 502 || strings.Contains(w.Body.String(), "provider raw quota error") || strings.Contains(w.Body.String(), "must-not-leak") {
		t.Fatal("private error escaped to the conversation", w.Code, w.Body.String())
	}
	if recorded == nil {
		t.Fatal("error trace was not uploaded")
	}
	query := url.Values{"path": {input.Path}, "sessionId": {input.SessionID}, "turnId": {input.TurnID}}
	logs := call(t, s, "GET", "/api/ai/context/turn?"+query.Encode(), nil, true)
	if logs.Code != 200 || reads != 1 {
		t.Fatal("logs did not use SDK retrieval", logs.Code, logs.Body.String())
	}
	for _, required := range []string{"SYSTEM_END", "DOCUMENT_END", "provider raw quota error", "req-failed-1", "429", "doraeval.error"} {
		if !strings.Contains(logs.Body.String(), required) {
			t.Fatal("missing complete error chain field", required)
		}
	}
	if strings.Contains(logs.Body.String(), "must-not-leak") {
		t.Fatal("credential was not redacted")
	}
	var tables int
	_ = s.db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND (name LIKE '%error_log%' OR name LIKE '%context_snapshot%')").Scan(&tables)
	if tables != 0 {
		t.Fatal("DoraRead created its own error/context log store")
	}
}

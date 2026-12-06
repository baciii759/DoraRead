package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/baciii759/DoraEval/sdk/go/doraeval"
)

type doraFixture struct {
	mcps     map[string]hostedMCP
	mu       sync.Mutex
	prompts  map[string]string
	skills   map[string]doraSkill
	traces   []map[string]any
	created  int
	updated  int
	deleted  int
	lastBody map[string]any
}

func newDoraFixture() *doraFixture {
	return &doraFixture{mcps: map[string]hostedMCP{},
		prompts: map[string]string{
			"folio-reader-system": "DORA_READER_SYSTEM：优先依据资料回答。",
			"folio-agent-route":   "DORA_ROUTE_SYSTEM：只输出 route JSON。",
			"folio-document-edit": "DORA_EDIT_SYSTEM：只输出最小补丁。",
			"folio-supplement":    "DORA_SUPPLEMENT_SYSTEM：只输出补充 JSON。",
		},
		skills: map[string]doraSkill{
			"remote-skill": {
				ID: "sk_remote", Name: "远程规则", Slug: "remote-skill", Version: "1.0.0",
				SkillMD: "REMOTE_SKILL：先列依据，再给结论。", Enabled: true,
				UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
			},
		},
	}
}

func TestDoraEvalIdentifiersRemainCompatible(t *testing.T) {
	if doraServiceName != "folio-reader" || doraTraceTag != "folio-reader" {
		t.Fatal("DoraEval service identity changed and would split historical traces")
	}
	traces := map[string]string{
		"agent":      doraTraceAgent,
		"ask":        doraTraceAsk,
		"edit":       doraTraceEdit,
		"supplement": doraTraceSupplement,
		"turn_id":    doraAttributeTurnID,
		"path":       doraAttributePath,
		"version":    doraAttributeVersion,
	}
	wantTraces := map[string]string{
		"agent":      "FolioReaderAgent",
		"ask":        "FolioReaderAsk",
		"edit":       "FolioDocumentEdit",
		"supplement": "FolioDocumentSupplement",
		"turn_id":    "folio.turn_id",
		"path":       "folio.document_path",
		"version":    "folio.document_version",
	}
	for name, value := range wantTraces {
		if traces[name] != value {
			t.Fatalf("%s DoraEval identifier changed: %s", name, traces[name])
		}
	}
	slugs := map[doraPromptKind]string{
		doraPromptReader:     defaultDoraPromptSlug,
		doraPromptRoute:      doraRoutePromptSlug,
		doraPromptEdit:       doraEditPromptSlug,
		doraPromptSupplement: doraSupplementPromptSlug,
	}
	want := map[doraPromptKind]string{
		doraPromptReader:     "folio-reader-system",
		doraPromptRoute:      "folio-agent-route",
		doraPromptEdit:       "folio-document-edit",
		doraPromptSupplement: "folio-supplement",
	}
	for kind, slug := range want {
		if slugs[kind] != slug {
			t.Fatalf("%s prompt slug changed: %s", kind, slugs[kind])
		}
	}
}

func (f *doraFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.URL.Path == mcpRegistryPath || strings.HasPrefix(r.URL.Path, mcpRegistryPath+"/"):
		f.serveRegistryMCP(w, r)
	case r.URL.Path == "/v1/traces" && r.Method == http.MethodPost:
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		f.traces = append(f.traces, payload)
		jsonResponse(w, http.StatusOK, Object{"ok": true})
	case r.URL.Path == "/api/v1/skills" && r.Method == http.MethodGet:
		items := make([]doraSkill, 0, len(f.skills))
		for _, item := range f.skills {
			items = append(items, item)
		}
		jsonResponse(w, http.StatusOK, Object{"items": items})
	case r.URL.Path == "/api/v1/skills" && r.Method == http.MethodPost:
		var item doraSkill
		_ = json.NewDecoder(r.Body).Decode(&item)
		item.ID = "sk_created"
		if item.Slug == "" {
			item.Slug = "created-skill"
		}
		item.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		f.skills[item.Slug] = item
		f.created++
		jsonResponse(w, http.StatusCreated, item)
	case r.URL.Path == "/api/v1/prompts" && r.Method == http.MethodGet:
		items := []doraPrompt{}
		for slug := range f.prompts {
			items = append(items, doraPrompt{Slug: slug})
		}
		jsonResponse(w, http.StatusOK, Object{"items": items})
	case r.URL.Path == "/api/v1/prompts" && r.Method == http.MethodPost:
		var body struct {
			Slug    string `json:"slug"`
			Content string `json:"content"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.prompts[body.Slug] = body.Content
		jsonResponse(w, http.StatusCreated, Object{"slug": body.Slug, "content": body.Content})
	case strings.HasPrefix(r.URL.Path, "/api/v1/skills/by-slug/"):
		slug := strings.TrimPrefix(r.URL.Path, "/api/v1/skills/by-slug/")
		item, ok := f.skills[slug]
		if !ok {
			http.NotFound(w, r)
			return
		}
		jsonResponse(w, http.StatusOK, item)
	case strings.HasPrefix(r.URL.Path, "/api/v1/skills/") && r.Method == http.MethodPut:
		var item doraSkill
		_ = json.NewDecoder(r.Body).Decode(&item)
		item.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		f.skills[item.Slug] = item
		f.updated++
		jsonResponse(w, http.StatusOK, item)
	case strings.HasPrefix(r.URL.Path, "/api/v1/skills/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(r.URL.Path, "/api/v1/skills/")
		for slug, item := range f.skills {
			if item.ID == id {
				delete(f.skills, slug)
			}
		}
		f.deleted++
		jsonResponse(w, http.StatusOK, Object{"deleted": true})
	case strings.HasPrefix(r.URL.Path, "/api/v1/prompts/by-slug/"):
		slug := strings.TrimPrefix(r.URL.Path, "/api/v1/prompts/by-slug/")
		content, ok := f.prompts[slug]
		if !ok {
			http.NotFound(w, r)
			return
		}
		jsonResponse(w, http.StatusOK, Object{"slug": slug, "content": content, "active_version": 1})
	default:
		http.NotFound(w, r)
	}
}

func doraServiceForTest(t *testing.T, server *httptest.Server) *DoraEvalService {
	t.Helper()
	options := doraeval.Options{
		BaseURL:      server.URL,
		ProjectID:    "proj_default",
		ServiceName:  "folio-reader",
		AgentVersion: "test",
		Transport:    doraeval.TransportOTLP,
		CacheTTL:     time.Minute,
	}
	return &DoraEvalService{
		client:    doraeval.NewClient(options),
		baseURL:   server.URL,
		projectID: "proj_default",
		promptSlugs: map[doraPromptKind]string{
			doraPromptReader:     "folio-reader-system",
			doraPromptRoute:      "folio-agent-route",
			doraPromptEdit:       "folio-document-edit",
			doraPromptSupplement: "folio-supplement",
		},
		httpClient: &http.Client{Timeout: time.Second},
		cacheTTL:   time.Minute,
		traceAsync: false,
	}
}

func traceSpanKinds(t *testing.T, payload map[string]any) (map[string]string, map[string]string) {
	t.Helper()
	kinds, outputs := map[string]string{}, map[string]string{}
	resourceSpans, _ := payload["resourceSpans"].([]any)
	if len(resourceSpans) != 1 {
		t.Fatalf("unexpected resource spans: %#v", payload)
	}
	resource := resourceSpans[0].(map[string]any)
	scopeSpans, _ := resource["scopeSpans"].([]any)
	if len(scopeSpans) != 1 {
		t.Fatalf("unexpected scope spans: %#v", resource)
	}
	spans, _ := scopeSpans[0].(map[string]any)["spans"].([]any)
	for _, raw := range spans {
		span := raw.(map[string]any)
		name, _ := span["name"].(string)
		attributes, _ := span["attributes"].([]any)
		for _, rawAttribute := range attributes {
			attribute := rawAttribute.(map[string]any)
			key, _ := attribute["key"].(string)
			value, _ := attribute["value"].(map[string]any)
			text, _ := value["stringValue"].(string)
			if key == "openinference.span.kind" {
				kinds[name] = text
			}
			if key == "output.value" {
				outputs[name] = text
			}
		}
	}
	return kinds, outputs
}

func traceSpanInts(t *testing.T, payload map[string]any) map[string]map[string]int {
	t.Helper()
	values := map[string]map[string]int{}
	resourceSpans, _ := payload["resourceSpans"].([]any)
	if len(resourceSpans) != 1 {
		t.Fatalf("unexpected resource spans: %#v", payload)
	}
	scopeSpans, _ := resourceSpans[0].(map[string]any)["scopeSpans"].([]any)
	if len(scopeSpans) != 1 {
		t.Fatalf("unexpected scope spans: %#v", resourceSpans[0])
	}
	spans, _ := scopeSpans[0].(map[string]any)["spans"].([]any)
	for _, raw := range spans {
		span := raw.(map[string]any)
		name, _ := span["name"].(string)
		attributes, _ := span["attributes"].([]any)
		for _, rawAttribute := range attributes {
			attribute := rawAttribute.(map[string]any)
			key, _ := attribute["key"].(string)
			value, _ := attribute["value"].(map[string]any)
			text, _ := value["intValue"].(string)
			if text == "" {
				continue
			}
			number, err := strconv.Atoi(text)
			if err != nil {
				continue
			}
			if values[name] == nil {
				values[name] = map[string]int{}
			}
			values[name][key] = number
		}
	}
	return values
}

func TestAITracePromptAndRemoteSkillUseDoraEval(t *testing.T) {
	fixture := newDoraFixture()
	dora := httptest.NewServer(fixture)
	defer dora.Close()
	var instructions string
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		instructions, _ = body["instructions"].(string)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: delta\ndata: {\"text\":\"DoraEval traced answer\"}\n\nevent: done\ndata: {}\n\n")
	})
	s.dora = doraServiceForTest(t, dora)
	input["skillIds"] = []string{"remote-skill"}
	result := call(t, s, "POST", "/api/ai/ask", input, true)
	if result.Code != http.StatusOK {
		t.Fatal(result.Code, result.Body.String())
	}
	if !strings.Contains(instructions, "DORA_READER_SYSTEM") || !strings.Contains(instructions, "REMOTE_SKILL") {
		t.Fatalf("DoraEval prompt or Skill was not used: %q", instructions)
	}
	fixture.mu.Lock()
	traces := append([]map[string]any(nil), fixture.traces...)
	fixture.mu.Unlock()
	if len(traces) != 1 {
		t.Fatalf("expected one trace, got %d", len(traces))
	}
	kinds, outputs := traceSpanKinds(t, traces[0])
	if kinds["FolioReaderAsk"] != "AGENT" || kinds["chat test-model"] != "LLM" {
		t.Fatalf("missing AGENT or LLM trace spans: %#v", kinds)
	}
	for _, name := range []string{"load system prompt", "load selected skills", "read document context"} {
		if kinds[name] != "RETRIEVER" {
			t.Fatalf("missing retriever span %q: %#v", name, kinds)
		}
	}
	if outputs["chat test-model"] != "DoraEval traced answer" {
		t.Fatalf("trace did not capture model output: %#v", outputs)
	}
}

func TestDoraSkillListAndWritesUseRemoteSourceOfTruth(t *testing.T) {
	fixture := newDoraFixture()
	dora := httptest.NewServer(fixture)
	defer dora.Close()
	s := testServer(t)
	s.dora = doraServiceForTest(t, dora)

	list := call(t, s, "GET", "/api/ai/skills", nil, true)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "remote-skill") || !strings.Contains(list.Body.String(), "REMOTE_SKILL") {
		t.Fatal(list.Code, list.Body.String())
	}
	created := call(t, s, "POST", "/api/ai/skills", Object{"name": "新规则", "instructions": "NEW_RULE", "enabled": true}, true)
	if created.Code != http.StatusOK {
		t.Fatal(created.Code, created.Body.String())
	}
	var skill AISkill
	if err := json.Unmarshal(created.Body.Bytes(), &skill); err != nil {
		t.Fatal(err)
	}
	if skill.ID == "" || skill.Instructions != "NEW_RULE" {
		t.Fatalf("unexpected created skill: %+v", skill)
	}
	updated := call(t, s, "PUT", "/api/ai/skills/"+skill.ID, Object{
		"name": "更新规则", "instructions": "UPDATED_RULE", "enabled": false, "version": skill.Version,
	}, true)
	if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), "UPDATED_RULE") {
		t.Fatal(updated.Code, updated.Body.String())
	}
	var current AISkill
	_ = json.Unmarshal(updated.Body.Bytes(), &current)
	deleted := call(t, s, "DELETE", "/api/ai/skills/"+current.ID, Object{"version": current.Version}, true)
	if deleted.Code != http.StatusOK {
		t.Fatal(deleted.Code, deleted.Body.String())
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if fixture.created != 1 || fixture.updated != 1 || fixture.deleted != 1 {
		t.Fatalf("remote writes were not used: %+v", fixture)
	}
}

func TestDoraBootstrapCreatesMissingPromptsAndMigratesLocalSkills(t *testing.T) {
	fixture := newDoraFixture()
	fixture.prompts = map[string]string{}
	dora := httptest.NewServer(fixture)
	defer dora.Close()
	s := testServer(t)
	local := skillForTest(t, s)
	s.dora = doraServiceForTest(t, dora)
	result, err := s.syncDoraAssets(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if result.Prompts != 4 || result.Skills != 1 {
		t.Fatalf("unexpected sync result: %+v", result)
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if _, ok := fixture.prompts["folio-reader-system"]; !ok {
		t.Fatal("reader prompt was not created")
	}
	found := false
	for _, item := range fixture.skills {
		if item.Name == local.Name && item.SkillMD == local.Instructions {
			found = true
		}
	}
	if !found {
		t.Fatal("local skill was not migrated to DoraEval")
	}
}

func TestAgentRouteIsToolSpanInExecutionTrace(t *testing.T) {
	tests := []struct {
		name        string
		action      string
		llmOutput   string
		traceOutput string
	}{
		{
			name:        "answer",
			action:      "answer",
			llmOutput:   "DoraEval traced answer",
			traceOutput: "DoraEval traced answer",
		},
		{
			name:        "edit",
			action:      "edit",
			traceOutput: "新增标题",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newDoraFixture()
			dora := httptest.NewServer(fixture)
			defer dora.Close()
			s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
				var body Object
				_ = json.NewDecoder(r.Body).Decode(&body)
				format, _ := body["format"].(map[string]any)
				formatName, _ := format["name"].(string)
				switch formatName {
				case "agent_route":
					writeAgentRouteDecision(w, test.action)
				case "document_edit":
					writeDocumentEditPlan(w, DocumentEditPlan{
						Summary: "新增标题",
						Edits:   []DocumentEditOperation{{Op: "insert_after", Find: "# Title", Content: "\n\n## 新增"}},
					})
				default:
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, "event: delta\ndata: {\"text\":\"DoraEval traced answer\"}\n\nevent: done\ndata: {\"model\":\"test-model\",\"usage\":{\"input_tokens\":900,\"output_tokens\":120,\"total_tokens\":1020}}\n\n")
				}
			})
			s.dora = doraServiceForTest(t, dora)
			input["question"] = "请处理这个请求"
			result := call(t, s, "POST", "/api/ai/agent", input, true)
			if result.Code != http.StatusOK {
				t.Fatal(result.Code, result.Body.String())
			}
			if !strings.Contains(result.Body.String(), `event: route`) || !strings.Contains(result.Body.String(), `"action":"`+test.action+`"`) {
				t.Fatalf("missing route event: %s", result.Body.String())
			}
			fixture.mu.Lock()
			if len(fixture.traces) != 1 {
				t.Fatalf("expected one execution trace, got %d", len(fixture.traces))
			}
			payload := fixture.traces[0]
			fixture.mu.Unlock()
			kinds, outputs := traceSpanKinds(t, payload)
			if kinds["FolioReaderAgent"] != "AGENT" || kinds["route_question"] != "TOOL" {
				t.Fatalf("route was not recorded as a tool in the agent trace: %#v", kinds)
			}
			if outputs["route_question"] != `{"action":"`+test.action+`"}` {
				t.Fatalf("route tool output was not preserved: %#v", outputs)
			}
			if outputs["FolioReaderAgent"] != test.traceOutput {
				t.Fatalf("agent trace output was not preserved: %#v", outputs)
			}
			if test.llmOutput != "" && outputs["chat test-model"] != test.llmOutput {
				t.Fatalf("execution LLM output was not preserved: %#v", outputs)
			}
			numbers := traceSpanInts(t, payload)
			if numbers["route_question"]["gen_ai.usage.input_tokens"] != 1200 || numbers["route_question"]["gen_ai.usage.output_tokens"] != 20 {
				t.Fatalf("route tool usage was not preserved: %#v", numbers)
			}
			expectedInput, expectedOutput := 800, 100
			if test.action == "answer" {
				expectedInput, expectedOutput = 900, 120
			}
			if numbers["chat test-model"]["gen_ai.usage.input_tokens"] != expectedInput || numbers["chat test-model"]["gen_ai.usage.output_tokens"] != expectedOutput {
				t.Fatalf("LLM usage was not preserved: %#v", numbers)
			}
			for _, name := range []string{"FolioReaderAsk", "FolioDocumentEdit", "FolioAgentRoute"} {
				if _, exists := kinds[name]; exists {
					t.Fatalf("agent execution leaked a separate %s trace", name)
				}
			}
		})
	}
}

func TestDoraPromptAndTraceCoverEditAndSupplement(t *testing.T) {
	tests := []struct {
		name    string
		prompt  string
		root    string
		request func(*testing.T, *Server, Object) *httptest.ResponseRecorder
	}{
		{
			name:   "edit",
			prompt: "DORA_EDIT_SYSTEM",
			root:   "FolioDocumentEdit",
			request: func(t *testing.T, s *Server, input Object) *httptest.ResponseRecorder {
				return call(t, s, "POST", "/api/ai/edit", documentEditRequest(input, "新增二级标题"), true)
			},
		},
		{
			name:   "supplement",
			prompt: "DORA_SUPPLEMENT_SYSTEM",
			root:   "FolioDocumentSupplement",
			request: func(t *testing.T, s *Server, input Object) *httptest.ResponseRecorder {
				request := Object{
					"path": input["path"], "version": input["version"], "model": input["model"],
					"question": "Q", "answer": "A", "mode": "auto", "targetId": "",
					"anchor": Object{"quote": "Selected passage.", "prefix": "", "suffix": ""}, "history": []any{},
				}
				return call(t, s, "POST", "/api/ai/supplement", request, true)
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newDoraFixture()
			dora := httptest.NewServer(fixture)
			defer dora.Close()
			var instructions string
			s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
				var body Object
				_ = json.NewDecoder(r.Body).Decode(&body)
				instructions, _ = body["instructions"].(string)
				switch test.name {
				case "route":
					writeAgentRouteDecision(w, "answer")
				case "edit":
					writeDocumentEditPlan(w, DocumentEditPlan{
						Summary: "新增标题",
						Edits:   []DocumentEditOperation{{Op: "insert_after", Find: "# Title", Content: "\n\n## 新增"}},
					})
				default:
					plan, _ := marshalSupplementChanges(SupplementPlan{Action: "new", TargetID: "root", Title: "新问题", Markdown: "补充正文。", Summary: "新增问题"})
					delta, _ := json.Marshal(Object{"text": string(plan)})
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = w.Write([]byte("event: delta\ndata: " + string(delta) + "\n\nevent: done\ndata: {\"model\":\"test-model\",\"usage\":{\"input_tokens\":600,\"output_tokens\":80,\"total_tokens\":680}}\n\n"))
				}
			})
			s.dora = doraServiceForTest(t, dora)
			result := test.request(t, s, input)
			if result.Code != http.StatusOK {
				t.Fatal(result.Code, result.Body.String())
			}
			if !strings.Contains(instructions, test.prompt) {
				t.Fatalf("%s prompt was not loaded from DoraEval: %q", test.name, instructions)
			}
			fixture.mu.Lock()
			if len(fixture.traces) != 1 {
				t.Fatalf("expected one trace, got %d", len(fixture.traces))
			}
			payload := fixture.traces[0]
			fixture.mu.Unlock()
			kinds, outputs := traceSpanKinds(t, payload)
			if kinds[test.root] != "AGENT" {
				t.Fatalf("missing root trace for %s: %#v", test.name, kinds)
			}
			numbers := traceSpanInts(t, payload)
			expectedInput, expectedOutput := 800, 100
			if test.name == "supplement" {
				expectedInput, expectedOutput = 600, 80
			}
			if numbers["chat test-model"]["gen_ai.usage.input_tokens"] != expectedInput || numbers["chat test-model"]["gen_ai.usage.output_tokens"] != expectedOutput {
				t.Fatalf("LLM usage was not preserved for %s: %#v outputs=%#v", test.name, numbers, outputs)
			}
		})
	}
}

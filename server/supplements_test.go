package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOutlineUsesRealRootHeadingsAndByteOffsets(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		source := []byte(strings.ReplaceAll("# 文档\n\n## 分类\n\n### 1. **问题**\n\n回答甲。\n\n```md\n## 伪标题\n```\n\n> # 引用\n\n- # 列表\n\n另一个问题\n---\n\n回答乙。", "\n", eol))
		sections := markdownOutline(source)
		if len(sections) != 4 {
			t.Fatalf("outline: %+v", sections)
		}
		if sections[2].Title != "1. 问题" || sections[2].ParentID != "h1" || sections[2].End != sections[3].Start || sections[3].Level != 2 {
			t.Fatalf("hierarchy: %+v", sections)
		}
		if !strings.HasPrefix(string(source[sections[2].Body:]), eol+"回答甲") || !strings.HasPrefix(string(source[sections[3].Body:]), eol+"回答乙") {
			t.Fatalf("incorrect body offsets: %+v; %q", sections, string(source[sections[3].Body:]))
		}
	}
}

func marshalSupplementChanges(plans ...SupplementPlan) ([]byte, error) {
	return json.Marshal(Object{"changes": plans})
}

func previewTestPlan(source []byte, sections []OutlineSection, input SupplementInput, plan SupplementPlan) (Object, error) {
	data, err := marshalSupplementChanges(plan)
	if err != nil {
		return nil, err
	}
	plans, issues := checkedSupplementPlans(data, sections, input)
	if len(issues) > 0 {
		return nil, fmt.Errorf("%v", issues)
	}
	return integrateSupplementPlans(source, sections, input, plans)
}

func TestSupplementInsertionsPreserveAnswersAndNumbering(t *testing.T) {
	original := "# 文档\n\n## 分类甲\n\n### 1. 问题甲\n\n回答 A。\n\n### 2. 问题乙\n\n回答 B。\n\n## 分类乙\n\n### 3. 问题丙\n\n回答 C。\n"
	source := []byte(original)
	input := SupplementInput{Mode: "new", TargetID: "h1"}
	preview, err := previewTestPlan(source, markdownOutline(source), input, SupplementPlan{Action: "new", TargetID: "h1", Title: "问题丁", Markdown: "新增答案。", Summary: "相同主题"})
	if err != nil {
		t.Fatal(err)
	}
	content := preview["content"].(string)
	if !strings.Contains(content, "### 3. 问题丁\n\n新增答案。") || !strings.Contains(content, "### 4. 问题丙\n\n回答 C。") || preview["renumbered"] != true || !strings.Contains(preview["fragment"].(string), "3. 问题丁") {
		t.Fatal(content, preview)
	}
	for _, answer := range []string{"回答 A。\n\n", "回答 B。\n\n", "回答 C。\n"} {
		if !strings.Contains(content, answer) {
			t.Fatal("lost original answer")
		}
	}
	preview, err = previewTestPlan(source, markdownOutline(source), SupplementInput{Mode: "existing", TargetID: "h2"}, SupplementPlan{Action: "existing", TargetID: "h2", Markdown: "#### 例子\n\n补充到甲。", Summary: "补充例子"})
	if err != nil {
		t.Fatal(err)
	}
	content = preview["content"].(string)
	if !strings.Contains(content, "回答 A。\n\n\n\n#### 例子\n\n补充到甲。\n\n### 2.") || strings.Replace(content, "\n\n#### 例子\n\n补充到甲。\n\n", "", 1) != original {
		t.Fatal("existing insertion rewrote original", content)
	}
	// Repeated text and reset sequences in separate categories must not be globally renumbered.
	local := strings.Replace(original, "### 3. 问题丙", "### 1. 问题丙", 1)
	preview, err = previewTestPlan([]byte(local), markdownOutline([]byte(local)), input, SupplementPlan{Action: "new", TargetID: "h1", Title: "新问题", Markdown: "答案。", Summary: "归入甲"})
	if err != nil || !strings.Contains(preview["content"].(string), "### 3. 新问题") || !strings.Contains(preview["content"].(string), "### 1. 问题丙") {
		t.Fatal(err, preview)
	}
}

func TestSupplementRejectsEscapingOrIncompleteMarkdown(t *testing.T) {
	source := []byte("# Title\n\n## Question\n\nAnswer.")
	for _, plan := range []SupplementPlan{
		{Action: "existing", TargetID: "h1", Markdown: "```go\nunclosed"},
		{Action: "existing", TargetID: "h1", Markdown: "$$\nx"},
		{Action: "existing", TargetID: "h1", Markdown: "<script>alert(1)</script>"},
		{Action: "existing", TargetID: "missing", Markdown: "text"},
		{Action: "new", TargetID: "h1", Title: "title\n## injected", Markdown: "text"},
		{Action: "new", TargetID: "root", Title: "title", Markdown: "text"},
	} {
		if _, err := previewTestPlan(source, markdownOutline(source), SupplementInput{Mode: "existing", TargetID: "h1"}, plan); err == nil {
			t.Fatalf("accepted invalid plan: %+v", plan)
		}
	}
	if err := validateFragment("```html\n<div>example</div>\n```\n\n$$x$$", 3); err != nil {
		t.Fatal(err)
	}
	preview, err := previewTestPlan(source, markdownOutline(source), SupplementInput{Mode: "existing", TargetID: "h1"}, SupplementPlan{Action: "existing", TargetID: "h1", Markdown: "## 同名标题\n\n补充正文。", Summary: "自动降级"})
	if err != nil || !strings.Contains(preview["fragment"].(string), "### 同名标题") {
		t.Fatal(err, preview)
	}
}

func TestNormalizeFragmentHeadingsDemotesAncestorHeadings(t *testing.T) {
	input := "# 顶层\n\n正文\n\n## 二级\n\n- 列表\n\n```md\n## 代码内标题\n```\n\nSetext\n---\n"
	output := normalizeFragmentHeadings(input, 2)
	for _, want := range []string{"### 顶层", "#### 二级", "#### Setext", "## 代码内标题"} {
		if !strings.Contains(output, want) {
			t.Fatalf("missing %q in %q", want, output)
		}
	}
	if strings.Contains(output, "\n---\n\n") {
		t.Fatalf("setext underline was not removed: %q", output)
	}
}

func TestDecodeSupplementPlanEnforcesFieldContract(t *testing.T) {
	valid := `{"action":"new","targetId":"root","title":"新问题","markdown":"正文","summary":"新主题"}`
	if plan, issues := decodeSupplementPlan([]byte(valid)); len(issues) != 0 || plan.Title != "新问题" {
		t.Fatalf("valid plan rejected: %+v %+v", plan, issues)
	}
	cases := []struct {
		name, value, field string
	}{
		{"array", `[]`, "json"},
		{"unknown field", `{"action":"new","targetId":"root","title":"t","markdown":"m","summary":"s","extra":1}`, "extra"},
		{"missing field", `{"action":"new","targetId":"root","title":"t","markdown":"m"}`, "summary"},
		{"null string", `{"action":"new","targetId":"root","title":"t","markdown":"m","summary":null}`, "summary"},
		{"wrong type", `{"action":"new","targetId":"root","title":"t","markdown":12,"summary":"s"}`, "markdown"},
		{"duplicate field", `{"action":"new","targetId":"root","title":"t","markdown":"m","summary":"a","summary":"b"}`, "summary"},
		{"trailing object", valid + `{"action":"new"}`, "json"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, issues := decodeSupplementPlan([]byte(test.value))
			found := false
			for _, issue := range issues {
				if issue.Field == test.field {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing %q issue: %+v", test.field, issues)
			}
		})
	}
}

func TestValidateSupplementPlanEnforcesContentContract(t *testing.T) {
	source := []byte("# 文档\n\n## 分类\n\n### 问题\n\n回答。")
	sections := markdownOutline(source)
	valid := SupplementPlan{Action: "new", TargetID: "h1", Title: "新问题", Markdown: "### 同级标题\n\n正文。", Summary: "同一分类下的新主题"}
	if plan, issues := validateSupplementPlan(sections, SupplementInput{Mode: "auto"}, valid); len(issues) != 0 || !strings.Contains(plan.Markdown, "#### 同级标题") {
		t.Fatalf("valid plan rejected or heading not normalized: %+v %+v", plan, issues)
	}
	cases := []struct {
		name  string
		input SupplementInput
		plan  SupplementPlan
		field string
	}{
		{"fixed mode target mismatch", SupplementInput{Mode: "new", TargetID: "h1"}, SupplementPlan{Action: "new", TargetID: "root", Title: "新问题", Markdown: "正文。", Summary: "理由"}, "targetId"},
		{"existing title", SupplementInput{Mode: "existing", TargetID: "h1"}, SupplementPlan{Action: "existing", TargetID: "h1", Title: "不应出现", Markdown: "正文。", Summary: "理由"}, "title"},
		{"missing target", SupplementInput{Mode: "auto"}, SupplementPlan{Action: "new", TargetID: "h99", Title: "新问题", Markdown: "正文。", Summary: "理由"}, "targetId"},
		{"multiline title", SupplementInput{Mode: "auto"}, SupplementPlan{Action: "new", TargetID: "root", Title: "标题\n第二行", Markdown: "正文。", Summary: "理由"}, "title"},
		{"markdown heading title", SupplementInput{Mode: "auto"}, SupplementPlan{Action: "new", TargetID: "root", Title: "## 新问题", Markdown: "正文。", Summary: "理由"}, "title"},
		{"raw html", SupplementInput{Mode: "auto"}, SupplementPlan{Action: "new", TargetID: "root", Title: "新问题", Markdown: "<script>x</script>", Summary: "理由"}, "markdown"},
		{"unclosed fence", SupplementInput{Mode: "auto"}, SupplementPlan{Action: "new", TargetID: "root", Title: "新问题", Markdown: "```go\nx", Summary: "理由"}, "markdown"},
		{"empty summary", SupplementInput{Mode: "auto"}, SupplementPlan{Action: "new", TargetID: "root", Title: "新问题", Markdown: "正文。", Summary: " "}, "summary"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, issues := validateSupplementPlan(sections, test.input, test.plan)
			found := false
			for _, issue := range issues {
				if issue.Field == test.field {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing %q issue: %+v", test.field, issues)
			}
		})
	}
}

func skillForTest(t *testing.T, s *Server) AISkill {
	t.Helper()
	w := call(t, s, "POST", "/api/ai/skills", Object{"name": "测试规则", "instructions": "RULE_FOR_TEST：逐条解释并给出一个例子。", "enabled": true}, true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var skill AISkill
	if err := json.Unmarshal(w.Body.Bytes(), &skill); err != nil {
		t.Fatal(err)
	}
	return skill
}
func TestSkillsPersistInDatabaseWithOptimisticEditsAndBackup(t *testing.T) {
	s := testServer(t)
	if w := call(t, s, "GET", "/api/ai/skills", nil, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	skill := skillForTest(t, s)
	w := call(t, s, "PUT", "/api/ai/skills/"+skill.ID, Object{"name": skill.Name, "instructions": "changed", "enabled": false, "version": skill.Version}, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var updated AISkill
	_ = json.Unmarshal(w.Body.Bytes(), &updated)
	if updated.Version == skill.Version || updated.Enabled {
		t.Fatal("edit not applied")
	}
	for _, method := range []string{"PUT", "DELETE"} {
		if w := call(t, s, method, "/api/ai/skills/"+skill.ID, skill, true); w.Code != 409 {
			t.Fatal("stale version accepted", w.Code)
		}
	}
	reloaded, err := loadServer(s.data, t.TempDir(), "http://localhost")
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.db.Close()
	items, err := reloaded.skills()
	if err != nil || len(items) != 1 || items[0].Instructions != "changed" {
		t.Fatal(items, err)
	}
	w = call(t, s, "GET", "/api/backup", nil, true)
	archive, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, file := range archive.File {
		if file.Name == "ai-skills.json" {
			found = true
		}
	}
	if !found {
		t.Fatal("skills missing from backup")
	}
	if w := call(t, s, "DELETE", "/api/ai/skills/"+skill.ID, Object{"version": updated.Version}, true); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
}

func TestAIUsesServerSkillsAndExplicitWholeDocumentScope(t *testing.T) {
	calls := 0
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		if !strings.Contains(body["instructions"].(string), "RULE_FOR_TEST") || strings.Contains(body["prompt"].(string), "RULE_FOR_TEST") || !strings.Contains(body["prompt"].(string), "Unrelated private paragraph") {
			t.Error("skill and document context not separated")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: done\ndata: {}\n\n")
	})
	skill := skillForTest(t, s)
	input["skillIds"] = []string{skill.ID}
	input["scope"] = "document"
	if w := call(t, s, "POST", "/api/ai/ask", input, true); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	input["skillIds"] = []string{"missing"}
	if w := call(t, s, "POST", "/api/ai/ask", input, true); w.Code != 404 || calls != 1 {
		t.Fatal("missing skill invoked AI", w.Code)
	}
}

func TestSupplementRequiresCompletedStreamAndChecksCurrentVersion(t *testing.T) {
	for _, scenario := range []string{"success", "partial", "error", "conflict", "malformed"} {
		t.Run(scenario, func(t *testing.T) {
			var s *Server
			var input Object
			s, input = setupAI(t, func(w http.ResponseWriter, r *http.Request) {
				var body Object
				_ = json.NewDecoder(r.Body).Decode(&body)
				if body["format"].(map[string]any)["strict"] != true || !strings.Contains(body["prompt"].(string), "Unrelated private paragraph") {
					t.Error("structured whole-document request missing")
				}
				plan, _ := marshalSupplementChanges(SupplementPlan{Action: "new", TargetID: "root", Title: "New question?", Markdown: "New answer.", Summary: "New topic"})
				if scenario == "malformed" {
					plan = []byte(`{"action":"new","targetId":"root","title":"x","markdown":"y","summary":"z","unexpected":true}`)
				}
				if scenario == "conflict" {
					// A normal concurrent save must remain available during model generation.
					update := call(t, s, "PUT", "/api/documents/"+strings.TrimPrefix(input["path"].(string), "cloud:"), Object{"version": input["version"], "content": "# Changed while generating"}, true)
					if update.Code != 200 {
						t.Error(update.Code, update.Body.String())
					}
				}
				delta, _ := json.Marshal(Object{"text": string(plan)})
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprintf(w, "event: delta\ndata: %s\n\n", delta)
				if scenario == "error" {
					_, _ = io.WriteString(w, "event: error\ndata: {\"message\":\"private upstream text\"}\n\n")
				} else if scenario != "partial" {
					_, _ = io.WriteString(w, "event: done\ndata: {}\n\n")
				}
			})
			input["answer"] = "A completed answer."
			input["mode"] = "auto"
			w := call(t, s, "POST", "/api/ai/supplement", input, true)
			expected := map[string]int{"success": 200, "partial": 422, "error": 422, "conflict": 409, "malformed": 422}[scenario]
			if w.Code != expected || strings.Contains(w.Body.String(), "private upstream text") {
				t.Fatal(w.Code, w.Body.String())
			}
			if scenario == "success" {
				var preview Object
				_ = json.Unmarshal(w.Body.Bytes(), &preview)
				doc, _ := s.document(input["path"].(string))
				original, _ := s.contents(doc)
				if strings.Contains(string(original), "New answer") || !strings.Contains(preview["content"].(string), "New answer") {
					t.Fatal("preview mutated library")
				}
				// Save through the existing CAS endpoint, then reject a stale second application.
				for i, expected := range []int{200, 409} {
					saved := call(t, s, "PUT", "/api/documents/"+doc.ID, Object{"version": input["version"], "content": preview["content"]}, true)
					if saved.Code != expected {
						t.Fatal(i, saved.Code, saved.Body.String())
					}
				}
			}
		})
	}
}

func TestSupplementAutomaticallyRepairsInvalidModelOutput(t *testing.T) {
	calls := 0
	var prompts, instructions []string
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		prompts = append(prompts, body["prompt"].(string))
		instructions = append(instructions, body["instructions"].(string))
		plan := SupplementPlan{Action: "new", TargetID: "root", Title: "新问题", Markdown: "新答案。", Summary: ""}
		if calls == 2 {
			plan.Summary = "补充会话中的新主题"
		}
		encoded, _ := marshalSupplementChanges(plan)
		delta, _ := json.Marshal(Object{"text": string(encoded)})
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "event: delta\ndata: %s\n\nevent: done\ndata: {}\n\n", delta)
	})
	input["answer"] = "A completed answer."
	input["mode"] = "auto"
	result := call(t, s, "POST", "/api/ai/supplement", input, true)
	if result.Code != 200 {
		t.Fatal(result.Code, result.Body.String())
	}
	if calls != 2 || len(prompts) != 2 || !strings.Contains(prompts[1], "上一轮输出未通过字段与内容校验") || !strings.Contains(prompts[1], "summary") {
		t.Fatalf("invalid output was not returned for correction: calls=%d prompts=%+v", calls, prompts)
	}
	if !strings.Contains(instructions[1], "字段与内容规范") {
		t.Fatal("validation rules were not sent to the model")
	}
}

func TestSupplementStopsAfterThreeInvalidModelOutputs(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%v", stream), func(t *testing.T) {
			calls := 0
			s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				plan, _ := marshalSupplementChanges(SupplementPlan{Action: "new", TargetID: "root", Title: "新问题", Markdown: "正文。", Summary: ""})
				delta, _ := json.Marshal(Object{"text": string(plan)})
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprintf(w, "event: delta\ndata: %s\n\nevent: done\ndata: {}\n\n", delta)
			})
			input["answer"] = "A completed answer."
			input["mode"] = "auto"
			input["stream"] = stream
			result := call(t, s, "POST", "/api/ai/supplement", input, true)
			if calls != maxSupplementAttempts {
				t.Fatalf("expected %d attempts, got %d", maxSupplementAttempts, calls)
			}
			if stream {
				if result.Code != 200 || !strings.Contains(result.Body.String(), "event: error") || strings.Contains(result.Body.String(), "summary") {
					t.Fatal(result.Code, result.Body.String())
				}
			} else if result.Code != 422 || !strings.Contains(result.Body.String(), "未通过字段与内容校验") {
				t.Fatal(result.Code, result.Body.String())
			}
		})
	}
}

func TestSupplementStreamsProgressAndUsesStoredSessionHistory(t *testing.T) {
	var prompts []string
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		prompt, _ := body["prompt"].(string)
		prompts = append(prompts, prompt)
		plan, _ := marshalSupplementChanges(SupplementPlan{Action: "new", TargetID: "root", Title: "会话总结", Markdown: "整合后的补充。", Summary: "覆盖整个会话"})
		delta, _ := json.Marshal(Object{"text": string(plan)})
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: reasoning\ndata: {\"text\":\"先梳理会话主题\"}\n\n")
		_, _ = fmt.Fprintf(w, "event: delta\ndata: %s\n\n", delta)
		_, _ = io.WriteString(w, "event: done\ndata: {}\n\n")
	})
	if err := s.persist(); err != nil {
		t.Fatal(err)
	}

	created := call(t, s, "POST", "/api/ai/sessions", Object{"path": input["path"]}, true)
	if created.Code != 200 {
		t.Fatal(created.Code, created.Body.String())
	}
	var session ChatSession
	if err := json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	for index, turn := range []struct{ question, answer string }{
		{"第一轮问题", "第一轮回答"},
		{"第二轮问题", "第二轮回答"},
	} {
		value := Object{
			"id": fmt.Sprintf("00000000-0000-4000-8000-%012d", index+1),
			"context": Object{
				"path": input["path"], "version": input["version"], "title": "note.md",
				"anchor": Object{"quote": "Selected passage.", "prefix": "", "suffix": "", "start": 0},
				"scope":  "document",
			},
			"question": turn.question, "answer": turn.answer, "model": "test-model",
			"skillIds": []string{}, "status": "done", "createdAt": time.Now().UnixMilli() + int64(index),
			"sessionId": session.ID,
		}
		saved := call(t, s, "POST", "/api/ai/conversations", Object{"path": input["path"], "turn": value}, true)
		if saved.Code != 200 {
			t.Fatal(saved.Code, saved.Body.String())
		}
	}

	request := Object{"answer": "本轮回答", "mode": "auto", "sessionId": session.ID, "stream": true}
	for key, value := range input {
		request[key] = value
	}
	result := call(t, s, "POST", "/api/ai/supplement", request, true)
	body := result.Body.String()
	if result.Code != 200 || !strings.Contains(body, "event: stage") || !strings.Contains(body, "event: reasoning") || !strings.Contains(body, "event: progress") || !strings.Contains(body, "event: done") {
		t.Fatal(result.Code, body)
	}
	if !strings.Contains(prompts[0], "第一轮问题") || !strings.Contains(prompts[0], "第二轮问题") || !strings.Contains(prompts[0], "本轮回答") {
		t.Fatal("stored session history was not sent to the model")
	}

	single := clone(request)
	single["conversationScope"] = "turn"
	single["question"] = "只总结这一轮"
	single["answer"] = "这一轮的回答"
	single["history"] = []any{Object{"question": "不应发送的客户端历史", "answer": "不应发送的客户端历史回答"}}
	result = call(t, s, "POST", "/api/ai/supplement", single, true)
	if result.Code != 200 {
		t.Fatal(result.Code, result.Body.String())
	}
	singlePrompt := prompts[len(prompts)-1]
	for _, unexpected := range []string{"第一轮问题", "第二轮问题", "本轮回答", "不应发送的客户端历史"} {
		if strings.Contains(singlePrompt, unexpected) {
			t.Fatalf("single-turn scope leaked %q into prompt", unexpected)
		}
	}
	if !strings.Contains(singlePrompt, "只总结这一轮") || !strings.Contains(singlePrompt, "这一轮的回答") || !strings.Contains(singlePrompt, `"conversationScope":"turn"`) {
		t.Fatal("single-turn scope did not send the focused turn")
	}
}

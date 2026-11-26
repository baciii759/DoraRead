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

func TestSupplementInsertionsPreserveAnswersAndNumbering(t *testing.T) {
	original := "# 文档\n\n## 分类甲\n\n### 1. 问题甲\n\n回答 A。\n\n### 2. 问题乙\n\n回答 B。\n\n## 分类乙\n\n### 3. 问题丙\n\n回答 C。\n"
	source := []byte(original)
	input := SupplementInput{Mode: "new", TargetID: "h1"}
	preview, err := integrateSupplement(source, markdownOutline(source), input, SupplementPlan{Action: "new", TargetID: "h1", Title: "问题丁", Markdown: "新增答案。", Summary: "相同主题"})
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
	preview, err = integrateSupplement(source, markdownOutline(source), SupplementInput{Mode: "existing", TargetID: "h2"}, SupplementPlan{Action: "existing", TargetID: "h2", Markdown: "#### 例子\n\n补充到甲。"})
	if err != nil {
		t.Fatal(err)
	}
	content = preview["content"].(string)
	if !strings.Contains(content, "回答 A。\n\n\n\n#### 例子\n\n补充到甲。\n\n### 2.") || strings.Replace(content, "\n\n#### 例子\n\n补充到甲。\n\n", "", 1) != original {
		t.Fatal("existing insertion rewrote original", content)
	}
	// Repeated text and reset sequences in separate categories must not be globally renumbered.
	local := strings.Replace(original, "### 3. 问题丙", "### 1. 问题丙", 1)
	preview, err = integrateSupplement([]byte(local), markdownOutline([]byte(local)), input, SupplementPlan{Action: "new", TargetID: "h1", Title: "新问题", Markdown: "答案。"})
	if err != nil || !strings.Contains(preview["content"].(string), "### 3. 新问题") || !strings.Contains(preview["content"].(string), "### 1. 问题丙") {
		t.Fatal(err, preview)
	}
}

func TestSupplementRejectsEscapingOrIncompleteMarkdown(t *testing.T) {
	source := []byte("# Title\n\n## Question\n\nAnswer.")
	for _, plan := range []SupplementPlan{
		{Action: "existing", TargetID: "h1", Markdown: "## Replaced"},
		{Action: "existing", TargetID: "h1", Markdown: "```go\nunclosed"},
		{Action: "existing", TargetID: "h1", Markdown: "$$\nx"},
		{Action: "existing", TargetID: "h1", Markdown: "<script>alert(1)</script>"},
		{Action: "existing", TargetID: "missing", Markdown: "text"},
		{Action: "new", TargetID: "h1", Title: "title\n## injected", Markdown: "text"},
		{Action: "new", TargetID: "root", Title: "title", Markdown: "text"},
	} {
		if _, err := integrateSupplement(source, markdownOutline(source), SupplementInput{Mode: "existing", TargetID: "h1"}, plan); err == nil {
			t.Fatalf("accepted invalid plan: %+v", plan)
		}
	}
	if err := validateFragment("```html\n<div>example</div>\n```\n\n$$x$$", 3); err != nil {
		t.Fatal(err)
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
				plan, _ := json.Marshal(SupplementPlan{Action: "new", TargetID: "root", Title: "New question?", Markdown: "New answer.", Summary: "New topic"})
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
			expected := map[string]int{"success": 200, "partial": 502, "error": 502, "conflict": 409, "malformed": 422}[scenario]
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

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func documentEditRequest(input Object, instruction string) Object {
	return Object{
		"path": input["path"], "version": input["version"], "model": input["model"],
		"instruction": instruction, "history": []any{}, "feedback": []any{},
		"skillIds": []any{}, "previousContent": "", "previousSummary": "",
		"anchor": Object{"quote": "Selected passage.", "prefix": "", "suffix": ""},
	}
}

func writeDocumentEditPlan(w http.ResponseWriter, plan DocumentEditPlan) {
	encoded, _ := json.Marshal(plan)
	delta, _ := json.Marshal(Object{"text": string(encoded)})
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(w, "event: delta\ndata: %s\n\nevent: done\ndata: {}\n\n", delta)
}

func TestDocumentEditBuildsReviewableDiffWithoutMutatingLibrary(t *testing.T) {
	const candidate = "# Title\n\n## 需求分析\n\n新增内容。\n\nSelected passage."
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		prompt, _ := body["prompt"].(string)
		format, _ := body["format"].(map[string]any)
		if format["strict"] != true || !strings.Contains(prompt, "新增二级标题") || !strings.Contains(prompt, "Unrelated private paragraph") {
			t.Error("document edit prompt or schema missing")
		}
		writeDocumentEditPlan(w, DocumentEditPlan{Content: candidate, Summary: "新增需求分析并删除无关段落"})
	})
	request := documentEditRequest(input, "新增二级标题“需求分析”，删除无关段落")
	result := call(t, s, "POST", "/api/ai/edit", request, true)
	if result.Code != 200 {
		t.Fatal(result.Code, result.Body.String())
	}
	var preview DocumentEditPreview
	if err := json.Unmarshal(result.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	if preview.Content != candidate || preview.Summary == "" || preview.Stats.Added == 0 || preview.Stats.Removed == 0 || len(preview.Hunks) == 0 {
		t.Fatalf("incomplete preview: %+v", preview)
	}
	foundAddedHeading, foundRemovedParagraph := false, false
	for _, hunk := range preview.Hunks {
		for _, line := range hunk.Lines {
			if line.Kind == "added" && line.Text == "## 需求分析" {
				foundAddedHeading = true
			}
			if line.Kind == "removed" && strings.Contains(line.Text, "Unrelated private paragraph") {
				foundRemovedParagraph = true
			}
		}
	}
	if !foundAddedHeading || !foundRemovedParagraph {
		t.Fatalf("diff did not expose added and removed content: %+v", preview.Hunks)
	}
	doc, _ := s.document(input["path"].(string))
	original, _ := s.contents(doc)
	if strings.Contains(string(original), "## 需求分析") {
		t.Fatal("preview mutated the stored document")
	}
	for index, expected := range []int{200, 409} {
		saved := call(t, s, "PUT", "/api/documents/"+doc.ID, Object{"version": input["version"], "content": preview.Content}, true)
		if saved.Code != expected {
			t.Fatalf("save %d: %d %s", index, saved.Code, saved.Body.String())
		}
	}
}

func TestDocumentEditAutomaticallyRepairsInvalidModelOutput(t *testing.T) {
	calls := 0
	var prompts []string
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		prompts = append(prompts, body["prompt"].(string))
		if calls == 1 {
			writeDocumentEditPlan(w, DocumentEditPlan{Content: "```md\n未闭合", Summary: "无效修改"})
			return
		}
		writeDocumentEditPlan(w, DocumentEditPlan{Content: "# Title\n\nSelected passage.\n\n## 新增\n\n正文。", Summary: "新增章节"})
	})
	result := call(t, s, "POST", "/api/ai/edit", documentEditRequest(input, "新增二级标题"), true)
	if result.Code != 200 {
		t.Fatal(result.Code, result.Body.String())
	}
	if calls != 2 || len(prompts) != 2 || !strings.Contains(prompts[1], "代码块") || !strings.Contains(prompts[1], "只输出修正后的完整 JSON") {
		t.Fatalf("invalid edit was not returned for correction: calls=%d prompts=%+v", calls, prompts)
	}
}

func TestDocumentEditRejectsNoChangeAfterAllAttempts(t *testing.T) {
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		writeDocumentEditPlan(w, DocumentEditPlan{Content: "# Title\n\nSelected passage.\n\nUnrelated private paragraph.", Summary: "未修改"})
	})
	result := call(t, s, "POST", "/api/ai/edit", documentEditRequest(input, "删除整篇文档"), true)
	if result.Code != 422 || !strings.Contains(result.Body.String(), "未通过修改稿校验") {
		t.Fatal(result.Code, result.Body.String())
	}
}

func TestDocumentEditStreamsProgressAndChecksVersionAfterGeneration(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(fmt.Sprintf("conflict=%v", conflict), func(t *testing.T) {
			var s *Server
			var input Object
			s, input = setupAI(t, func(w http.ResponseWriter, r *http.Request) {
				if conflict {
					update := call(t, s, "PUT", "/api/documents/"+strings.TrimPrefix(input["path"].(string), "cloud:"), Object{"version": input["version"], "content": "# Concurrent change"}, true)
					if update.Code != 200 {
						t.Error(update.Code, update.Body.String())
					}
				}
				encoded, _ := json.Marshal(DocumentEditPlan{Content: "# Title\n\nSelected passage.\n\n## New\n\nText.", Summary: "New section"})
				delta, _ := json.Marshal(Object{"text": string(encoded)})
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "event: reasoning\ndata: {\"text\":\"planning\"}\n\n")
				_, _ = fmt.Fprintf(w, "event: delta\ndata: %s\n\n", delta)
				_, _ = io.WriteString(w, "event: done\ndata: {}\n\n")
			})
			request := documentEditRequest(input, "新增二级标题")
			request["stream"] = true
			result := call(t, s, "POST", "/api/ai/edit", request, true)
			if conflict {
				if result.Code != 200 || !strings.Contains(result.Body.String(), "event: error") {
					t.Fatal(result.Code, result.Body.String())
				}
				return
			}
			body := result.Body.String()
			if result.Code != 200 || !strings.Contains(body, "event: stage") || !strings.Contains(body, "event: reasoning") || !strings.Contains(body, "event: progress") || !strings.Contains(body, "event: done") {
				t.Fatal(result.Code, body)
			}
		})
	}
}

func TestDocumentEditDiffKeepsLocalLineChangesReadable(t *testing.T) {
	hunks, stats := documentEditDiff("A\nB\nC", "A\nX\nB\nC")
	if stats.Added != 1 || stats.Removed != 0 || len(hunks) != 1 {
		t.Fatalf("unexpected stats: %+v %+v", stats, hunks)
	}
	var added string
	for _, line := range hunks[0].Lines {
		if line.Kind == "added" {
			added = line.Text
		}
	}
	if added != "X" {
		t.Fatalf("unexpected insertion diff: %+v", hunks)
	}
	hunks, stats = documentEditDiff("A\nB\nC\nD", "C\nD\nA\nB")
	if stats.Added == 0 || stats.Removed == 0 || len(hunks) == 0 {
		t.Fatalf("reorder was not represented: %+v %+v", stats, hunks)
	}
}

func TestDocumentEditDiffReconstructsBothInputs(t *testing.T) {
	random := rand.New(rand.NewSource(7))
	tokens := []string{"a", "b", "c", "d", "e", ""}
	for iteration := 0; iteration < 500; iteration++ {
		a := make([]string, random.Intn(32))
		b := make([]string, random.Intn(32))
		for index := range a {
			a[index] = tokens[random.Intn(len(tokens))]
		}
		for index := range b {
			b[index] = tokens[random.Intn(len(tokens))]
		}
		var oldLines, newLines []string
		for _, operation := range documentEditLineDiff(a, b) {
			switch operation.kind {
			case "equal":
				oldLines = append(oldLines, operation.text)
				newLines = append(newLines, operation.text)
			case "removed":
				oldLines = append(oldLines, operation.text)
			case "added":
				newLines = append(newLines, operation.text)
			}
		}
		if !reflect.DeepEqual(append([]string{}, oldLines...), a) || !reflect.DeepEqual(append([]string{}, newLines...), b) {
			t.Fatalf("diff reconstruction failed\na=%q\nb=%q\nold=%q\nnew=%q\nops=%+v", a, b, oldLines, newLines, documentEditLineDiff(a, b))
		}
	}
}

func TestDecodeDocumentEditPlanEnforcesStrictFields(t *testing.T) {
	if plan, issues := decodeDocumentEditPlan([]byte(`{"content":"# changed\n","summary":"ok"}`)); len(issues) != 0 || !strings.Contains(plan.Content, "changed") {
		t.Fatal(plan, issues)
	}
	for _, test := range []struct {
		value, field string
	}{
		{`[]`, "json"},
		{`{"content":"x"}`, "summary"},
		{`{"content":null,"summary":"s"}`, "content"},
		{`{"content":"x","summary":"s","extra":1}`, "extra"},
		{`{"content":"x","summary":"one","summary":"two"}`, "summary"},
		{`{"content":"x","summary":"s"} {}`, "json"},
	} {
		_, issues := decodeDocumentEditPlan([]byte(test.value))
		found := false
		for _, issue := range issues {
			if issue.Field == test.field {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s missing issue for %q: %+v", test.field, test.value, issues)
		}
	}
}

func TestDocumentEditNormalizesLineEndingsAndRejectsNoOp(t *testing.T) {
	source := []byte("# Title\r\n\r\nText.\r\n")
	plan, issues := validateDocumentEditPlan(source, DocumentEditPlan{Content: "# Title\n\nText.\n\nAdded.\n", Summary: "Added"})
	if len(issues) != 0 || !strings.Contains(plan.Content, "\r\nAdded.\r\n") {
		t.Fatal(plan, issues)
	}
	_, issues = validateDocumentEditPlan(source, DocumentEditPlan{Content: "# Title\n\nText.\n", Summary: "No change"})
	found := false
	for _, issue := range issues {
		if issue.Field == "content" && strings.Contains(issue.Message, "实际修改") {
			found = true
		}
	}
	if !found {
		t.Fatal(issues)
	}
	_, issues = validateDocumentEditPlan(source, DocumentEditPlan{Content: "```markdown\n# Title\n\nText.\n\nAdded.\n```\n", Summary: "Wrapped"})
	found = false
	for _, issue := range issues {
		if issue.Field == "content" && strings.Contains(issue.Message, "整篇文档") {
			found = true
		}
	}
	if !found {
		t.Fatal(issues)
	}
}

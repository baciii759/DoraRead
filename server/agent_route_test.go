package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func writeAgentRouteDecision(w http.ResponseWriter, action string) {
	encoded, _ := json.Marshal(AgentRouteDecision{Action: action})
	delta, _ := json.Marshal(Object{"text": string(encoded)})
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(w, "event: delta\ndata: %s\n\nevent: done\ndata: {\"model\":\"test-model\",\"usage\":{\"input_tokens\":1200,\"output_tokens\":20,\"total_tokens\":1220}}\n\n", delta)
}

func TestAgentRouteUsesModelDecision(t *testing.T) {
	for _, action := range []string{"answer", "edit"} {
		t.Run(action, func(t *testing.T) {
			s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
				var body Object
				_ = json.NewDecoder(r.Body).Decode(&body)
				prompt, _ := body["prompt"].(string)
				instructions, _ := body["instructions"].(string)
				format, _ := body["format"].(map[string]any)
				formatName, _ := format["name"].(string)
				if formatName == "document_edit" {
					writeDocumentEditPlan(w, DocumentEditPlan{
						Summary: "新增标题",
						Edits:   []DocumentEditOperation{{Op: "insert_after", Find: "# Title", Content: "\n\n## 新增"}},
					})
					return
				}
				if formatName == "" {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = w.Write([]byte("event: delta\ndata: {\"text\":\"answer\"}\n\nevent: done\ndata: {}\n\n"))
					return
				}
				schema, _ := format["schema"].(map[string]any)
				properties, _ := schema["properties"].(map[string]any)
				field, _ := properties["action"].(map[string]any)
				values, _ := field["enum"].([]any)
				if format["strict"] != true || len(values) != 2 || !strings.Contains(prompt, "新建一个二级标题") || !strings.Contains(prompt, "Selected passage") {
					t.Error("route prompt or schema missing")
				}
				if strings.Contains(prompt, "Unrelated private paragraph") {
					t.Error("route prompt sent unrelated document content")
				}
				if !strings.Contains(instructions, "无法确定时选择 answer") || !strings.Contains(instructions, "edit") || !strings.Contains(instructions, "answer") {
					t.Error("route instructions are incomplete")
				}
				writeAgentRouteDecision(w, action)
			})
			input["question"] = "帮我新建一个二级标题"
			result := call(t, s, "POST", "/api/ai/agent", input, true)
			if result.Code != 200 || !strings.Contains(result.Body.String(), `event: route`) ||
				!strings.Contains(result.Body.String(), `"action":"`+action+`"`) {
				t.Fatal(result.Code, result.Body.String())
			}
		})
	}
}

func TestAgentRouteRejectsInvalidModelDecision(t *testing.T) {
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		writeAgentRouteDecision(w, "delete")
	})
	result := call(t, s, "POST", "/api/ai/agent", input, true)
	if result.Code != 502 || !strings.Contains(result.Body.String(), "无效操作") {
		t.Fatal(result.Code, result.Body.String())
	}
}

func TestAgentRouteRejectsEditWhenEditorHasUnsavedChanges(t *testing.T) {
	calls := 0
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		writeAgentRouteDecision(w, "edit")
	})
	input["question"] = "帮我新增一个二级标题"
	input["editorDirty"] = true
	result := call(t, s, "POST", "/api/ai/agent", input, true)
	if result.Code != http.StatusConflict || !strings.Contains(result.Body.String(), "请先保存") {
		t.Fatal(result.Code, result.Body.String())
	}
	if calls != 1 {
		t.Fatalf("edit generation should not start after route rejection, upstream calls = %d", calls)
	}
}

func TestAgentRouteIncludesPendingEditContext(t *testing.T) {
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		prompt, _ := body["prompt"].(string)
		format, _ := body["format"].(map[string]any)
		if format["name"] == "document_edit" {
			writeDocumentEditPlan(w, DocumentEditPlan{
				Summary: "缩短表达",
				Edits:   []DocumentEditOperation{{Op: "replace", Find: "Selected passage.", Replace: "Short passage."}},
			})
			return
		}
		if !strings.Contains(prompt, "pendingEdit") || !strings.Contains(prompt, "新增二级标题 MCP") || !strings.Contains(prompt, "把这一版再短一点") {
			t.Error("pending edit context was not forwarded")
		}
		writeAgentRouteDecision(w, "edit")
	})
	input["question"] = "把这一版再短一点"
	input["pendingEdit"] = Object{"instruction": "新增二级标题 MCP", "summary": "新增了 MCP 标题"}
	result := call(t, s, "POST", "/api/ai/agent", input, true)
	if result.Code != 200 || !strings.Contains(result.Body.String(), `"action":"edit"`) {
		t.Fatal(result.Code, result.Body.String())
	}
}

func TestAgentRouteAllowsZipAttachmentsInDocumentEdit(t *testing.T) {
	edited := false
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		var body Object
		prompt := ""
		if strings.Contains(r.Header.Get("Content-Type"), "multipart/form-data") {
			if err := r.ParseMultipartForm(2 << 20); err != nil {
				t.Error(err)
			}
			prompt = r.FormValue("prompt")
			if len(r.MultipartForm.File["files"]) != 0 {
				t.Error("archive was forwarded as a binary part")
			}
			var format Object
			_ = json.Unmarshal([]byte(r.FormValue("format")), &format)
			if format["name"] != "document_edit" {
				t.Error("unexpected edit format")
			}
		} else {
			_ = json.NewDecoder(r.Body).Decode(&body)
			prompt, _ = body["prompt"].(string)
			format, _ := body["format"].(map[string]any)
			if format["name"] == "agent_route" {
				writeAgentRouteDecision(w, "edit")
				return
			}
			if format["name"] != "document_edit" {
				t.Errorf("unexpected format %v", format["name"])
			}
		}
		if !strings.Contains(prompt, "ZIP_EDIT_MARKER") {
			t.Error("archive text missing from edit prompt")
		}
		edited = true
		writeDocumentEditPlan(w, DocumentEditPlan{
			Summary: "沉淀附件笔记",
			Edits:   []DocumentEditOperation{{Op: "insert_after", Find: "# Title", Content: "\n\n## 附件笔记"}},
		})
	})
	if err := s.persist(); err != nil {
		t.Fatal(err)
	}
	session := sessionForTest(t, s, input["path"].(string))
	archive := buildTestArchive(t, map[string][]byte{"notes/README.md": []byte("ZIP_EDIT_MARKER\n")})
	uploaded := uploadForTest(t, s, input["path"].(string), session.ID, "notes.zip", archive, true)
	if uploaded.Code != 200 {
		t.Fatal(uploaded.Code, uploaded.Body.String())
	}
	var file ChatAttachment
	_ = json.Unmarshal(uploaded.Body.Bytes(), &file)
	input["sessionId"] = session.ID
	input["attachmentIds"] = []string{file.ID}
	input["question"] = "根据附件内容将相关知识沉淀到当前文档"
	result := call(t, s, "POST", "/api/ai/agent", input, true)
	if result.Code != 200 || !edited || !strings.Contains(result.Body.String(), `"action":"edit"`) {
		t.Fatal(result.Code, result.Body.String())
	}
}

func TestAgentRouteRequiresAuthenticationAndValidSelection(t *testing.T) {
	calls := 0
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		writeAgentRouteDecision(w, "answer")
	})
	if result := call(t, s, "POST", "/api/ai/agent", input, false); result.Code != 401 {
		t.Fatal(result.Code)
	}
	invalid := clone(input)
	invalid["version"] = "old"
	if result := call(t, s, "POST", "/api/ai/agent", invalid, true); result.Code != 409 {
		t.Fatal(result.Code, result.Body.String())
	}
	if calls != 0 {
		t.Fatal("invalid route request invoked upstream")
	}
}

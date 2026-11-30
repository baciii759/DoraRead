package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func callConversationMCP(t *testing.T, s *Server, name string, args Object) Object {
	t.Helper()
	raw, _ := json.Marshal(Object{"jsonrpc": "2.0", "id": 9, "method": "tools/call", "params": Object{"name": name, "arguments": args}})
	result := decodeRPC(t, mcpPost(t, s, string(raw), map[string]string{"Authorization": "Bearer " + s.mcpToken()}))
	if result.Error != nil {
		t.Fatal(result.Error)
	}
	value := result.Result.(Object)
	if value["isError"] == true {
		t.Fatal(value)
	}
	return value
}
func TestMCPReadsCompleteConversationAndAttachmentResources(t *testing.T) {
	s, body := setupAI(t, func(_ http.ResponseWriter, _ *http.Request) {})
	input := contextInput(t, body)
	turns := saveContextHistory(t, s, &input, 125, "原始回答，不应截断。")
	last := turns[len(turns)-1]
	last.Reasoning = "完整思考内容\n保留换行"
	last.Context.Scope = "selection"
	last.Context.Anchor = ChatAnchor{AIAnchor: AIAnchor{Quote: "原文引句", Prefix: "前文", Suffix: "后文"}, Start: 9}
	fileID := strings.Repeat("a", 32)
	last.Attachments = []ChatAttachment{{ID: fileID, Name: "fixture.png", MIME: "image/png", Size: 4}}
	raw, _ := json.Marshal(last)
	if _, err := s.db.Exec("UPDATE ai_chat_turns SET metadata=? WHERE id=?", string(raw), last.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO ai_chat_attachments(id,document_id,session_id,name,mime,size,content,created_at) VALUES(?,?,?,?,?,?,?,?)", fileID, strings.TrimPrefix(input.Path, "cloud:"), input.SessionID, "fixture.png", "image/png", 4, []byte{1, 2, 3, 4}, 1); err != nil {
		t.Fatal(err)
	}
	list := callConversationMCP(t, s, "list_ai_conversations", Object{"document_id": input.Path})["structuredContent"].(Object)
	if list["total"] != float64(1) {
		t.Fatal(list)
	}
	result := callConversationMCP(t, s, "get_ai_conversation", Object{"session_id": input.SessionID})
	value := result["structuredContent"].(Object)
	all := value["turns"].([]any)
	if value["complete"] != true || len(all) != 125 || all[0].(Object)["id"] != turns[0].ID || all[124].(Object)["reasoning"] != last.Reasoning {
		t.Fatal("conversation was paginated, summarized or lost fields")
	}
	if all[124].(Object)["context"].(Object)["anchor"].(Object)["quote"] != "原文引句" {
		t.Fatal("citation lost")
	}
	files := all[124].(Object)["attachments"].([]any)
	if files[0].(Object)["uri"] != "doraread://ai-attachments/"+fileID {
		t.Fatal("attachment URI missing")
	}
	rpc := `{"jsonrpc":"2.0","id":10,"method":"resources/read","params":{"uri":"doraread://ai-attachments/` + fileID + `"}}`
	resource := decodeRPC(t, mcpPost(t, s, rpc, map[string]string{"Authorization": "Bearer " + s.mcpToken()}))
	if resource.Error != nil || resource.Result.(Object)["contents"].([]any)[0].(Object)["blob"] != "AQIDBA==" {
		t.Fatal("attachment bytes not available through MCP")
	}
	anonymous := mcpPost(t, s, rpc, nil)
	if anonymous.Code != 401 {
		t.Fatal("MCP resource bypassed authentication")
	}
}

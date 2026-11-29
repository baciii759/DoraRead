package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func mcpPost(t *testing.T, s *Server, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for key, value := range headers {
		r.Header.Set(key, value)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func decodeRPC(t *testing.T, w *httptest.ResponseRecorder) mcpResponse {
	t.Helper()
	var resp mcpResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON-RPC response %q: %v", w.Body.String(), err)
	}
	return resp
}

func TestMCPAuthentication(t *testing.T) {
	s := testServer(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	if w := mcpPost(t, s, body, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous MCP call accepted: %d", w.Code)
	}
	if w := mcpPost(t, s, body, map[string]string{"Authorization": "Bearer forged.token"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("forged bearer token accepted: %d", w.Code)
	}
	if w := mcpPost(t, s, body, map[string]string{"Cookie": "folio_session=" + s.sessionCookie()}); w.Code != http.StatusOK {
		t.Fatalf("cookie-authenticated MCP call failed: %d %s", w.Code, w.Body.String())
	}
	token := s.mcpToken()
	if w := mcpPost(t, s, body, map[string]string{"Authorization": "Bearer " + token}); w.Code != http.StatusOK {
		t.Fatalf("bearer-authenticated MCP call failed: %d %s", w.Code, w.Body.String())
	}
}

func TestMCPInitializeAndTools(t *testing.T) {
	s := testServer(t)
	headers := map[string]string{"Authorization": "Bearer " + s.mcpToken()}
	init := decodeRPC(t, mcpPost(t, s, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"test","version":"0"}}}`, headers))
	if init.Error != nil {
		t.Fatalf("initialize failed: %#v", init.Error)
	}
	result := init.Result.(Object)
	if result["protocolVersion"] != "2025-06-18" {
		t.Fatalf("unexpected protocol version: %v", result["protocolVersion"])
	}
	if result["serverInfo"].(Object)["name"] != "DoraRead" {
		t.Fatalf("unexpected serverInfo: %v", result["serverInfo"])
	}
	list := decodeRPC(t, mcpPost(t, s, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, headers))
	if list.Error != nil {
		t.Fatalf("tools/list failed: %#v", list.Error)
	}
	names := map[string]bool{}
	for _, tool := range list.Result.(Object)["tools"].([]any) {
		names[tool.(Object)["name"].(string)] = true
	}
	for _, expected := range []string{"list_documents", "get_document", "search_documents"} {
		if !names[expected] {
			t.Fatalf("missing tool %s in %v", expected, names)
		}
	}
}

func TestMCPToolCalls(t *testing.T) {
	s := testServer(t)
	imported := call(t, s, "POST", "/api/documents/import", Object{"name": "资料.md", "content": "# 标题\n\n正文里有唯一关键词「量子阅读」。", "state": state()}, true)
	if imported.Code != 200 {
		t.Fatalf("import failed: %s", imported.Body.String())
	}
	var doc Object
	_ = json.Unmarshal(imported.Body.Bytes(), &doc)
	id := doc["path"].(string)[6:]
	headers := map[string]string{"Authorization": "Bearer " + s.mcpToken()}
	callRPC := func(method string, params string) Object {
		t.Helper()
		body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `"` + params + `}`
		resp := decodeRPC(t, mcpPost(t, s, body, headers))
		if resp.Error != nil {
			t.Fatalf("%s failed: %#v", method, resp.Error)
		}
		return resp.Result.(Object)
	}
	list := callRPC("tools/call", `,"params":{"name":"list_documents","arguments":{}}}`)
	content := list["content"].([]any)[0].(Object)["text"].(string)
	if !strings.Contains(content, "资料.md") || !strings.Contains(content, id) {
		t.Fatalf("list_documents missing document: %s", content)
	}
	get := callRPC("tools/call", `,"params":{"name":"get_document","arguments":{"id":"`+id+`"}}}`)
	text := get["content"].([]any)[0].(Object)["text"].(string)
	if text != "# 标题\n\n正文里有唯一关键词「量子阅读」。" {
		t.Fatalf("get_document returned wrong content: %q", text)
	}
	search := callRPC("tools/call", `,"params":{"name":"search_documents","arguments":{"query":"量子阅读"}}}`)
	searchText := search["content"].([]any)[0].(Object)["text"].(string)
	if !strings.Contains(searchText, "资料.md") || !strings.Contains(searchText, "snippet") {
		t.Fatalf("search_documents returned wrong result: %s", searchText)
	}
	missing := callRPC("tools/call", `,"params":{"name":"get_document","arguments":{"id":"不存在"}}}`)
	if missing["isError"] != true {
		t.Fatalf("missing document should be a tool error: %#v", missing)
	}
}

func TestMCPTokenEndpoint(t *testing.T) {
	s := testServer(t)
	if w := call(t, s, "GET", "/api/mcp/token", nil, false); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated token request accepted: %d", w.Code)
	}
	w := call(t, s, "GET", "/api/mcp/token", nil, true)
	if w.Code != http.StatusOK {
		t.Fatalf("token request failed: %d %s", w.Code, w.Body.String())
	}
	var payload Object
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	token, _ := payload["token"].(string)
	if !s.validMCPToken(token) {
		t.Fatal("issued token does not validate")
	}
	if payload["url"] != "http://localhost/mcp" {
		t.Fatalf("unexpected endpoint url: %v", payload["url"])
	}
}

func TestMCPHelpersWithoutDatabase(t *testing.T) {
	s := &Server{account: Account{SigningKey: "test-signing-key-for-mcp"}}
	token := s.mcpToken()
	if !s.validMCPToken(token) {
		t.Fatal("minted token does not validate")
	}
	if s.validMCPToken("mcp:9999999999:deadbeef.forged") {
		t.Fatal("forged token validated")
	}
	if s.validMCPToken(s.sessionCookie()) {
		t.Fatal("session cookie must not double as an MCP token")
	}
	if got := searchSnippet("abcdefghij", 2, 3); !strings.Contains(got, "cde") {
		t.Fatalf("snippet lost the match: %q", got)
	}
	info := s.mcpInitialize(json.RawMessage(`{"protocolVersion":"2025-03-26"}`))
	if info["protocolVersion"] != "2025-03-26" {
		t.Fatalf("client protocol version not honored: %v", info["protocolVersion"])
	}
	if len(mcpTools()) != 3 {
		t.Fatalf("unexpected tool count: %d", len(mcpTools()))
	}
}

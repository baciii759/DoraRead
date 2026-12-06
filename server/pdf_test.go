package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPDFOriginalParsedTextAndDerivedMarkdownAreStoredAtomically(t *testing.T) {
	s := testServer(t)
	source := []byte("%PDF-1.4\nsynthetic fixture\n%%EOF")
	input := Object{"name": "example.pdf", "data": base64.StdEncoding.EncodeToString(source), "pages": []string{"第一页正文😀\n可引用的文字。", "第二页内容。"}, "dimensions": []Object{{"width": 595, "height": 842}, {"width": 842, "height": 595}}}
	response := call(t, s, "POST", "/api/documents/import-pdf", input, true)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var view Object
	_ = json.Unmarshal(response.Body.Bytes(), &view)
	if view["kind"] != "pdf" || view["readonly"] != true || !strings.Contains(view["content"].(string), "第一页正文😀") {
		t.Fatal(view)
	}
	id := strings.TrimPrefix(view["path"].(string), "cloud:")
	request := httptest.NewRequest("GET", "/api/documents/"+id+"/pdf", nil)
	request.Header.Set("Cookie", "doraread_session="+s.sessionCookie())
	request.Header.Set("Range", "bytes=0-7")
	partial := httptest.NewRecorder()
	s.ServeHTTP(partial, request)
	if partial.Code != 206 || !bytes.Equal(partial.Body.Bytes(), source[:8]) || partial.Header().Get("Content-Type") != "application/pdf" {
		t.Fatal("PDF ranges or original bytes changed", partial.Code)
	}
	duplicate := call(t, s, "POST", "/api/documents/import-pdf", input, true)
	var same Object
	_ = json.Unmarshal(duplicate.Body.Bytes(), &same)
	if same["path"] != view["path"] {
		t.Fatal("duplicate PDF imported twice")
	}
	edit := call(t, s, "PUT", "/api/documents/"+id, Object{"version": view["version"], "content": "overwrite original"}, true)
	if edit.Code != 403 {
		t.Fatal("PDF original became editable")
	}
	draft := call(t, s, "POST", "/api/documents/"+id+"/parsed", Object{}, true)
	if draft.Code != 200 {
		t.Fatal(draft.Body.String())
	}
	var derived Object
	_ = json.Unmarshal(draft.Body.Bytes(), &derived)
	doc := derived["document"].(Object)
	if doc["readonly"] != false || !strings.Contains(doc["content"].(string), "## 第 2 页") || !strings.Contains(doc["content"].(string), "😀") {
		t.Fatal("parsed Markdown lost text or UTF16 offsets", doc)
	}
	again := call(t, s, "POST", "/api/documents/"+id+"/parsed", Object{}, true)
	var next Object
	_ = json.Unmarshal(again.Body.Bytes(), &next)
	if next["document"].(Object)["path"] != doc["path"] {
		t.Fatal("opening parsed draft duplicated it")
	}
	original := call(t, s, "GET", "/api/documents/"+id+"/pdf", nil, true)
	if !bytes.Equal(original.Body.Bytes(), source) {
		t.Fatal("parsed draft changed original PDF")
	}
	anonymous := call(t, s, "GET", "/api/documents/"+id+"/pdf", nil, false)
	if anonymous.Code != 401 {
		t.Fatal("PDF original bypassed authentication")
	}
	resource, _ := json.Marshal(Object{"uri": "doraread://pdf/" + id})
	result, rpcErr := s.mcpReadResource(resource)
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	contents := result.(Object)["contents"].([]any)
	if contents[0].(Object)["blob"] != base64.StdEncoding.EncodeToString(source) {
		t.Fatal("MCP lost PDF original bytes")
	}
	_ = s.db.Close()
	restarted, err := loadServer(s.data, s.static, s.origin)
	if err != nil {
		t.Fatal("PDF prevented database restart", err)
	}
	t.Cleanup(func() { _ = restarted.db.Close() })
	restored := call(t, restarted, "GET", "/api/documents/"+id+"/pdf", nil, true)
	if restored.Code != 200 || !bytes.Equal(restored.Body.Bytes(), source) {
		t.Fatal("restart lost PDF original")
	}
	if restarted.library.Documents[id].PDF.DraftID == "" {
		t.Fatal("restart lost parsed draft relationship")
	}
}

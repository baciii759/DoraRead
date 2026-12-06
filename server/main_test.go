package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func thread(id, text string) Object {
	return Object{"id": id, "anchor": Object{"quote": "原文", "prefix": "", "suffix": "", "start": float64(0)}, "createdAt": float64(1), "resolved": false, "messages": []any{Object{"id": "message-" + id, "text": text, "author": "我", "createdAt": float64(1)}}}
}
func state(threads ...any) Object {
	return Object{"comments": threads, "bookmarks": []any{}, "scroll": float64(.2)}
}
func testServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	if e := makeAccount(dir, "reader", "a-long-test-password-for-doraread"); e != nil {
		t.Fatal(e)
	}
	s, e := loadServer(dir, t.TempDir(), "http://localhost")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = s.db.Close() })
	return s
}
func call(t *testing.T, s *Server, method, target string, body any, authenticated bool) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, target, bytes.NewReader(b))
	r.Header.Set("X-DoraRead-Request", "1")
	r.Header.Set("Origin", "http://localhost")
	if authenticated {
		r.AddCookie(&http.Cookie{Name: "doraread_session", Value: s.sessionCookie()})
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}
func TestMergeConcurrentRepliesAndDistinctEdits(t *testing.T) {
	base := state(thread("one", "起始评论"))
	a := clone(base)
	b := clone(base)
	a["comments"].([]any)[0].(Object)["messages"] = append(a["comments"].([]any)[0].(Object)["messages"].([]any), Object{"id": "reply-a", "text": "桌面回复"})
	b["comments"].([]any)[0].(Object)["messages"] = append(b["comments"].([]any)[0].(Object)["messages"].([]any), Object{"id": "reply-b", "text": "Web 回复"})
	merged, e := merge(base, a, b, "state")
	if e != nil {
		t.Fatal(e)
	}
	messages := merged.(Object)["comments"].([]any)[0].(Object)["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("lost reply: %#v", merged)
	}
}
func TestMergeConflictingTextAndDeletionRejects(t *testing.T) {
	base := thread("one", "原评论")
	a := clone(base)
	b := clone(base)
	a["messages"].([]any)[0].(Object)["text"] = "桌面编辑"
	b["messages"].([]any)[0].(Object)["text"] = "Web 编辑"
	if _, e := merge(base, a, b, "thread"); e == nil {
		t.Fatal("concurrent text changes must not overwrite")
	}
	if _, e := merge(base, a, nil, "thread"); e == nil {
		t.Fatal("delete must not erase a concurrent reply/edit")
	}
}
func TestAuthenticationAndCSRF(t *testing.T) {
	s := testServer(t)
	if w := call(t, s, "GET", "/api/bootstrap", nil, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := call(t, s, "POST", "/api/login", Object{"username": "reader", "password": "wrong"}, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w := call(t, s, "POST", "/api/login", Object{"username": "reader", "password": "a-long-test-password-for-doraread"}, false)
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	r := httptest.NewRequest("PATCH", "/api/prefs", bytes.NewBufferString(`{"theme":"dark"}`))
	r.AddCookie(w.Result().Cookies()[0])
	bad := httptest.NewRecorder()
	s.ServeHTTP(bad, r)
	if bad.Code != 403 {
		t.Fatal("missing CSRF header accepted")
	}
	cookie := s.sessionCookie()
	cookie = cookie[:len(cookie)-2] + "xx"
	r = httptest.NewRequest("GET", "/api/auth", nil)
	r.AddCookie(&http.Cookie{Name: "doraread_session", Value: cookie})
	bad = httptest.NewRecorder()
	s.ServeHTTP(bad, r)
	if bad.Code != 401 {
		t.Fatal("tampered cookie accepted")
	}
	r = httptest.NewRequest("GET", "/api/auth", nil)
	r.AddCookie(&http.Cookie{Name: legacyCookieName, Value: s.sessionCookie()})
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal("legacy session cookie was not accepted")
	}
	r = httptest.NewRequest("PATCH", "/api/prefs", bytes.NewBufferString(`{"theme":"dark"}`))
	r.Header.Set(legacyRequestHdr, "1")
	r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: s.sessionCookie()})
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal("legacy request header was not accepted")
	}
}
func TestFileVersionAndStateMergePersistAcrossRestart(t *testing.T) {
	s := testServer(t)
	w := call(t, s, "POST", "/api/documents/import", Object{"name": "资料.md", "content": "# 原文\n\n正文", "state": state(thread("one", "已有评论"))}, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var doc Object
	_ = json.Unmarshal(w.Body.Bytes(), &doc)
	id := doc["path"].(string)[6:]
	w = call(t, s, "PUT", "/api/documents/"+id, Object{"content": "# 新的正文", "version": doc["version"]}, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	w = call(t, s, "PUT", "/api/documents/"+id, Object{"content": "# 过期草稿", "version": doc["version"]}, true)
	if w.Code != 409 {
		t.Fatal("stale source overwrote latest", w.Code)
	}
	base := doc["state"].(Object)
	next := clone(base)
	next["comments"] = append(next["comments"].([]any), thread("two", "新评论"))
	w = call(t, s, "PATCH", "/api/documents/"+id+"/state", Object{"base": base, "next": next}, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	recovered, e := loadServer(s.data, s.static, s.origin)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = recovered.db.Close() })
	d := recovered.library.Documents[id]
	if len(d.State["comments"].([]any)) != 2 {
		t.Fatal("comments not durable")
	}
	content, _ := recovered.contents(d)
	if string(content) != "# 新的正文" {
		t.Fatal("file not durable")
	}
}

func TestCreateDocumentUsesTitleAndAvoidsNameCollisions(t *testing.T) {
	s := testServer(t)
	w := call(t, s, "POST", "/api/documents", Object{"title": "项目笔记"}, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var first Object
	if err := json.Unmarshal(w.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	doc := first["document"].(Object)
	if doc["name"] != "项目笔记.md" || doc["content"] != "# 项目笔记\n\n" {
		t.Fatalf("unexpected document: %#v", doc)
	}
	recents := first["recents"].([]any)
	if len(recents) != 1 || recents[0].(Object)["path"] != doc["path"] || recents[0].(Object)["title"] != "项目笔记" {
		t.Fatalf("new document missing from recents: %#v", recents)
	}
	w = call(t, s, "POST", "/api/documents", Object{"title": "项目笔记.md"}, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var second Object
	_ = json.Unmarshal(w.Body.Bytes(), &second)
	if name := second["document"].(Object)["name"]; name != "项目笔记 2.md" {
		t.Fatalf("duplicate title was not disambiguated: %v", name)
	}
	for _, title := range []string{"", "../逃逸", "a/b", "名称\n换行"} {
		if w := call(t, s, "POST", "/api/documents", Object{"title": title}, true); w.Code != 400 {
			t.Fatalf("invalid title %q returned %d: %s", title, w.Code, w.Body.String())
		}
	}
}
func TestAssetTraversalAndProtectedAccess(t *testing.T) {
	s := testServer(t)
	d, e := s.importDocument(Import{Name: "a.md", Content: "# Test"})
	if e != nil {
		t.Fatal(e)
	}
	_ = os.WriteFile(filepath.Join(s.data, "private.svg"), []byte("secret"), 0600)
	for _, candidate := range []string{"../private.svg", "%2e%2e%2fprivate.svg", "/etc/passwd", "x.txt", "x\\a.png"} {
		if _, ok := safeAsset(candidate); ok {
			t.Fatal("accepted path:", candidate)
		}
	}
	if _, ok := safeAsset("images/a b.png"); !ok {
		t.Fatal("safe image rejected")
	}
	if w := call(t, s, "GET", "/api/assets/"+d.ID+"/a.svg", nil, false); w.Code != 401 {
		t.Fatal("unauthenticated assets exposed")
	}
	if w := call(t, s, "GET", "/api/assets/"+d.ID+"/a.svg", nil, true); w.Code != 404 {
		t.Fatal(w.Code)
	}
}
func TestUnchangedLocalStateDoesNotRemoveRemoteComments(t *testing.T) {
	base := state(thread("one", "旧评论"))
	remote := clone(base)
	remote["comments"] = append(remote["comments"].([]any), thread("two", "远端新评论"))
	next := clone(base)
	next["scroll"] = .8
	merged, e := merge(base, remote, next, "state")
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(merged.(Object)["comments"], remote["comments"]) {
		t.Fatal("remote comment lost")
	}
}

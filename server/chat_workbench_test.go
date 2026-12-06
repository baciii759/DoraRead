package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func sessionForTest(t *testing.T, s *Server, path string) ChatSession {
	t.Helper()
	w := call(t, s, "POST", "/api/ai/sessions", Object{"path": path}, true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var item ChatSession
	_ = json.Unmarshal(w.Body.Bytes(), &item)
	return item
}
func sessionPageForTest(t *testing.T, s *Server, query string) Object {
	t.Helper()
	w := call(t, s, "GET", "/api/ai/sessions?"+query, nil, true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var page Object
	_ = json.Unmarshal(w.Body.Bytes(), &page)
	return page
}
func TestSessionIsolationRenameArchiveAndSearch(t *testing.T) {
	s := testServer(t)
	turn := chatFixture(t, s)
	first := sessionForTest(t, s, turn.Context.Path)
	second := sessionForTest(t, s, turn.Context.Path)
	turn.SessionID = first.ID
	turn.Question = "Alpha topic"
	turn.Answer = "unique historical answer needle"
	w := call(t, s, "POST", "/api/ai/conversations", Object{"path": turn.Context.Path, "turn": turn}, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	turn.ID = "00000000-0000-0000-0000-000000000002"
	turn.SessionID = second.ID
	turn.Question = "Beta topic"
	turn.Answer = "different context"
	w = call(t, s, "POST", "/api/ai/conversations", Object{"path": turn.Context.Path, "turn": turn}, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	w = call(t, s, "GET", "/api/ai/conversations?"+url.Values{"path": {turn.Context.Path}, "sessionId": {first.ID}, "after": {"0"}}.Encode(), nil, true)
	var page ChatPageForTest
	_ = json.Unmarshal(w.Body.Bytes(), &page)
	if len(page.Turns) != 1 || page.Turns[0].Question != "Alpha topic" {
		t.Fatal(w.Body.String())
	}
	first, _ = s.chatSession(first.ID)
	if first.Title != "Alpha topic" || first.TurnCount != 1 {
		t.Fatal(first)
	}
	w = call(t, s, "PATCH", "/api/ai/sessions/"+first.ID, Object{"version": first.Version, "title": "Renamed topic"}, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w = call(t, s, "PATCH", "/api/ai/sessions/"+first.ID, Object{"version": first.Version, "title": "Stale rename"}, true); w.Code != 409 {
		t.Fatal("stale rename accepted")
	}
	matched := sessionPageForTest(t, s, url.Values{"path": {turn.Context.Path}, "search": {"historical answer needle"}}.Encode())["sessions"].([]any)
	if len(matched) != 1 || matched[0].(Object)["id"] != first.ID {
		t.Fatal(matched)
	}
	first, _ = s.chatSession(first.ID)
	w = call(t, s, "PATCH", "/api/ai/sessions/"+first.ID, Object{"version": first.Version, "archived": true}, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	active := sessionPageForTest(t, s, "path="+url.QueryEscape(turn.Context.Path))["sessions"].([]any)
	for _, v := range active {
		if v.(Object)["id"] == first.ID {
			t.Fatal("archived session remained active")
		}
	}
	archived := sessionPageForTest(t, s, "archived=1")["sessions"].([]any)
	if len(archived) != 1 {
		t.Fatal(archived)
	}
	first, _ = s.chatSession(first.ID)
	w = call(t, s, "PATCH", "/api/ai/sessions/"+first.ID, Object{"version": first.Version, "archived": false}, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	first, _ = s.chatSession(first.ID)
	if first.TurnCount != 1 || first.Title != "Renamed topic" {
		t.Fatal("archive lost data", first)
	}
	other, _ := s.importDocument(Import{Name: "other.md", Content: "# Another"})
	_ = s.persist()
	w = call(t, s, "GET", "/api/ai/conversations?"+url.Values{"path": {"cloud:" + other.ID}, "sessionId": {first.ID}}.Encode(), nil, true)
	if w.Code != 400 {
		t.Fatal("foreign document session accepted", w.Code)
	}
}

type ChatPageForTest struct {
	Turns    []ChatTurn  `json:"turns"`
	Session  ChatSession `json:"session"`
	Sequence int64       `json:"sequence"`
}

func TestDefaultChatSessionIDRemainsStable(t *testing.T) {
	const documentID = "00112233445566778899aabbccddeeff"
	const id = "e84638259edf4b303e00170e825f5c6e"
	if got := defaultChatSessionID(documentID); got != id {
		t.Fatalf("default session identity changed: %s", got)
	}
}

func TestLegacySessionMigrationKeepsRawTurnsAndRetryIdentity(t *testing.T) {
	s := testServer(t)
	turn := chatFixture(t, s)
	raw, _ := json.Marshal(turn)
	docID := strings.TrimPrefix(turn.Context.Path, "cloud:")
	if _, err := s.db.Exec("INSERT INTO ai_chat_turns(id,document_id,created_at,metadata) VALUES(?,?,?,?)", turn.ID, docID, turn.CreatedAt, string(raw)); err != nil {
		t.Fatal(err)
	}
	_, err := s.db.Exec(`DROP INDEX ai_chat_session_turns;DROP INDEX ai_chat_session_updates;DROP TABLE ai_chat_attachments;DROP TABLE ai_chat_sessions;ALTER TABLE ai_chat_turns DROP COLUMN session_id;`)
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := loadServer(s.data, t.TempDir(), "http://localhost")
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.db.Close()
	var after, sessionID string
	if err = reloaded.db.QueryRow("SELECT metadata,session_id FROM ai_chat_turns WHERE id=?", turn.ID).Scan(&after, &sessionID); err != nil {
		t.Fatal(err)
	}
	if after != string(raw) || sessionID != defaultChatSessionID(docID) {
		t.Fatal("migration changed raw history")
	}
	session, err := reloaded.chatSession(sessionID)
	if err != nil || session.TurnCount != 1 || session.Title != turn.Question {
		t.Fatal(session, err)
	}
	w := call(t, reloaded, "POST", "/api/ai/conversations", Object{"path": turn.Context.Path, "turn": turn}, true)
	if w.Code != 200 {
		t.Fatal("legacy retry was not idempotent", w.Body.String())
	}
	if err = migrateChatSessions(reloaded.db); err != nil {
		t.Fatal(err)
	}
	var count int
	_ = reloaded.db.QueryRow("SELECT COUNT(*) FROM ai_chat_sessions").Scan(&count)
	if count != 1 {
		t.Fatal("migration duplicated sessions")
	}
}
func uploadForTest(t *testing.T, s *Server, path, session, name string, data []byte, auth bool) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("path", path)
	_ = writer.WriteField("sessionId", session)
	part, _ := writer.CreateFormFile("file", name)
	_, _ = part.Write(data)
	_ = writer.Close()
	r := httptest.NewRequest("POST", "/api/ai/attachments", &body)
	r.Header.Set("X-DoraRead-Request", "1")
	r.Header.Set("Content-Type", writer.FormDataContentType())
	if auth {
		r.AddCookie(&http.Cookie{Name: "doraread_session", Value: s.sessionCookie()})
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}
func TestMultimodalUploadAndBridgeSessionBoundary(t *testing.T) {
	calls := 0
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if err := r.ParseMultipartForm(2 << 20); err != nil {
			t.Error(err)
		}
		if !strings.Contains(r.FormValue("instructions"), "Markdown 阅读助手") {
			t.Error("instructions missing")
		}
		if len(r.MultipartForm.File["files"]) != 2 {
			t.Error("media missing")
		}
		if !strings.Contains(r.FormValue("prompt"), "availableAttachments") {
			t.Error("attachment context missing")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: done\ndata: {}\n\n")
	})
	if err := s.persist(); err != nil {
		t.Fatal(err)
	}
	session := sessionForTest(t, s, input["path"].(string))
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/lFEAAAAASUVORK5CYII=")
	files := []ChatAttachment{}
	for name, data := range map[string][]byte{"pixel.png": png, "paper.pdf": []byte("%PDF-1.4\nfixture\n%%EOF")} {
		w := uploadForTest(t, s, input["path"].(string), session.ID, name, data, true)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var file ChatAttachment
		_ = json.Unmarshal(w.Body.Bytes(), &file)
		files = append(files, file)
	}
	input["sessionId"] = session.ID
	input["attachmentIds"] = []string{files[0].ID, files[1].ID}
	if w := call(t, s, "POST", "/api/ai/ask", input, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	download := call(t, s, "GET", files[0].URL, nil, false)
	if download.Code != 401 {
		t.Fatal("download was unauthenticated")
	}
	download = call(t, s, "GET", files[0].URL, nil, true)
	if download.Code != 200 || download.Body.Len() == 0 {
		t.Fatal("stored media cannot be read")
	}
	another := sessionForTest(t, s, input["path"].(string))
	input["sessionId"] = another.ID
	if w := call(t, s, "POST", "/api/ai/ask", input, true); w.Code != 400 || calls != 1 {
		t.Fatal("cross-session media reached upstream", w.Code)
	}
	for name, data := range map[string][]byte{"bad.png": []byte("not a PNG"), "program.exe": []byte("MZ")} {
		if w := uploadForTest(t, s, input["path"].(string), session.ID, name, data, true); w.Code != 415 {
			t.Fatal("invalid media accepted", w.Code)
		}
	}
	if w := uploadForTest(t, s, input["path"].(string), session.ID, "pixel.png", png, false); w.Code != 401 {
		t.Fatal("upload did not require auth")
	}
}
func TestCommentCitationUsesAuthoritativeSnapshotAndPreservesHistory(t *testing.T) {
	calls := 0
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		var data Object
		_ = json.NewDecoder(r.Body).Decode(&data)
		if !strings.Contains(data["prompt"].(string), "COMMENT_REFERENCE_ONLY") || strings.Contains(data["instructions"].(string), "COMMENT_REFERENCE_ONLY") {
			t.Error("citation not separated from instructions")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: done\ndata: {}\n\n")
	})
	doc, _ := s.document(input["path"].(string))
	doc.State = state(thread("quoted", "COMMENT_REFERENCE_ONLY"))
	_ = s.persist()
	input["commentCitation"] = CommentCitation{ThreadID: "quoted", MessageID: "message-quoted", Text: "COMMENT_REFERENCE_ONLY"}
	if w := call(t, s, "POST", "/api/ai/ask", input, true); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	input["commentCitation"] = CommentCitation{ThreadID: "quoted", MessageID: "message-quoted", Text: "forged or stale"}
	if w := call(t, s, "POST", "/api/ai/ask", input, true); w.Code != 409 || calls != 1 {
		t.Fatal("stale citation invoked model", w.Code)
	}
	doc.State = state()
	_ = s.persist()
	input["commentCitation"] = CommentCitation{ThreadID: "quoted", Text: "COMMENT_REFERENCE_ONLY"}
	if w := call(t, s, "POST", "/api/ai/ask", input, true); w.Code != 404 {
		t.Fatal("deleted note accepted", w.Code)
	}
}
func TestChatTurnAndSessionUpdateAreAtomic(t *testing.T) {
	s := testServer(t)
	turn := chatFixture(t, s)
	session := sessionForTest(t, s, turn.Context.Path)
	turn.SessionID = session.ID
	if _, err := s.db.Exec(`CREATE TRIGGER fail_session_update BEFORE UPDATE ON ai_chat_sessions BEGIN SELECT RAISE(ABORT,'test failure');END;`); err != nil {
		t.Fatal(err)
	}
	if w := call(t, s, "POST", "/api/ai/conversations", Object{"path": turn.Context.Path, "turn": turn}, true); w.Code != 500 {
		t.Fatal(w.Code)
	}
	var count int
	_ = s.db.QueryRow("SELECT COUNT(*) FROM ai_chat_turns WHERE id=?", turn.ID).Scan(&count)
	if count != 0 {
		t.Fatal("failed session update committed a turn")
	}
}

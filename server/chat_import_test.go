package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func archiveFixture(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var data bytes.Buffer
	w := zip.NewWriter(&data)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}
func TestSkillZIPImportsOnlyOneUTF8RuleFile(t *testing.T) {
	for _, name := range []string{"SKILL.md", "my-skill/SKILL.md", "./my-skill/SKILL.md"} {
		data := archiveFixture(t, map[string]string{name: "---\nname: sample\n---\n\n保留原意。", "my-skill/scripts/run.sh": "exit 9", "__MACOSX/._SKILL.md": "metadata"})
		value, err := readSkillArchive(data)
		if err != nil || value["content"] != "---\nname: sample\n---\n\n保留原意。" || value["ignoredFiles"] != 1 {
			t.Fatal(err, value)
		}
	}
	s := testServer(t)
	data := archiveFixture(t, map[string]string{"SKILL.md": "A rule"})
	for _, auth := range []bool{false, true} {
		r := httptest.NewRequest("POST", "/api/ai/skills/import", bytes.NewReader(data))
		r.Header.Set("X-DoraRead-Request", "1")
		if auth {
			r.AddCookie(&http.Cookie{Name: "doraread_session", Value: s.sessionCookie()})
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if auth && w.Code != 200 || !auth && w.Code != 401 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	skills, _ := s.skills()
	if len(skills) != 0 {
		t.Fatal("import preview wrote configuration before save")
	}
}
func TestSkillZIPRejectsInvalidArchivesAndPaths(t *testing.T) {
	cases := []map[string]string{
		{"readme.md": "no skill"},
		{"a/SKILL.md": "one", "b/SKILL.md": "two"},
		{"../SKILL.md": "escape"},
		{"/SKILL.md": "absolute"},
		{"a/../../SKILL.md": "escape"},
		{"C:\\SKILL.md": "escape"},
		{"SKILL.md": strings.Repeat("x", 32001)},
		{"SKILL.md": string([]byte{0xff, 0xfe})},
		{"SKILL.md": "rule", "huge.txt": strings.Repeat("x", 2<<20)},
	}
	for _, files := range cases {
		if _, err := readSkillArchive(archiveFixture(t, files)); err == nil {
			t.Fatal("accepted invalid archive")
		}
	}
	if _, err := readSkillArchive([]byte("invalid zip")); err == nil {
		t.Fatal("invalid ZIP accepted")
	}
	var data bytes.Buffer
	w := zip.NewWriter(&data)
	h := &zip.FileHeader{Name: "SKILL.md"}
	h.SetMode(os.ModeSymlink | 0755)
	f, _ := w.CreateHeader(h)
	_, _ = f.Write([]byte("/etc/passwd"))
	_ = w.Close()
	if _, err := readSkillArchive(data.Bytes()); err == nil {
		t.Fatal("symlink accepted")
	}
}

func chatFixture(t *testing.T, s *Server) ChatTurn {
	t.Helper()
	doc, err := s.importDocument(Import{Name: "chat.md", Content: "# Sample\n\nA passage."})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.persist(); err != nil {
		t.Fatal(err)
	}
	return ChatTurn{ID: "00000000-0000-0000-0000-000000000001", Context: ChatContext{Path: "cloud:" + doc.ID, Version: doc.Version, Title: doc.Name, Scope: "selection", Anchor: ChatAnchor{AIAnchor: AIAnchor{Quote: "A passage."}, Start: 8}}, Question: "Explain it", Answer: "A careful answer.", Reasoning: "先确认问题，再给出结论。", Model: "test-model", SkillIDs: []string{}, Status: "done", CreatedAt: 1, Usage: &ChatUsage{InputTokens: 4096, CachedTokens: 3072, OutputTokens: 128, TotalTokens: 4224}}
}
func TestChatTurnsPersistWithoutOverwritingConcurrentOrRepeatedWrites(t *testing.T) {
	s := testServer(t)
	turn := chatFixture(t, s)
	post := func(v ChatTurn, auth bool) *httptest.ResponseRecorder {
		return call(t, s, "POST", "/api/ai/conversations", Object{"path": v.Context.Path, "turn": v}, auth)
	}
	if post(turn, false).Code != 401 {
		t.Fatal("chat write did not require authentication")
	}
	for i := 0; i < 2; i++ {
		if w := post(turn, true); w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	changed := turn
	changed.Answer = "conflicting rewrite"
	if w := post(changed, true); w.Code != 409 {
		t.Fatal("immutable turn was overwritten", w.Code)
	}
	another := turn
	another.ID = "00000000-0000-0000-0000-000000000002"
	another.Question = "From another client"
	another.CreatedAt = 2
	if w := post(another, true); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	reloaded, err := loadServer(s.data, t.TempDir(), "http://localhost")
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.db.Close()
	w := call(t, reloaded, "GET", "/api/ai/conversations?path="+turn.Context.Path, nil, true)
	var page struct {
		Turns []ChatTurn `json:"turns"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &page)
	if w.Code != 200 || len(page.Turns) != 2 || page.Turns[0].Answer != turn.Answer || page.Turns[0].Reasoning != turn.Reasoning || page.Turns[0].Usage == nil || page.Turns[0].Usage.CachedTokens != 3072 || page.Turns[1].Question != another.Question {
		t.Fatal(w.Body.String())
	}
	backup := call(t, s, "GET", "/api/backup", nil, true)
	archive, err := zip.NewReader(bytes.NewReader(backup.Body.Bytes()), int64(backup.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, file := range archive.File {
		if file.Name == "ai-conversations.json" {
			found = true
		}
	}
	if !found {
		t.Fatal("conversation history missing from backup")
	}
}
func TestChatContextValidationAndPagination(t *testing.T) {
	s := testServer(t)
	turn := chatFixture(t, s)
	for _, mutate := range []func(*ChatTurn){func(v *ChatTurn) { v.Status = "generating" }, func(v *ChatTurn) { v.Context.Scope = "unknown" }, func(v *ChatTurn) { v.Context.Version = strings.Repeat("0", 64) }, func(v *ChatTurn) { v.Context.Path = "cloud:missing" }, func(v *ChatTurn) { v.ID = "../escape" }, func(v *ChatTurn) { v.Answer = strings.Repeat("x", 128001) }, func(v *ChatTurn) { v.Reasoning = strings.Repeat("x", 160001) }, func(v *ChatTurn) { v.Usage.CachedTokens = -1 }, func(v *ChatTurn) { v.Usage.InputTokens = 1<<41 + 1 }} {
		invalid := turn
		if turn.Usage != nil {
			usage := *turn.Usage
			invalid.Usage = &usage
		}
		mutate(&invalid)
		w := call(t, s, "POST", "/api/ai/conversations", Object{"path": turn.Context.Path, "turn": invalid}, true)
		if w.Code < 400 {
			t.Fatal("invalid chat accepted")
		}
	}
	for i := 0; i < 103; i++ {
		turn.ID = fmt.Sprintf("%032x", i+1)
		turn.CreatedAt = int64(i + 1)
		w := call(t, s, "POST", "/api/ai/conversations", Object{"path": turn.Context.Path, "turn": turn}, true)
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	documentID := strings.TrimPrefix(turn.Context.Path, "cloud:")
	recent, more, err := s.chatTurns(documentID, "")
	if err != nil || !more || len(recent) != 100 || recent[0].CreatedAt != 4 {
		t.Fatal(len(recent), more, err)
	}
	older, more, err := s.chatTurns(documentID, recent[0].ID)
	if err != nil || more || len(older) != 3 || older[0].CreatedAt != 1 {
		t.Fatal(len(older), more, err)
	}
	if _, _, err := s.chatTurns("another-document", recent[0].ID); err == nil {
		t.Fatal("foreign cursor accepted")
	}
	turn.ID = "ffffffff-ffff-ffff-ffff-ffffffffffff"
	turn.CreatedAt = 1 // A late offline upload still arrives through the sync cursor.
	w := call(t, s, "POST", "/api/ai/conversations", Object{"path": turn.Context.Path, "turn": turn}, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	w = call(t, s, "GET", "/api/ai/conversations?path="+turn.Context.Path+"&after=103", nil, true)
	var updates struct {
		Turns    []ChatTurn `json:"turns"`
		Sequence int64      `json:"sequence"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &updates)
	if w.Code != 200 || len(updates.Turns) != 1 || updates.Turns[0].ID != turn.ID || updates.Sequence != 104 {
		t.Fatal(w.Body.String())
	}
}

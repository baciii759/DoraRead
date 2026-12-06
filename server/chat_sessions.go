package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"
)

type ChatSession struct {
	ID           string `json:"id"`
	DocumentPath string `json:"documentPath"`
	DocumentName string `json:"documentName"`
	Title        string `json:"title"`
	Preview      string `json:"preview"`
	CreatedAt    int64  `json:"createdAt"`
	UpdatedAt    int64  `json:"updatedAt"`
	Version      int64  `json:"version"`
	TurnCount    int    `json:"turnCount"`
	Archived     bool   `json:"archived"`
	IsDefault    bool   `json:"isDefault"`
}

func defaultChatSessionID(documentID string) string {
	// This prefix is persisted in existing databases. Keep it stable even
	// though the product name is DoraRead so upgrades can still find the
	// default conversation for each document.
	return digest([]byte("folio-default-chat:" + documentID))[:32]
}
func chatSnippet(value string, limit int) string {
	value = strings.Join(strings.Fields(value), " ")
	runes := []rune(value)
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return value
}

func migrateChatSessions(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS ai_chat_sessions (
 id TEXT PRIMARY KEY, document_id TEXT NOT NULL REFERENCES documents(id),
 title TEXT NOT NULL, custom_title INTEGER NOT NULL DEFAULT 0,
 created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
 preview TEXT NOT NULL DEFAULT '', is_default INTEGER NOT NULL DEFAULT 0,
 archived INTEGER NOT NULL DEFAULT 0, version INTEGER NOT NULL DEFAULT 1
);
CREATE UNIQUE INDEX IF NOT EXISTS ai_chat_default_session ON ai_chat_sessions(document_id) WHERE is_default=1;
CREATE INDEX IF NOT EXISTS ai_chat_session_list ON ai_chat_sessions(document_id,updated_at,id);
CREATE TABLE IF NOT EXISTS ai_chat_attachments (
 id TEXT PRIMARY KEY, document_id TEXT NOT NULL REFERENCES documents(id),
 session_id TEXT NOT NULL REFERENCES ai_chat_sessions(id), name TEXT NOT NULL,
 mime TEXT NOT NULL, size INTEGER NOT NULL, content BLOB NOT NULL, created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS ai_chat_attachment_session ON ai_chat_attachments(session_id);
CREATE TABLE IF NOT EXISTS ai_chat_attachment_texts (
 attachment_id TEXT PRIMARY KEY REFERENCES ai_chat_attachments(id) ON DELETE CASCADE,
 content TEXT NOT NULL, entries INTEGER NOT NULL DEFAULT 0, texts INTEGER NOT NULL DEFAULT 0
);`)
	if err != nil {
		return err
	}
	rows, err := db.Query("PRAGMA table_info(ai_chat_turns)")
	if err != nil {
		return err
	}
	hasColumn := false
	for rows.Next() {
		var index, notNull, primary int
		var name, kind string
		var defaultValue any
		if err := rows.Scan(&index, &name, &kind, &notNull, &defaultValue, &primary); err != nil {
			rows.Close()
			return err
		}
		if name == "session_id" {
			hasColumn = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !hasColumn {
		if _, err = tx.Exec("ALTER TABLE ai_chat_turns ADD COLUMN session_id TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	rows, err = tx.Query("SELECT document_id,MIN(created_at),MAX(created_at) FROM ai_chat_turns WHERE session_id='' GROUP BY document_id")
	if err != nil {
		return err
	}
	type legacy struct {
		id          string
		first, last int64
	}
	items := []legacy{}
	for rows.Next() {
		var item legacy
		if err := rows.Scan(&item.id, &item.first, &item.last); err != nil {
			rows.Close()
			return err
		}
		items = append(items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, item := range items {
		var firstJSON, lastJSON string
		if err = tx.QueryRow("SELECT metadata FROM ai_chat_turns WHERE document_id=? AND session_id='' ORDER BY created_at,id LIMIT 1", item.id).Scan(&firstJSON); err != nil {
			return err
		}
		if err = tx.QueryRow("SELECT metadata FROM ai_chat_turns WHERE document_id=? AND session_id='' ORDER BY created_at DESC,id DESC LIMIT 1", item.id).Scan(&lastJSON); err != nil {
			return err
		}
		var first, last ChatTurn
		if err = json.Unmarshal([]byte(firstJSON), &first); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(lastJSON), &last); err != nil {
			return err
		}
		title := chatSnippet(first.Question, 36)
		if title == "" {
			title = "历史会话"
		}
		id := defaultChatSessionID(item.id)
		if _, err = tx.Exec("INSERT OR IGNORE INTO ai_chat_sessions(id,document_id,title,created_at,updated_at,preview,is_default) VALUES(?,?,?,?,?,?,1)", id, item.id, title, item.first, item.last, chatSnippet(last.Question, 120)); err != nil {
			return err
		}
		if _, err = tx.Exec("UPDATE ai_chat_turns SET session_id=? WHERE document_id=? AND session_id=''", id, item.id); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("CREATE INDEX IF NOT EXISTS ai_chat_session_turns ON ai_chat_turns(session_id,created_at,id)"); err != nil {
		return err
	}
	if _, err = tx.Exec("CREATE INDEX IF NOT EXISTS ai_chat_session_updates ON ai_chat_turns(session_id,sequence)"); err != nil {
		return err
	}
	return tx.Commit()
}

const chatSessionSelect = `SELECT s.id,s.document_id,s.title,s.preview,s.created_at,s.updated_at,s.version,s.archived,s.is_default,
 (SELECT COUNT(*) FROM ai_chat_turns t WHERE t.session_id=s.id) FROM ai_chat_sessions s`

type sessionScanner interface{ Scan(...any) error }

func (s *Server) scanChatSession(row sessionScanner) (ChatSession, error) {
	var item ChatSession
	var docID string
	err := row.Scan(&item.ID, &docID, &item.Title, &item.Preview, &item.CreatedAt, &item.UpdatedAt, &item.Version, &item.Archived, &item.IsDefault, &item.TurnCount)
	if errors.Is(err, sql.ErrNoRows) {
		return item, fail(404, "会话不存在，请刷新历史列表")
	}
	if err != nil {
		return item, err
	}
	doc, err := s.document(docID)
	if err != nil {
		return item, err
	}
	item.DocumentPath = "cloud:" + docID
	item.DocumentName = doc.Name
	return item, nil
}
func (s *Server) chatSession(id string) (ChatSession, error) {
	return s.scanChatSession(s.db.QueryRow(chatSessionSelect+" WHERE s.id=?", id))
}
func (s *Server) ensureDefaultChatSession(docID string) (ChatSession, error) {
	id := defaultChatSessionID(docID)
	timestamp := now()
	_, err := s.db.Exec("INSERT OR IGNORE INTO ai_chat_sessions(id,document_id,title,created_at,updated_at,is_default) VALUES(?,?,?, ?,?,1)", id, docID, "新会话", timestamp, timestamp)
	if err != nil {
		return ChatSession{}, err
	}
	return s.chatSession(id)
}
func (s *Server) resolveChatSession(docID, id string) (ChatSession, error) {
	if id == "" {
		return s.ensureDefaultChatSession(docID)
	}
	item, err := s.chatSession(id)
	if err != nil {
		return item, err
	}
	if item.DocumentPath != "cloud:"+docID {
		return item, fail(400, "会话与当前文档不匹配")
	}
	return item, nil
}
func (s *Server) chatSessionBackup() ([]ChatSession, error) {
	rows, err := s.db.Query(chatSessionSelect + " ORDER BY s.created_at,s.id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []ChatSession{}
	for rows.Next() {
		item, err := s.scanChatSession(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
func (s *Server) serveChatSessions(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, err := s.chatSessionsAPI(w, r)
	if err != nil {
		code, message := 500, "会话历史暂时无法读取或保存，请稍后重试"
		var api apiError
		if errors.As(err, &api) {
			code, message = api.Code, api.Message
		}
		jsonResponse(w, code, Object{"error": message})
		return
	}
	jsonResponse(w, 200, value)
}
func (s *Server) chatSessionsAPI(w http.ResponseWriter, r *http.Request) (any, error) {
	const base = "/api/ai/sessions"
	if r.URL.Path == base && r.Method == "GET" {
		path := r.URL.Query().Get("path")
		var defaultSession ChatSession
		if path != "" {
			doc, err := s.document(path)
			if err != nil {
				return nil, err
			}
			path = "cloud:" + doc.ID
			defaultSession, err = s.ensureDefaultChatSession(doc.ID)
			if err != nil {
				return nil, err
			}
		}
		search := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("search")))
		if utf8.RuneCountInString(search) > 200 {
			return nil, fail(400, "搜索内容请保持在 200 字以内")
		}
		archived := r.URL.Query().Get("archived") == "1"
		items, err := s.chatSessionBackup()
		if err != nil {
			return nil, err
		}
		// Lists are metadata only; the large answer bodies stay in the paged turn API.
		filtered := []ChatSession{}
		for _, item := range items {
			if path != "" && item.DocumentPath != path || item.Archived != archived {
				continue
			}
			if search != "" && !strings.Contains(strings.ToLower(item.Title+"\n"+item.Preview+"\n"+item.DocumentName), search) {
				var found int
				err := s.db.QueryRow(`SELECT 1 FROM ai_chat_turns WHERE session_id=? AND (instr(lower(json_extract(metadata,'$.question')),?)>0 OR instr(lower(json_extract(metadata,'$.answer')),?)>0 OR instr(lower(json_extract(metadata,'$.context.commentCitation.text')),?)>0) LIMIT 1`, item.ID, search, search, search).Scan(&found)
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				if err != nil {
					return nil, err
				}
			}
			filtered = append(filtered, item)
		}
		slicesSortSessions(filtered)
		start := 0
		if before := r.URL.Query().Get("before"); before != "" {
			start = -1
			for i, item := range filtered {
				if item.ID == before {
					start = i + 1
					break
				}
			}
			if start < 0 {
				return nil, fail(409, "会话列表已更新，请刷新后重新加载")
			}
		}
		end := min(start+50, len(filtered))
		return Object{"sessions": filtered[start:end], "hasMore": end < len(filtered), "defaultSession": defaultSession}, nil
	}
	if r.URL.Path == base && r.Method == "POST" {
		var input struct {
			Path string `json:"path"`
		}
		if err := decodeBody(w, r, &input); err != nil {
			return nil, err
		}
		doc, err := s.document(input.Path)
		if err != nil {
			return nil, err
		}
		id, timestamp := randomToken(16), now()
		if _, err = s.db.Exec("INSERT INTO ai_chat_sessions(id,document_id,title,created_at,updated_at) VALUES(?,?,?,?,?)", id, doc.ID, "新会话", timestamp, timestamp); err != nil {
			return nil, err
		}
		return s.chatSession(id)
	}
	id := strings.TrimPrefix(r.URL.Path, base+"/")
	if !hexLength(id, 16) {
		return nil, fail(404, "会话不存在")
	}
	item, err := s.chatSession(id)
	if err != nil {
		return nil, err
	}
	if r.Method == "GET" {
		return item, nil
	}
	if r.Method != "PATCH" {
		return nil, fail(405, "请求方法不支持")
	}
	var input struct {
		Version  int64   `json:"version"`
		Title    *string `json:"title"`
		Archived *bool   `json:"archived"`
	}
	if err := decodeBody(w, r, &input); err != nil {
		return nil, err
	}
	if input.Version != item.Version {
		return nil, fail(409, "会话已在另一端更新，请刷新后检查再保存")
	}
	if input.Title == nil && input.Archived == nil {
		return nil, fail(400, "请选择需要修改的会话信息")
	}
	var custom bool
	if err := s.db.QueryRow("SELECT custom_title FROM ai_chat_sessions WHERE id=?", id).Scan(&custom); err != nil {
		return nil, err
	}
	if input.Title != nil {
		title := strings.TrimSpace(*input.Title)
		if title == "" || utf8.RuneCountInString(title) > 80 || strings.ContainsAny(title, "\r\n") {
			return nil, fail(400, "会话名称需为 1 至 80 字的单行文字")
		}
		item.Title = title
		custom = true
	}
	if input.Archived != nil {
		item.Archived = *input.Archived
	}
	result, err := s.db.Exec("UPDATE ai_chat_sessions SET title=?,custom_title=?,archived=?,updated_at=?,version=version+1 WHERE id=? AND version=?", item.Title, custom, item.Archived, now(), id, input.Version)
	if err != nil {
		return nil, err
	}
	if count, _ := result.RowsAffected(); count != 1 {
		return nil, fail(409, "会话已更新，请刷新后重试")
	}
	return s.chatSession(id)
}

func slicesSortSessions(items []ChatSession) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].UpdatedAt == items[j].UpdatedAt {
			return items[i].ID > items[j].ID
		}
		return items[i].UpdatedAt > items[j].UpdatedAt
	})
}

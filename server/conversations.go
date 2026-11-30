package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

type ChatAnchor struct {
	AIAnchor
	Start int `json:"start"`
}
type ChatContext struct {
	Path            string           `json:"path"`
	Version         string           `json:"version"`
	Title           string           `json:"title"`
	Anchor          ChatAnchor       `json:"anchor"`
	Scope           string           `json:"scope"`
	CommentCitation *CommentCitation `json:"commentCitation,omitempty"`
}
type ChatUsage struct {
	InputTokens     int `json:"inputTokens"`
	CachedTokens    int `json:"cachedTokens"`
	OutputTokens    int `json:"outputTokens,omitempty"`
	TotalTokens     int `json:"totalTokens,omitempty"`
	ReasoningTokens int `json:"reasoningTokens,omitempty"`
}
type ChatTurn struct {
	MCPIDs       []string         `json:"mcpIds,omitempty"`
	TraceID      string           `json:"traceId,omitempty"`
	ContextUsage *ContextUsage    `json:"contextUsage,omitempty"`
	ID           string           `json:"id"`
	Context      ChatContext      `json:"context"`
	Question     string           `json:"question"`
	Answer       string           `json:"answer"`
	Reasoning    string           `json:"reasoning,omitempty"`
	Model        string           `json:"model"`
	SkillIDs     []string         `json:"skillIds"`
	Status       string           `json:"status"`
	CreatedAt    int64            `json:"createdAt"`
	SessionID    string           `json:"sessionId,omitempty"`
	Attachments  []ChatAttachment `json:"attachments,omitempty"`
	Usage        *ChatUsage       `json:"usage,omitempty"`
}

func (s *Server) chatTurns(documentID, before string) ([]ChatTurn, bool, error) {
	session, err := s.resolveChatSession(documentID, "")
	if err != nil {
		return nil, false, err
	}
	return s.sessionTurns(documentID, session.ID, before)
}
func (s *Server) sessionTurns(documentID, sessionID, before string) ([]ChatTurn, bool, error) {
	query := "SELECT metadata FROM ai_chat_turns WHERE document_id=? AND session_id=?"
	args := []any{documentID, sessionID}
	if before != "" {
		var timestamp int64
		err := s.db.QueryRow("SELECT created_at FROM ai_chat_turns WHERE id=? AND document_id=? AND session_id=?", before, documentID, sessionID).Scan(&timestamp)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, fail(400, "对话记录的分页位置无效，请刷新后重试")
		}
		if err != nil {
			return nil, false, err
		}
		query += " AND (created_at < ? OR (created_at = ? AND id < ?))"
		args = append(args, timestamp, timestamp, before)
	}
	query += " ORDER BY created_at DESC, id DESC LIMIT 101"
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	turns := []ChatTurn{}
	for rows.Next() {
		var metadata string
		if err := rows.Scan(&metadata); err != nil {
			return nil, false, err
		}
		var turn ChatTurn
		if err := json.Unmarshal([]byte(metadata), &turn); err != nil {
			return nil, false, err
		}
		turn.SessionID = sessionID
		turns = append(turns, turn)
	}
	more := len(turns) > 100
	if more {
		turns = turns[:100]
	}
	slices.Reverse(turns)
	return turns, more, rows.Err()
}

func (s *Server) serveConversations(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, err := s.conversationsAPI(w, r)
	if err != nil {
		code, message := 500, "对话暂时无法同步，请稍后重试"
		var api apiError
		if errors.As(err, &api) {
			code, message = api.Code, api.Message
		}
		jsonResponse(w, code, Object{"error": message})
		return
	}
	jsonResponse(w, 200, value)
}

func (s *Server) chatBackup() ([]json.RawMessage, error) {
	rows, err := s.db.Query("SELECT metadata,session_id FROM ai_chat_turns ORDER BY created_at,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []json.RawMessage{}
	for rows.Next() {
		var metadata, sessionID string
		if err := rows.Scan(&metadata, &sessionID); err != nil {
			return nil, err
		}
		var turn ChatTurn
		if err := json.Unmarshal([]byte(metadata), &turn); err != nil {
			return nil, err
		}
		turn.SessionID = sessionID
		value, err := json.Marshal(turn)
		if err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, rows.Err()
}

func (s *Server) conversationsAPI(w http.ResponseWriter, r *http.Request) (any, error) {
	if r.URL.Path != "/api/ai/conversations" {
		if r.Method != "GET" {
			return nil, fail(405, "请求方法不支持")
		}
		id := strings.TrimPrefix(r.URL.Path, "/api/ai/conversations/")
		if !hexLength(strings.ReplaceAll(id, "-", ""), 16) {
			return nil, fail(404, "问答记录不存在")
		}
		var metadata, sessionID string
		err := s.db.QueryRow("SELECT metadata,session_id FROM ai_chat_turns WHERE id=?", id).Scan(&metadata, &sessionID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fail(404, "问答记录不存在")
		}
		if err != nil {
			return nil, err
		}
		var turn ChatTurn
		if err = json.Unmarshal([]byte(metadata), &turn); err != nil {
			return nil, err
		}
		turn.SessionID = sessionID
		return turn, nil
	}
	if r.Method == "GET" {
		doc, err := s.document(r.URL.Query().Get("path"))
		if err != nil {
			return nil, err
		}
		session, err := s.resolveChatSession(doc.ID, r.URL.Query().Get("sessionId"))
		if err != nil {
			return nil, err
		}
		if value := r.URL.Query().Get("after"); value != "" {
			after, err := strconv.ParseInt(value, 10, 64)
			if err != nil || after < 0 || r.URL.Query().Get("before") != "" {
				return nil, fail(400, "对话同步位置无效")
			}
			rows, err := s.db.Query("SELECT metadata,sequence FROM ai_chat_turns WHERE document_id=? AND session_id=? AND sequence>? ORDER BY sequence LIMIT 100", doc.ID, session.ID, after)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			turns := []ChatTurn{}
			for rows.Next() {
				var metadata string
				if err := rows.Scan(&metadata, &after); err != nil {
					return nil, err
				}
				var turn ChatTurn
				if err := json.Unmarshal([]byte(metadata), &turn); err != nil {
					return nil, err
				}
				turn.SessionID = session.ID
				turns = append(turns, turn)
			}
			return Object{"turns": turns, "sequence": after, "hasMore": false, "session": session}, rows.Err()
		}
		turns, more, err := s.sessionTurns(doc.ID, session.ID, r.URL.Query().Get("before"))
		if err != nil {
			return nil, err
		}
		var sequence int64
		err = s.db.QueryRow("SELECT COALESCE(MAX(sequence),0) FROM ai_chat_turns WHERE document_id=? AND session_id=?", doc.ID, session.ID).Scan(&sequence)
		return Object{"turns": turns, "hasMore": more, "sequence": sequence, "session": session}, err
	}
	if r.Method != "POST" {
		return nil, fail(405, "请求方法不支持")
	}
	var input struct {
		Path string   `json:"path"`
		Turn ChatTurn `json:"turn"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	if err := decoder.Decode(&input); err != nil {
		return nil, fail(400, "对话内容无效或过长")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return nil, fail(400, "对话格式无效")
	}
	doc, err := s.document(input.Path)
	if err != nil {
		return nil, err
	}
	turn := input.Turn
	if !hexLength(strings.ReplaceAll(turn.ID, "-", ""), 16) || turn.Context.Path != "cloud:"+doc.ID || !hexLength(turn.Context.Version, 32) || turn.CreatedAt <= 0 || turn.CreatedAt > 1<<53 {
		return nil, fail(400, "对话标识或文档信息无效")
	}
	if turn.Status != "done" && turn.Status != "stopped" && turn.Status != "error" || !validAIScope(turn.Context.Scope) {
		return nil, fail(400, "只能同步已完成或已停止的对话")
	}
	if strings.TrimSpace(turn.Question) == "" || len(turn.Question) > 12000 || len(turn.Answer) > 128000 || len(turn.Reasoning) > 160000 || len(turn.Model) > 100 || len(turn.SkillIDs) > 8 || len(turn.Context.Anchor.Quote) > 24000 || len(turn.Context.Anchor.Prefix) > 2000 || len(turn.Context.Anchor.Suffix) > 2000 || turn.Context.Anchor.Start < 0 {
		return nil, fail(413, "对话内容过长，请复制保存回答后缩小提问范围")
	}
	if len(turn.TraceID) > 160 {
		return nil, fail(400, "调用链标识无效")
	}
	if turn.ContextUsage != nil && (turn.ContextUsage.Window < 0 || turn.ContextUsage.InputTokens < 0 || turn.ContextUsage.InputTokens > 1<<40) {
		return nil, fail(400, "上下文用量无效")
	}
	if turn.Usage != nil {
		values := []int{turn.Usage.InputTokens, turn.Usage.CachedTokens, turn.Usage.OutputTokens, turn.Usage.TotalTokens, turn.Usage.ReasoningTokens}
		for _, value := range values {
			if value < 0 || value > 1<<40 {
				return nil, fail(400, "Token 用量信息无效")
			}
		}
	}
	for _, id := range turn.SkillIDs {
		if len(id) > 80 {
			return nil, fail(400, "Skill 标识无效")
		}
	}
	if _, err := s.readBlob(doc.ID, "content", turn.Context.Version); err != nil {
		return nil, fail(409, "对话引用的文档版本不存在")
	}
	turn.Context.Title = doc.Name
	session, err := s.resolveChatSession(doc.ID, turn.SessionID)
	if err != nil {
		return nil, err
	}
	turn.SessionID = session.ID
	if turn.Context.CommentCitation != nil {
		c := turn.Context.CommentCitation
		if len(c.ThreadID) > 160 || len(c.MessageID) > 160 || len(c.Author) > 200 || len(c.Text) > 64000 {
			return nil, fail(413, "旁注引用过长")
		}
	}
	ids := []string{}
	for _, file := range turn.Attachments {
		ids = append(ids, file.ID)
	}
	files, err := s.chatAttachmentSet(ids, doc.ID, session.ID)
	if err != nil {
		return nil, err
	}
	if len(files) > 0 {
		turn.Attachments = []ChatAttachment{}
		for _, file := range files {
			turn.Attachments = append(turn.Attachments, file.ChatAttachment)
		}
	}
	storedTurn := turn
	storedTurn.SessionID = ""
	metadata, err := json.Marshal(storedTurn)
	if err != nil {
		return nil, err
	}
	var stored []byte
	var storedSession string
	err = s.db.QueryRow("SELECT metadata,session_id FROM ai_chat_turns WHERE id=?", turn.ID).Scan(&stored, &storedSession)
	if err == nil {
		if storedSession != session.ID || !bytes.Equal(stored, metadata) {
			return nil, fail(409, "这条对话已存在不同内容，当前草稿已保留")
		}
		return turn, nil // Retry after a lost response is idempotent.
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO ai_chat_turns(id,document_id,created_at,metadata,session_id) VALUES (?,?,?,?,?)", turn.ID, doc.ID, turn.CreatedAt, string(metadata), session.ID); err != nil {
		return nil, err
	}
	var firstMetadata string
	if err = tx.QueryRow("SELECT metadata FROM ai_chat_turns WHERE session_id=? ORDER BY created_at,id LIMIT 1", session.ID).Scan(&firstMetadata); err != nil {
		return nil, err
	}
	var first ChatTurn
	if err = json.Unmarshal([]byte(firstMetadata), &first); err != nil {
		return nil, err
	}
	title := chatSnippet(first.Question, 36)
	if _, err = tx.Exec("UPDATE ai_chat_sessions SET title=CASE WHEN custom_title=0 THEN ? ELSE title END,version=version+CASE WHEN custom_title=0 AND title!=? THEN 1 ELSE 0 END,preview=?,updated_at=MAX(updated_at,?) WHERE id=?", title, title, chatSnippet(turn.Question, 120), now(), session.ID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return turn, nil
}

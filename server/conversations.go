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
	Path    string     `json:"path"`
	Version string     `json:"version"`
	Title   string     `json:"title"`
	Anchor  ChatAnchor `json:"anchor"`
	Scope   string     `json:"scope"`
}
type ChatTurn struct {
	ID        string      `json:"id"`
	Context   ChatContext `json:"context"`
	Question  string      `json:"question"`
	Answer    string      `json:"answer"`
	Model     string      `json:"model"`
	SkillIDs  []string    `json:"skillIds"`
	Status    string      `json:"status"`
	CreatedAt int64       `json:"createdAt"`
}

func (s *Server) chatTurns(documentID, before string) ([]ChatTurn, bool, error) {
	query := "SELECT metadata FROM ai_chat_turns WHERE document_id=?"
	args := []any{documentID}
	if before != "" {
		var timestamp int64
		err := s.db.QueryRow("SELECT created_at FROM ai_chat_turns WHERE id=? AND document_id=?", before, documentID).Scan(&timestamp)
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
	rows, err := s.db.Query("SELECT metadata FROM ai_chat_turns ORDER BY created_at,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []json.RawMessage{}
	for rows.Next() {
		var metadata string
		if err := rows.Scan(&metadata); err != nil {
			return nil, err
		}
		result = append(result, json.RawMessage(metadata))
	}
	return result, rows.Err()
}

func (s *Server) conversationsAPI(w http.ResponseWriter, r *http.Request) (any, error) {
	if r.Method == "GET" {
		doc, err := s.document(r.URL.Query().Get("path"))
		if err != nil {
			return nil, err
		}
		if value := r.URL.Query().Get("after"); value != "" {
			after, err := strconv.ParseInt(value, 10, 64)
			if err != nil || after < 0 || r.URL.Query().Get("before") != "" {
				return nil, fail(400, "对话同步位置无效")
			}
			rows, err := s.db.Query("SELECT metadata,sequence FROM ai_chat_turns WHERE document_id=? AND sequence>? ORDER BY sequence LIMIT 100", doc.ID, after)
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
				turns = append(turns, turn)
			}
			return Object{"turns": turns, "sequence": after, "hasMore": false}, rows.Err()
		}
		turns, more, err := s.chatTurns(doc.ID, r.URL.Query().Get("before"))
		if err != nil {
			return nil, err
		}
		var sequence int64
		err = s.db.QueryRow("SELECT COALESCE(MAX(sequence),0) FROM ai_chat_turns WHERE document_id=?", doc.ID).Scan(&sequence)
		return Object{"turns": turns, "hasMore": more, "sequence": sequence}, err
	}
	if r.Method != "POST" {
		return nil, fail(405, "请求方法不支持")
	}
	var input struct {
		Path string   `json:"path"`
		Turn ChatTurn `json:"turn"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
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
	if turn.Status != "done" && turn.Status != "stopped" && turn.Status != "error" || turn.Context.Scope != "selection" && turn.Context.Scope != "document" {
		return nil, fail(400, "只能同步已完成或已停止的对话")
	}
	if strings.TrimSpace(turn.Question) == "" || len(turn.Question) > 12000 || len(turn.Answer) > 128000 || len(turn.Model) > 100 || len(turn.SkillIDs) > 8 || len(turn.Context.Anchor.Quote) > 24000 || len(turn.Context.Anchor.Prefix) > 2000 || len(turn.Context.Anchor.Suffix) > 2000 || turn.Context.Anchor.Start < 0 {
		return nil, fail(413, "对话内容过长，请复制保存回答后缩小提问范围")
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
	metadata, err := json.Marshal(turn)
	if err != nil {
		return nil, err
	}
	var stored []byte
	err = s.db.QueryRow("SELECT metadata FROM ai_chat_turns WHERE id=?", turn.ID).Scan(&stored)
	if err == nil {
		if !bytes.Equal(stored, metadata) {
			return nil, fail(409, "这条对话已存在不同内容，当前草稿已保留")
		}
		return turn, nil // Retry after a lost response is idempotent.
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	_, err = s.db.Exec("INSERT INTO ai_chat_turns(id,document_id,created_at,metadata) VALUES (?,?,?,?)", turn.ID, doc.ID, turn.CreatedAt, string(metadata))
	return turn, err
}

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"
)

type AISkill struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Instructions string `json:"instructions"`
	Enabled      bool   `json:"enabled"`
	Version      string `json:"version"`
	ModifiedAt   int64  `json:"modifiedAt"`
}

func (s *Server) skills() ([]AISkill, error) {
	return s.skillsContext(context.Background())
}

func (s *Server) skillsContext(ctx context.Context) ([]AISkill, error) {
	if s.dora != nil {
		items, err := s.dora.AISkills(ctx, false)
		if err == nil {
			return items, nil
		}
	}
	return s.localSkills()
}

func (s *Server) localSkills() ([]AISkill, error) {
	rows, err := s.db.Query("SELECT metadata FROM ai_skills")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AISkill{}
	for rows.Next() {
		var metadata string
		if err := rows.Scan(&metadata); err != nil {
			return nil, err
		}
		var skill AISkill
		if err := json.Unmarshal([]byte(metadata), &skill); err != nil {
			return nil, err
		}
		items = append(items, skill)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].ModifiedAt == items[j].ModifiedAt {
			return items[i].ID < items[j].ID
		}
		return items[i].ModifiedAt > items[j].ModifiedAt
	})
	return items, rows.Err()
}

func (s *Server) skill(id string) (AISkill, error) {
	return s.skillContext(context.Background(), id)
}

func (s *Server) skillContext(ctx context.Context, id string) (AISkill, error) {
	if s.dora != nil {
		item, err := s.dora.GetSkill(ctx, id)
		if err == nil {
			return doraSkillToAI(item), nil
		}
	}
	var metadata string
	err := s.db.QueryRow("SELECT metadata FROM ai_skills WHERE id=?", id).Scan(&metadata)
	if errors.Is(err, sql.ErrNoRows) {
		return AISkill{}, fail(404, "Skill 已被删除，请刷新后重新选择")
	}
	if err != nil {
		return AISkill{}, err
	}
	var item AISkill
	err = json.Unmarshal([]byte(metadata), &item)
	return item, err
}

func (s *Server) skillInstructions(ctx context.Context, ids []string) (string, error) {
	if len(ids) > 8 {
		return "", fail(400, "每次最多使用 8 个 Skill")
	}
	var rules strings.Builder
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		item, err := s.skillContext(ctx, id)
		if err != nil {
			return "", err
		}
		rules.WriteString("\n\n## 用户配置的 Skill：" + item.Name + "\n" + item.Instructions)
		if rules.Len() > 64000 {
			return "", fail(400, "所选 Skill 的内容合计过长，请减少选择")
		}
	}
	return rules.String(), nil
}

func (s *Server) serveSkills(w http.ResponseWriter, r *http.Request) {
	if s.dora == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	value, err := s.skillsAPI(w, r)
	if err != nil {
		code := 500
		message := "无法读取或保存 Skill，请稍后重试"
		var api apiError
		if errors.As(err, &api) {
			code = api.Code
			message = api.Message
		}
		jsonResponse(w, code, Object{"error": message})
		return
	}
	jsonResponse(w, 200, value)
}

func (s *Server) skillsAPI(w http.ResponseWriter, r *http.Request) (any, error) {
	const base = "/api/ai/skills"
	id := strings.TrimPrefix(r.URL.Path, base+"/")
	collection := r.URL.Path == base
	if collection && r.Method == "GET" {
		items, err := s.skillsContext(r.Context())
		return Object{"skills": items}, err
	}
	if collection && r.Method != "POST" || !collection && r.Method != "PUT" && r.Method != "DELETE" {
		return nil, fail(405, "请求方法不支持")
	}
	if !collection && s.dora == nil && !hexLength(id, 16) {
		return nil, fail(404, "Skill 不存在")
	}
	var input AISkill
	if err := decodeBody(w, r, &input); err != nil {
		return nil, err
	}
	if r.Method != http.MethodDelete {
		input.Name = strings.TrimSpace(input.Name)
		input.Instructions = strings.TrimSpace(input.Instructions)
		if input.Name == "" || utf8.RuneCountInString(input.Name) > 80 || strings.ContainsAny(input.Name, "\r\n") {
			return nil, fail(400, "请填写 80 字以内的 Skill 名称")
		}
		if input.Instructions == "" || len(input.Instructions) > 32000 {
			return nil, fail(400, "Skill 规则不能为空，且不能超过 32 KB")
		}
	}
	if s.dora != nil {
		switch {
		case collection:
			return s.dora.CreateSkill(r.Context(), input)
		case r.Method == http.MethodPut:
			return s.dora.UpdateSkill(r.Context(), id, input)
		default:
			return Object{"ok": true}, s.dora.DeleteSkill(r.Context(), id, input.Version)
		}
	}
	if !collection {
		current, err := s.skill(id)
		if err != nil {
			return nil, err
		}
		if input.Version != current.Version {
			return nil, fail(409, "Skill 已在另一端修改，请刷新后检查再保存")
		}
		if r.Method == "DELETE" {
			_, err = s.db.Exec("DELETE FROM ai_skills WHERE id=?", id)
			return Object{"ok": true}, err
		}
	} else {
		var count int
		if err := s.db.QueryRow("SELECT COUNT(*) FROM ai_skills").Scan(&count); err != nil {
			return nil, err
		}
		if count >= 40 {
			return nil, fail(400, "最多保存 40 个 Skill，请先整理已有配置")
		}
		id = randomToken(16)
	}
	item := AISkill{ID: id, Name: input.Name, Instructions: input.Instructions, Enabled: input.Enabled, ModifiedAt: now()}
	fingerprint, err := json.Marshal(Object{"id": item.ID, "name": item.Name, "instructions": item.Instructions, "enabled": item.Enabled})
	if err != nil {
		return nil, err
	}
	item.Version = digest(fingerprint)
	metadata, err := json.Marshal(item)
	if err != nil {
		return nil, err
	}
	_, err = s.db.Exec("INSERT INTO ai_skills(id,metadata) VALUES (?,?) ON CONFLICT(id) DO UPDATE SET metadata=excluded.metadata", id, string(metadata))
	return item, err
}

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
)

func conversationMCPTools() []mcpTool {
	return []mcpTool{
		{Name: "list_ai_conversations", Description: "列出 AI 会话，返回 sessionId、所属文档、会话名称、时间和轮数；可按文档及关键词筛选。", InputSchema: Object{"type": "object", "additionalProperties": false, "properties": Object{"document_id": Object{"type": "string"}, "query": Object{"type": "string"}, "include_archived": Object{"type": "boolean"}}}},
		{Name: "get_ai_conversation", Description: "获取指定 AI 会话的全部原始内容，按时间返回每轮问题、完整回答、思考内容、引用、模型、状态和附件资源 URI；不受界面最近 100 轮分页或模型上下文摘要影响。附件二进制通过 resources/read 读取。", InputSchema: Object{"type": "object", "additionalProperties": false, "properties": Object{"session_id": Object{"type": "string", "description": "list_ai_conversations 返回的会话 ID"}}, "required": []string{"session_id"}}},
		{Name: "get_ai_turn_context", Description: "通过 DoraEval SDK 获取指定一轮对话实际提供给模型的 Context、工具调用及错误链路。旧记录未采集的字段不进行重建。", InputSchema: Object{"type": "object", "additionalProperties": false, "properties": Object{"session_id": Object{"type": "string"}, "turn_id": Object{"type": "string"}}, "required": []string{"session_id", "turn_id"}}},
	}
}
func mcpJSONResult(value Object) Object {
	data, _ := json.Marshal(value)
	return Object{"content": []any{Object{"type": "text", "text": string(data)}}, "structuredContent": value}
}
func (s *Server) mcpListConversations(args Object) (any, *mcpError) {
	sessions, err := s.chatSessionBackup()
	if err != nil {
		return mcpToolFailure("会话列表读取失败"), nil
	}
	docID, _ := args["document_id"].(string)
	docID = strings.TrimPrefix(docID, "cloud:")
	query, _ := args["query"].(string)
	query = strings.ToLower(strings.TrimSpace(query))
	archived, _ := args["include_archived"].(bool)
	result := []ChatSession{}
	for _, session := range sessions {
		if docID != "" && session.DocumentPath != "cloud:"+docID || !archived && session.Archived {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(session.Title+" "+session.DocumentName+" "+session.Preview), query) {
			continue
		}
		result = append(result, session)
	}
	slicesSortSessions(result)
	return mcpJSONResult(Object{"sessions": result, "total": len(result)}), nil
}
func (s *Server) mcpGetConversation(args Object) (any, *mcpError) {
	id, _ := args["session_id"].(string)
	if !hexLength(id, 16) {
		return mcpToolFailure("session_id 无效"), nil
	}
	session, err := s.chatSession(id)
	if err != nil {
		return mcpToolFailure("会话不存在"), nil
	}
	rows, err := s.db.Query("SELECT metadata FROM ai_chat_turns WHERE session_id=? ORDER BY created_at,id", id)
	if err != nil {
		return mcpToolFailure("会话内容读取失败"), nil
	}
	defer rows.Close()
	turns := []Object{}
	attachments := map[string]ChatAttachment{}
	for rows.Next() {
		var metadata string
		if rows.Scan(&metadata) != nil {
			return mcpToolFailure("会话内容读取失败"), nil
		}
		var turn ChatTurn
		if json.Unmarshal([]byte(metadata), &turn) != nil {
			return mcpToolFailure("会话记录格式无效"), nil
		}
		value := Object{}
		if json.Unmarshal([]byte(metadata), &value) != nil {
			return mcpToolFailure("会话记录格式无效"), nil
		}
		value["sessionId"] = id
		files := []Object{}
		for _, file := range turn.Attachments {
			attachments[file.ID] = file
			files = append(files, Object{"id": file.ID, "name": file.Name, "mime": file.MIME, "size": file.Size, "uri": "doraread://ai-attachments/" + file.ID})
		}
		value["attachments"] = files
		turns = append(turns, value)
	}
	if rows.Err() != nil {
		return mcpToolFailure("会话内容未完整读取，请重试"), nil
	}
	result := mcpJSONResult(Object{"session": session, "turns": turns, "turnCount": len(turns), "complete": true, "order": "oldest_first"})
	content := result["content"].([]any)
	for _, file := range attachments {
		content = append(content, Object{"type": "resource_link", "uri": "doraread://ai-attachments/" + file.ID, "name": file.Name, "mimeType": file.MIME})
	}
	result["content"] = content
	return result, nil
}
func (s *Server) mcpGetTurnContext(ctx context.Context, args Object) (any, *mcpError) {
	id, _ := args["session_id"].(string)
	turn, _ := args["turn_id"].(string)
	s.mu.Lock()
	session, err := s.chatSession(id)
	s.mu.Unlock()
	if err != nil {
		return mcpToolFailure("会话不存在"), nil
	}
	value, err := s.loadTurnContext(ctx, session.DocumentPath, id, turn)
	if err != nil {
		return mcpToolFailure(err.Error()), nil
	}
	return mcpJSONResult(value), nil
}
func (s *Server) mcpReadResource(params json.RawMessage) (any, *mcpError) {
	var input struct {
		URI string `json:"uri"`
	}
	if json.Unmarshal(params, &input) != nil {
		return nil, &mcpError{Code: -32602, Message: "资源参数无效"}
	}
	if strings.HasPrefix(input.URI, "doraread://pdf/") {
		id := strings.TrimPrefix(input.URI, "doraread://pdf/")
		if !hexLength(id, 16) {
			return nil, &mcpError{Code: -32602, Message: "PDF 资源 URI 无效"}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		doc, err := s.document(id)
		if err != nil || doc.PDF == nil {
			return nil, &mcpError{Code: -32002, Message: "PDF 原件不存在"}
		}
		data, err := s.readBlob(id, "asset", doc.PDF.SourceFile)
		if err != nil {
			return nil, &mcpError{Code: -32603, Message: "PDF 原件读取失败"}
		}
		return Object{"contents": []any{Object{"uri": input.URI, "mimeType": "application/pdf", "blob": base64.StdEncoding.EncodeToString(data)}}}, nil
	}
	const prefix = "doraread://ai-attachments/"
	id := strings.TrimPrefix(input.URI, prefix)
	if !strings.HasPrefix(input.URI, prefix) || !hexLength(id, 16) {
		return nil, &mcpError{Code: -32602, Message: "附件资源 URI 无效"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var name, mime string
	var data []byte
	err := s.db.QueryRow("SELECT name,mime,content FROM ai_chat_attachments WHERE id=?", id).Scan(&name, &mime, &data)
	if err != nil {
		return nil, &mcpError{Code: -32002, Message: "附件不存在"}
	}
	return Object{"contents": []any{Object{"uri": input.URI, "mimeType": mime, "blob": base64.StdEncoding.EncodeToString(data)}}}, nil
}

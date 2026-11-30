package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const mcpProtocolVersion = "2025-06-18"

var mcpKnownVersions = map[string]bool{
	"2024-11-05": true,
	"2025-03-26": true,
	"2025-06-18": true,
}

// mcpToken mints a long-lived bearer token for MCP clients. It reuses the
// account signing key so tokens remain valid across restarts and never touch
// the database or private configuration files.
func (s *Server) mcpToken() string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("mcp:%d:%s", time.Now().Add(365*24*time.Hour).Unix(), randomToken(24))))
	h := hmac.New(sha256.New, []byte(s.account.SigningKey))
	_, _ = h.Write([]byte(payload))
	return payload + "." + hex.EncodeToString(h.Sum(nil))
}

func (s *Server) validMCPToken(value string) bool {
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		return false
	}
	h := hmac.New(sha256.New, []byte(s.account.SigningKey))
	_, _ = h.Write([]byte(parts[0]))
	sig, err := hex.DecodeString(parts[1])
	if err != nil || !hmac.Equal(h.Sum(nil), sig) {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return false
	}
	fields := strings.SplitN(string(payload), ":", 3)
	if len(fields) != 3 || fields[0] != "mcp" {
		return false
	}
	exp, err := strconv.ParseInt(fields[1], 10, 64)
	return err == nil && time.Now().Unix() < exp
}

func (s *Server) mcpAuthenticated(r *http.Request) bool {
	if s.authenticated(r) {
		return true
	}
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		return s.validMCPToken(strings.TrimSpace(strings.TrimPrefix(auth, "Bearer ")))
	}
	return false
}

type mcpRequest struct {
	ctx     context.Context
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *mcpError       `json:"error,omitempty"`
}

type mcpTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema Object `json:"inputSchema"`
}

func mcpTools() []mcpTool {
	return append([]mcpTool{
		{
			Name:        "list_documents",
			Description: "列出 DoraRead 资料库中的全部文档，返回每篇的 id、path、名称、标题、版本、修改时间与只读状态。",
			InputSchema: Object{"type": "object", "properties": Object{}, "additionalProperties": false},
		},
		{
			Name:        "get_document",
			Description: "按 id 拉取 Markdown 正文或 PDF 提取文字。PDF 另提供原件资源 URI。id 来自 list_documents，可传纯 id，也可传带 cloud: 前缀的 path。",
			InputSchema: Object{
				"type": "object",
				"properties": Object{
					"id": Object{"type": "string", "description": "文档 id（可带 cloud: 前缀）"},
				},
				"required": []any{"id"},
			},
		},
		{
			Name:        "search_documents",
			Description: "在文档名称、标题与正文中搜索关键词（不区分大小写），返回匹配文档与命中片段。",
			InputSchema: Object{
				"type": "object",
				"properties": Object{
					"query": Object{"type": "string", "description": "搜索关键词"},
				},
				"required": []any{"query"},
			},
		},
	}, conversationMCPTools()...)
}

func mcpToolResult(text string) Object {
	return Object{"content": []any{Object{"type": "text", "text": text}}}
}

func mcpToolFailure(text string) Object {
	return Object{"content": []any{Object{"type": "text", "text": text}}, "isError": true}
}

func (s *Server) serveMCP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
	w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, OPTIONS")
		http.Error(w, "MCP endpoint accepts POST only", http.StatusMethodNotAllowed)
		return
	}
	if !s.mcpAuthenticated(r) {
		jsonResponse(w, http.StatusUnauthorized, mcpResponse{JSONRPC: "2.0", Error: &mcpError{Code: -32001, Message: "未授权：请登录 DoraRead 或提供有效的 Bearer Token"}})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "无法读取请求", http.StatusBadRequest)
		return
	}
	var req mcpRequest
	if err := json.Unmarshal(body, &req); err != nil || req.JSONRPC != "2.0" || req.Method == "" {
		jsonResponse(w, http.StatusBadRequest, mcpResponse{JSONRPC: "2.0", Error: &mcpError{Code: -32700, Message: "解析请求失败"}})
		return
	}
	if len(req.ID) == 0 || string(req.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	req.ctx = r.Context()
	resp := mcpResponse{JSONRPC: "2.0", ID: req.ID}
	if result, rpcErr := s.handleMCP(req); rpcErr != nil {
		resp.Error = rpcErr
	} else {
		resp.Result = result
	}
	jsonResponse(w, http.StatusOK, resp)
}

func (s *Server) handleMCP(req mcpRequest) (any, *mcpError) {
	switch req.Method {
	case "initialize":
		return s.mcpInitialize(req.Params), nil
	case "ping":
		return Object{}, nil
	case "resources/list":
		return Object{"resources": []any{}}, nil
	case "resources/templates/list":
		return Object{"resourceTemplates": []any{Object{"uriTemplate": "doraread://ai-attachments/{id}", "name": "AI 对话附件"}, Object{"uriTemplate": "doraread://pdf/{id}", "name": "PDF 原件"}}}, nil
	case "resources/read":
		return s.mcpReadResource(req.Params)
	case "tools/list":
		return Object{"tools": mcpTools()}, nil
	case "tools/call":
		return s.mcpCallTool(req.ctx, req.Params)
	default:
		return nil, &mcpError{Code: -32601, Message: "未知方法: " + req.Method}
	}
}

func (s *Server) mcpInitialize(params json.RawMessage) Object {
	version := mcpProtocolVersion
	var input struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(params, &input) == nil && mcpKnownVersions[input.ProtocolVersion] {
		version = input.ProtocolVersion
	}
	return Object{
		"protocolVersion": version,
		"capabilities":    Object{"tools": Object{"listChanged": false}, "resources": Object{"subscribe": false, "listChanged": false}},
		"serverInfo":      Object{"name": "DoraRead", "title": "DoraRead 资料库", "version": appVersion},
	}
}

func (s *Server) mcpCallTool(ctx context.Context, params json.RawMessage) (any, *mcpError) {
	var input struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if json.Unmarshal(params, &input) != nil || input.Name == "" {
		return nil, &mcpError{Code: -32602, Message: "无效的 tools/call 参数"}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if input.Name == "get_ai_turn_context" {
		return s.mcpGetTurnContext(ctx, input.Arguments)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch input.Name {
	case "list_ai_conversations":
		return s.mcpListConversations(input.Arguments)
	case "get_ai_conversation":
		return s.mcpGetConversation(input.Arguments)
	case "list_documents":
		docs := s.mcpListDocuments()
		text, _ := json.MarshalIndent(docs, "", "  ")
		return mcpToolResult(string(text)), nil
	case "get_document":
		return s.mcpGetDocument(input.Arguments)
	case "search_documents":
		return s.mcpSearchDocuments(input.Arguments)
	default:
		return nil, &mcpError{Code: -32602, Message: "未知工具: " + input.Name}
	}
}

func (s *Server) mcpListDocuments() []Object {
	docs := make([]Object, 0, len(s.library.Documents))
	for _, d := range s.library.Documents {
		docs = append(docs, Object{
			"id":         d.ID,
			"path":       "cloud:" + d.ID,
			"name":       d.Name,
			"title":      d.Title,
			"version":    d.Version,
			"modifiedAt": d.Modified,
			"readonly":   d.Readonly,
			"kind":       documentKind(d),
		})
	}
	sort.Slice(docs, func(i, j int) bool {
		left, _ := docs[i]["name"].(string)
		right, _ := docs[j]["name"].(string)
		return left < right
	})
	return docs
}

func (s *Server) mcpGetDocument(args map[string]any) (any, *mcpError) {
	id, _ := args["id"].(string)
	if id == "" {
		return mcpToolFailure("缺少 id 参数"), nil
	}
	d, err := s.document(id)
	if err != nil {
		return mcpToolFailure("文档不存在: " + id), nil
	}
	content, err := s.contents(d)
	if err != nil {
		return nil, &mcpError{Code: -32603, Message: "读取文档失败: " + err.Error()}
	}
	result := mcpToolResult(string(content))
	if d.PDF != nil {
		result["content"] = append(result["content"].([]any), Object{"type": "resource_link", "uri": "doraread://pdf/" + d.ID, "name": d.Name, "mimeType": "application/pdf"})
	}
	return result, nil
}

func documentKind(d *Document) string {
	if d.PDF != nil {
		return "pdf"
	}
	return "markdown"
}

func (s *Server) mcpSearchDocuments(args map[string]any) (any, *mcpError) {
	value, _ := args["query"].(string)
	query := strings.TrimSpace(strings.ToLower(value))
	if query == "" {
		return mcpToolFailure("缺少 query 参数"), nil
	}
	results := []Object{}
	for _, d := range s.library.Documents {
		content, err := s.contents(d)
		if err != nil {
			continue
		}
		hit := Object{"id": d.ID, "path": "cloud:" + d.ID, "name": d.Name, "title": d.Title}
		if strings.Contains(strings.ToLower(d.Name), query) || strings.Contains(strings.ToLower(d.Title), query) {
			hit["matchedIn"] = "name"
		}
		lowered := strings.ToLower(string(content))
		if index := strings.Index(lowered, query); index >= 0 {
			hit["matchedIn"] = "content"
			hit["snippet"] = searchSnippet(string(content), index, len(query))
		}
		if _, ok := hit["matchedIn"]; ok {
			results = append(results, hit)
		}
	}
	text, _ := json.MarshalIndent(results, "", "  ")
	return mcpToolResult(string(text)), nil
}

func searchSnippet(content string, index, queryLen int) string {
	if index > len(content) {
		index = len(content)
	}
	start := index - 80
	if start < 0 {
		start = 0
	}
	end := index + queryLen + 120
	if end > len(content) {
		end = len(content)
	}
	prefix, suffix := "", ""
	if start > 0 {
		prefix = "…"
	}
	if end < len(content) {
		suffix = "…"
	}
	return prefix + strings.ReplaceAll(content[start:end], "\n", " ") + suffix
}

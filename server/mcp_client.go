package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type MCPConnection struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	Transport  string `json:"transport"`
	Enabled    bool   `json:"enabled"`
	Default    bool   `json:"default"`
	Version    string `json:"version"`
	ModifiedAt int64  `json:"modifiedAt"`
}
type MCPToolDescription struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema any    `json:"inputSchema"`
}
type mcpStoredConnection struct {
	MCPConnection
	Headers   map[string]string
	Tools     []MCPToolDescription
	CheckedAt int64
}

func migrateMCPConnections(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS ai_mcp_servers(id TEXT PRIMARY KEY,metadata TEXT NOT NULL,secret TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS ai_mcp_registry_imports(id TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS ai_mcp_tool_catalog(server_id TEXT PRIMARY KEY,config_version TEXT NOT NULL,catalog TEXT NOT NULL,checked_at INTEGER NOT NULL);`)
	return err
}
func (s *Server) mcpCipher() (cipher.AEAD, error) {
	key := sha256.Sum256([]byte("doraread-mcp-headers-v1:" + s.account.SigningKey))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func (s *Server) sealMCPHeaders(headers map[string]string) (string, error) {
	aead, err := s.mcpCipher()
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(headers)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(aead.Seal(nonce, nonce, raw, nil)), nil
}
func (s *Server) openMCPHeaders(secret string) (map[string]string, error) {
	aead, err := s.mcpCipher()
	if err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(secret)
	if err != nil || len(raw) < aead.NonceSize() {
		return nil, errors.New("MCP 授权配置无法读取")
	}
	decoded, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], nil)
	if err != nil {
		return nil, err
	}
	result := map[string]string{}
	err = json.Unmarshal(decoded, &result)
	return result, err
}
func (s *Server) mcpConnection(id string) (mcpStoredConnection, error) {
	var raw, secret string
	var result mcpStoredConnection
	if !hexLength(id, 16) {
		return result, fail(400, "MCP 服务标识无效")
	}
	if err := s.db.QueryRow("SELECT metadata,secret FROM ai_mcp_servers WHERE id=?", id).Scan(&raw, &secret); err != nil {
		return result, fail(404, "MCP 服务不存在")
	}
	if err := json.Unmarshal([]byte(raw), &result.MCPConnection); err != nil {
		return result, err
	}
	headers, err := s.openMCPHeaders(secret)
	result.Headers = headers
	return result, err
}
func (s *Server) localMCPs() ([]mcpStoredConnection, error) {
	rows, err := s.db.Query("SELECT metadata,secret FROM ai_mcp_servers ORDER BY id")
	if err != nil {
		return nil, err
	}
	configs := []mcpStoredConnection{}
	for rows.Next() {
		var raw, secret string
		var item mcpStoredConnection
		if err = rows.Scan(&raw, &secret); err != nil {
			break
		}
		if err = json.Unmarshal([]byte(raw), &item.MCPConnection); err != nil {
			break
		}
		if item.Headers, err = s.openMCPHeaders(secret); err != nil {
			break
		}
		configs = append(configs, item)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return nil, err
	}
	for i := range configs {
		configs[i].Tools, configs[i].CheckedAt = s.cachedMCPTools(configs[i].MCPConnection)
	}
	return configs, nil
}

func mcpView(item mcpStoredConnection) Object {
	raw, _ := json.Marshal(item.MCPConnection)
	view := Object{}
	_ = json.Unmarshal(raw, &view)
	names := []string{}
	for name := range item.Headers {
		names = append(names, name)
	}
	sort.Strings(names)
	view["headerNames"], view["hasHeaders"] = names, len(names) > 0
	view["tools"], view["checkedAt"] = item.Tools, item.CheckedAt
	return view
}
func (s *Server) cachedMCPTools(config MCPConnection) ([]MCPToolDescription, int64) {
	var raw string
	var checked int64
	if s.db.QueryRow("SELECT catalog,checked_at FROM ai_mcp_tool_catalog WHERE server_id=? AND config_version=?", config.ID, config.Version).Scan(&raw, &checked) != nil {
		return []MCPToolDescription{}, 0
	}
	var tools []MCPToolDescription
	if json.Unmarshal([]byte(raw), &tools) != nil {
		return []MCPToolDescription{}, 0
	}
	return tools, checked
}

var headerName = regexp.MustCompile(`^[!#$%&'*+.^_` + "`" + `|~0-9A-Za-z-]+$`)

func validateMCPConnection(config *MCPConnection, headers map[string]string) error {
	config.Name = strings.TrimSpace(config.Name)
	config.URL = strings.TrimSpace(config.URL)
	if config.Name == "" || len([]rune(config.Name)) > 80 || strings.ContainsAny(config.Name, "\r\n") {
		return fail(400, "请填写 80 字以内的服务名称")
	}
	endpoint, err := url.Parse(config.URL)
	if err != nil || endpoint.Host == "" || endpoint.User != nil || endpoint.Fragment != "" || len(config.URL) > 4096 || endpoint.Scheme != "https" && endpoint.Scheme != "http" {
		return fail(400, "请填写有效的 HTTP 或 HTTPS MCP 地址")
	}
	if config.Transport == "" || config.Transport == "http" {
		config.Transport = "streamable-http"
	}
	if config.Transport != "streamable-http" && config.Transport != "sse" {
		return fail(400, "支持远程 Streamable HTTP 和 SSE；stdio 服务请先部署为远程端点")
	}
	if !config.Enabled {
		config.Default = false
	}
	if len(headers) > 20 {
		return fail(400, "授权头数量过多")
	}
	for name, value := range headers {
		if !headerName.MatchString(name) || len(name) > 100 || len(value) > 8192 || strings.ContainsAny(value, "\r\n") {
			return fail(400, "授权头名称或内容无效")
		}
		switch strings.ToLower(name) {
		case "host", "content-length", "connection", "transfer-encoding", "upgrade", "mcp-session-id", "mcp-protocol-version", "content-type", "accept", "origin":
			return fail(400, "不能覆盖 MCP 协议保留请求头")
		}
	}
	return nil
}
func (s *Server) serveMCPConnections(w http.ResponseWriter, r *http.Request) {
	tail := strings.TrimPrefix(r.URL.Path, "/api/ai/mcp")
	parts := strings.Split(strings.Trim(tail, "/"), "/")
	id := ""
	if len(parts) > 0 {
		id = parts[0]
	}
	if id != "" && len(parts) == 2 && parts[1] == "test" {
		if r.Method != "POST" {
			aiError(w, fail(405, "请求方法不支持"))
			return
		}
		config, err := s.resolveMCP(r.Context(), id)
		if err != nil {
			aiError(w, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		trace := s.startAITrace("DoraReadMCPConnectionTest", config.Name, "")
		if trace != nil && trace.trace != nil {
			w.Header().Set("X-DoraRead-Trace-ID", trace.trace.ID)
		}
		session, tools, err := s.connectMCP(ctx, config, trace)
		trace.finish(fmt.Sprintf("%d tools", len(tools)), err)
		if session != nil {
			defer session.Close()
		}
		if err != nil {
			aiError(w, fail(502, "MCP 连接或工具发现失败，请检查地址、网络与授权头"))
			return
		}
		jsonResponse(w, 200, Object{"tools": tools, "connected": true})
		return
	}
	if len(parts) > 1 {
		aiError(w, fail(404, "MCP 接口不存在"))
		return
	}
	if id == "" && r.Method == "GET" {
		configs, err := s.listMCPs(r.Context())
		items := make([]Object, 0, len(configs))
		for _, config := range configs {
			items = append(items, mcpView(config))
		}
		if err != nil {
			aiError(w, err)
			return
		}
		jsonResponse(w, 200, Object{"servers": items})
		return
	}
	var input struct {
		MCPConnection
		Headers *map[string]string `json:"headers"`
	}
	if r.Method != "POST" && r.Method != "PUT" && r.Method != "DELETE" {
		aiError(w, fail(405, "请求方法不支持"))
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&input); err != nil {
		aiError(w, fail(400, "MCP 配置无效或过长"))
		return
	}
	if s.dora != nil {
		view, err := s.changeHostedMCP(r.Context(), r.Method, id, input.MCPConnection, input.Headers)
		if err != nil {
			aiError(w, err)
			return
		}
		jsonResponse(w, 200, view)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	headers := map[string]string{}
	if id != "" {
		current, err := s.mcpConnection(id)
		if err != nil {
			aiError(w, err)
			return
		}
		if current.Version != input.Version {
			aiError(w, fail(409, "MCP 配置已被另一端修改，请刷新后再保存"))
			return
		}
		headers = current.Headers
	}
	if input.Headers != nil {
		headers = *input.Headers
	}
	if r.Method == "DELETE" {
		if id == "" {
			aiError(w, fail(400, "缺少服务标识"))
			return
		}
		if _, err := s.db.Exec("DELETE FROM ai_mcp_servers WHERE id=?", id); err != nil {
			aiError(w, err)
			return
		}
		_, _ = s.db.Exec("DELETE FROM ai_mcp_tool_catalog WHERE server_id=?", id)
		jsonResponse(w, 200, Object{"removed": true})
		return
	}
	if r.Method == "POST" && id != "" || r.Method == "PUT" && id == "" {
		aiError(w, fail(405, "请求方法不支持"))
		return
	}
	config := input.MCPConnection
	if id == "" {
		var count int
		_ = s.db.QueryRow("SELECT COUNT(*) FROM ai_mcp_servers").Scan(&count)
		if count >= 20 {
			aiError(w, fail(400, "最多配置 20 个 MCP 服务"))
			return
		}
		id = randomToken(16)
	}
	config.ID = id
	config.ModifiedAt = now()
	if err := validateMCPConnection(&config, headers); err != nil {
		aiError(w, err)
		return
	}
	config.Version = ""
	version, _ := json.Marshal(Object{"config": config, "headers": headers})
	config.Version = digest(version)
	metadata, _ := json.Marshal(config)
	secret, err := s.sealMCPHeaders(headers)
	if err != nil {
		aiError(w, err)
		return
	}
	if _, err = s.db.Exec("INSERT INTO ai_mcp_servers(id,metadata,secret) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET metadata=excluded.metadata,secret=excluded.secret", id, string(metadata), secret); err != nil {
		aiError(w, err)
		return
	}
	view := Object{}
	_ = json.Unmarshal(metadata, &view)
	view["hasHeaders"] = len(headers) > 0
	jsonResponse(w, 200, view)
}

type mcpHeaderTransport struct {
	base     http.RoundTripper
	headers  map[string]string
	failures *mcpHTTPFailures
}

type mcpHTTPFailures struct {
	mu       sync.Mutex
	events   []Object
	cancelWG sync.WaitGroup
}

func (f *mcpHTTPFailures) take() []Object {
	f.mu.Lock()
	defer f.mu.Unlock()
	events := f.events
	f.events = nil
	return events
}
func (f *mcpHTTPFailures) add(event Object) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, event)
}

type mcpCallError struct {
	cause  error
	events []Object
}

func (e *mcpCallError) Error() string    { return "MCP 服务请求失败" }
func (e *mcpCallError) Unwrap() error    { return e.cause }
func (e *mcpCallError) Diagnostics() any { return Object{"http": e.events, "cause": e.cause.Error()} }
func mcpOperationError(err error, failures *mcpHTTPFailures) error {
	if err == nil {
		return nil
	}
	return &mcpCallError{cause: err, events: failures.take()}
}

type mcpReplayBody struct {
	io.Reader
	io.Closer
}

type mcpCancelBody struct {
	io.ReadCloser
	stop func()
}

func (b *mcpCancelBody) Close() error { err := b.ReadCloser.Close(); b.stop(); return err }

// The SDK retires calls eagerly and sends cancellation asynchronously. Keep
// the session alive until a bounded legacy cancellation has actually been sent.
func (t *mcpHeaderTransport) watchCancellation(request *http.Request) func() {
	if request.GetBody == nil || request.Header.Get("Mcp-Session-Id") == "" {
		return func() {}
	}
	body, err := request.GetBody()
	if err != nil {
		return func() {}
	}
	raw, _ := io.ReadAll(io.LimitReader(body, 1<<20))
	body.Close()
	var rpc struct {
		Method string          `json:"method"`
		ID     json.RawMessage `json:"id"`
	}
	if json.Unmarshal(raw, &rpc) != nil || rpc.Method != "tools/call" || len(rpc.ID) == 0 {
		return func() {}
	}
	t.failures.cancelWG.Add(1)
	deliver := func() {
		defer t.failures.cancelWG.Done()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(request.Context()), 2*time.Second)
		defer cancel()
		payload, _ := json.Marshal(Object{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": Object{"requestId": rpc.ID, "reason": "Request canceled"}})
		notice := request.Clone(ctx)
		notice.Body = io.NopCloser(bytes.NewReader(payload))
		notice.GetBody = nil
		notice.ContentLength = int64(len(payload))
		if response, err := t.base.RoundTrip(notice); err == nil {
			response.Body.Close()
		}
	}
	stop := context.AfterFunc(request.Context(), deliver)
	var once sync.Once
	return func() {
		once.Do(func() {
			if stop() {
				if request.Context().Err() != nil {
					deliver()
				} else {
					t.failures.cancelWG.Done()
				}
			}
		})
	}
}

func (t *mcpHeaderTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	copy := request.Clone(request.Context())
	copy.Header = request.Header.Clone()
	for name, value := range t.headers {
		copy.Header.Set(name, value)
	}
	stop := t.watchCancellation(copy)
	response, err := t.base.RoundTrip(copy)
	if err != nil {
		stop()
	} else {
		response.Body = &mcpCancelBody{ReadCloser: response.Body, stop: stop}
	}
	if err != nil || response.StatusCode >= 300 {
		endpoint := *request.URL
		endpoint.RawQuery = ""
		event := Object{"method": request.Method, "endpoint": endpoint.String()}
		if request.GetBody != nil {
			body, bodyErr := request.GetBody()
			if bodyErr == nil {
				raw, _ := io.ReadAll(io.LimitReader(body, 1<<20))
				body.Close()
				var value any
				if json.Unmarshal(raw, &value) != nil {
					value = string(raw)
				}
				event["request"] = value
			}
		}
		if err != nil {
			event["error"] = err.Error()
		} else {
			event["status"] = response.StatusCode
			event["requestId"] = response.Header.Get("X-Request-ID")
			raw, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
			var value any
			if json.Unmarshal(raw, &value) != nil {
				value = string(raw)
			}
			event["response"] = value
			event["possiblyTruncated"] = len(raw) == 1<<20
			response.Body = &mcpReplayBody{Reader: io.MultiReader(bytes.NewReader(raw), response.Body), Closer: response.Body}
		}
		t.failures.add(event)
	}
	return response, err
}
func mcpHTTPClient(headers map[string]string, failures *mcpHTTPFailures) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Connect to the validated endpoint directly, including DNS resolution in
	// DialContext. An environment proxy would resolve it outside that validation.
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = 15 * time.Second
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		var lastError error
		for _, ip := range ips {
			if ip.IP.IsLinkLocalUnicast() || ip.IP.IsLinkLocalMulticast() || ip.IP.IsMulticast() || ip.IP.IsUnspecified() {
				continue
			}
			connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
			if err == nil {
				return connection, nil
			}
			lastError = err
		}
		if lastError != nil {
			return nil, lastError
		}
		return nil, errors.New("MCP 地址不能指向链路本地或元数据服务")
	}
	return &http.Client{Transport: &mcpHeaderTransport{base: transport, headers: headers, failures: failures}, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("MCP 服务不能跨地址重定向") }}
}
func (s *Server) connectMCP(ctx context.Context, config mcpStoredConnection, trace *aiTrace, collectors ...*mcpHTTPFailures) (*mcpsdk.ClientSession, []MCPToolDescription, error) {
	span := trace.startSpan("TOOL", "connect MCP: "+config.Name, config.ID)
	failures := &mcpHTTPFailures{}
	if len(collectors) > 0 {
		failures = collectors[0]
	}
	if span != nil && span.span != nil {
		endpoint, _ := url.Parse(config.URL)
		if endpoint != nil {
			endpoint.RawQuery = ""
		}
		span.span.SetRequest(Object{"serverId": config.ID, "name": config.Name, "transport": config.Transport, "endpoint": fmt.Sprint(endpoint)})
	}
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "DoraRead", Version: appVersion}, nil)
	httpClient := mcpHTTPClient(config.Headers, failures)
	var transport mcpsdk.Transport
	if config.Transport == "sse" {
		transport = &mcpsdk.SSEClientTransport{Endpoint: config.URL, HTTPClient: httpClient}
	} else {
		transport = &mcpsdk.StreamableClientTransport{Endpoint: config.URL, HTTPClient: httpClient, DisableStandaloneSSE: true, MaxRetries: 1, MaxEventSize: 8 << 20}
	}
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		err = mcpOperationError(err, failures)
		span.End("", err)
		return nil, nil, err
	}
	tools := []MCPToolDescription{}
	cursor := ""
	for {
		result, err := session.ListTools(ctx, &mcpsdk.ListToolsParams{Cursor: cursor})
		if err != nil {
			err = mcpOperationError(err, failures)
			span.End("", err)
			session.Close()
			return nil, nil, err
		}
		for _, tool := range result.Tools {
			schema, _ := json.Marshal(tool.InputSchema)
			if len(schema) > 32<<10 || len(tool.Name) > 200 || len(tool.Description) > 12000 {
				continue
			}
			tools = append(tools, MCPToolDescription{Name: tool.Name, Description: tool.Description, InputSchema: tool.InputSchema})
			if len(tools) > 100 {
				span.End("", errors.New("MCP 工具目录过大"))
				session.Close()
				return nil, nil, fail(413, "单个 MCP 服务最多使用 100 个工具")
			}
		}
		cursor = result.NextCursor
		if cursor == "" {
			break
		}
	}
	raw, _ := json.Marshal(tools)
	if span != nil && span.span != nil {
		span.span.SetResponse(Object{"tools": tools})
		for _, event := range failures.take() {
			span.span.AddEvent("MCP HTTP diagnostic", event)
		}
	}
	if len(raw) > 512<<10 {
		session.Close()
		return nil, nil, fail(413, "MCP 工具定义过长")
	}
	if s.dora != nil {
		err = s.recordHostedTools(ctx, config, tools)
	} else {
		_, err = s.db.ExecContext(ctx, "INSERT OR REPLACE INTO ai_mcp_tool_catalog(server_id,config_version,catalog,checked_at) VALUES(?,?,?,?)", config.ID, config.Version, string(raw), now())
	}
	if err != nil {
		span.End("", err)
		session.Close()
		return nil, nil, err
	}
	span.End(fmt.Sprintf("%d tools", len(tools)), err)
	return session, tools, nil
}

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"time"
)

const mcpRegistryPath = "/api/v1/mcp-servers"
const readerBinding = "DORAREAD_PRIVATE_V1"

type hostedTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Schema      any    `json:"input_schema,omitempty"`
}

type hostedMCP struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Slug        string            `json:"slug"`
	Description string            `json:"description"`
	Version     string            `json:"version"`
	Transport   string            `json:"transport"`
	URL         string            `json:"endpoint_url"`
	Command     string            `json:"command"`
	Args        []string          `json:"args"`
	Headers     map[string]string `json:"headers"`
	Env         map[string]string `json:"env"`
	Tools       []hostedTool      `json:"tools"`
	Enabled     bool              `json:"enabled"`
	Health      string            `json:"health_status"`
	LastError   string            `json:"last_error"`
	Checked     *time.Time        `json:"last_checked_at"`
	Updated     time.Time         `json:"updated_at"`
}

func (d *DoraEvalService) registeredMCPs(ctx context.Context) ([]hostedMCP, error) {
	var list struct {
		Items []hostedMCP `json:"items"`
	}
	if err := d.request(ctx, "GET", mcpRegistryPath, nil, nil, &list); err != nil {
		return nil, fail(503, "暂时无法读取 DoraEval MCP 配置")
	}
	return list.Items, nil
}

func (s *Server) readerMCP(asset hostedMCP) (mcpStoredConnection, error) {
	cfg := mcpStoredConnection{MCPConnection: MCPConnection{ID: asset.ID, Name: asset.Name, URL: asset.URL, Transport: strings.ReplaceAll(asset.Transport, "_", "-"), Enabled: asset.Enabled, ModifiedAt: asset.Updated.UnixMilli()}, Tools: []MCPToolDescription{}, Headers: map[string]string{}}
	for k, v := range asset.Headers {
		cfg.Headers[k] = v
	}
	if blob := asset.Env[readerBinding]; blob != "" {
		bound, err := s.openMCPHeaders(blob)
		if err != nil {
			return cfg, fail(422, "DoraRead 无法解密该服务的专属配置")
		}
		// Registry editors can change the destination. Only release private
		// parameters to the original service, endpoint and transport.
		if bound["id"] == asset.ID && bound["endpoint"] == asset.URL && bound["transport"] == asset.Transport {
			cfg.Default = asset.Enabled && bound["default"] == "true"
			cfg.URL = bound["url"]
			if err = json.Unmarshal([]byte(bound["headers"]), &cfg.Headers); err != nil {
				return cfg, err
			}
		}
	}
	if err := validateMCPConnection(&cfg.MCPConnection, cfg.Headers); err != nil {
		return cfg, err
	}
	for _, tool := range asset.Tools {
		cfg.Tools = append(cfg.Tools, MCPToolDescription{tool.Name, tool.Description, tool.Schema})
	}
	if asset.Checked != nil {
		cfg.CheckedAt = asset.Checked.UnixMilli()
	}
	// Health/catalog refreshes do not invalidate a session that is using the
	// same connection. Configuration or credentials changing must do so.
	info, _ := json.Marshal([]any{cfg.ID, cfg.Name, cfg.URL, cfg.Transport, cfg.Enabled, cfg.Default, cfg.Headers, asset.Version})
	cfg.Version = digest(info)
	return cfg, nil
}

func (s *Server) listMCPs(ctx context.Context) ([]mcpStoredConnection, error) {
	if s.dora == nil {
		return s.localMCPs()
	}
	assets, err := s.dora.registeredMCPs(ctx)
	if err != nil {
		return nil, err
	}
	items := []mcpStoredConnection{}
	for _, asset := range assets {
		if asset.Transport != "sse" && asset.Transport != "streamable_http" {
			continue
		}
		item, err := s.readerMCP(asset)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

func (s *Server) resolveMCP(ctx context.Context, id string) (mcpStoredConnection, error) {
	if s.dora == nil {
		return s.mcpConnection(id)
	}
	asset, err := s.hostedMCP(ctx, id)
	if err != nil {
		return mcpStoredConnection{}, err
	}
	return s.readerMCP(asset)
}

func (s *Server) hostedMCP(ctx context.Context, id string) (hostedMCP, error) {
	items, err := s.dora.registeredMCPs(ctx)
	if err != nil {
		return hostedMCP{}, err
	}
	for _, item := range items {
		if item.ID == id && (item.Transport == "streamable_http" || item.Transport == "sse") {
			return item, nil
		}
	}
	return hostedMCP{}, fail(404, "DoraEval 中没有这个远程 MCP 服务")
}

func (s *Server) writeHostedMCP(ctx context.Context, method string, asset hostedMCP) (hostedMCP, error) {
	path := mcpRegistryPath
	if method != "POST" {
		path += "/" + url.PathEscape(asset.ID)
	}
	var saved hostedMCP
	if err := s.dora.request(ctx, method, path, nil, asset, &saved); err != nil {
		return saved, fail(503, "未能在 DoraEval 保存 MCP 配置，请刷新后重试")
	}
	// Older registry servers enable a new record unconditionally.
	if method == "POST" && saved.Enabled != asset.Enabled {
		saved.Enabled = asset.Enabled
		return s.writeHostedMCP(ctx, "PUT", saved)
	}
	return saved, nil
}

func toHostedTools(tools []MCPToolDescription) []hostedTool {
	result := make([]hostedTool, 0, len(tools))
	for _, t := range tools {
		result = append(result, hostedTool{t.Name, t.Description, t.InputSchema})
	}
	return result
}

func (s *Server) setHostedConfig(asset *hostedMCP, cfg MCPConnection, headers map[string]string) error {
	if err := validateMCPConnection(&cfg, headers); err != nil {
		return err
	}
	u, _ := url.Parse(cfg.URL)
	privateQuery := u.RawQuery != "" || u.ForceQuery
	if privateQuery {
		u.RawQuery = ""
		u.ForceQuery = false
	}
	asset.ID, asset.Name, asset.URL, asset.Enabled = cfg.ID, cfg.Name, u.String(), cfg.Enabled
	asset.Transport = strings.ReplaceAll(cfg.Transport, "-", "_")
	if asset.Env == nil {
		asset.Env = map[string]string{}
	}
	delete(asset.Env, readerBinding)
	asset.Headers = nil
	if cfg.Default || len(headers) > 0 || privateQuery {
		raw, _ := json.Marshal(headers)
		blob, err := s.sealMCPHeaders(map[string]string{"id": cfg.ID, "endpoint": asset.URL, "transport": asset.Transport, "url": cfg.URL, "headers": string(raw), "default": fmt.Sprint(cfg.Default)})
		if err != nil {
			return err
		}
		asset.Env[readerBinding] = blob
	}
	return nil
}

func (s *Server) changeHostedMCP(ctx context.Context, method, id string, cfg MCPConnection, supplied *map[string]string) (Object, error) {
	s.mcpRegistryMu.Lock()
	defer s.mcpRegistryMu.Unlock()
	if (id == "") != (method == "POST") {
		return nil, fail(405, "请求方法不支持")
	}
	var asset hostedMCP
	headers := map[string]string{}
	if id != "" {
		var err error
		asset, err = s.hostedMCP(ctx, id)
		if err != nil {
			return nil, err
		}
		current, err := s.readerMCP(asset)
		if err != nil {
			return nil, err
		}
		if current.Version != cfg.Version {
			return nil, fail(409, "MCP 配置已在另一端修改，请刷新后重试")
		}
		if method == "DELETE" {
			err = s.dora.request(ctx, http.MethodDelete, mcpRegistryPath+"/"+url.PathEscape(id), nil, nil, nil)
			if err != nil {
				return nil, fail(503, "未能从 DoraEval 删除 MCP 服务")
			}
			return Object{"removed": true}, nil
		}
		if cfg.URL == current.URL && cfg.Transport == current.Transport {
			headers = current.Headers
		}
		if cfg.URL != current.URL || cfg.Transport != current.Transport || supplied != nil {
			asset.Tools = nil
			asset.Checked = nil
			asset.Health = "UNKNOWN"
			asset.LastError = ""
		}
	} else {
		items, err := s.dora.registeredMCPs(ctx)
		if err != nil {
			return nil, err
		}
		n := 0
		for _, item := range items {
			if item.Transport == "streamable_http" || item.Transport == "sse" {
				n++
			}
		}
		if n >= 20 {
			return nil, fail(400, "最多配置 20 个远程 MCP 服务")
		}
		id = randomToken(16)
		asset.Slug = "doraread-" + id
	}
	cfg.ID = id
	if supplied != nil {
		headers = *supplied
	}
	// Preserve public headers authored in DoraEval unless the reader explicitly
	// replaces them or changes the endpoint. Private overrides stay encrypted.
	public := asset.Headers
	if supplied != nil || cfg.URL != asset.URL || cfg.Transport != strings.ReplaceAll(asset.Transport, "_", "-") {
		public = nil
	}
	private := map[string]string{}
	for k, v := range headers {
		if old, ok := public[k]; !ok || old != v {
			private[k] = v
		}
	}
	if err := s.setHostedConfig(&asset, cfg, private); err != nil {
		return nil, err
	}
	asset.Headers = public
	saved, err := s.writeHostedMCP(ctx, method, asset)
	if err != nil {
		return nil, err
	}
	item, err := s.readerMCP(saved)
	if err != nil {
		return nil, err
	}
	return mcpView(item), nil
}

func (s *Server) recordHostedTools(ctx context.Context, cfg mcpStoredConnection, tools []MCPToolDescription) error {
	s.mcpRegistryMu.Lock()
	defer s.mcpRegistryMu.Unlock()
	asset, err := s.hostedMCP(ctx, cfg.ID)
	if err != nil {
		return err
	}
	current, err := s.readerMCP(asset)
	if err != nil {
		return err
	}
	if current.Version != cfg.Version {
		return fail(409, "发现工具期间 MCP 配置已修改，请刷新后重试")
	}
	found := toHostedTools(tools)
	if reflect.DeepEqual(asset.Tools, found) && asset.Health == "HEALTHY" && asset.Checked != nil && time.Since(*asset.Checked) < time.Minute {
		return nil
	}
	checked := time.Now().UTC()
	asset.Tools, asset.Health, asset.Checked, asset.LastError = found, "HEALTHY", &checked, ""
	_, err = s.writeHostedMCP(ctx, "PUT", asset)
	return err
}

func (s *Server) importLocalMCPs(ctx context.Context) (int, error) {
	local, err := s.localMCPs()
	if err != nil || len(local) == 0 {
		return 0, err
	}
	remote, err := s.dora.registeredMCPs(ctx)
	if err != nil {
		return 0, err
	}
	ids := map[string]bool{}
	for _, item := range remote {
		ids[item.ID] = true
	}
	count := 0
	for _, cfg := range local {
		var done bool
		if err = s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM ai_mcp_registry_imports WHERE id=?)", cfg.ID).Scan(&done); err != nil {
			return count, err
		}
		if done {
			continue
		}
		if !ids[cfg.ID] {
			asset := hostedMCP{Slug: "doraread-" + cfg.ID, Tools: toHostedTools(cfg.Tools)}
			if cfg.CheckedAt > 0 {
				t := time.UnixMilli(cfg.CheckedAt).UTC()
				asset.Checked = &t
				asset.Health = "HEALTHY"
			}
			if err = s.setHostedConfig(&asset, cfg.MCPConnection, cfg.Headers); err != nil {
				return count, err
			}
			if _, err = s.writeHostedMCP(ctx, "POST", asset); err != nil {
				return count, err
			}
			count++
		}
		if _, err = s.db.ExecContext(ctx, "INSERT OR IGNORE INTO ai_mcp_registry_imports(id) VALUES(?)", cfg.ID); err != nil {
			return count, err
		}
	}
	return count, nil
}

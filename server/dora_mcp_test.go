package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func (f *doraFixture) serveRegistryMCP(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, mcpRegistryPath+"/")
	switch r.Method {
	case "GET":
		items := []hostedMCP{}
		for _, m := range f.mcps {
			items = append(items, m)
		}
		jsonResponse(w, 200, Object{"items": items})
	case "DELETE":
		delete(f.mcps, id)
		jsonResponse(w, 200, Object{"deleted": true})
	case "POST", "PUT":
		var m hostedMCP
		if json.NewDecoder(r.Body).Decode(&m) != nil {
			w.WriteHeader(400)
			return
		}
		if r.Method == "POST" {
			m.Enabled = true
		} else if _, ok := f.mcps[id]; !ok {
			w.WriteHeader(404)
			return
		}
		m.Updated = time.Now().UTC()
		f.mcps[m.ID] = m
		jsonResponse(w, 200, m)
	}
}

func TestMCPRegistryMigrationDiscoveryAndExternalEdits(t *testing.T) {
	ctx := t.Context()
	s := testServer(t)
	service := fixtureMCP(t, func(context.Context, *mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
		return &mcpsdk.CallToolResult{}, nil
	})
	cfg := testMCPConfig(t, s, service.URL+"?access_token=fixture-private-query")
	f := newDoraFixture()
	registry := httptest.NewServer(f)
	defer registry.Close()
	s.dora = doraServiceForTest(t, registry)
	if n, err := s.importLocalMCPs(ctx); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	stored := f.mcps[cfg.ID]
	wire, _ := json.Marshal(stored)
	for _, secret := range []string{"fixture-private-query", "mcp-fixture-secret"} {
		if strings.Contains(string(wire), secret) {
			t.Fatal("private configuration exposed in registry")
		}
	}
	items, err := s.selectedMCP(ctx, []string{cfg.ID})
	if err != nil || len(items) != 1 || items[0].URL != cfg.URL || !items[0].Default || items[0].Headers["Authorization"] != "Bearer mcp-fixture-secret" {
		t.Fatal("migrated configuration did not resolve", err)
	}
	w := call(t, s, "POST", "/api/ai/mcp/"+cfg.ID+"/test", Object{}, true)
	if w.Code != 200 || len(f.mcps[cfg.ID].Tools) != 1 || f.mcps[cfg.ID].Tools[0].Name != "lookup" {
		t.Fatal("discovery was not published", w.Code, w.Body)
	}
	asset := f.mcps[cfg.ID]
	asset.Name = "Renamed in DoraEval"
	asset.Tools = []hostedTool{{"from-registry", "new description", Object{"type": "object"}}}
	f.mcps[cfg.ID] = asset
	preview, err := s.mcpPreview(ctx, []string{cfg.ID})
	if err != nil || !strings.Contains(preview, "from-registry") || !strings.Contains(preview, asset.Name) {
		t.Fatal(preview, err)
	}
	stale := items[0].MCPConnection
	w = call(t, s, "PUT", "/api/ai/mcp/"+cfg.ID, stale, true)
	if w.Code != 409 {
		t.Fatal("stale edit accepted", w.Code)
	}
	asset.URL = "https://updated.example/mcp"
	f.mcps[cfg.ID] = asset
	updated, err := s.resolveMCP(ctx, cfg.ID)
	if err != nil || len(updated.Headers) != 0 || updated.Default || updated.URL != asset.URL {
		t.Fatal("old secrets followed new endpoint", err)
	}
	asset.Enabled = false
	f.mcps[cfg.ID] = asset
	if _, err = s.selectedMCP(ctx, []string{cfg.ID}); err == nil {
		t.Fatal("disabled service can still run")
	}
	delete(f.mcps, cfg.ID)
	if _, err = s.resolveMCP(ctx, cfg.ID); err == nil {
		t.Fatal("deleted service fell back to local configuration")
	}
	if n, err := s.importLocalMCPs(ctx); n != 0 || err != nil || len(f.mcps) != 0 {
		t.Fatal("migration resurrected deleted entry", n, err)
	}
}

func TestMCPRegistryOwnsReaderCRUD(t *testing.T) {
	s := testServer(t)
	f := newDoraFixture()
	registry := httptest.NewServer(f)
	defer registry.Close()
	s.dora = doraServiceForTest(t, registry)
	cfg := testMCPConfig(t, s, "https://docs.example/mcp")
	if cfg.ID == "" || len(f.mcps) != 1 {
		t.Fatal("missing registry record")
	}
	asset := f.mcps[cfg.ID]
	asset.Description = "registry description"
	asset.Env["other"] = "keep"
	f.mcps[cfg.ID] = asset
	cfg.Name = "Updated"
	cfg.Enabled = false
	cfg.Default = false
	w := call(t, s, "PUT", "/api/ai/mcp/"+cfg.ID, cfg, true)
	if w.Code != 200 {
		t.Fatal(w.Body)
	}
	item := f.mcps[cfg.ID]
	if item.Enabled || item.Description != "registry description" || item.Env["other"] != "keep" {
		t.Fatal("registry edit lost metadata")
	}
	fresh, err := s.resolveMCP(t.Context(), cfg.ID)
	if err != nil {
		t.Fatal(err)
	}
	w = call(t, s, "DELETE", "/api/ai/mcp/"+cfg.ID, fresh.MCPConnection, true)
	if w.Code != 200 || len(f.mcps) != 0 {
		t.Fatal("registry delete failed", w.Code)
	}
	f.mcps["mcp_external"] = hostedMCP{ID: "mcp_external", Name: "External", Transport: "sse", URL: "https://docs.example/sse", Enabled: true, Headers: map[string]string{"X-Key": "private-external-key"}}
	f.mcps["mcp_stdio"] = hostedMCP{ID: "mcp_stdio", Name: "Local process", Transport: "stdio", Enabled: true}
	w = call(t, s, "GET", "/api/ai/mcp", nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "mcp_external") || strings.Contains(w.Body.String(), "private-external-key") || strings.Contains(w.Body.String(), "mcp_stdio") {
		t.Fatal("unexpected picker result", w.Code)
	}
}

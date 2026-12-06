package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func testMCPConfig(t *testing.T, s *Server, endpoint string) MCPConnection {
	t.Helper()
	w := call(t, s, "POST", "/api/ai/mcp", Object{"name": "Fixture docs", "url": endpoint, "enabled": true, "default": true, "headers": Object{"Authorization": "Bearer mcp-fixture-secret"}}, true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var config MCPConnection
	if json.Unmarshal(w.Body.Bytes(), &config) != nil {
		t.Fatal("invalid configuration response")
	}
	return config
}

func fixtureMCP(t *testing.T, handler func(context.Context, *mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error)) *httptest.Server {
	t.Helper()
	server := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "fixture", Version: "1"}, nil)
	server.AddTool(&mcpsdk.Tool{Name: "lookup", Description: "Look up a technical fact", InputSchema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"],"additionalProperties":false}`)}, handler)
	transport := mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server { return server }, &mcpsdk.StreamableHTTPOptions{JSONResponse: true, PropagateRequestCancellation: true})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mcp-fixture-secret" {
			t.Error("MCP authorization not transmitted")
			w.WriteHeader(401)
			return
		}
		transport.ServeHTTP(w, r)
	}))
	t.Cleanup(upstream.Close)
	return upstream
}

func writeMCPDecision(w http.ResponseWriter, value mcpDecision) {
	raw, _ := json.Marshal(value)
	delta, _ := json.Marshal(Object{"text": string(raw)})
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "event: delta\ndata: %s\n\nevent: done\ndata: {}\n\n", delta)
}

func TestMCPConfigurationEncryptionCASAndDiscovery(t *testing.T) {
	s := testServer(t)
	upstream := fixtureMCP(t, func(context.Context, *mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
		return &mcpsdk.CallToolResult{}, nil
	})
	config := testMCPConfig(t, s, upstream.URL)
	var stored string
	if err := s.db.QueryRow("SELECT secret FROM ai_mcp_servers WHERE id=?", config.ID).Scan(&stored); err != nil || strings.Contains(stored, "mcp-fixture-secret") {
		t.Fatal("MCP credentials stored in plaintext", err)
	}
	view := call(t, s, "GET", "/api/ai/mcp", nil, true)
	if strings.Contains(view.Body.String(), "mcp-fixture-secret") || !strings.Contains(view.Body.String(), "Authorization") {
		t.Fatal("unsafe public MCP view")
	}
	if w := call(t, s, "PUT", "/api/ai/mcp/"+config.ID, Object{"version": "stale"}, true); w.Code != 409 {
		t.Fatal("stale config accepted")
	}
	if w := call(t, s, "POST", "/api/ai/mcp/"+config.ID+"/test", Object{}, true); w.Code != 200 || !strings.Contains(w.Body.String(), "lookup") {
		t.Fatal("SDK discovery failed", w.Code, w.Body.String())
	}
	if w := call(t, s, "GET", "/api/ai/mcp", nil, false); w.Code != 401 {
		t.Fatal("MCP config authentication bypass")
	}
}

func TestMCPToolsFeedAnswerAndReviewableDocumentEdit(t *testing.T) {
	for _, action := range []string{"answer", "edit"} {
		t.Run(action, func(t *testing.T) {
			var serverID string
			var planned, calls atomic.Int32
			upstream := fixtureMCP(t, func(_ context.Context, req *mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
				calls.Add(1)
				if !strings.Contains(string(req.Params.Arguments), "cache") {
					t.Error("tool arguments were lost")
				}
				return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "Fixture fact: a cache uses a stable prefix."}}}, nil
			})
			handler := func(w http.ResponseWriter, r *http.Request) {
				var body Object
				_ = json.NewDecoder(r.Body).Decode(&body)
				format, _ := body["format"].(map[string]any)
				prompt, _ := body["prompt"].(string)
				switch format["name"] {
				case "agent_route":
					writeAgentRouteDecision(w, action)
				case "mcp_tool_decision":
					attempt := planned.Add(1)
					if attempt == 1 {
						writeMCPDecision(w, mcpDecision{Action: "call", Tool: serverID + ":lookup", Arguments: `{"query":42}`, Reason: "查询"})
					} else if attempt == 2 {
						if !strings.Contains(prompt, "上一轮输出未通过校验") {
							t.Error("invalid MCP argument did not trigger repair")
						}
						writeMCPDecision(w, mcpDecision{Action: "call", Tool: serverID + ":lookup", Arguments: `{"query":"cache"}`, Reason: "查询缓存资料"})
					} else {
						writeMCPDecision(w, mcpDecision{Action: "finish", Arguments: "{}"})
					}
				case "document_edit":
					if !strings.Contains(prompt, "a cache uses a stable prefix") {
						t.Error("edit lost tool data")
					}
					writeDocumentEditPlan(w, DocumentEditPlan{Summary: "补充缓存", Edits: []DocumentEditOperation{{Op: "insert_after", Find: "# Title", Content: "\n\nStable prefix cache."}}})
				default:
					if !strings.Contains(prompt, "a cache uses a stable prefix") {
						t.Error("answer lost tool data")
					}
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "event: delta\ndata: {\"text\":\"Based on the tool result.\"}\n\nevent: done\ndata: {}\n\n")
				}
			}
			s, input := setupAIWithPlanner(t, handler, handler)
			if action == "answer" {
				registry := httptest.NewServer(newDoraFixture())
				defer registry.Close()
				s.dora = doraServiceForTest(t, registry)
			}
			config := testMCPConfig(t, s, upstream.URL)
			serverID = config.ID
			input["mcpIds"] = []string{serverID}
			response := call(t, s, "POST", "/api/ai/agent", input, true)
			if response.Code != 200 || strings.Contains(response.Body.String(), "event: error") || !strings.Contains(response.Body.String(), "event: tool") || calls.Load() != 1 {
				t.Fatal(response.Code, response.Body.String(), calls.Load())
			}
			if action == "edit" && !strings.Contains(response.Body.String(), "Stable prefix cache") {
				t.Fatal("edit preview absent")
			}
			doc, _ := s.document(input["path"].(string))
			source, _ := s.contents(doc)
			if strings.Contains(string(source), "Stable prefix cache") {
				t.Fatal("tool edit was saved without review")
			}
		})
	}
}

func TestMCPCancellationReachesTool(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	upstream := fixtureMCP(t, func(ctx context.Context, _ *mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return nil, ctx.Err()
	})
	var id string
	handler := func(w http.ResponseWriter, r *http.Request) {
		writeMCPDecision(w, mcpDecision{Action: "call", Tool: id + ":lookup", Arguments: `{"query":"cache"}`})
	}
	s, input := setupAIWithPlanner(t, handler, handler)
	id = testMCPConfig(t, s, upstream.URL).ID
	input["mcpIds"] = []string{id}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	prepared, err := s.prepareAnswerContext(ctx, agentInputForTest(t, input), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() {
		_, err := s.prepareMCPAnswer(ctx, prepared, nil, func(MCPActivity) error { return nil })
		finished <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("tool never started")
	}
	cancel()
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("cancellation accepted as success")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancel blocked")
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("remote MCP tool was not canceled")
	}
}

func TestMCPFailedHTTPIsReportedToDoraEvalWithoutCredentials(t *testing.T) {
	fixture := newDoraFixture()
	dora := httptest.NewServer(fixture)
	defer dora.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"fixture-node-unavailable"}`, 503)
	}))
	defer upstream.Close()
	s := testServer(t)
	s.dora = doraServiceForTest(t, dora)
	config := testMCPConfig(t, s, upstream.URL)
	w := call(t, s, "POST", "/api/ai/mcp/"+config.ID+"/test", Object{}, true)
	if w.Code != 502 || strings.Contains(w.Body.String(), "fixture-node-unavailable") {
		t.Fatal("upstream error exposed to UI")
	}
	fixture.mu.Lock()
	raw, _ := json.Marshal(fixture.traces)
	fixture.mu.Unlock()
	if !bytes.Contains(raw, []byte("fixture-node-unavailable")) || bytes.Contains(raw, []byte("mcp-fixture-secret")) {
		t.Fatal("missing diagnostic or leaked secret")
	}
}

func TestMCPBinaryReferencesAreRecursive(t *testing.T) {
	value := Object{"resource": Object{"blob": "fixture-binary"}, "content": []any{Object{"type": "image", "data": "other-binary"}}, "structured": Object{"data": "useful structured text"}}
	raw, _ := json.Marshal(mcpResultReferences(value))
	if bytes.Contains(raw, []byte("fixture-binary")) || bytes.Contains(raw, []byte("other-binary")) || !bytes.Contains(raw, []byte("sha256")) {
		t.Fatal("embedded binary leaked into model context")
	}
	if !bytes.Contains(raw, []byte("useful structured text")) {
		t.Fatal("structured text was mistaken for binary")
	}
}

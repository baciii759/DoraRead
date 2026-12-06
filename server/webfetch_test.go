package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestHTMLToTextKeepsReadableContent(t *testing.T) {
	raw := `<!doctype html><html><head><title>Magpie 文档</title><style>.x{color:red}</style></head>
<body><nav>导航菜单</nav><script>window.secret = "SCRIPT_MARKER"</script>
<article><h1>Magpie</h1><p>桌面应用和本地网关。</p><ul><li>路由模型</li><li>管理订阅</li></ul></article>
<footer>页脚</footer></body></html>`
	title, text := htmlToText(raw)
	if title != "Magpie 文档" {
		t.Fatalf("title = %q", title)
	}
	for _, expected := range []string{"Magpie", "桌面应用和本地网关", "路由模型", "管理订阅"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("text is missing %q: %s", expected, text)
		}
	}
	if strings.Contains(text, "SCRIPT_MARKER") || strings.Contains(text, "color:red") {
		t.Fatalf("script or style leaked into text: %s", text)
	}
}

func TestFetchWebPageRejectsLoopback(t *testing.T) {
	if _, err := fetchWebPage(context.Background(), "http://127.0.0.1:8080/health"); err == nil {
		t.Fatal("loopback address was fetched")
	}
	if _, err := fetchWebPage(context.Background(), "file:///etc/passwd"); err == nil {
		t.Fatal("non-http scheme was fetched")
	}
}

func TestWebFetchToolIsAvailableWithoutQuestionURL(t *testing.T) {
	previousFetch, previousSearch := webPageFetcher, webSearchFetcher
	defer func() {
		webPageFetcher, webSearchFetcher = previousFetch, previousSearch
	}()
	var fetches atomic.Int32
	webSearchFetcher = func(_ context.Context, query string) ([]webSearchResult, error) {
		return []webSearchResult{{Title: "最新公开内容", URL: "https://example.com/latest", Snippet: "候选来源"}}, nil
	}
	webPageFetcher = func(_ context.Context, raw string) (webPage, error) {
		fetches.Add(1)
		if raw != "https://example.com/latest" {
			return webPage{}, fmt.Errorf("unexpected URL %s", raw)
		}
		return webPage{URL: raw, Host: "example.com", Title: "最新页面", Text: "DEFAULT_TOOL_MARKER 页面正文"}, nil
	}
	var planned atomic.Int32
	catalogPrompt := ""
	finalPrompt := ""
	main := func(w http.ResponseWriter, r *http.Request) {
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["format"] == nil {
			finalPrompt, _ = body["prompt"].(string)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: delta\ndata: {\"text\":\"answer\"}\n\nevent: done\ndata: {}\n\n"))
	}
	planner := func(w http.ResponseWriter, r *http.Request) {
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch planned.Add(1) {
		case 1:
			catalogPrompt, _ = body["prompt"].(string)
			writeMCPDecision(w, mcpDecision{Action: "call", Tool: webSearchToolKey, Arguments: `{"query":"最新公开内容"}`, Reason: "先搜索候选来源"})
		case 2:
			writeMCPDecision(w, mcpDecision{Action: "call", Tool: webFetchToolKey, Arguments: `{"url":"https://example.com/latest"}`, Reason: "读取需要的网页"})
		default:
			writeMCPDecision(w, mcpDecision{Action: "finish", Arguments: "{}", Reason: "信息已足够"})
		}
	}
	s, input := setupAIWithPlanner(t, main, planner)
	input["question"] = "帮我查一下最新的公开内容"
	if w := call(t, s, "POST", "/api/ai/ask", input, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, expected := range []string{webSearchToolKey, "search_web", webFetchToolKey, "fetch_web_page"} {
		if !strings.Contains(catalogPrompt, expected) {
			t.Fatalf("default tool catalog is missing %q", expected)
		}
	}
	if !strings.Contains(finalPrompt, "DEFAULT_TOOL_MARKER") {
		t.Fatalf("tool result missing from final prompt: %s", finalPrompt)
	}
	if fetches.Load() != 1 {
		t.Fatalf("fetches = %d, want 1", fetches.Load())
	}
}

func TestExtractEmbeddedPageContentSurfacesRenderedLists(t *testing.T) {
	raw := `<!doctype html><html><body>
<article>项目介绍</article>
<script type="application/json" data-target="react-app.embeddedData">{"payload":{"tree":{"items":[{"name":".github","path":".github","contentType":"directory"},{"name":"internal","path":"internal","contentType":"directory"},{"name":"README.md","path":"README.md","contentType":"file"}]},"watch":{"items":[{"name":"Issue","enabled":true},{"name":"Pull request","enabled":false},{"name":"Discussions","enabled":true}]}}}</script>
</body></html>`
	got := extractEmbeddedPageContent(raw, "项目介绍")
	for _, want := range []string{"页面列表（3 项）", "- .github/", "- internal/", "- README.md"} {
		if !strings.Contains(got, want) {
			t.Fatalf("embedded content is missing %q: %s", want, got)
		}
	}
	for _, unwanted := range []string{"Issue", "Pull request", "Discussions"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("stateful UI list leaked %q: %s", unwanted, got)
		}
	}
}

func TestExtractEmbeddedPageContentIncludesArticleText(t *testing.T) {
	body := strings.Repeat("这是页面脚本里的正文。", 8)
	raw := `<!doctype html><html><body><script type="application/ld+json">{"article":{"body":"` + body + `"}}</script></body></html>`
	if got := extractEmbeddedPageContent(raw, "页面可见文本"); !strings.Contains(got, body) {
		t.Fatalf("article body was not extracted: %s", got)
	}
	if got := extractEmbeddedPageContent(raw, body); got != "" {
		t.Fatalf("visible text was duplicated: %s", got)
	}
}

func TestExtractEmbeddedPageContentIgnoresBrokenScripts(t *testing.T) {
	raw := `<!doctype html><html><body><script type="application/json">{"payload":</script></body></html>`
	if got := extractEmbeddedPageContent(raw, "正文"); got != "" {
		t.Fatalf("broken script produced content: %s", got)
	}
}

func TestExtractWebLinksPrioritizesMainContent(t *testing.T) {
	raw := `<!doctype html><html><body>
<nav><a href="/pricing">Pricing</a><a href="/docs">Docs</a></nav>
<main>
<a href="/repo/blob/main/tools.go">tools.go</a>
<a href="/repo/blob/main/tools_test.go">tools_test.go</a>
<a href="/repo/blob/main/logo.png">logo</a>
<a href="https://example.org/guide">Guide</a>
</main>
<footer><a href="/privacy">Privacy</a></footer>
</body></html>`
	base, _ := url.Parse("https://github.com/repo/tree/main/tools")
	links := extractWebLinks(raw, base)
	text := formatWebLinks(links)
	for _, want := range []string{
		"tools.go — https://github.com/repo/blob/main/tools.go",
		"tools_test.go — https://github.com/repo/blob/main/tools_test.go",
		"Guide — https://example.org/guide",
		"Pricing — https://github.com/pricing",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("links are missing %q: %s", want, text)
		}
	}
	if strings.Contains(text, "logo.png") {
		t.Fatalf("asset link was included: %s", text)
	}
	if strings.Index(text, "tools.go") > strings.Index(text, "Pricing") {
		t.Fatalf("main content links should come before navigation: %s", text)
	}
}

func TestCallWebFetchToolRejectsCredentials(t *testing.T) {
	if _, err := callWebFetchTool(context.Background(), Object{"url": "https://user:secret@example.com/page"}); err == nil || !strings.Contains(err.Error(), "账号或密码") {
		t.Fatalf("credential URL was accepted: %v", err)
	}
}

func TestAgentFollowsPageLinksWithWebTool(t *testing.T) {
	previous := webPageFetcher
	defer func() { webPageFetcher = previous }()
	var fetches atomic.Int32
	webPageFetcher = func(_ context.Context, raw string) (webPage, error) {
		fetches.Add(1)
		switch raw {
		case "https://example.com/dir":
			return webPage{URL: raw, Host: "example.com", Title: "目录", Text: "目录页只列出了文件名。\n页面链接：\n- file.go — https://example.com/file.go"}, nil
		case "https://example.com/file.go":
			return webPage{URL: raw, Host: "example.com", Title: "file.go", Text: "FILE_CONTENT_MARKER package demo"}, nil
		default:
			return webPage{}, fmt.Errorf("unexpected URL %s", raw)
		}
	}
	var planned atomic.Int32
	finalPrompt := ""
	main := func(w http.ResponseWriter, r *http.Request) {
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		format, _ := body["format"].(map[string]any)
		prompt, _ := body["prompt"].(string)
		if format["name"] == "agent_route" {
			writeAgentRouteDecision(w, "answer")
			return
		}
		finalPrompt = prompt
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: delta\ndata: {\"text\":\"FILE_CONTENT_MARKER answer\"}\n\nevent: done\ndata: {}\n\n")
	}
	planner := func(w http.ResponseWriter, r *http.Request) {
		switch planned.Add(1) {
		case 1:
			writeMCPDecision(w, mcpDecision{Action: "call", Tool: webFetchToolKey, Arguments: `{"url":"https://example.com/dir"}`, Reason: "先打开目录"})
		case 2:
			writeMCPDecision(w, mcpDecision{Action: "call", Tool: webFetchToolKey, Arguments: `{"url":"https://example.com/file.go"}`, Reason: "打开目录里的文件"})
		default:
			writeMCPDecision(w, mcpDecision{Action: "finish", Arguments: "{}", Reason: "内容已足够"})
		}
	}
	s, input := setupAIWithPlanner(t, main, planner)
	input["question"] = "打开 https://example.com/dir 继续查看 file.go 的内容"
	response := call(t, s, "POST", "/api/ai/agent", input, true)
	if response.Code != 200 || strings.Contains(response.Body.String(), "event: error") {
		t.Fatal(response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "event: tool") {
		t.Fatalf("web tool activity was not streamed: %s", response.Body.String())
	}
	if !strings.Contains(finalPrompt, "FILE_CONTENT_MARKER") {
		t.Fatalf("follow-up page content missing from final prompt")
	}
	if fetches.Load() != 2 {
		t.Fatalf("fetches = %d, want 2", fetches.Load())
	}
}

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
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

func TestQuestionURLsFollowRecentLink(t *testing.T) {
	history := []AITurn{{Question: "https://github.com/yetone/magpie 可以看到这个链接的内容吗", Answer: "..."}}
	urls := questionURLs("你直接浏览 github 页面", history)
	if len(urls) != 1 || urls[0] != "https://github.com/yetone/magpie" {
		t.Fatalf("urls = %#v", urls)
	}
	if urls = questionURLs("今天天气怎么样", history); len(urls) != 0 {
		t.Fatalf("unrelated question fetched links: %#v", urls)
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

func TestWebPageContentIsInjectedIntoPrompt(t *testing.T) {
	previous := webPageFetcher
	webPageFetcher = func(_ context.Context, raw string) (webPage, error) {
		return webPage{URL: raw, Host: "example.com", Title: "示例页面", Text: "WEB_PAGE_MARKER 页面正文"}, nil
	}
	defer func() { webPageFetcher = previous }()
	prompt := ""
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		prompt, _ = body["prompt"].(string)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: delta\ndata: {\"text\":\"answer\"}\n\nevent: done\ndata: {}\n\n"))
	})
	input["question"] = "请看看 https://example.com/notes 这个链接的内容"
	if w := call(t, s, "POST", "/api/ai/ask", input, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, expected := range []string{"网页内容", "WEB_PAGE_MARKER", "https://example.com/notes", "示例页面"} {
		if !strings.Contains(prompt, expected) {
			t.Fatalf("prompt is missing %q", expected)
		}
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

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

func TestWebResearchInstructionsSupplementRemotePrompt(t *testing.T) {
	remote := "DORA_READER_SYSTEM：优先依据资料回答。"
	got := withWebResearchInstructions(remote)
	for _, expected := range []string{remote, "search_web", "fetch_web_page", "不能冒充原文"} {
		if !strings.Contains(got, expected) {
			t.Fatalf("effective prompt is missing %q: %s", expected, got)
		}
	}
	if again := withWebResearchInstructions(got); strings.Count(again, "search_web") != 1 {
		t.Fatalf("web research instructions were duplicated: %s", again)
	}
}

func TestRequiresWebResearchDetectsExternalSourceRequests(t *testing.T) {
	for _, question := range []string{
		"帮我搜索《春雪》原文并补充到文档",
		"查找这本书的完整内容",
		"帮我查一下最新的公开资料",
	} {
		if !requiresWebResearch(question, nil) {
			t.Fatalf("research request was not detected: %s", question)
		}
	}
	for _, question := range []string{
		"解释这段原文",
		"打开 https://example.com/book 并整理内容",
		"新增一个二级标题",
	} {
		if requiresWebResearch(question, nil) {
			t.Fatalf("local request was treated as web research: %s", question)
		}
	}
	if requiresWebResearch("查找这本书的完整内容", []string{"attachment-1"}) {
		t.Fatal("attachment source still triggered web research")
	}
}

func TestParseWebSearchResultsExtractsVerifiedCandidates(t *testing.T) {
	raw := `<!doctype html><html><body>
<ul>
  <li class="res-list">
    <h3 class="res-title"><a href="https://www.so.com/link?tracking=1" data-mdurl="https://example.com/book">丰饶之海 春雪 全文</a></h3>
    <p class="res-desc">候选来源摘要</p>
  </li>
  <li class="res-list">
    <h3 class="res-title"><a href="https://example.com/book">重复结果</a></h3>
    <p class="res-desc">不应重复出现</p>
  </li>
  <li class="res-list">
    <h3 class="res-title"><a href="javascript:alert(1)">不安全结果</a></h3>
  </li>
</ul>
</body></html>`
	base, _ := url.Parse("https://www.so.com/s?q=test")
	results, err := parseWebSearchResults(raw, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("unexpected results: %+v", results)
	}
	if results[0].Title != "丰饶之海 春雪 全文" || results[0].URL != "https://example.com/book" || results[0].Snippet != "候选来源摘要" {
		t.Fatalf("unexpected result: %+v", results[0])
	}
}

func TestSearchWebToolFindsThenVerifiesBeforeEdit(t *testing.T) {
	previousSearch, previousFetch := webSearchFetcher, webPageFetcher
	defer func() {
		webSearchFetcher, webPageFetcher = previousSearch, previousFetch
	}()

	var searches, fetches atomic.Int32
	verified := strings.Repeat("VERIFIED_ORIGINAL_PASSAGE 经过页面核对后的正文，这一段来自实际抓取的页面内容。", 6)
	webSearchFetcher = func(_ context.Context, query string) ([]webSearchResult, error) {
		searches.Add(1)
		if !strings.Contains(query, "春雪") {
			t.Fatalf("unexpected search query: %s", query)
		}
		return []webSearchResult{
			{Title: "丰饶之海 春雪 全文", URL: "https://example.com/book", Snippet: "SEARCH_INDEX_ONLY 只用于定位"},
			{Title: "丰饶之海 春雪 第一章", URL: "https://example.com/book/chapter", Snippet: "SEARCH_INDEX_ONLY 只用于定位"},
		}, nil
	}
	webPageFetcher = func(_ context.Context, raw string) (webPage, error) {
		fetches.Add(1)
		if raw != "https://example.com/book" && raw != "https://example.com/book/chapter" {
			t.Fatalf("unexpected fetch URL: %s", raw)
		}
		return webPage{
			URL:   raw,
			Host:  "example.com",
			Title: "丰饶之海 春雪",
			Text:  verified,
		}, nil
	}

	var planned atomic.Int32
	handler := func(w http.ResponseWriter, r *http.Request) {
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		format, _ := body["format"].(map[string]any)
		prompt, _ := body["prompt"].(string)
		switch format["name"] {
		case "agent_route":
			writeAgentRouteDecision(w, "edit")
		case "mcp_tool_decision":
			switch planned.Add(1) {
			case 1:
				if !strings.Contains(prompt, webSearchToolKey) || !strings.Contains(prompt, webFetchToolKey) {
					t.Error("web search and fetch tools were not both exposed")
				}
				writeMCPDecision(w, mcpDecision{Action: "call", Tool: webSearchToolKey, Arguments: `{"query":"三岛由纪夫 丰饶之海 春雪 全文"}`, Reason: "先搜索候选来源"})
			case 2:
				if !strings.Contains(prompt, "SEARCH_INDEX_ONLY") {
					t.Error("search result did not reach the planner")
				}
				writeMCPDecision(w, mcpDecision{Action: "call", Tool: webFetchToolKey, Arguments: `{"url":"https://example.com/book"}`, Reason: "打开候选页面核对正文"})
			case 3:
				if !strings.Contains(prompt, "VERIFIED_ORIGINAL_PASSAGE") {
					t.Error("verified page content did not reach the planner")
				}
				writeMCPDecision(w, mcpDecision{Action: "call", Tool: webFetchToolKey, Arguments: `{"url":"https://example.com/book/chapter"}`, Reason: "打开章节正文页核对"})
			default:
				if !strings.Contains(prompt, "VERIFIED_ORIGINAL_PASSAGE") {
					t.Error("verified page content did not reach the planner")
				}
				writeMCPDecision(w, mcpDecision{Action: "finish", Arguments: "{}", Reason: "正文已核对"})
			}
		case "document_edit":
			if !strings.Contains(prompt, "VERIFIED_ORIGINAL_PASSAGE") {
				t.Error("verified content did not reach the document editor")
			}
			writeDocumentEditPlan(w, DocumentEditPlan{
				Summary: "补充核对后的原文",
				Edits:   []DocumentEditOperation{{Op: "insert_after", Find: "# Title", Content: "\n\n" + verified}},
			})
		default:
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "event: delta\ndata: {\"text\":\"ok\"}\n\nevent: done\ndata: {}\n\n")
		}
	}

	s, input := setupAIWithPlanner(t, handler, handler)
	input["question"] = "帮我搜索《春雪》原文，校验后补充到文档"
	response := call(t, s, "POST", "/api/ai/agent", input, true)
	if response.Code != 200 || strings.Contains(response.Body.String(), "event: error") {
		t.Fatal(response.Code, response.Body.String())
	}
	if searches.Load() != 1 || fetches.Load() != 2 {
		t.Fatalf("searches=%d fetches=%d", searches.Load(), fetches.Load())
	}
	if !strings.Contains(response.Body.String(), "VERIFIED_ORIGINAL_PASSAGE") || !strings.Contains(response.Body.String(), "event: tool") {
		t.Fatalf("verified edit preview is missing: %s", response.Body.String())
	}
	doc, err := s.document(input["path"].(string))
	if err != nil {
		t.Fatal(err)
	}
	source, err := s.contents(doc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(source), "VERIFIED_ORIGINAL_PASSAGE") {
		t.Fatal("edit preview was saved without review")
	}
}

func TestMCPPlannerCannotSkipWebResearch(t *testing.T) {
	previousSearch, previousFetch := webSearchFetcher, webPageFetcher
	defer func() {
		webSearchFetcher, webPageFetcher = previousSearch, previousFetch
	}()
	var searches, fetches atomic.Int32
	webSearchFetcher = func(_ context.Context, query string) ([]webSearchResult, error) {
		searches.Add(1)
		return []webSearchResult{{Title: "候选", URL: "https://example.com/source", Snippet: "摘要"}}, nil
	}
	webPageFetcher = func(_ context.Context, raw string) (webPage, error) {
		fetches.Add(1)
		return webPage{URL: raw, Host: "example.com", Title: "正文", Text: "VERIFIED_SOURCE_TEXT"}, nil
	}
	var planned atomic.Int32
	main := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: delta\ndata: {\"text\":\"ok\"}\n\nevent: done\ndata: {}\n\n")
	}
	planner := func(w http.ResponseWriter, r *http.Request) {
		switch planned.Add(1) {
		case 1:
			writeMCPDecision(w, mcpDecision{Action: "finish", Arguments: "{}", Reason: "跳过检索"})
		case 2:
			writeMCPDecision(w, mcpDecision{Action: "call", Tool: webSearchToolKey, Arguments: `{"query":"完整内容"}`, Reason: "搜索来源"})
		case 3:
			writeMCPDecision(w, mcpDecision{Action: "call", Tool: webFetchToolKey, Arguments: `{"url":"https://example.com/source"}`, Reason: "打开来源"})
		case 4:
			writeMCPDecision(w, mcpDecision{Action: "call", Tool: webFetchToolKey, Arguments: `{"url":"https://example.com/source/chapter"}`, Reason: "打开正文页"})
		default:
			writeMCPDecision(w, mcpDecision{Action: "finish", Arguments: "{}", Reason: "已核对"})
		}
	}
	s, input := setupAIWithPlanner(t, main, planner)
	input["question"] = "帮我查找这本书的完整内容并整理"
	response := call(t, s, "POST", "/api/ai/ask", input, true)
	if response.Code != 200 || strings.Contains(response.Body.String(), "event: error") {
		t.Fatal(response.Code, response.Body.String())
	}
	if searches.Load() != 1 || fetches.Load() != 2 {
		t.Fatalf("forced research calls searches=%d fetches=%d", searches.Load(), fetches.Load())
	}
}

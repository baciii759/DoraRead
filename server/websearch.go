package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	nethtml "golang.org/x/net/html"
)

const (
	webSearchEndpoint      = "https://www.so.com/s"
	maxWebSearchResults    = 10
	maxWebSearchQueryBytes = 500
)

type webSearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet,omitempty"`
}

var webSearchFetcher = searchWeb

func requiresWebResearch(question string, attachmentIDs []string) bool {
	if len(attachmentIDs) > 0 {
		return false
	}
	question = strings.ToLower(strings.TrimSpace(question))
	if strings.Contains(question, "http://") || strings.Contains(question, "https://") {
		return false
	}
	for _, marker := range []string{"搜索", "检索", "查找", "查询", "查一下", "找一下", "找到", "获取", "下载", "打开网页"} {
		if strings.Contains(question, marker) {
			return true
		}
	}
	needsFullText := false
	for _, marker := range []string{"原文", "全文", "完整内容", "全书"} {
		if strings.Contains(question, marker) {
			needsFullText = true
			break
		}
	}
	if !needsFullText {
		return false
	}
	for _, marker := range []string{"补充", "添加", "写入", "编辑", "修改", "整理", "沉淀", "到文档"} {
		if strings.Contains(question, marker) {
			return true
		}
	}
	return false
}

func callWebSearchTool(ctx context.Context, arguments Object) (Object, error) {
	query, _ := arguments["query"].(string)
	query = strings.TrimSpace(query)
	if query == "" || len(query) > maxWebSearchQueryBytes {
		return Object{"query": query}, errors.New("query 参数无效")
	}
	results, err := webSearchFetcher(ctx, query)
	if err != nil {
		return Object{"query": query}, err
	}
	if len(results) == 0 {
		return Object{"query": query, "results": []webSearchResult{}}, errors.New("没有找到相关网页")
	}
	if len(results) > maxWebSearchResults {
		results = results[:maxWebSearchResults]
	}
	return Object{
		"query":   query,
		"results": results,
		"note":    "搜索结果只用于定位来源。请调用 fetch_web_page 打开候选链接，核对正文与要编辑的内容后再下结论。",
	}, nil
}

func searchWeb(ctx context.Context, query string) ([]webSearchResult, error) {
	endpoint, err := url.Parse(webSearchEndpoint)
	if err != nil {
		return nil, err
	}
	params := endpoint.Query()
	params.Set("q", query)
	endpoint.RawQuery = params.Encode()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	request.Header.Set("Accept", "text/html,application/xhtml+xml")
	request.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	response, err := webHTTPClient().Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("搜索服务返回 HTTP %d", response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxWebResponseBytes))
	if err != nil {
		return nil, err
	}
	return parseWebSearchResults(string(raw), endpoint)
}

func parseWebSearchResults(raw string, base *url.URL) ([]webSearchResult, error) {
	doc, err := nethtml.Parse(strings.NewReader(raw))
	if err != nil || doc == nil {
		return nil, errors.New("搜索页面无法解析")
	}
	results := []webSearchResult{}
	seen := map[string]bool{}
	var walk func(*nethtml.Node)
	walk = func(node *nethtml.Node) {
		if len(results) >= maxWebSearchResults {
			return
		}
		if node.Type == nethtml.ElementNode && node.Data == "li" && webNodeHasClass(node, "res-list") {
			if result, ok := parseWebSearchResultNode(node, base); ok && !seen[result.URL] {
				seen[result.URL] = true
				results = append(results, result)
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(doc)
	return results, nil
}

func parseWebSearchResultNode(node *nethtml.Node, base *url.URL) (webSearchResult, bool) {
	heading := webNodeByClass(node, "res-title")
	if heading == nil {
		return webSearchResult{}, false
	}
	anchor := webFirstElement(heading, "a")
	if anchor == nil {
		return webSearchResult{}, false
	}
	title := limitTextBytes(webNodeText(anchor), 300)
	if title == "" {
		return webSearchResult{}, false
	}
	rawURL := webNodeAttribute(anchor, "data-mdurl")
	if rawURL == "" {
		rawURL = webNodeAttribute(anchor, "href")
	}
	resolved, ok := webSearchResultURL(rawURL, base)
	if !ok {
		return webSearchResult{}, false
	}
	snippet := ""
	for _, class := range []string{"res-desc", "res-list-summary", "res-abstract"} {
		if target := webNodeByClass(node, class); target != nil {
			snippet = limitTextBytes(webNodeText(target), 600)
			if snippet != "" {
				break
			}
		}
	}
	return webSearchResult{Title: title, URL: resolved, Snippet: snippet}, true
}

func webSearchResultURL(raw string, base *url.URL) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "#") {
		return "", false
	}
	lower := strings.ToLower(raw)
	for _, prefix := range []string{"javascript:", "mailto:", "tel:", "data:", "blob:"} {
		if strings.HasPrefix(lower, prefix) {
			return "", false
		}
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	if base != nil {
		ref = base.ResolveReference(ref)
	}
	if ref.Host == "" || ref.User != nil || (ref.Scheme != "http" && ref.Scheme != "https") || webAssetPath(ref.Path) {
		return "", false
	}
	ref.Fragment, ref.RawFragment = "", ""
	return ref.String(), true
}

func webNodeByClass(node *nethtml.Node, class string) *nethtml.Node {
	if node.Type == nethtml.ElementNode && webNodeHasClass(node, class) {
		return node
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if found := webNodeByClass(child, class); found != nil {
			return found
		}
	}
	return nil
}

func webNodeHasClass(node *nethtml.Node, class string) bool {
	for _, attr := range node.Attr {
		if attr.Key != "class" {
			continue
		}
		for _, value := range strings.Fields(attr.Val) {
			if value == class {
				return true
			}
		}
	}
	return false
}

func webFirstElement(node *nethtml.Node, name string) *nethtml.Node {
	if node.Type == nethtml.ElementNode && node.Data == name {
		return node
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if found := webFirstElement(child, name); found != nil {
			return found
		}
	}
	return nil
}

func webNodeAttribute(node *nethtml.Node, name string) string {
	for _, attr := range node.Attr {
		if attr.Key == name {
			return attr.Val
		}
	}
	return ""
}

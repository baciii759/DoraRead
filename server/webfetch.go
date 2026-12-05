package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/baciii759/DoraEval/sdk/go/doraeval"
)

const (
	maxQuestionURLs     = 3
	maxWebPageBytes     = 48 << 10
	maxWebTotalBytes    = 120 << 10
	maxWebResponseBytes = 3 << 20
)

var (
	webURLPattern   = regexp.MustCompile(`https?://[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+`)
	webIntent       = regexp.MustCompile(`(?i)这个链接|该链接|链接内容|这个页面|该页面|网页|打开|浏览|访问|看一下|看看|browse|open (the|this) (link|page)|fetch`)
	webPageFetcher  = fetchWebPage
	webSkipTags     = map[string]bool{"script": true, "style": true, "noscript": true, "svg": true, "template": true, "iframe": true, "canvas": true}
	webBlockTags    = map[string]bool{"p": true, "div": true, "section": true, "article": true, "header": true, "footer": true, "main": true, "aside": true, "nav": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "tr": true, "br": true, "pre": true, "blockquote": true, "table": true, "ul": true, "ol": true}
	webPageCache    = struct {
		sync.Mutex
		items map[string]webCacheItem
	}{items: map[string]webCacheItem{}}
)

type webPage struct {
	URL   string `json:"url"`
	Host  string `json:"host"`
	Title string `json:"title,omitempty"`
	Text  string `json:"text"`
	Note  string `json:"note,omitempty"`
}

type webCacheItem struct {
	page   webPage
	expiry time.Time
}

func webHTTPClient() *http.Client {
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           safeWebDial,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		DisableKeepAlives:     true,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   25 * time.Second,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= 4 {
				return errors.New("重定向次数过多")
			}
			if request.URL.Scheme != "http" && request.URL.Scheme != "https" {
				return errors.New("只允许 http/https 跳转")
			}
			return nil
		},
	}
}

func safeWebDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || host == "" {
		return nil, errors.New("目标地址无效")
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if ip := net.ParseIP(host); ip != nil {
		if blockedWebIP(ip) {
			return nil, errors.New("目标地址不允许访问")
		}
		return dialer.DialContext(ctx, network, address)
	}
	if blockedWebHost(host) {
		return nil, errors.New("目标地址不允许访问")
	}
	addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, errors.New("无法解析目标域名")
	}
	var last error
	for _, item := range addresses {
		if blockedWebIP(item.IP) {
			continue
		}
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(item.IP.String(), port))
		if dialErr == nil {
			return conn, nil
		}
		last = dialErr
	}
	if last != nil {
		return nil, last
	}
	return nil, errors.New("目标地址不允许访问")
}

func blockedWebHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal")
}

func blockedWebIP(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return true
	}
	if v4 := ip.To4(); v4 != nil && v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
		return true
	}
	return false
}

func extractWebURLs(text string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, match := range webURLPattern.FindAllString(text, -1) {
		value := strings.TrimRight(match, ".,;:!?)]}>'\"")
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
		if len(out) >= maxQuestionURLs {
			break
		}
	}
	return out
}

// questionURLs looks at the current message first, then falls back to recent
// questions when the user refers back to a link without repeating it.
func questionURLs(question string, history []AITurn) []string {
	urls := extractWebURLs(question)
	if len(urls) > 0 || !webIntent.MatchString(question) {
		return urls
	}
	for index := len(history) - 1; index >= 0 && index >= len(history)-3; index-- {
		if urls = extractWebURLs(history[index].Question); len(urls) > 0 {
			return urls
		}
	}
	return nil
}

func (s *Server) fetchQuestionPages(ctx context.Context, question string, history []AITurn, trace *aiTrace) []webPage {
	urls := questionURLs(question, history)
	pages := []webPage{}
	total := 0
	for _, raw := range urls {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" {
			continue
		}
		span := trace.startSpan(doraeval.SpanRetriever, "fetch web page "+parsed.Host, raw)
		page, fetchErr := webPageFetcher(ctx, raw)
		if fetchErr != nil {
			page = webPage{URL: raw, Host: parsed.Host, Title: parsed.Host, Text: "抓取失败：" + publicErrorText(fetchErr), Note: "服务端抓取失败，请按失败原因说明，不要编造页面内容。"}
		}
		span.End(fmt.Sprintf("%d bytes", len(page.Text)), fetchErr)
		if total+len(page.Text) > maxWebTotalBytes {
			page.Text = limitTextBytes(page.Text, maxWebTotalBytes-total)
		}
		total += len(page.Text)
		pages = append(pages, page)
		if total >= maxWebTotalBytes {
			break
		}
	}
	return pages
}

func publicErrorText(err error) string {
	return err.Error()
}

func fetchWebPage(ctx context.Context, raw string) (webPage, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return webPage{}, errors.New("只支持 http/https 链接")
	}
	cacheKey := parsed.String()
	webPageCache.Lock()
	if item, ok := webPageCache.items[cacheKey]; ok && time.Now().Before(item.expiry) {
		webPageCache.Unlock()
		return item.page, nil
	}
	webPageCache.Unlock()

	page, err := fetchWebPageUncached(ctx, parsed)
	if err != nil {
		return webPage{}, err
	}
	page.URL, page.Host = parsed.String(), parsed.Host
	webPageCache.Lock()
	now := time.Now()
	for key, item := range webPageCache.items {
		if now.After(item.expiry) {
			delete(webPageCache.items, key)
		}
	}
	if len(webPageCache.items) >= 64 {
		for key := range webPageCache.items {
			delete(webPageCache.items, key)
			break
		}
	}
	webPageCache.items[cacheKey] = webCacheItem{page: page, expiry: now.Add(10 * time.Minute)}
	webPageCache.Unlock()
	return page, nil
}

func fetchWebPageUncached(ctx context.Context, parsed *url.URL) (webPage, error) {
	if owner, repo, ok := githubRepo(parsed); ok {
		if page, err := fetchGitHubReadme(ctx, owner, repo); err == nil {
			page.Host = parsed.Host
			return page, nil
		}
	}
	if owner, repo, ok := giteeRepo(parsed); ok {
		if page, err := fetchGiteeReadme(ctx, owner, repo); err == nil {
			page.Host = parsed.Host
			return page, nil
		}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return webPage{}, err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (compatible; DoraRead/1.0)")
	request.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain,application/json;q=0.9,*/*;q=0.5")
	response, err := webHTTPClient().Do(request)
	if err != nil {
		return webPage{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return webPage{}, fmt.Errorf("HTTP %d", response.StatusCode)
	}
	kind, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if kind != "" && !strings.HasPrefix(kind, "text/") && kind != "application/json" && kind != "application/xhtml+xml" && kind != "application/xml" {
		return webPage{}, fmt.Errorf("不支持的内容类型 %s", kind)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxWebResponseBytes))
	if err != nil {
		return webPage{}, err
	}
	title, text := "", string(raw)
	if strings.Contains(kind, "html") || strings.Contains(string(raw[:min(len(raw), 512)]), "<html") {
		title, text = htmlToText(string(raw))
	}
	if strings.TrimSpace(text) == "" {
		return webPage{}, errors.New("页面没有可读取的文本")
	}
	if title == "" {
		title = parsed.Host + parsed.Path
	}
	return webPage{Title: title, Text: limitTextBytes(text, maxWebPageBytes)}, nil
}

func githubRepo(parsed *url.URL) (string, string, bool) {
	if parsed.Host != "github.com" && parsed.Host != "www.github.com" {
		return "", "", false
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], strings.TrimSuffix(parts[1], ".git"), true
}

func giteeRepo(parsed *url.URL) (string, string, bool) {
	if parsed.Host != "gitee.com" && parsed.Host != "www.gitee.com" {
		return "", "", false
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], strings.TrimSuffix(parts[1], ".git"), true
}

func fetchGitHubReadme(ctx context.Context, owner, repo string) (webPage, error) {
	target := "https://api.github.com/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/readme"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return webPage{}, err
	}
	request.Header.Set("Accept", "application/vnd.github.raw")
	request.Header.Set("User-Agent", "DoraRead/1.0")
	if token := strings.TrimSpace(os.Getenv("FOLIO_GITHUB_TOKEN")); token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := webHTTPClient().Do(request)
	if err != nil {
		return webPage{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return webPage{}, fmt.Errorf("GitHub README HTTP %d", response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxWebResponseBytes))
	if err != nil {
		return webPage{}, err
	}
	text := limitTextBytes(string(raw), maxWebPageBytes)
	return webPage{Title: owner + "/" + repo + " README", Text: text}, nil
}

func fetchGiteeReadme(ctx context.Context, owner, repo string) (webPage, error) {
	target := "https://gitee.com/api/v5/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/readme"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return webPage{}, err
	}
	request.Header.Set("User-Agent", "DoraRead/1.0")
	response, err := webHTTPClient().Do(request)
	if err != nil {
		return webPage{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return webPage{}, fmt.Errorf("Gitee README HTTP %d", response.StatusCode)
	}
	var payload struct {
		Name    string `json:"name"`
		Content string `json:"content"`
	}
	if err = json.NewDecoder(io.LimitReader(response.Body, maxWebResponseBytes)).Decode(&payload); err != nil {
		return webPage{}, err
	}
	decoded, err := base64.StdEncoding.DecodeString(payload.Content)
	if err != nil {
		return webPage{}, err
	}
	title := owner + "/" + repo + " README"
	if payload.Name != "" {
		title = owner + "/" + repo + " " + payload.Name
	}
	return webPage{Title: title, Text: limitTextBytes(string(decoded), maxWebPageBytes)}, nil
}

func htmlToText(raw string) (string, string) {
	lower := strings.ToLower(raw)
	title := ""
	var out strings.Builder
	for i := 0; i < len(raw); {
		if i >= len(raw) {
			break
		}
		offset := strings.IndexByte(raw[i:], '<')
		if offset < 0 {
			out.WriteString(html.UnescapeString(raw[i:]))
			break
		}
		if offset > 0 {
			out.WriteString(html.UnescapeString(raw[i : i+offset]))
		}
		i += offset
		if strings.HasPrefix(raw[i:], "<!--") {
			end := strings.Index(raw[i:], "-->")
			if end < 0 {
				break
			}
			i += end + 3
			continue
		}
		end := strings.IndexByte(raw[i:], '>')
		if end < 0 {
			break
		}
		name := htmlTagName(raw[i+1 : i+end])
		i += end + 1
		if name == "" {
			continue
		}
		if name == "title" {
			if closeAt := strings.Index(lower[i:], "</title"); closeAt >= 0 {
				title = strings.TrimSpace(html.UnescapeString(raw[i : i+closeAt]))
				if end = strings.IndexByte(raw[i+closeAt:], '>'); end >= 0 {
					i += closeAt + end + 1
				} else {
					i += closeAt
				}
			}
			continue
		}
		if webSkipTags[name] {
			if closeAt := strings.Index(lower[i:], "</"+name); closeAt >= 0 {
				i += closeAt
				if end = strings.IndexByte(raw[i:], '>'); end >= 0 {
					i += end + 1
				}
			}
			continue
		}
		if name == "li" {
			out.WriteString("\n- ")
			continue
		}
		if webBlockTags[name] {
			out.WriteString("\n")
		}
	}
	return title, normalizeWebText(out.String())
}

func htmlTagName(tag string) string {
	tag = strings.TrimSpace(tag)
	if tag == "" || strings.HasPrefix(tag, "!") || strings.HasPrefix(tag, "?") {
		return ""
	}
	tag = strings.TrimPrefix(tag, "/")
	for index, char := range tag {
		if char == ' ' || char == '\t' || char == '\n' || char == '\r' || char == '/' || char == '>' {
			tag = tag[:index]
			break
		}
	}
	return strings.ToLower(tag)
}

func normalizeWebText(value string) string {
	value = strings.ReplaceAll(value, "\u00a0", " ")
	lines := strings.Split(value, "\n")
	cleaned := make([]string, 0, len(lines))
	blank := 0
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			blank++
			if blank > 1 {
				continue
			}
		} else {
			blank = 0
		}
		cleaned = append(cleaned, line)
	}
	return strings.TrimSpace(strings.Join(cleaned, "\n"))
}

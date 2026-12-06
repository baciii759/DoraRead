package main

import (
	"archive/zip"
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Object = map[string]any
type Document struct {
	PDF       *PDFMetadata      `json:"pdf,omitempty"`
	OriginPDF string            `json:"originPdf,omitempty"`
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Title     string            `json:"title"`
	Version   string            `json:"version"`
	Modified  int64             `json:"modifiedAt"`
	Readonly  bool              `json:"readonly"`
	SourceKey string            `json:"sourceKey,omitempty"`
	Assets    map[string]string `json:"assets"`
	State     Object            `json:"state"`
	Revision  int64             `json:"revision"`
}
type Recent struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Title  string `json:"title"`
	Opened int64  `json:"openedAt"`
	Pinned bool   `json:"pinned"`
}
type Session struct {
	Paths  []string `json:"paths"`
	Active string   `json:"active"`
}
type Library struct {
	Version        int                  `json:"version"`
	Sequence       int64                `json:"sequence"`
	Documents      map[string]*Document `json:"documents"`
	Recents        []Recent             `json:"recents"`
	Prefs          Object               `json:"prefs"`
	Sessions       map[string]Session   `json:"sessions"`
	DefaultSession Session              `json:"defaultSession"`
}
type Account struct {
	Username     string `json:"username"`
	Salt         string `json:"salt"`
	PasswordHash string `json:"passwordHash"`
	SigningKey   string `json:"signingKey"`
}
type Server struct {
	contextPolicy        *ContextPolicy
	mcpRegistryMu        sync.Mutex
	contextMu            sync.Mutex
	contextActive        map[string]bool
	mu                   sync.Mutex
	data, static, origin string
	db                   *sql.DB
	pendingBlobs         map[blobKey][]byte
	library              Library
	account              Account
	failures             map[string][]time.Time
	ai                   *AIBridge
	jev                  *JevClient
	dora                 *DoraEvalService
}
type apiError struct {
	Code    int
	Message string
}

func (e apiError) Error() string       { return e.Message }
func fail(code int, text string) error { return apiError{code, text} }

var appVersion = "dev"
var buildCommit = "dev"

const (
	sessionCookieName = "doraread_session"
	legacyCookieName  = "folio_session"
	requestHeader     = "X-DoraRead-Request"
	legacyRequestHdr  = "X-Folio-Request"
)

func now() int64                   { return time.Now().UnixMilli() }
func digest(content []byte) string { h := sha256.Sum256(content); return hex.EncodeToString(h[:]) }
func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func emptyState() Object {
	return Object{"comments": []any{}, "bookmarks": []any{}, "scroll": float64(0)}
}
func defaultPrefs() Object {
	return Object{"theme": "light", "fontSize": float64(17), "lineHeight": 1.9, "contentWidth": float64(740), "fontFamily": "sans", "sidebar": true, "comments": true, "author": "我", "restoreSession": true, "showLineNumbers": true}
}
func clone[T any](v T) T { b, _ := json.Marshal(v); var out T; _ = json.Unmarshal(b, &out); return out }
func readJSON(file string, v any) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
func atomicJSON(file string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(file); err == nil && json.Valid(old) {
		if err = os.WriteFile(file+".bak", old, 0600); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(file+".tmp", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(file+".tmp", file); err != nil {
		return err
	}
	if d, e := os.Open(filepath.Dir(file)); e == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func loadServer(data, static, origin string) (*Server, error) {
	if err := os.MkdirAll(data, 0700); err != nil {
		return nil, err
	}
	s := &Server{data: data, static: static, origin: strings.TrimRight(origin, "/"), failures: map[string][]time.Time{}, pendingBlobs: map[blobKey][]byte{}}
	if err := readJSON(filepath.Join(data, "account.json"), &s.account); err != nil {
		return nil, errors.New("account.json is missing; initialize the owner first")
	}
	db, err := openDatabase(data)
	if err != nil {
		return nil, err
	}
	s.db = db
	if err = s.loadLibrary(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.configureContextPolicy(); err != nil {
		return nil, err
	}
	if err := s.configureAI(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if s.jev, err = configureJev(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if s.dora, err = configureDoraEval(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}
func makeAccount(data, username, password string) error {
	if len(password) < 16 {
		return errors.New("password must contain at least 16 characters")
	}
	file := filepath.Join(data, "account.json")
	if _, e := os.Stat(file); e == nil {
		return errors.New("account already exists")
	}
	salt := randomToken(24)
	key, err := pbkdf2.Key(sha256.New, password, []byte(salt), 600000, 32)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(data, 0700); err != nil {
		return err
	}
	return atomicJSON(file, Account{username, salt, hex.EncodeToString(key), randomToken(32)})
}
func (s *Server) sessionCookie() string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d:%s", time.Now().Add(90*24*time.Hour).Unix(), randomToken(24))))
	h := hmac.New(sha256.New, []byte(s.account.SigningKey))
	_, _ = h.Write([]byte(payload))
	return payload + "." + hex.EncodeToString(h.Sum(nil))
}
func (s *Server) authenticated(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		cookie, err = r.Cookie(legacyCookieName)
	}
	if err != nil {
		return false
	}
	parts := strings.Split(cookie.Value, ".")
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
	exp, err := strconv.ParseInt(strings.SplitN(string(payload), ":", 2)[0], 10, 64)
	return err == nil && time.Now().Unix() < exp
}
func jsonResponse(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func decodeBody(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 48<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		return fail(400, "请求内容无法读取或超出大小限制")
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return fail(400, "请求格式无效")
	}
	return nil
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	if r.URL.Path == "/mcp" {
		s.serveMCP(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != "GET" && r.Method != "HEAD" {
			origin := r.Header.Get("Origin")
			if origin != "" && origin != s.origin {
				jsonResponse(w, 403, Object{"error": "请求来源不匹配"})
				return
			}
			if r.Header.Get(requestHeader) != "1" && r.Header.Get(legacyRequestHdr) != "1" {
				jsonResponse(w, 403, Object{"error": "缺少请求校验"})
				return
			}
		}
		if r.URL.Path == "/api/health" {
			jsonResponse(w, 200, Object{"ok": true, "version": appVersion, "commit": buildCommit, "storage": "sqlite"})
			return
		}
		if r.URL.Path == "/api/login" {
			s.login(w, r)
			return
		}
		if !s.authenticated(r) {
			jsonResponse(w, 401, Object{"error": "请先登录 DoraRead"})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/ai/") {
			s.serveAI(w, r)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		// SQLite commits metadata, annotations and bodies together. Restore staged
		// state on validation/I/O errors, without reverting an already committed write.
		before := Library{}
		var beforeBlobs map[blobKey][]byte
		if r.Method != "GET" {
			before = clone(s.library)
			beforeBlobs = maps.Clone(s.pendingBlobs)
		}
		value, err := s.api(w, r)
		if err != nil {
			if r.Method != "GET" && s.library.Sequence == before.Sequence {
				s.library = before
				s.pendingBlobs = beforeBlobs
			}
			code := 500
			var api apiError
			if errors.As(err, &api) {
				code = api.Code
			} else {
				log.Printf("request failed: %s %s: %v", r.Method, r.URL.Path, err)
			}
			jsonResponse(w, code, Object{"error": err.Error()})
			return
		}
		if value != nil {
			jsonResponse(w, 200, value)
		}
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		http.Error(w, "Method not allowed", 405)
		return
	}
	clean := path.Clean(r.URL.Path)
	if strings.Contains(clean, "..") || strings.HasPrefix(clean, "/.") {
		http.NotFound(w, r)
		return
	}
	if clean == "/" {
		w.Header().Set("Cache-Control", "no-cache")
	} else if strings.HasPrefix(clean, "/assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.FileServer(http.Dir(s.static)).ServeHTTP(w, r)
}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		jsonResponse(w, 405, Object{"error": "请使用 POST"})
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" && host == "127.0.0.1" {
		host = strings.TrimSpace(strings.Split(forwarded, ",")[0])
	}
	s.mu.Lock()
	recent := []time.Time{}
	for _, t := range s.failures[host] {
		if time.Since(t) < 15*time.Minute {
			recent = append(recent, t)
		}
	}
	s.failures[host] = recent
	if len(recent) >= 10 {
		s.mu.Unlock()
		jsonResponse(w, 429, Object{"error": "登录尝试过多，请在 15 分钟后重试"})
		return
	}
	s.mu.Unlock()
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeBody(w, r, &input); err != nil {
		jsonResponse(w, 400, Object{"error": "登录信息无效"})
		return
	}
	if len(input.Password) > 1000 {
		jsonResponse(w, 400, Object{"error": "登录信息无效"})
		return
	}
	actual, _ := pbkdf2.Key(sha256.New, input.Password, []byte(s.account.Salt), 600000, 32)
	expected, _ := hex.DecodeString(s.account.PasswordHash)
	if subtle.ConstantTimeCompare(actual, expected) != 1 || input.Username != s.account.Username {
		s.mu.Lock()
		if len(s.failures) > 10000 {
			s.failures = map[string][]time.Time{}
		}
		s.failures[host] = append(s.failures[host], time.Now())
		s.mu.Unlock()
		jsonResponse(w, 401, Object{"error": "用户名或密码不正确"})
		return
	}
	s.mu.Lock()
	delete(s.failures, host)
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: s.sessionCookie(), Path: "/", HttpOnly: true, Secure: strings.HasPrefix(s.origin, "https:"), SameSite: http.SameSiteStrictMode, MaxAge: 90 * 86400})
	jsonResponse(w, 200, Object{"username": s.account.Username})
}
func (s *Server) touch(d *Document) {
	key := "cloud:" + d.ID
	pinned := false
	next := []Recent{}
	for _, r := range s.library.Recents {
		if r.Path == key {
			pinned = r.Pinned
		} else {
			next = append(next, r)
		}
	}
	s.library.Recents = append([]Recent{{key, d.Name, d.Title, now(), pinned}}, next...)
	count := 0
	limited := []Recent{}
	for _, r := range s.library.Recents {
		if r.Pinned || count < 40 {
			limited = append(limited, r)
			if !r.Pinned {
				count++
			}
		}
	}
	s.library.Recents = limited
}
func (s *Server) document(id string) (*Document, error) {
	id = strings.TrimPrefix(id, "cloud:")
	d := s.library.Documents[id]
	if d == nil {
		return nil, fail(404, "文档不存在")
	}
	return d, nil
}
func (s *Server) contents(d *Document) ([]byte, error) {
	return s.readBlob(d.ID, "content", d.Version)
}
func (s *Server) view(d *Document) (Object, error) {
	b, e := s.contents(d)
	if e != nil {
		return nil, e
	}
	view := Object{"path": "cloud:" + d.ID, "name": d.Name, "content": string(b), "version": d.Version, "modifiedAt": d.Modified, "assetBase": "/api/assets/" + d.ID + "/", "state": d.State, "readonly": d.Readonly, "revision": d.Revision}
	if d.PDF != nil {
		view["kind"] = "pdf"
		metadata := clone(*d.PDF)
		view["pdf"] = metadata
		view["sourceURL"] = "/api/documents/" + d.ID + "/pdf?v=" + d.PDF.Hash
	}
	if d.OriginPDF != "" {
		view["originPdf"] = "cloud:" + d.OriginPDF
	}
	return view, nil
}
func (s *Server) views() ([]Object, error) {
	docs := []Object{}
	for _, d := range s.library.Documents {
		v, e := s.view(d)
		if e != nil {
			return nil, e
		}
		docs = append(docs, v)
	}
	return docs, nil
}
func (s *Server) session(device string) Session {
	if v, ok := s.library.Sessions[device]; ok {
		return v
	}
	return s.library.DefaultSession
}
func validateState(state Object) error {
	if state == nil {
		return fail(400, "批注格式无效")
	}
	comments, ok := state["comments"].([]any)
	if !ok {
		return fail(400, "评论格式无效")
	}
	bookmarks, ok := state["bookmarks"].([]any)
	if !ok {
		return fail(400, "书签格式无效")
	}
	anchorOK := func(value any) bool {
		a, ok := value.(map[string]any)
		if !ok {
			return false
		}
		quote, _ := a["quote"].(string)
		prefix, pok := a["prefix"].(string)
		suffix, sok := a["suffix"].(string)
		start, ok := a["start"].(float64)
		if page, exists := a["page"]; exists {
			number, ok := page.(float64)
			if !ok || number < 1 || number > 2000 || number != float64(int(number)) {
				return false
			}
		}
		return quote != "" && len(quote) <= 80000 && pok && sok && len(prefix) <= 400 && len(suffix) <= 400 && ok && start >= 0 && start == float64(int64(start))
	}
	ids := map[string]bool{}
	validID := func(v any) bool {
		id, ok := v.(string)
		if !ok || id == "" || len(id) > 100 || ids[id] {
			return false
		}
		ids[id] = true
		return true
	}
	for _, value := range comments {
		thread, ok := value.(map[string]any)
		if !ok || !validID(thread["id"]) || !anchorOK(thread["anchor"]) {
			return fail(400, "评论格式无效")
		}
		if _, ok := thread["resolved"].(bool); !ok {
			return fail(400, "评论状态无效")
		}
		messages, ok := thread["messages"].([]any)
		if !ok || len(messages) == 0 {
			return fail(400, "评论内容不能为空")
		}
		for _, v := range messages {
			m, ok := v.(map[string]any)
			if !ok || !validID(m["id"]) {
				return fail(400, "回复格式无效")
			}
			text, _ := m["text"].(string)
			author, ok := m["author"].(string)
			_, timeOK := m["createdAt"].(float64)
			if strings.TrimSpace(text) == "" || len(text) > 80000 || !ok || len(author) > 400 || !timeOK {
				return fail(400, "回复格式无效")
			}
		}
	}
	for _, value := range bookmarks {
		b, ok := value.(map[string]any)
		if !ok || !validID(b["id"]) || !anchorOK(b["anchor"]) {
			return fail(400, "书签格式无效")
		}
	}
	if raw, exists := state["highlights"]; exists && raw != nil {
		highlights, ok := raw.([]any)
		if !ok {
			return fail(400, "高亮格式无效")
		}
		for _, value := range highlights {
			highlight, ok := value.(map[string]any)
			if !ok || !validID(highlight["id"]) || !anchorOK(highlight["anchor"]) {
				return fail(400, "高亮格式无效")
			}
			if _, ok := highlight["createdAt"].(float64); !ok {
				return fail(400, "高亮时间无效")
			}
		}
	}
	b, _ := json.Marshal(state)
	if len(b) > 8<<20 {
		return fail(413, "批注资料过大")
	}
	if value, exists := state["pdf"]; exists && !validatePDFView(value) {
		return fail(400, "PDF 阅读位置无效")
	}
	scroll, ok := state["scroll"].(float64)
	if !ok || scroll < 0 || scroll > 1 {
		return fail(400, "阅读位置无效")
	}
	return nil
}

// Three-way merges preserve independent comments/replies from different clients.
// A concurrent edit to the same field is rejected, so the caller can retain its draft.
func merge(base, current, next any, field string) (any, error) {
	if reflect.DeepEqual(base, next) {
		return current, nil
	}
	if reflect.DeepEqual(base, current) || reflect.DeepEqual(current, next) {
		return next, nil
	}
	if field == "scroll" || field == "pdf" {
		return next, nil
	}
	b, bok := base.(map[string]any)
	c, cok := current.(map[string]any)
	n, nok := next.(map[string]any)
	if bok && cok && nok {
		out := clone(c)
		keys := map[string]bool{}
		for k := range b {
			keys[k] = true
		}
		for k := range n {
			keys[k] = true
		}
		for k := range keys {
			if k == "editedAt" {
				if value, ok := n[k]; ok {
					out[k] = value
				}
				continue
			}
			v, e := merge(b[k], c[k], n[k], k)
			if e != nil {
				return nil, e
			}
			if v == nil {
				delete(out, k)
			} else {
				out[k] = v
			}
		}
		return out, nil
	}
	ba, bok := base.([]any)
	ca, cok := current.([]any)
	na, nok := next.([]any)
	if bok && cok && nok {
		index := func(values []any) (map[string]any, error) {
			out := map[string]any{}
			for _, v := range values {
				m, ok := v.(map[string]any)
				if !ok {
					return nil, errors.New("not keyed")
				}
				id, ok := m["id"].(string)
				if !ok || id == "" {
					return nil, errors.New("not keyed")
				}
				out[id] = v
			}
			return out, nil
		}
		bi, be := index(ba)
		ci, ce := index(ca)
		ni, ne := index(na)
		if be == nil && ce == nil && ne == nil {
			result := []any{}
			seen := map[string]bool{}
			order := append(append([]any{}, ca...), na...)
			for _, v := range order {
				id := v.(map[string]any)["id"].(string)
				if seen[id] {
					continue
				}
				seen[id] = true
				m, e := merge(bi[id], ci[id], ni[id], field)
				if e != nil {
					return nil, e
				}
				if m != nil {
					result = append(result, m)
				}
			}
			return result, nil
		}
	}
	return nil, fail(409, "同一内容已在另一端修改，当前修改已保留。请重新载入后再保存")
}
func safeAsset(value string) (string, bool) {
	decoded, err := url.PathUnescape(value)
	if err != nil {
		return "", false
	}
	clean := path.Clean(decoded)
	if clean == "." || strings.HasPrefix(clean, "/") || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "\\") || strings.ContainsRune(clean, 0) {
		return "", false
	}
	ext := strings.ToLower(path.Ext(clean))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".svg", ".bmp", ".ico":
		return clean, true
	}
	return "", false
}
func validName(name string) bool {
	name = path.Base(name)
	if name == "" || len(name) > 250 {
		return false
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdown", ".mkd", ".txt":
		return true
	}
	return false
}
func titleFor(name, content string) string {
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "# "))
		}
	}
	return strings.TrimSuffix(name, path.Ext(name))
}

type Import struct {
	Name      string `json:"name"`
	Content   string `json:"content"`
	State     Object `json:"state"`
	SourceKey string `json:"sourceKey"`
	Force     bool   `json:"force"`
	Assets    []struct {
		Path string `json:"path"`
		Data string `json:"data"`
	} `json:"assets"`
}

func (s *Server) importDocument(input Import) (*Document, error) {
	if !validName(input.Name) || path.Base(input.Name) != input.Name {
		return nil, fail(400, "文件名无效")
	}
	if len(input.Content) > 20<<20 {
		return nil, fail(413, "文档超过 20 MB")
	}
	version := digest([]byte(input.Content))
	if !input.Force {
		for _, d := range s.library.Documents {
			if input.SourceKey != "" && d.SourceKey == input.SourceKey || d.Name == input.Name && d.Version == version {
				s.touch(d)
				return d, nil
			}
		}
	}
	state := input.State
	if state == nil {
		state = emptyState()
	}
	if err := validateState(state); err != nil {
		return nil, err
	}
	d := &Document{ID: randomToken(16), Name: input.Name, Title: titleFor(input.Name, input.Content), Version: version, Modified: now(), SourceKey: input.SourceKey, Assets: map[string]string{}, State: state, Revision: 1}
	s.stageBlob(d.ID, "content", version, []byte(input.Content))
	total := 0
	if len(input.Assets) > 100 {
		return nil, fail(400, "图片数量超过 100 张")
	}
	for _, asset := range input.Assets {
		name, ok := safeAsset(asset.Path)
		if !ok {
			return nil, fail(400, "图片路径无效")
		}
		b, e := base64.StdEncoding.DecodeString(asset.Data)
		if e != nil {
			return nil, fail(400, "图片数据无效")
		}
		total += len(b)
		if total > 20<<20 {
			return nil, fail(413, "图片总大小超过 20 MB")
		}
		file := digest(b) + path.Ext(name)
		s.stageBlob(d.ID, "asset", file, b)
		d.Assets[name] = file
	}
	s.library.Documents[d.ID] = d
	s.touch(d)
	return d, nil
}

func (s *Server) createDocument(input string) (*Document, error) {
	title := strings.TrimSpace(input)
	if ext := path.Ext(title); ext != "" {
		switch strings.ToLower(ext) {
		case ".md", ".markdown", ".mdown", ".mkd", ".txt":
			title = strings.TrimSpace(strings.TrimSuffix(title, path.Ext(title)))
		}
	}
	if title == "" || title == "." || title == ".." || len(title) > 240 {
		return nil, fail(400, "请输入 1 到 240 字节的文档名称")
	}
	for _, r := range title {
		if r < 32 || r == 127 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return nil, fail(400, "文档名称不能包含路径分隔符或特殊字符")
		}
	}
	names := map[string]bool{}
	for _, d := range s.library.Documents {
		names[strings.ToLower(d.Name)] = true
	}
	name := title + ".md"
	for index := 2; names[strings.ToLower(name)]; index++ {
		name = fmt.Sprintf("%s %d.md", title, index)
	}
	return s.importDocument(Import{Name: name, Content: "# " + title + "\n\n", Force: true})
}
func (s *Server) api(w http.ResponseWriter, r *http.Request) (any, error) {
	device := r.Header.Get("X-DoraRead-Device")
	if device == "" {
		device = r.Header.Get("X-Folio-Device")
	}
	if len(device) > 100 {
		return nil, fail(400, "设备标识无效")
	}
	if device == "" {
		device = "default"
	}
	switch r.URL.Path {
	case "/api/auth":
		return Object{"username": s.account.Username}, nil
	case "/api/mcp/token":
		if r.Method != "GET" {
			return nil, fail(405, "请求方法不支持")
		}
		return Object{"token": s.mcpToken(), "server": "DoraRead", "url": s.origin + "/mcp"}, nil
	case "/api/logout":
		http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: "", Path: "/", HttpOnly: true, Secure: strings.HasPrefix(s.origin, "https:"), SameSite: http.SameSiteStrictMode, MaxAge: -1})
		http.SetCookie(w, &http.Cookie{Name: legacyCookieName, Value: "", Path: "/", HttpOnly: true, Secure: strings.HasPrefix(s.origin, "https:"), SameSite: http.SameSiteStrictMode, MaxAge: -1})
		return Object{"ok": true}, nil
	case "/api/bootstrap":
		return Object{"prefs": s.library.Prefs, "recents": s.library.Recents, "session": s.session(device), "warning": "", "welcomePath": s.welcome(), "dark": false, "sequence": s.library.Sequence}, nil
	case "/api/sync":
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		if after == s.library.Sequence {
			return Object{"sequence": s.library.Sequence}, nil
		}
		docs, e := s.views()
		return Object{"sequence": s.library.Sequence, "documents": docs, "prefs": s.library.Prefs, "recents": s.library.Recents}, e
	case "/api/prefs":
		if r.Method != "PATCH" {
			return nil, fail(405, "请求方法不支持")
		}
		var prefs Object
		if e := decodeBody(w, r, &prefs); e != nil {
			return nil, e
		}
		for k, v := range prefs {
			switch k {
			case "sidebar", "comments", "restoreSession", "showLineNumbers":
				if _, ok := v.(bool); ok {
					s.library.Prefs[k] = v
				}
			case "theme":
				if v == "light" || v == "dark" || v == "sepia" || v == "system" {
					s.library.Prefs[k] = v
				}
			case "fontFamily":
				if v == "sans" || v == "serif" || v == "mono" {
					s.library.Prefs[k] = v
				}
			case "author":
				if value, ok := v.(string); ok && len(value) <= 160 {
					if strings.TrimSpace(value) == "" {
						value = "我"
					}
					s.library.Prefs[k] = value
				}
			case "fontSize", "contentWidth", "lineHeight":
				if number, ok := v.(float64); ok {
					bounds := map[string][2]float64{"fontSize": {13, 26}, "contentWidth": {540, 1040}, "lineHeight": {1.4, 2.4}}
					limits := bounds[k]
					if number < limits[0] {
						number = limits[0]
					}
					if number > limits[1] {
						number = limits[1]
					}
					s.library.Prefs[k] = number
				}
			}
		}
		return s.library.Prefs, s.persist()
	case "/api/session":
		if r.Method != "PUT" {
			return nil, fail(405, "请求方法不支持")
		}
		var session Session
		if e := decodeBody(w, r, &session); e != nil {
			return nil, e
		}
		if len(session.Paths) > 30 {
			return nil, fail(400, "最多打开 30 份文档")
		}
		for _, p := range session.Paths {
			if _, e := s.document(p); e != nil {
				return nil, e
			}
		}
		s.library.Sessions[device] = session
		s.library.DefaultSession = session
		return true, s.persist()
	case "/api/documents":
		switch r.Method {
		case "GET":
			items := []Object{}
			opened := map[string]int64{}
			for _, item := range s.library.Recents {
				opened[item.Path] = item.Opened
			}
			for _, doc := range s.library.Documents {
				scroll, _ := doc.State["scroll"].(float64)
				comments, _ := doc.State["comments"].([]any)
				item := Object{"path": "cloud:" + doc.ID, "name": doc.Name, "title": doc.Title, "version": doc.Version, "modifiedAt": doc.Modified, "openedAt": opened["cloud:"+doc.ID], "readonly": doc.Readonly, "scroll": scroll, "commentsCount": len(comments)}
				if doc.PDF != nil {
					item["kind"] = "pdf"
					item["pageCount"] = len(doc.PDF.Pages)
				}
				items = append(items, item)
			}
			return Object{"documents": items}, nil
		case "POST":
			var input struct {
				Title string `json:"title"`
			}
			if e := decodeBody(w, r, &input); e != nil {
				return nil, e
			}
			doc, e := s.createDocument(input.Title)
			if e != nil {
				return nil, e
			}
			if e = s.persist(); e != nil {
				return nil, e
			}
			v, e := s.view(doc)
			return Object{"document": v, "recents": s.library.Recents}, e
		}
		return nil, fail(405, "请求方法不支持")
	case "/api/documents/import-pdf":
		if r.Method != "POST" {
			return nil, fail(405, "请求方法不支持")
		}
		var input PDFImport
		if err := decodeBody(w, r, &input); err != nil {
			return nil, err
		}
		doc, err := s.importPDF(input)
		if err != nil {
			return nil, err
		}
		if err = s.persist(); err != nil {
			return nil, err
		}
		return s.view(doc)
	case "/api/documents/import":
		if r.Method != "POST" {
			return nil, fail(405, "请求方法不支持")
		}
		var input Import
		if e := decodeBody(w, r, &input); e != nil {
			return nil, e
		}
		d, e := s.importDocument(input)
		if e != nil {
			return nil, e
		}
		if e = s.persist(); e != nil {
			return nil, e
		}
		return s.view(d)
	case "/api/backup":
		if r.Method != "GET" {
			return nil, fail(405, "请求方法不支持")
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute))
		skills, err := s.skills()
		if err != nil {
			return nil, err
		}
		conversations, err := s.chatBackup()
		if err != nil {
			return nil, err
		}
		sessions, err := s.chatSessionBackup()
		if err != nil {
			return nil, err
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", "attachment; filename=doraread-backup.zip")
		z := zip.NewWriter(w)
		b, _ := json.MarshalIndent(s.library, "", "  ")
		entry, _ := z.Create("library.json")
		_, _ = entry.Write(b)
		if len(skills) > 0 {
			b, _ := json.MarshalIndent(skills, "", "  ")
			entry, _ := z.Create("ai-skills.json")
			_, _ = entry.Write(b)
		}
		if len(conversations) > 0 {
			b, _ := json.MarshalIndent(conversations, "", "  ")
			entry, _ := z.Create("ai-conversations.json")
			_, _ = entry.Write(b)
		}
		if len(sessions) > 0 {
			b, _ := json.MarshalIndent(sessions, "", "  ")
			entry, _ := z.Create("ai-sessions.json")
			_, _ = entry.Write(b)
		}
		for _, d := range s.library.Documents {
			files := map[string]string{d.Version + ".md": d.Version + ".md"}
			for _, file := range d.Assets {
				files[file] = file
			}
			for _, file := range files {
				var b []byte
				var e error
				if file == d.Version+".md" {
					b, e = s.contents(d)
				} else {
					b, e = s.readBlob(d.ID, "asset", file)
				}
				if e != nil {
					_ = z.Close()
					return nil, nil
				}
				entry, e := z.Create("documents/" + d.ID + "/" + file)
				if e == nil {
					_, _ = entry.Write(b)
				}
			}
		}
		rows, err := s.db.Query("SELECT id,name,mime,size,document_id,session_id,content FROM ai_chat_attachments ORDER BY id")
		if err != nil {
			_ = z.Close()
			return nil, err
		}
		attachmentIndex := []Object{}
		for rows.Next() {
			var id, name, kind, docID, sessionID string
			var size int64
			var data []byte
			if err = rows.Scan(&id, &name, &kind, &size, &docID, &sessionID, &data); err != nil {
				rows.Close()
				_ = z.Close()
				return nil, err
			}
			entry, e := z.Create("ai-attachments/" + id + "/" + name)
			if e != nil {
				rows.Close()
				_ = z.Close()
				return nil, e
			}
			if _, e = entry.Write(data); e != nil {
				rows.Close()
				_ = z.Close()
				return nil, e
			}
			attachmentIndex = append(attachmentIndex, Object{"id": id, "name": name, "mime": kind, "size": size, "documentPath": "cloud:" + docID, "sessionId": sessionID})
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			_ = z.Close()
			return nil, err
		}
		if len(attachmentIndex) > 0 {
			entry, _ := z.Create("ai-attachments.json")
			data, _ := json.MarshalIndent(attachmentIndex, "", "  ")
			_, _ = entry.Write(data)
		}
		return nil, z.Close()
	}
	if strings.HasPrefix(r.URL.Path, "/api/assets/") {
		if r.Method != "GET" && r.Method != "HEAD" {
			return nil, fail(405, "请求方法不支持")
		}
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/api/assets/"), "/", 2)
		if len(parts) != 2 {
			return nil, fail(404, "图片不存在")
		}
		d, e := s.document(parts[0])
		if e != nil {
			return nil, e
		}
		key, ok := safeAsset(parts[1])
		if !ok {
			return nil, fail(400, "图片路径无效")
		}
		file, ok := d.Assets[key]
		if !ok {
			return nil, fail(404, "图片不存在")
		}
		b, e := s.readBlob(d.ID, "asset", file)
		if e != nil {
			return nil, e
		}
		media := mime.TypeByExtension(path.Ext(file))
		if media == "" {
			media = "application/octet-stream"
		}
		w.Header().Set("Content-Type", media)
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		_, e = w.Write(b)
		return nil, e
	}
	if strings.HasPrefix(r.URL.Path, "/api/documents/") {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/documents/"), "/")
		d, e := s.document(parts[0])
		if e != nil {
			return nil, e
		}
		if len(parts) == 1 {
			switch r.Method {
			case "GET":
				return s.view(d)
			case "PUT":
				var input struct {
					Content string `json:"content"`
					Version string `json:"version"`
				}
				if e := decodeBody(w, r, &input); e != nil {
					return nil, e
				}
				if d.Readonly {
					return nil, fail(403, readonlyHelp(d))
				}
				if d.Version != input.Version {
					return nil, fail(409, "文件已在另一端修改，当前草稿已保留。请重新载入或另存副本")
				}
				if len(input.Content) > 20<<20 {
					return nil, fail(413, "文档超过 20 MB")
				}
				version := digest([]byte(input.Content))
				s.stageBlob(d.ID, "content", version, []byte(input.Content))
				d.Version = version
				d.Title = titleFor(d.Name, input.Content)
				d.Modified = now()
				d.Revision++
				if e = s.persist(); e != nil {
					return nil, e
				}
				return s.view(d)
			}
			return nil, fail(405, "请求方法不支持")
		}
		switch parts[1] {
		case "pdf":
			return nil, s.servePDFSource(w, r, d)
		case "parsed":
			if r.Method != "POST" {
				return nil, fail(405, "请求方法不支持")
			}
			draft, err := s.pdfDraft(d)
			if err != nil {
				return nil, err
			}
			if err = s.persist(); err != nil {
				return nil, err
			}
			v, err := s.view(draft)
			return Object{"document": v, "recents": s.library.Recents}, err
		case "touch":
			if r.Method != "POST" {
				return nil, fail(405, "请求方法不支持")
			}
			s.touch(d)
			if e = s.persist(); e != nil {
				return nil, e
			}
			v, e := s.view(d)
			return Object{"files": []Object{v}, "errors": []string{}, "recents": s.library.Recents}, e
		case "state":
			if r.Method != "PATCH" {
				return nil, fail(405, "请求方法不支持")
			}
			var input struct {
				Base Object `json:"base"`
				Next Object `json:"next"`
			}
			if e = decodeBody(w, r, &input); e != nil {
				return nil, e
			}
			if e = validateState(input.Base); e != nil {
				return nil, e
			}
			if e = validateState(input.Next); e != nil {
				return nil, e
			}
			value, e := merge(input.Base, d.State, input.Next, "state")
			if e != nil {
				return nil, e
			}
			state := value.(map[string]any)
			if e = validateState(state); e != nil {
				return nil, e
			}
			d.State = state
			d.Revision++
			if e = s.persist(); e != nil {
				return nil, e
			}
			return d.State, nil
		case "pin":
			if r.Method != "POST" {
				return nil, fail(405, "请求方法不支持")
			}
			for i := range s.library.Recents {
				if s.library.Recents[i].Path == "cloud:"+d.ID {
					s.library.Recents[i].Pinned = !s.library.Recents[i].Pinned
				}
			}
			return s.library.Recents, s.persist()
		case "recent":
			if r.Method != "DELETE" {
				return nil, fail(405, "请求方法不支持")
			}
			next := []Recent{}
			for _, v := range s.library.Recents {
				if v.Path != "cloud:"+d.ID {
					next = append(next, v)
				}
			}
			s.library.Recents = next
			return next, s.persist()
		case "copy":
			if r.Method != "POST" {
				return nil, fail(405, "请求方法不支持")
			}
			var input struct {
				Content string `json:"content"`
			}
			if e = decodeBody(w, r, &input); e != nil {
				return nil, e
			}
			copy, e := s.importDocument(Import{Name: strings.TrimSuffix(d.Name, path.Ext(d.Name)) + " 副本.md", Content: input.Content, State: clone(d.State), Force: true})
			if e != nil {
				return nil, e
			}
			copy.Assets = clone(d.Assets)
			for _, file := range d.Assets {
				b, e := s.readBlob(d.ID, "asset", file)
				if e != nil {
					return nil, e
				}
				s.stageBlob(copy.ID, "asset", file, b)
			}
			if e = s.persist(); e != nil {
				return nil, e
			}
			v, e := s.view(copy)
			return Object{"document": v, "recents": s.library.Recents}, e
		case "relative":
			if r.Method != "POST" {
				return nil, fail(405, "请求方法不支持")
			}
			var input struct {
				Target string `json:"target"`
			}
			if e = decodeBody(w, r, &input); e != nil {
				return nil, e
			}
			target, e := url.PathUnescape(strings.Split(strings.Split(input.Target, "#")[0], "?")[0])
			if e != nil {
				return nil, fail(400, "链接无效")
			}
			name := path.Base(target)
			for _, candidate := range s.library.Documents {
				if candidate.Name == name {
					s.touch(candidate)
					if e = s.persist(); e != nil {
						return nil, e
					}
					v, e := s.view(candidate)
					return Object{"files": []Object{v}, "errors": []string{}, "recents": s.library.Recents}, e
				}
			}
			return nil, fail(404, "尚未导入链接指向的文档，请先导入对应 Markdown 文件")
		}
	}
	return nil, fail(404, "接口不存在")
}
func (s *Server) welcome() string {
	for _, d := range s.library.Documents {
		if d.SourceKey == "builtin:欢迎使用 DoraRead.md" {
			return "cloud:" + d.ID
		}
	}
	return ""
}
func (s *Server) seed(examples string) error {
	entries, e := os.ReadDir(examples)
	if e != nil {
		return e
	}
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || !validName(entry.Name()) {
			continue
		}
		key := "builtin:" + entry.Name()
		legacyKey := ""
		if entry.Name() == "欢迎使用 DoraRead.md" {
			legacyKey = "builtin:欢迎使用墨读.md"
		}
		var found *Document
		for _, d := range s.library.Documents {
			if d.SourceKey == key || (legacyKey != "" && d.SourceKey == legacyKey) {
				found = d
				if d.SourceKey == legacyKey {
					d.SourceKey = key
					d.Name = entry.Name()
					d.Title = titleFor(entry.Name(), "")
					for index := range s.library.Recents {
						if s.library.Recents[index].Path == "cloud:"+d.ID {
							s.library.Recents[index].Name = d.Name
							s.library.Recents[index].Title = d.Title
						}
					}
				}
			}
		}
		b, e := os.ReadFile(filepath.Join(examples, entry.Name()))
		if e != nil {
			return e
		}
		if found != nil {
			version := digest(b)
			if found.Version != version {
				s.stageBlob(found.ID, "content", version, b)
				found.Version = version
				found.Modified = now()
				found.Revision++
			}
			continue
		}
		input := Import{Name: entry.Name(), Content: string(b), SourceKey: key}
		if svg, e := os.ReadFile(filepath.Join(examples, "doraread-mark.svg")); e == nil {
			input.Assets = append(input.Assets, struct {
				Path string `json:"path"`
				Data string `json:"data"`
			}{"doraread-mark.svg", base64.StdEncoding.EncodeToString(svg)})
		}
		d, e := s.importDocument(input)
		if e != nil {
			return e
		}
		d.Readonly = true
	}
	if len(s.library.DefaultSession.Paths) == 0 {
		w := s.welcome()
		s.library.DefaultSession = Session{Paths: []string{w}, Active: w}
	}
	return s.persist()
}
func main() {
	data := flag.String("data", "./data", "Private data directory")
	static := flag.String("static", "../dist", "Web build directory")
	origin := flag.String("origin", "http://127.0.0.1:4387", "Public origin")
	listen := flag.String("listen", "127.0.0.1:4387", "Listen address")
	examples := flag.String("examples", "../examples", "Bundled examples")
	initialize := flag.Bool("init", false, "Read owner JSON from stdin")
	migrateStorage := flag.Bool("migrate-storage", false, "Migrate document storage to SQLite and exit without serving requests")
	syncDora := flag.Bool("sync-doraeval", false, "Create missing DoraEval prompts and migrate local Skills and MCP servers, then exit")
	flag.Parse()
	if *initialize {
		var v struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if e := json.NewDecoder(os.Stdin).Decode(&v); e != nil {
			log.Fatal(e)
		}
		if e := makeAccount(*data, v.Username, v.Password); e != nil {
			log.Fatal(e)
		}
		fmt.Println("Owner initialized")
		return
	}
	s, e := loadServer(*data, *static, *origin)
	if e != nil {
		log.Fatal(e)
	}
	defer s.db.Close()
	if *syncDora {
		result, err := s.syncDoraAssets(context.Background())
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("DoraEval sync complete: %d prompt(s), %d skill(s), %d MCP server(s)\n", result.Prompts, result.Skills, result.MCPServers)
		return
	}
	if *migrateStorage {
		fmt.Printf("SQLite storage ready: %d documents\n", len(s.library.Documents))
		return
	}
	if e = s.seed(*examples); e != nil {
		log.Fatal(e)
	}
	server := &http.Server{Addr: *listen, Handler: s, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 60 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 16 << 10}
	log.Printf("DoraRead listening on %s", *listen)
	go func() {
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("DoraRead stopped: %v", err)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	// Deploys and restarts must not cut off an answer that is already streaming.
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		_ = server.Close()
	}
	if s.dora != nil {
		done := make(chan struct{})
		go func() { s.dora.tracesWG.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(6 * time.Second):
			log.Print("DoraEval trace shutdown wait expired")
		}
	}
}

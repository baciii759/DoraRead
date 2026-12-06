package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/baciii759/DoraEval/sdk/go/doraeval"
)

type doraPromptKind string

const (
	doraPromptReader     doraPromptKind = "reader"
	doraPromptRoute      doraPromptKind = "route"
	doraPromptEdit       doraPromptKind = "edit"
	doraPromptSupplement doraPromptKind = "supplement"

	// These identifiers are part of the DoraEval data contract. Keep them stable
	// so traces, evaluators, dashboards and hosted prompts are not split by a
	// product-name change.
	doraServiceName          = "folio-reader"
	doraTraceTag             = "folio-reader"
	defaultDoraPromptSlug    = "folio-reader-system"
	doraRoutePromptSlug      = "folio-agent-route"
	doraEditPromptSlug       = "folio-document-edit"
	doraSupplementPromptSlug = "folio-supplement"
	doraTraceAgent           = "FolioReaderAgent"
	doraTraceAsk             = "FolioReaderAsk"
	doraTraceEdit            = "FolioDocumentEdit"
	doraTraceSupplement      = "FolioDocumentSupplement"
	doraAttributeTurnID      = "folio.turn_id"
	doraAttributePath        = "folio.document_path"
	doraAttributeVersion     = "folio.document_version"
	defaultDoraCacheTTL      = 60 * time.Second
	doraResourceHTTPClient   = 8 * time.Second
)

// DoraEvalService keeps immutable runtime configuration in one place. The
// official SDK owns prompt caching and trace uploads; the small REST helpers
// cover Skill listing and write-through, which are not exposed by the Go SDK.
type DoraEvalService struct {
	client       *doraeval.Client
	baseURL      string
	projectID    string
	promptSlugs  map[doraPromptKind]string
	httpClient   *http.Client
	headers      map[string]string
	cacheTTL     time.Duration
	traceAsync   bool
	tracesWG     sync.WaitGroup
	skillsMu     sync.RWMutex
	skillsCache  []doraSkill
	skillsExpiry time.Time
}

type doraSkill struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Slug          string            `json:"slug"`
	Version       string            `json:"version"`
	Description   string            `json:"description"`
	Category      string            `json:"category"`
	SkillMD       string            `json:"skill_md"`
	Resources     map[string]string `json:"resources,omitempty"`
	RequiredTools []string          `json:"required_tools,omitempty"`
	Enabled       bool              `json:"enabled"`
	UpdatedAt     string            `json:"updated_at,omitempty"`
}

type doraSkillList struct {
	Items []doraSkill `json:"items"`
}

type doraPrompt struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Slug          string `json:"slug"`
	ActiveVersion int    `json:"active_version"`
	ActiveContent string `json:"active_content,omitempty"`
}

type doraPromptList struct {
	Items []doraPrompt `json:"items"`
}

func configureDoraEval() (*DoraEvalService, error) {
	baseURL := strings.TrimSpace(os.Getenv("DORAEVAL_BASE_URL"))
	if baseURL == "" {
		return nil, nil
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("DORAEVAL_BASE_URL must be an HTTP(S) origin or path without credentials, query or fragment")
	}
	cacheTTL := defaultDoraCacheTTL
	if value := strings.TrimSpace(os.Getenv("DORAEVAL_CACHE_TTL")); value != "" {
		cacheTTL, err = time.ParseDuration(value)
		if err != nil || cacheTTL < 0 {
			return nil, errors.New("DORAEVAL_CACHE_TTL must be a non-negative duration")
		}
	}
	projectID := strings.TrimSpace(os.Getenv("DORAEVAL_PROJECT_ID"))
	if projectID == "" {
		projectID = "proj_default"
	}
	headers := map[string]string{}
	if token := strings.TrimSpace(os.Getenv("DORAEVAL_API_TOKEN")); token != "" {
		headers["Authorization"] = "Bearer " + token
	}
	client := doraeval.NewClient(doraeval.Options{
		BaseURL:      strings.TrimRight(baseURL, "/"),
		ProjectID:    projectID,
		ServiceName:  doraServiceName,
		AgentVersion: doraAgentVersion(),
		Transport:    doraeval.TransportOTLP,
		Timeout:      doraResourceHTTPClient,
		CacheTTL:     cacheTTL,
		Headers:      headers,
	})
	prompts := map[doraPromptKind]string{
		doraPromptReader:     envOrDefault("DORAEVAL_PROMPT_SLUG", defaultDoraPromptSlug),
		doraPromptRoute:      envOrDefault("DORAEVAL_ROUTE_PROMPT_SLUG", doraRoutePromptSlug),
		doraPromptEdit:       envOrDefault("DORAEVAL_EDIT_PROMPT_SLUG", doraEditPromptSlug),
		doraPromptSupplement: envOrDefault("DORAEVAL_SUPPLEMENT_PROMPT_SLUG", doraSupplementPromptSlug),
	}
	return &DoraEvalService{
		client:      client,
		baseURL:     strings.TrimRight(baseURL, "/"),
		projectID:   projectID,
		promptSlugs: prompts,
		httpClient:  &http.Client{Timeout: doraResourceHTTPClient},
		headers:     headers,
		cacheTTL:    cacheTTL,
		traceAsync:  true,
	}, nil
}

// The release identity already carries run number and short commit, and the
// trace list uses this string as a label. Keep it free of the "+" separators
// and of the duplicated full commit hash.
func doraAgentVersion() string {
	value := strings.TrimSpace(appVersion)
	if value == "" {
		value = "dev"
	}
	if value == "dev" && buildCommit != "" && buildCommit != "dev" {
		return "dev-" + buildCommit[:min(7, len(buildCommit))]
	}
	return strings.ReplaceAll(value, "+", "-")
}

func envOrDefault(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func (d *DoraEvalService) apiURL(path string, query url.Values) string {
	if query == nil {
		query = url.Values{}
	}
	query.Set("project_id", d.projectID)
	return d.baseURL + path + "?" + query.Encode()
}

func (d *DoraEvalService) request(ctx context.Context, method, path string, query url.Values, body any, output any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, d.apiURL(path, query), reader)
	if err != nil {
		return err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for key, value := range d.headers {
		request.Header.Set(key, value)
	}
	response, err := d.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("DoraEval HTTP %d: %s", response.StatusCode, limitTextBytes(string(payload), 500))
	}
	if output != nil && len(payload) > 0 {
		if err := json.Unmarshal(payload, output); err != nil {
			return fmt.Errorf("DoraEval returned invalid JSON: %w", err)
		}
	}
	return nil
}

func (d *DoraEvalService) PromptContent(ctx context.Context, kind doraPromptKind) (string, error) {
	slug := d.promptSlugs[kind]
	if slug == "" {
		return "", errors.New("DoraEval prompt slug is empty")
	}
	prompt, err := d.client.GetPrompt(ctx, slug, nil)
	if err != nil {
		return "", err
	}
	content := strings.TrimSpace(prompt.Content)
	if content == "" {
		content = strings.TrimSpace(prompt.ActiveContent)
	}
	if content == "" {
		return "", errors.New("DoraEval prompt is empty")
	}
	return content, nil
}

func (d *DoraEvalService) ListPrompts(ctx context.Context) ([]doraPrompt, error) {
	var value doraPromptList
	if err := d.request(ctx, http.MethodGet, "/api/v1/prompts", nil, nil, &value); err != nil {
		return nil, err
	}
	if value.Items == nil {
		value.Items = []doraPrompt{}
	}
	return value.Items, nil
}

func (d *DoraEvalService) CreatePrompt(ctx context.Context, slug, name, content string) error {
	body := Object{
		"name":           name,
		"slug":           slug,
		"description":    "DoraRead managed prompt",
		"tags":           []string{"folio-reader"},
		"content":        content,
		"commit_message": "Initial DoraRead integration",
	}
	return d.request(ctx, http.MethodPost, "/api/v1/prompts", nil, body, nil)
}

func (d *DoraEvalService) invalidateSkills() {
	d.skillsMu.Lock()
	d.skillsCache = nil
	d.skillsExpiry = time.Time{}
	d.skillsMu.Unlock()
}

func (d *DoraEvalService) ListSkills(ctx context.Context, force bool) ([]doraSkill, error) {
	d.skillsMu.RLock()
	if !force && !d.skillsExpiry.IsZero() && time.Now().Before(d.skillsExpiry) {
		items := append([]doraSkill(nil), d.skillsCache...)
		d.skillsMu.RUnlock()
		return items, nil
	}
	d.skillsMu.RUnlock()
	var value doraSkillList
	if err := d.request(ctx, http.MethodGet, "/api/v1/skills", nil, nil, &value); err != nil {
		return nil, err
	}
	if value.Items == nil {
		value.Items = []doraSkill{}
	}
	d.skillsMu.Lock()
	d.skillsCache = append([]doraSkill(nil), value.Items...)
	d.skillsExpiry = time.Now().Add(d.cacheTTL)
	d.skillsMu.Unlock()
	return value.Items, nil
}

func (d *DoraEvalService) GetSkill(ctx context.Context, slug string) (doraSkill, error) {
	d.skillsMu.RLock()
	for _, item := range d.skillsCache {
		if item.Slug == slug || item.ID == slug {
			d.skillsMu.RUnlock()
			return item, nil
		}
	}
	d.skillsMu.RUnlock()
	var item doraSkill
	if err := d.request(ctx, http.MethodGet, "/api/v1/skills/by-slug/"+url.PathEscape(slug), nil, nil, &item); err != nil {
		return doraSkill{}, err
	}
	return item, nil
}

func doraSkillToAI(item doraSkill) AISkill {
	modified := int64(0)
	if parsed, err := time.Parse(time.RFC3339Nano, item.UpdatedAt); err == nil {
		modified = parsed.UnixMilli()
	}
	fingerprint, _ := json.Marshal(Object{"id": item.Slug, "name": item.Name, "instructions": item.SkillMD, "enabled": item.Enabled})
	return AISkill{
		ID:           item.Slug,
		Name:         item.Name,
		Instructions: item.SkillMD,
		Enabled:      item.Enabled,
		Version:      digest(fingerprint),
		ModifiedAt:   modified,
	}
}

func (d *DoraEvalService) AISkills(ctx context.Context, force bool) ([]AISkill, error) {
	items, err := d.ListSkills(ctx, force)
	if err != nil {
		return nil, err
	}
	skills := make([]AISkill, 0, len(items))
	for _, item := range items {
		if strings.TrimSpace(item.Slug) == "" || strings.TrimSpace(item.SkillMD) == "" {
			continue
		}
		skills = append(skills, doraSkillToAI(item))
	}
	sort.Slice(skills, func(i, j int) bool {
		if skills[i].ModifiedAt == skills[j].ModifiedAt {
			return skills[i].ID < skills[j].ID
		}
		return skills[i].ModifiedAt > skills[j].ModifiedAt
	})
	return skills, nil
}

func (d *DoraEvalService) CreateSkill(ctx context.Context, input AISkill) (AISkill, error) {
	return d.CreateSkillWithSlug(ctx, input, "doraread-"+randomToken(6))
}

func (d *DoraEvalService) CreateSkillWithSlug(ctx context.Context, input AISkill, slug string) (AISkill, error) {
	body := doraSkill{
		Name:        input.Name,
		Slug:        slug,
		Version:     "1.0.0",
		Description: "DoraRead AI Skill",
		Category:    "doraread",
		SkillMD:     input.Instructions,
		Enabled:     input.Enabled,
	}
	var created doraSkill
	if err := d.request(ctx, http.MethodPost, "/api/v1/skills", nil, body, &created); err != nil {
		return AISkill{}, err
	}
	d.invalidateSkills()
	return doraSkillToAI(created), nil
}

func (d *DoraEvalService) UpdateSkill(ctx context.Context, id string, input AISkill) (AISkill, error) {
	current, err := d.GetSkill(ctx, id)
	if err != nil {
		return AISkill{}, fail(404, "Skill 不存在或 DoraEval 暂时不可用")
	}
	if doraSkillToAI(current).Version != input.Version {
		return AISkill{}, fail(409, "Skill 已在 DoraEval 修改，请刷新后检查再保存")
	}
	current.Name = input.Name
	current.SkillMD = input.Instructions
	current.Enabled = input.Enabled
	var updated doraSkill
	if err := d.request(ctx, http.MethodPut, "/api/v1/skills/"+url.PathEscape(current.ID), nil, current, &updated); err != nil {
		return AISkill{}, err
	}
	d.invalidateSkills()
	return doraSkillToAI(updated), nil
}

func (d *DoraEvalService) DeleteSkill(ctx context.Context, id string, version string) error {
	current, err := d.GetSkill(ctx, id)
	if err != nil {
		return fail(404, "Skill 不存在或 DoraEval 暂时不可用")
	}
	if doraSkillToAI(current).Version != version {
		return fail(409, "Skill 已在 DoraEval 修改，请刷新后检查再删除")
	}
	if err := d.request(ctx, http.MethodDelete, "/api/v1/skills/"+url.PathEscape(current.ID), nil, nil, nil); err != nil {
		return err
	}
	d.invalidateSkills()
	return nil
}

func fallbackPrompt(kind doraPromptKind) string {
	switch kind {
	case doraPromptRoute:
		return agentRouteInstructions
	case doraPromptEdit:
		return documentEditInstructions + "\n\n" + documentEditValidationRules
	case doraPromptSupplement:
		return aiReaderInstructions + "\n\n" + batchSupplementInstructions
	default:
		return aiReaderInstructions
	}
}

func (s *Server) promptFor(ctx context.Context, kind doraPromptKind, trace *aiTrace) string {
	fallback := fallbackPrompt(kind)
	if s.dora == nil {
		return fallback
	}
	slug := s.dora.promptSlugs[kind]
	span := trace.startSpan(doraeval.SpanRetriever, "load system prompt", slug)
	content, err := s.dora.PromptContent(ctx, kind)
	if err != nil || strings.TrimSpace(content) == "" {
		span.End("built-in fallback", err)
		return fallback
	}
	span.End("loaded "+strconv.Itoa(len(content))+" bytes", nil)
	return content
}

type aiTrace struct {
	service *DoraEvalService
	trace   *doraeval.Trace
	once    sync.Once
}

type aiTraceSpan struct {
	trace *aiTrace
	span  *doraeval.Span
}

func (s *Server) startAITrace(name, input, sessionID string) *aiTrace {
	if s.dora == nil {
		return nil
	}
	s.dora.tracesWG.Add(1)
	trace := s.dora.client.StartTrace(name, doraTraceText(input))
	trace.SessionID = limitTextBytes(sessionID, 200)
	trace.UserID = limitTextBytes(s.account.Username, 200)
	trace.Tags = []string{doraTraceTag, "production"}
	return &aiTrace{service: s.dora, trace: trace}
}

func (t *aiTrace) startSpan(kind doraeval.SpanType, name, input string) *aiTraceSpan {
	if t == nil || t.trace == nil {
		return nil
	}
	return &aiTraceSpan{trace: t, span: t.trace.StartSpan(kind, name, doraTraceText(input))}
}

func (s *aiTraceSpan) End(output string, err error) {
	if s == nil || s.span == nil {
		return
	}
	if response, ok := s.span.Attributes["doraeval.call.response"].(map[string]any); ok {
		if answer, ok := response["answer"].(string); ok {
			output = answer
		}
	}
	s.span.End(doraTraceText(output), err)
}

func (t *aiTrace) finish(output string, err error) {
	if t == nil || t.trace == nil {
		return
	}
	t.once.Do(func() {
		flush := func() {
			defer t.service.tracesWG.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if uploadErr := t.trace.Flush(ctx, doraTraceText(output), err); uploadErr != nil {
				log.Printf("DoraEval trace upload failed: %v", uploadErr)
			}
		}
		if t.service.traceAsync {
			go flush()
		} else {
			flush()
		}
	})
}

func doraTraceText(value string) string { return strings.TrimSpace(value) }

// tracedSSE forwards the upstream byte stream while collecting only the event
// text needed for the DoraEval LLM span. It never delays the response path.
type tracedSSE struct {
	span        *aiTraceSpan
	pending     string
	event       string
	data        strings.Builder
	output      strings.Builder
	reasoning   strings.Builder
	model       string
	usage       aiUsage
	streamError error
	done        bool
}

func (w *tracedSSE) Write(value []byte) (int, error) {
	w.pending += string(value)
	for {
		index := strings.IndexByte(w.pending, '\n')
		if index < 0 {
			break
		}
		line := strings.TrimSuffix(w.pending[:index], "\r")
		w.pending = w.pending[index+1:]
		w.consumeLine(line)
	}
	return len(value), nil
}

func (w *tracedSSE) consumeLine(line string) {
	if line == "" {
		w.consumeEvent()
		return
	}
	if strings.HasPrefix(line, "event:") {
		w.event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
	} else if strings.HasPrefix(line, "data:") {
		if w.data.Len() > 0 {
			w.data.WriteByte('\n')
		}
		w.data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
	}
}

func (w *tracedSSE) consumeEvent() {
	if w.data.Len() == 0 {
		w.event = ""
		return
	}
	var value aiStreamEvent
	if json.Unmarshal([]byte(w.data.String()), &value) == nil {
		switch w.event {
		case "delta":
			w.output.WriteString(value.Text)
		case "reasoning":
			w.reasoning.WriteString(value.Text)
		case "error":
			message := strings.TrimSpace(value.Message)
			if message == "" {
				message = "upstream stream error"
			}
			w.streamError = errors.New(message)
		case "done":
			w.model = value.Model
			if value.Usage != nil {
				w.usage = *value.Usage
			}
			w.done = true
		}
	}
	w.event = ""
	w.data.Reset()
}

func (w *tracedSSE) finish(fallbackErr error) error {
	if w == nil {
		return fallbackErr
	}
	if w.pending != "" {
		w.consumeLine(strings.TrimSuffix(w.pending, "\r"))
		w.pending = ""
	}
	if w.event != "" || w.data.Len() > 0 {
		w.consumeEvent()
	}
	err := w.streamError
	if err == nil {
		err = fallbackErr
	}
	if w.reasoning.Len() > 0 {
		if w.span != nil && w.span.span != nil {
			w.span.span.Attributes["reasoning.chars"] = w.reasoning.Len()
		}
	}
	w.usage.apply(w.span, w.model)
	w.span.End(w.output.String(), err)
	return err
}

type captureObserver struct {
	output    strings.Builder
	reasoning strings.Builder
	model     string
	usage     aiUsage
}

func (c *captureObserver) Observe(progress supplementProgress) error {
	if progress.Event == "delta" {
		c.output.WriteString(progress.Text)
	} else if progress.Event == "reasoning" {
		c.reasoning.WriteString(progress.Text)
	} else if progress.Event == "done" {
		c.model = progress.Model
		c.usage = progress.Usage
	}
	return nil
}

func (c *captureObserver) apply(span *aiTraceSpan) {
	c.usage.apply(span, c.model)
}

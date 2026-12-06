package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/baciii759/DoraEval/sdk/go/doraeval"
)

func migrateTokenCounts(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS ai_token_counts(cache_key TEXT PRIMARY KEY,model TEXT NOT NULL,token_count INTEGER NOT NULL,created_at INTEGER NOT NULL);`)
	return err
}
func mediaTokenEstimate(files []attachmentBlob) int {
	count := 0
	for _, file := range files {
		// Archive contents are injected as extracted text, not as a media part.
		if isArchiveMIME(file.MIME) {
			continue
		}
		if len(file.MIME) >= 6 && file.MIME[:6] == "image/" {
			count += 4096
		} else {
			count += max(4096, int(file.Size/3))
		}
	}
	return count
}

// Counts a fixed text request through the selected provider. The cache contains
// only a content digest and a number, never document/request bodies or errors.
func (s *Server) providerTextCount(ctx context.Context, model, prompt, instructions string, format Object) (int, bool) {
	payload := Object{"model": model, "prompt": prompt, "instructions": instructions}
	if format != nil {
		payload["format"] = format
	}
	encoded, _ := json.Marshal(payload)
	key := digest(append([]byte("text-count-v1:"+s.ai.URL+":"), encoded...))
	s.mu.Lock()
	var count int
	err := s.db.QueryRow("SELECT token_count FROM ai_token_counts WHERE cache_key=? AND created_at>?", key, now()-int64(24*time.Hour/time.Millisecond)).Scan(&count)
	s.mu.Unlock()
	if err == nil {
		return count, true
	}
	state, _ := ctx.Value(contextCallKey{}).(contextCall)
	span := state.Trace.startSpan(doraeval.SpanTool, "count model input tokens", prompt)
	var countErr error
	defer func() { span.End("token count completed", countErr) }()
	if span != nil && span.span != nil {
		span.span.Model = model
		span.span.SetRequest(payload)
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, "POST", s.ai.URL+"/api/tokens", bytes.NewReader(encoded))
	if err != nil {
		countErr = err
		return 0, false
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-DoraRead-Diagnostics", "1")
	response, err := s.ai.Client.Do(request)
	if err != nil {
		countErr = err
		return 0, false
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if span != nil && span.span != nil {
		var body any
		if json.Unmarshal(raw, &body) != nil {
			body = string(raw)
		}
		span.span.SetResponse(Object{"httpStatus": response.StatusCode, "body": body})
	}
	if err != nil {
		countErr = err
		return 0, false
	}
	if response.StatusCode != 200 {
		countErr = &upstreamCallError{Status: response.StatusCode, Message: "模型计数暂不可用，使用明确标注的保守估算", Body: string(raw)}
		return 0, false
	}
	var result struct {
		Tokens int `json:"input_tokens"`
	}
	if json.Unmarshal(raw, &result) != nil || result.Tokens < 0 || result.Tokens == 0 && strings.TrimSpace(prompt+instructions) != "" {
		countErr = fmt.Errorf("invalid model token count")
		return 0, false
	}
	s.mu.Lock()
	_, _ = s.db.Exec("INSERT OR REPLACE INTO ai_token_counts(cache_key,model,token_count,created_at) VALUES(?,?,?,?)", key, model, result.Tokens, now())
	_, _ = s.db.Exec("DELETE FROM ai_token_counts WHERE created_at<?", now()-int64(7*24*time.Hour/time.Millisecond))
	s.mu.Unlock()
	return result.Tokens, true
}

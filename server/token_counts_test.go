package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestDocumentModelCountIsCachedSeparatelyFromRequestAndMedia(t *testing.T) {
	calls := 0
	doc := strings.Repeat("固定的文档正文。", 80)
	s, _ := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body Object
		_ = json.NewDecoder(r.Body).Decode(&body)
		count := 1000
		if body["prompt"] == doc {
			count = 500
		}
		jsonResponse(w, 200, Object{"input_tokens": count})
	})
	contextModel(s, 100000)
	detail := s.ai.catalog.ModelDetails["test-model"]
	detail.TokenCounting = true
	s.ai.catalog.ModelDetails["test-model"] = detail
	request := contextRequest{Input: AIInput{Model: "test-model", ContextDetails: true, AttachmentIDs: []string{"image"}}, Instructions: "system rules", Files: []attachmentBlob{{ChatAttachment: ChatAttachment{ID: "image", Name: "fixture.png", MIME: "image/png", Size: 100}}}, Sections: []ContextSection{{ID: "document", Content: doc}}, Render: func([]AITurn) string { return "reference: " + doc }}
	_, plan, err := s.budgetContext(context.Background(), request, true)
	if err != nil || plan.CountMethod != "provider-text" || plan.InputTokens != 5096 || calls != 2 {
		t.Fatal(err, plan, calls)
	}
	var section ContextSection
	for _, part := range plan.Sections {
		if part.ID == "document" {
			section = part
		}
	}
	if section.Tokens != 500 || section.CountMethod != "provider" {
		t.Fatal("document still uses a character ratio", section)
	}
	_, second, err := s.budgetContext(context.Background(), request, true)
	if err != nil || second.InputTokens != 5096 || calls != 2 {
		t.Fatal("fixed document/model count was not reused", err, calls)
	}
	request.Input.Model = "other-model"
	detail = s.ai.catalog.ModelDetails["other-model"]
	detail.TokenCounting = true
	s.ai.catalog.ModelDetails["other-model"] = detail
	if _, _, err = s.budgetContext(context.Background(), request, true); err != nil || calls != 4 {
		t.Fatal("model switch reused another tokenizer count", err, calls)
	}
	var cacheKey string
	if err = s.db.QueryRow("SELECT cache_key FROM ai_token_counts LIMIT 1").Scan(&cacheKey); err != nil || len(cacheKey) != 64 {
		t.Fatal("count cache persisted unexpected content", err)
	}
}

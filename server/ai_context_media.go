package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/baciii759/DoraEval/sdk/go/doraeval"
	"io"
	"net/http"
	"time"
)

func contextFiles(input AIInput, all []attachmentBlob, history []AITurn) []attachmentBlob {
	ids := map[string]bool{}
	for _, id := range input.AttachmentIDs {
		ids[id] = true
	}
	for _, turn := range history {
		for _, id := range turn.AttachmentIDs {
			ids[id] = true
		}
	}
	files := []attachmentBlob{}
	for _, file := range all {
		if ids[file.ID] {
			files = append(files, file)
		}
	}
	return files
}
func contextMediaFits(files []attachmentBlob) bool {
	var size int64
	for _, file := range files {
		size += file.Size
	}
	return len(files) <= 8 && size <= maxChatAttachmentBytes
}
func (s *Server) contextAttachmentMetadata(docID, sessionID string, input AIInput) ([]attachmentBlob, error) {
	hasFiles := len(input.AttachmentIDs) > 0
	for _, turn := range input.History {
		hasFiles = hasFiles || len(turn.AttachmentIDs) > 0
	}
	if !hasFiles {
		return []attachmentBlob{}, nil
	}
	if sessionID == "" {
		session, err := s.resolveChatSession(docID, "")
		if err != nil {
			return nil, err
		}
		sessionID = session.ID
	}
	rows, err := s.db.Query("SELECT id,name,mime,size FROM ai_chat_attachments WHERE document_id=? AND session_id=?", docID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := map[string]attachmentBlob{}
	for rows.Next() {
		var file attachmentBlob
		if err = rows.Scan(&file.ID, &file.Name, &file.MIME, &file.Size); err != nil {
			return nil, err
		}
		file.URL = "/api/ai/attachments/" + file.ID
		files[file.ID] = file
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	order := append([]string{}, input.AttachmentIDs...)
	for i := len(input.History) - 1; i >= 0; i-- {
		order = append(order, input.History[i].AttachmentIDs...)
	}
	out := []attachmentBlob{}
	seen := map[string]bool{}
	for _, id := range order {
		if seen[id] {
			continue
		}
		file, ok := files[id]
		if !ok {
			return nil, fail(400, "附件不属于当前文档和会话")
		}
		seen[id] = true
		out = append(out, file)
	}
	return out, nil
}
func (s *Server) loadContextFiles(docID, sessionID string, metadata []attachmentBlob) ([]attachmentBlob, error) {
	if !contextMediaFits(metadata) {
		return nil, fail(413, "本次附件与保留的历史附件超过单次上传上限，请减少附件或新建会话")
	}
	out := []attachmentBlob{}
	for _, file := range metadata {
		blob, err := s.chatAttachment(file.ID, docID, sessionID)
		if err != nil {
			return nil, err
		}
		out = append(out, blob)
	}
	return out, nil
}
func (s *Server) countContextRequest(ctx context.Context, request contextRequest, history []AITurn, dryRun bool) (int, string) {
	estimate := requestTokenEstimate(request, history)
	if dryRun || len(contextFiles(request.Input, request.Files, history)) > 0 {
		return estimate, "estimated"
	}
	catalog, err := s.ai.models(ctx)
	if err != nil || !catalog.ModelDetails[request.Input.Model].TokenCounting {
		return estimate, "estimated"
	}
	state, _ := ctx.Value(contextCallKey{}).(contextCall)
	span := state.Trace.startSpan(doraeval.SpanTool, "count input tokens", request.Render(history))
	var countErr error
	defer func() { span.End("token count completed", countErr) }()
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	payload := Object{"model": request.Input.Model, "prompt": request.Render(history), "instructions": request.Instructions}
	if request.Format != nil {
		payload["format"] = request.Format
	}
	if span != nil && span.span != nil {
		span.span.Model = request.Input.Model
		span.span.SetRequest(payload)
	}
	encoded, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, "POST", s.ai.URL+"/api/tokens", bytes.NewReader(encoded))
	if err != nil {
		return estimate, "estimated"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Folio-Diagnostics", "1")
	response, err := s.ai.Client.Do(req)
	if err != nil {
		countErr = err
		return estimate, "estimated"
	}
	defer response.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if span != nil && span.span != nil {
		var body any
		if json.Unmarshal(raw, &body) != nil {
			body = string(raw)
		}
		span.span.SetResponse(Object{"httpStatus": response.StatusCode, "body": body})
	}
	if readErr != nil {
		countErr = readErr
		return estimate, "estimated"
	}
	if response.StatusCode != 200 {
		countErr = &upstreamCallError{Status: response.StatusCode, Message: "精确计数不可用，本次使用保守估算", Body: string(raw)}
		return estimate, "estimated"
	}
	var value struct {
		Tokens int `json:"input_tokens"`
	}
	if json.Unmarshal(raw, &value) != nil || value.Tokens <= 0 {
		countErr = fmt.Errorf("invalid token count")
		return estimate, "estimated"
	}
	return value.Tokens, "provider"
}

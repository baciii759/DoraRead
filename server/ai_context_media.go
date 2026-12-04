package main

import (
	"context"
)

func contextFiles(input AIInput, all []attachmentBlob, _ []AITurn) []attachmentBlob {
	ids := map[string]bool{}
	for _, id := range input.AttachmentIDs {
		ids[id] = true
	}
	files := []attachmentBlob{}
	for _, file := range all {
		if ids[file.ID] {
			files = append(files, file)
		}
	}
	return files
}

const maxAttachedArchiveText = 256 << 10

// Several archives in one turn share a single extraction budget so the prompt
// cannot grow without bound just because each archive was individually small.
func capArchiveTexts(files []attachmentBlob) []attachmentBlob {
	out := make([]attachmentBlob, len(files))
	copy(out, files)
	remaining := maxAttachedArchiveText
	for index := range out {
		if out[index].Extracted == "" {
			continue
		}
		if remaining <= 0 {
			out[index].Extracted = ""
			continue
		}
		text := out[index].Extracted
		if len(text) > remaining {
			text = limitTextBytes(text, remaining) + "\n…（多个压缩包合计达到提取上限，其余内容未读取）"
		}
		remaining -= len(text)
		out[index].Extracted = text
	}
	return out
}

func contextMediaFits(files []attachmentBlob) bool {
	return len(files) <= 8
}
func (s *Server) contextAttachmentMetadata(docID, sessionID string, input AIInput) ([]attachmentBlob, error) {
	if len(input.AttachmentIDs) == 0 {
		return []attachmentBlob{}, nil
	}
	if sessionID == "" {
		session, err := s.resolveChatSession(docID, "")
		if err != nil {
			return nil, err
		}
		sessionID = session.ID
	}
	rows, err := s.db.Query(`SELECT a.id,a.name,a.mime,a.size,COALESCE(t.content,''),COALESCE(t.entries,0),COALESCE(t.texts,0)
FROM ai_chat_attachments a LEFT JOIN ai_chat_attachment_texts t ON t.attachment_id=a.id WHERE a.document_id=? AND a.session_id=?`, docID, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := map[string]attachmentBlob{}
	for rows.Next() {
		var file attachmentBlob
		if err = rows.Scan(&file.ID, &file.Name, &file.MIME, &file.Size, &file.Extracted, &file.Entries, &file.TextFiles); err != nil {
			return nil, err
		}
		file.URL = "/api/ai/attachments/" + file.ID
		files[file.ID] = file
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	order := append([]string{}, input.AttachmentIDs...)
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
	return capArchiveTexts(out), nil
}
func (s *Server) loadContextFiles(docID, sessionID string, metadata []attachmentBlob) ([]attachmentBlob, error) {
	if !contextMediaFits(metadata) {
		return nil, fail(413, "每次最多发送 8 个附件")
	}
	out := []attachmentBlob{}
	for _, file := range metadata {
		blob, err := s.chatAttachment(file.ID, docID, sessionID)
		if err != nil {
			return nil, err
		}
		out = append(out, blob)
	}
	return capArchiveTexts(out), nil
}
func (s *Server) countContextRequest(ctx context.Context, request contextRequest, history []AITurn, dryRun bool) (int, string) {
	estimate := requestTokenEstimate(request, history)
	if dryRun && !request.Input.ContextDetails {
		return estimate, "estimated"
	}
	catalog, err := s.ai.models(ctx)
	if err != nil || !catalog.ModelDetails[request.Input.Model].TokenCounting {
		return estimate, "estimated"
	}
	count, ok := s.providerTextCount(ctx, request.Input.Model, request.Render(history), request.Instructions, request.Format)
	if !ok {
		return estimate, "estimated"
	}
	files := contextFiles(request.Input, request.Files, history)
	if len(files) > 0 {
		return count + mediaTokenEstimate(files), "provider-text"
	}
	return count, "provider"
}

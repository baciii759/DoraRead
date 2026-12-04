package main

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const defaultMaxChatAttachmentBytes = 512 << 20

// The fixed product limit is gone; deployments can still lower or raise the
// per-file ceiling through FOLIO_MAX_ATTACHMENT_BYTES.
func maxChatAttachmentBytes() int64 {
	value := strings.TrimSpace(os.Getenv("FOLIO_MAX_ATTACHMENT_BYTES"))
	if value == "" {
		return defaultMaxChatAttachmentBytes
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < 1<<20 || parsed > 1<<30 {
		return defaultMaxChatAttachmentBytes
	}
	return parsed
}

type ChatAttachment struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	MIME    string `json:"mime"`
	Size    int64  `json:"size"`
	URL     string `json:"url"`
	Entries int    `json:"entries,omitempty"`
}
type attachmentBlob struct {
	ChatAttachment
	Content   []byte
	Extracted string
	TextFiles int
}

var chatMediaTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".pdf": "application/pdf", ".mp3": "audio/mpeg", ".wav": "audio/wav", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".flac": "audio/flac", ".webm": "audio/webm", ".zip": "application/zip"}

func validChatMedia(data []byte, kind string) bool {
	if len(data) == 0 {
		return false
	}
	if strings.HasPrefix(kind, "image/") {
		return http.DetectContentType(data) == kind
	}
	switch kind {
	case "application/pdf":
		return bytes.HasPrefix(data, []byte("%PDF-"))
	case "application/zip":
		return validZipArchive(data)
	case "audio/mpeg":
		return bytes.HasPrefix(data, []byte("ID3")) || len(data) > 2 && data[0] == 0xff && data[1]&0xe0 == 0xe0
	case "audio/wav":
		return len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WAVE"
	case "audio/mp4":
		return len(data) >= 12 && string(data[4:8]) == "ftyp"
	case "audio/ogg":
		return bytes.HasPrefix(data, []byte("OggS"))
	case "audio/flac":
		return bytes.HasPrefix(data, []byte("fLaC"))
	case "audio/webm":
		return bytes.HasPrefix(data, []byte{0x1a, 0x45, 0xdf, 0xa3})
	}
	return false
}
func (s *Server) chatAttachment(id, docID, sessionID string) (attachmentBlob, error) {
	var blob attachmentBlob
	var storedDoc, storedSession string
	err := s.db.QueryRow(`SELECT a.id,a.name,a.mime,a.size,a.content,a.document_id,a.session_id,COALESCE(t.content,''),COALESCE(t.entries,0),COALESCE(t.texts,0)
FROM ai_chat_attachments a LEFT JOIN ai_chat_attachment_texts t ON t.attachment_id=a.id WHERE a.id=?`, id).Scan(&blob.ID, &blob.Name, &blob.MIME, &blob.Size, &blob.Content, &storedDoc, &storedSession, &blob.Extracted, &blob.Entries, &blob.TextFiles)
	if errors.Is(err, sql.ErrNoRows) {
		return blob, fail(404, "附件不存在，请重新上传")
	}
	if err != nil {
		return blob, err
	}
	if docID != "" && storedDoc != docID || sessionID != "" && storedSession != sessionID {
		return blob, fail(400, "附件不属于当前文档和会话")
	}
	blob.URL = "/api/ai/attachments/" + blob.ID
	return blob, nil
}
func (s *Server) chatAttachmentSet(ids []string, docID, sessionID string) ([]attachmentBlob, error) {
	if len(ids) > 8 {
		return nil, fail(400, "每次最多发送 8 个附件")
	}
	blobs := []attachmentBlob{}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		blob, err := s.chatAttachment(id, docID, sessionID)
		if err != nil {
			return nil, err
		}
		blobs = append(blobs, blob)
	}
	return blobs, nil
}
func (s *Server) aiAttachments(docID string, input AIInput) ([]attachmentBlob, error) {
	hasFiles := len(input.AttachmentIDs) > 0
	for _, turn := range input.History {
		hasFiles = hasFiles || len(turn.AttachmentIDs) > 0
	}
	if !hasFiles && input.SessionID == "" {
		return nil, nil
	}
	session, err := s.resolveChatSession(docID, input.SessionID)
	if err != nil {
		return nil, err
	}
	if !hasFiles {
		return nil, nil
	}
	files, err := s.chatAttachmentSet(input.AttachmentIDs, docID, session.ID)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, file := range files {
		seen[file.ID] = true
	}
	for i := len(input.History) - 1; i >= 0; i-- {
		if len(input.History[i].AttachmentIDs) > 8 {
			return nil, fail(400, "历史附件数量无效")
		}
		for _, id := range input.History[i].AttachmentIDs {
			if seen[id] || len(files) >= 8 {
				continue
			}
			file, e := s.chatAttachment(id, docID, session.ID)
			if e != nil {
				return nil, e
			}
			seen[id] = true
			files = append(files, file)
		}
	}
	return files, nil
}
func (s *Server) serveChatAttachments(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/ai/attachments" {
		if r.Method != "GET" && r.Method != "HEAD" {
			aiError(w, fail(405, "请求方法不支持"))
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/api/ai/attachments/")
		if !hexLength(id, 16) {
			aiError(w, fail(404, "附件不存在"))
			return
		}
		s.mu.Lock()
		blob, err := s.chatAttachment(id, "", "")
		s.mu.Unlock()
		if err != nil {
			aiError(w, err)
			return
		}
		w.Header().Set("Content-Type", blob.MIME)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": blob.Name}))
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(6 * time.Minute))
		http.ServeContent(w, r, blob.Name, time.Time{}, bytes.NewReader(blob.Content))
		return
	}
	if r.Method != "POST" {
		aiError(w, fail(405, "请求方法不支持"))
		return
	}
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(6 * time.Minute))
	_ = controller.SetWriteDeadline(time.Now().Add(7 * time.Minute))
	limit := maxChatAttachmentBytes()
	r.Body = http.MaxBytesReader(w, r.Body, limit+(1<<20))
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		aiError(w, fail(413, "附件无法读取或超过单文件上限"))
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	if len(r.MultipartForm.File) != 1 || len(r.MultipartForm.File["file"]) != 1 {
		aiError(w, fail(400, "请每次上传一个附件"))
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		aiError(w, fail(400, "请选择附件"))
		return
	}
	defer file.Close()
	name := path.Base(strings.ReplaceAll(header.Filename, "\\", "/"))
	kind := chatMediaTypes[strings.ToLower(path.Ext(name))]
	if name == "" || utf8.RuneCountInString(name) > 160 || strings.ContainsAny(name, "\r\n\x00") || kind == "" {
		aiError(w, fail(415, "支持 PNG、JPEG、WebP、PDF、ZIP 和 MP3、WAV、M4A、OGG、FLAC、WebM 音频"))
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		aiError(w, fail(413, fmt.Sprintf("单个附件不能超过 %d MiB", limit>>20)))
		return
	}
	if !validChatMedia(data, kind) {
		aiError(w, fail(415, "文件内容与扩展名不匹配，请检查附件格式"))
		return
	}
	var extracted string
	var entries, texts int
	if isArchiveMIME(kind) {
		info, analyzeErr := analyzeArchive(data)
		if analyzeErr != nil {
			aiError(w, analyzeErr)
			return
		}
		extracted, entries, texts = info.Text, info.Entries, info.Texts
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := s.document(r.FormValue("path"))
	if err != nil {
		aiError(w, err)
		return
	}
	session, err := s.resolveChatSession(doc.ID, r.FormValue("sessionId"))
	if err != nil {
		aiError(w, err)
		return
	}
	id := randomToken(16)
	tx, err := s.db.Begin()
	if err != nil {
		aiError(w, err)
		return
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO ai_chat_attachments(id,document_id,session_id,name,mime,size,content,created_at) VALUES(?,?,?,?,?,?,?,?)", id, doc.ID, session.ID, name, kind, len(data), data, now()); err != nil {
		aiError(w, err)
		return
	}
	if extracted != "" {
		if _, err = tx.Exec("INSERT INTO ai_chat_attachment_texts(attachment_id,content,entries,texts) VALUES(?,?,?,?)", id, extracted, entries, texts); err != nil {
			aiError(w, err)
			return
		}
	}
	if err = tx.Commit(); err != nil {
		aiError(w, err)
		return
	}
	jsonResponse(w, 200, ChatAttachment{ID: id, Name: name, MIME: kind, Size: int64(len(data)), URL: "/api/ai/attachments/" + id, Entries: entries})
}

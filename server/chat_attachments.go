package main

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode/utf8"
)

const maxChatAttachmentBytes = 18 << 20

type ChatAttachment struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	MIME string `json:"mime"`
	Size int64  `json:"size"`
	URL  string `json:"url"`
}
type attachmentBlob struct {
	ChatAttachment
	Content []byte
}

var chatMediaTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".pdf": "application/pdf", ".mp3": "audio/mpeg", ".wav": "audio/wav", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".flac": "audio/flac", ".webm": "audio/webm"}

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
	err := s.db.QueryRow("SELECT id,name,mime,size,content,document_id,session_id FROM ai_chat_attachments WHERE id=?", id).Scan(&blob.ID, &blob.Name, &blob.MIME, &blob.Size, &blob.Content, &storedDoc, &storedSession)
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
	var total int64
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		blob, err := s.chatAttachment(id, docID, sessionID)
		if err != nil {
			return nil, err
		}
		total += blob.Size
		if total > maxChatAttachmentBytes {
			return nil, fail(413, "本次附件合计超过 18 MiB，请减少选择")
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
	var total int64
	for _, file := range files {
		seen[file.ID] = true
		total += file.Size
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
			if total+file.Size <= maxChatAttachmentBytes {
				files = append(files, file)
				total += file.Size
			}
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
	r.Body = http.MaxBytesReader(w, r.Body, maxChatAttachmentBytes+(1<<20))
	if err := r.ParseMultipartForm(maxChatAttachmentBytes + (1 << 20)); err != nil {
		aiError(w, fail(413, "附件无法读取或超过 18 MiB"))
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
		aiError(w, fail(415, "支持 PNG、JPEG、WebP、PDF 和 MP3、WAV、M4A、OGG、FLAC、WebM 音频"))
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, maxChatAttachmentBytes+1))
	if err != nil || len(data) > maxChatAttachmentBytes {
		aiError(w, fail(413, "单个附件不能超过 18 MiB"))
		return
	}
	if !validChatMedia(data, kind) {
		aiError(w, fail(415, "文件内容与扩展名不匹配，请检查附件格式"))
		return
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
	_, err = s.db.Exec("INSERT INTO ai_chat_attachments(id,document_id,session_id,name,mime,size,content,created_at) VALUES(?,?,?,?,?,?,?,?)", id, doc.ID, session.ID, name, kind, len(data), data, now())
	if err != nil {
		aiError(w, err)
		return
	}
	jsonResponse(w, 200, ChatAttachment{ID: id, Name: name, MIME: kind, Size: int64(len(data)), URL: "/api/ai/attachments/" + id})
}

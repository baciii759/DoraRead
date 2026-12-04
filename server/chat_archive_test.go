package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func buildTestArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, content := range files {
		part, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestZipAttachmentExtractsTextAndSkipsBinaryParts(t *testing.T) {
	prompt := ""
	forwarded := -1
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Content-Type"), "multipart/form-data") {
			if err := r.ParseMultipartForm(2 << 20); err != nil {
				t.Error(err)
			}
			forwarded = len(r.MultipartForm.File["files"])
			prompt = r.FormValue("prompt")
		} else {
			var body Object
			_ = json.NewDecoder(r.Body).Decode(&body)
			prompt, _ = body["prompt"].(string)
			forwarded = 0
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: delta\ndata: {\"text\":\"answer\"}\n\nevent: done\ndata: {}\n\n")
	})
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/lFEAAAAASUVORK5CYII=")
	archive := buildTestArchive(t, map[string][]byte{
		"repo-main/README.md":    []byte("# Repo\n\nZIP_MARKER_TEXT\n"),
		"repo-main/docs/note.md": []byte("笔记正文"),
		"repo-main/logo.png":     png,
		"../evil.txt":            []byte("ESCAPED_TRAVERSAL"),
	})
	if err := s.persist(); err != nil {
		t.Fatal(err)
	}
	session := sessionForTest(t, s, input["path"].(string))
	uploaded := uploadForTest(t, s, input["path"].(string), session.ID, "repo.zip", archive, true)
	if uploaded.Code != 200 {
		t.Fatal(uploaded.Code, uploaded.Body.String())
	}
	var file ChatAttachment
	if err := json.Unmarshal(uploaded.Body.Bytes(), &file); err != nil {
		t.Fatal(err)
	}
	if file.MIME != "application/zip" || file.Entries != 3 {
		t.Fatalf("unexpected archive metadata: %+v", file)
	}
	download := call(t, s, "GET", file.URL, nil, true)
	if download.Code != 200 || !bytes.Equal(download.Body.Bytes(), archive) {
		t.Fatal("stored archive cannot be downloaded unchanged")
	}
	media := uploadForTest(t, s, input["path"].(string), session.ID, "pixel.png", png, true)
	var image ChatAttachment
	_ = json.Unmarshal(media.Body.Bytes(), &image)

	input["sessionId"] = session.ID
	input["attachmentIds"] = []string{file.ID, image.ID}
	if w := call(t, s, "POST", "/api/ai/ask", input, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if forwarded != 1 {
		t.Fatalf("archive was forwarded as a binary part: %d files", forwarded)
	}
	for _, expected := range []string{"压缩包内容", "ZIP_MARKER_TEXT", "笔记正文", "repo-main/README.md"} {
		if !strings.Contains(prompt, expected) {
			t.Fatalf("prompt is missing %q", expected)
		}
	}
	if strings.Contains(prompt, "ESCAPED_TRAVERSAL") || strings.Contains(prompt, "../evil.txt") {
		t.Fatal("parent-relative archive entry leaked into context")
	}

	input["contextDetails"] = true
	preview := call(t, s, "POST", "/api/ai/context/preview", input, true)
	var plan ContextPlan
	if preview.Code != 200 || json.Unmarshal(preview.Body.Bytes(), &plan) != nil {
		t.Fatal(preview.Code, preview.Body.String())
	}
	found := false
	for _, section := range plan.Sections {
		if strings.HasPrefix(section.ID, "archive-") {
			found = true
			if section.Tokens == 0 || !strings.Contains(section.Content, "ZIP_MARKER_TEXT") {
				t.Fatal("archive section was not budgeted", section)
			}
		}
	}
	if !found {
		t.Fatal("archive section missing from context preview")
	}
}

func TestZipAttachmentValidationAndLargeUploads(t *testing.T) {
	s, input := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: done\ndata: {}\n\n")
	})
	if err := s.persist(); err != nil {
		t.Fatal(err)
	}
	session := sessionForTest(t, s, input["path"].(string))
	for name, content := range map[string][]byte{"broken.zip": []byte("not a zip"), "fake.zip": []byte("%PDF-1.4")} {
		if w := uploadForTest(t, s, input["path"].(string), session.ID, name, content, true); w.Code != 415 {
			t.Fatal("invalid archive accepted", name, w.Code)
		}
	}
	tooMany := map[string][]byte{}
	for index := 0; index < maxArchiveEntries+1; index++ {
		tooMany[fmt.Sprintf("f/%04d.txt", index)] = []byte("x")
	}
	if w := uploadForTest(t, s, input["path"].(string), session.ID, "many.zip", buildTestArchive(t, tooMany), true); w.Code != 413 {
		t.Fatal("oversized entry count accepted", w.Code)
	}
	// The former 18 MiB aggregate limit must not reject a single large file.
	large := append([]byte("%PDF-1.4\n"), bytes.Repeat([]byte("A"), 20<<20)...)
	if w := uploadForTest(t, s, input["path"].(string), session.ID, "large.pdf", large, true); w.Code != 200 {
		t.Fatal("large attachment rejected", w.Code, w.Body.String())
	}
}

package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestHistoricalAttachmentsAreNotResentOrBudgeted(t *testing.T) {
	var receivedFiles []int
	s, value := setupAI(t, func(w http.ResponseWriter, r *http.Request) {
		count := 0
		if strings.Contains(r.Header.Get("Content-Type"), "multipart/form-data") {
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Error(err)
			}
			count = len(r.MultipartForm.File["files"])
		} else {
			var body Object
			_ = json.NewDecoder(r.Body).Decode(&body)
			if strings.Contains(fmt.Sprint(body["prompt"]), "availableAttachments") {
				t.Error("historical attachment advertised as current")
			}
		}
		receivedFiles = append(receivedFiles, count)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: delta\ndata: {\"text\":\"answer\"}\n\nevent: done\ndata: {}\n\n")
	})
	input := contextInput(t, value)
	saved := saveContextHistory(t, s, &input, 1, "Previous answer")
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/lFEAAAAASUVORK5CYII=")
	upload := uploadForTest(t, s, input.Path, input.SessionID, "test.png", png, true)
	if upload.Code != 200 {
		t.Fatal(upload.Body.String())
	}
	var file ChatAttachment
	_ = json.Unmarshal(upload.Body.Bytes(), &file)
	input.AttachmentIDs = []string{file.ID}
	if w := call(t, s, "POST", "/api/ai/ask", input, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	turn := saved[0]
	turn.ID = randomToken(16)
	turn.CreatedAt = now()
	turn.Attachments = []ChatAttachment{file}
	if w := call(t, s, "POST", "/api/ai/conversations", Object{"path": input.Path, "turn": turn}, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	input.AttachmentIDs = nil
	input.ContextDetails = true
	w := call(t, s, "POST", "/api/ai/context/preview", input, true)
	var plan ContextPlan
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &plan) != nil {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, section := range plan.Sections {
		if section.ID == "attachments" && section.Tokens != 0 {
			t.Fatal("history consumed media budget", section)
		}
	}
	if w := call(t, s, "POST", "/api/ai/ask", input, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	// Old clients may still send historical IDs. The server must ignore them.
	input.ContextMode = ""
	input.History = []AITurn{{Question: "old", Answer: "answer", AttachmentIDs: []string{file.ID}}}
	if w := call(t, s, "POST", "/api/ai/ask", input, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if fmt.Sprint(receivedFiles) != "[1 0 0]" {
		t.Fatal("media was replayed", receivedFiles)
	}
	if w := call(t, s, "GET", file.URL, nil, true); w.Code != 200 || w.Body.Len() != len(png) {
		t.Fatal("original history file was removed")
	}
}

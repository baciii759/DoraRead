package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fixture(t *testing.T, handler http.HandlerFunc) *Service {
	t.Helper()
	upstream := httptest.NewServer(handler)
	t.Cleanup(upstream.Close)
	return newService(Config{APIBaseURL: upstream.URL, DefaultModel: "test-model", Models: []string{"test-model", "other-model"}, TranscriptionModel: "test-transcribe"}, "private-test-key", upstream.Client())
}

func post(t *testing.T, service *Service, body, kind string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", "http://127.0.0.1:18790/api/chat", strings.NewReader(body))
	r.Header.Set("Content-Type", kind)
	w := httptest.NewRecorder()
	service.ServeHTTP(w, r)
	return w
}

func finish(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"answer\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"model\":\"test-model\"}}\n\n")
}

func TestPayloadAndIncrementalDelivery(t *testing.T) {
	finishStream := make(chan struct{})
	defer close(finishStream)
	payloads := make(chan map[string]any, 1)
	service := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses" || r.Header.Get("Authorization") != "Bearer private-test-key" {
			t.Error("incorrect upstream route or authorization")
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		payloads <- payload
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"first\"}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-finishStream:
		case <-r.Context().Done():
			return
		}
		fmt.Fprint(w, "data: {\"type\":\"response.completed\"}\n\n")
	})
	server := httptest.NewServer(service)
	defer server.Close()
	body := `{"prompt":"question","model":"other-model","instructions":"skill instructions","reasoningEffort":"high","format":{"type":"json_schema","name":"supplement","strict":true,"schema":{"type":"object","additionalProperties":false}}}`
	response, err := server.Client().Post(server.URL+"/api/chat", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	line, err := reader.ReadString('\n')
	if err != nil || line != "event: delta\n" {
		t.Fatalf("first event did not arrive before completion: %q %v", line, err)
	}
	payload := <-payloads
	if payload["instructions"] != "skill instructions" || payload["model"] != "other-model" || payload["store"] != false || payload["stream"] != true {
		t.Fatal("request options were not preserved")
	}
	if payload["reasoning"].(map[string]any)["effort"] != "high" || payload["text"].(map[string]any)["format"].(map[string]any)["name"] != "supplement" {
		t.Fatal("reasoning or structured output was not preserved")
	}
	// Closing a client before upstream completion must cancel that request.
	_ = response.Body.Close()
	deadline := time.Now().Add(2 * time.Second)
	for service.active.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if service.active.Load() != 0 {
		t.Fatal("disconnect did not cancel the upstream request")
	}
}

func multipartBody(t *testing.T, fields map[string]string, files []File) (string, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range files {
		part, err := writer.CreateFormFile("files", file.Name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write(file.Data)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body.String(), writer.FormDataContentType()
}

func TestMultimodalTranscriptionAndCache(t *testing.T) {
	var transcriptions atomic.Int32
	var generations atomic.Int32
	service := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/audio/transcriptions" {
			transcriptions.Add(1)
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Error(err)
			}
			file, header, err := r.FormFile("file")
			if err != nil {
				t.Error(err)
				return
			}
			defer file.Close()
			data, _ := io.ReadAll(file)
			if header.Filename != "voice.wav" || string(data) != "audio bytes" || r.FormValue("model") != "test-transcribe" {
				t.Error("transcription input changed")
			}
			jsonResponse(w, 200, map[string]string{"text": "spoken words"})
			return
		}
		generations.Add(1)
		var payload struct {
			Input []struct {
				Content []map[string]any `json:"content"`
			} `json:"input"`
			Instructions string `json:"instructions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		content := payload.Input[0].Content
		if len(content) != 5 || content[2]["type"] != "input_image" || !strings.HasPrefix(content[2]["image_url"].(string), "data:image/png;base64,") || content[3]["type"] != "input_file" || content[3]["filename"] != "paper.pdf" || !strings.Contains(content[4]["text"].(string), "spoken words") || payload.Instructions != "selected skill" {
			t.Error("multimodal inputs or instructions were lost")
		}
		finish(w)
	})
	fields := map[string]string{"prompt": "compare attachments", "instructions": "selected skill", "reasoning_effort": "low"}
	files := []File{{Name: "image.png", Data: []byte("png bytes")}, {Name: "paper.pdf", Data: []byte("%PDF-fixture")}, {Name: "voice.wav", Data: []byte("audio bytes")}}
	for range 2 {
		body, kind := multipartBody(t, fields, files)
		w := post(t, service, body, kind)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "event: done") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if transcriptions.Load() != 1 || generations.Load() != 2 {
		t.Fatal("audio was transcribed again on follow-up")
	}
}

func TestValidationStopsBeforeUpstream(t *testing.T) {
	var calls atomic.Int32
	service := fixture(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); finish(w) })
	cases := []struct {
		body, kind string
		status     int
	}{
		{`{"prompt":"x","unknown":"private"}`, "application/json", 400},
		{`{"prompt":"x","model":"not-configured"}`, "application/json", 400},
		{`{"prompt":"x","reasoningEffort":"max"}`, "application/json", 400},
		{`{"prompt":"x","format":{"type":"json_schema","name":"x","strict":true,"schema":{"type":"object"}}}`, "application/json", 400},
		{`{"prompt":"x","instructions":null}`, "application/json", 400},
		{`{"prompt":"x"}`, "text/plain", 415},
		{`{"prompt":"` + strings.Repeat("a", maxBodyBytes) + `"}`, "application/json", 413},
	}
	for _, item := range cases {
		w := post(t, service, item.body, item.kind)
		if w.Code != item.status {
			t.Errorf("expected %d, got %d", item.status, w.Code)
		}
	}
	files := make([]File, 9)
	for index := range files {
		files[index] = File{Name: "file.png", Data: []byte("fixture")}
	}
	body, kind := multipartBody(t, map[string]string{"prompt": "x"}, files)
	if post(t, service, body, kind).Code != 400 {
		t.Fatal("too many files accepted")
	}
	if calls.Load() != 0 {
		t.Fatal("invalid input reached OpenAI")
	}
}

func TestErrorsRemainPrivateAndPartialStreamsStayIncomplete(t *testing.T) {
	cases := []struct {
		name, body, kind string
		status           int
		expected         string
	}{
		{"quota", `{"error":{"code":"insufficient_quota","message":"private-test-key private user content"}}`, "application/json", 429, "insufficient_quota"},
		{"auth", `{"error":{"message":"private-test-key"}}`, "application/json", 401, "未接受"},
		{"partial", "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial answer\"}\n\n", "text/event-stream", 200, "stream_interrupted"},
		{"failed", "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"message\":\"private-test-key\"}}}\n\n", "text/event-stream", 200, "upstream_error"},
		{"incomplete", "data: {\"type\":\"response.incomplete\"}\n\n", "text/event-stream", 200, "incomplete_response"},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			service := fixture(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", item.kind)
				w.WriteHeader(item.status)
				fmt.Fprint(w, item.body)
			})
			w := post(t, service, `{"prompt":"x"}`, "application/json")
			if !strings.Contains(w.Body.String(), item.expected) || strings.Contains(w.Body.String(), "private-test-key") || strings.Contains(w.Body.String(), "private user content") || strings.Contains(w.Body.String(), "event: done") {
				t.Fatal("error was leaked or marked complete", w.Body.String())
			}
		})
	}
}

func TestModelCatalogAndLoopbackOrigin(t *testing.T) {
	service := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, 200, map[string]any{"data": []map[string]string{{"id": "other-model"}, {"id": "not-configured"}}})
	})
	if err := service.refreshModels(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(service.models, ",") != "test-model,other-model" {
		t.Fatal(service.models)
	}
	for _, route := range []string{"/health", "/api/models"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "http://127.0.0.1:18790"+route, nil)
		service.ServeHTTP(w, r)
		if w.Code != 200 || strings.Contains(w.Body.String(), "private-test-key") {
			t.Fatal(w.Code)
		}
	}
	r := httptest.NewRequest("POST", "http://untrusted.invalid/api/chat", strings.NewReader(`{"prompt":"x"}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	service.ServeHTTP(w, r)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "invalid_origin") {
		t.Fatal("untrusted host accepted")
	}
}

func TestCompletedEventIncludesExactUsage(t *testing.T) {
	service := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"model\":\"test-model-snapshot\",\"usage\":{\"input_tokens\":1200,\"output_tokens\":45,\"total_tokens\":1245,\"input_tokens_details\":{\"cached_tokens\":300},\"output_tokens_details\":{\"reasoning_tokens\":12}}}}\n\n")
	})
	w := post(t, service, `{"prompt":"x"}`, "application/json")
	var done map[string]any
	for _, frame := range strings.Split(w.Body.String(), "\n\n") {
		for _, line := range strings.Split(frame, "\n") {
			if strings.HasPrefix(line, "data: ") && strings.Contains(line, "\"usage\"") {
				if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &done); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	usage, _ := done["usage"].(map[string]any)
	if done["model"] != "test-model-snapshot" || usage["input_tokens"] != float64(1200) || usage["output_tokens"] != float64(45) || usage["total_tokens"] != float64(1245) || usage["cached_tokens"] != float64(300) || usage["reasoning_tokens"] != float64(12) {
		t.Fatalf("usage was not relayed: %#v", done)
	}
}

func TestConfigRejectsPublicListenersAndExposedKeys(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "key")
	file := filepath.Join(dir, "config.json")
	if err := os.WriteFile(key, []byte("private-test-key"), 0600); err != nil {
		t.Fatal(err)
	}
	config := Config{Listen: "127.0.0.1:18790", APIKeyFile: key, APIBaseURL: "https://api.openai.com/v1", DefaultModel: "test-model", TranscriptionModel: "test-transcribe", ProxyURL: "socks5h://127.0.0.1:17890"}
	write := func() {
		data, _ := json.Marshal(config)
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	if _, _, err := loadConfig(file); err != nil {
		t.Fatal(err)
	}
	config.Listen = "0.0.0.0:18790"
	write()
	if _, _, err := loadConfig(file); err == nil {
		t.Fatal("public listener accepted")
	}
	config.Listen = "127.0.0.1:18790"
	config.APIBaseURL = "http://api.openai.com/v1"
	write()
	if _, _, err := loadConfig(file); err == nil {
		t.Fatal("unencrypted upstream accepted")
	}
	config.APIBaseURL = "https://api.openai.com/v1"
	write()
	if err := os.Chmod(key, 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadConfig(file); err == nil {
		t.Fatal("exposed key accepted")
	}
}

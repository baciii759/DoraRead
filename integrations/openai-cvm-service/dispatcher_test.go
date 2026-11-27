package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDispatcherPreservesGatewayCatalogAndJSON(t *testing.T) {
	body := `{"model":"deepseek-flash","prompt":"fixture","reasoningEffort":"max","providerOption":"preserve"}`
	var posts atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			jsonResponse(w, 200, map[string]any{"default_model": "deepseek-flash", "models": []string{"deepseek-flash", "test-model"}, "model_details": map[string]any{"deepseek-flash": map[string]any{"context_window": 1048576}}})
			return
		}
		posts.Add(1)
		data, _ := io.ReadAll(r.Body)
		if string(data) != body {
			t.Error("provider-specific JSON changed")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: done\ndata: {}\n\n")
	}))
	defer gateway.Close()
	service := fixture(t, func(w http.ResponseWriter, r *http.Request) { t.Error("DeepSeek request reached OpenAI") })
	service.config.GatewayURL = gateway.URL
	dispatcher := service.dispatcher()
	for _, request := range []*http.Request{httptest.NewRequest("GET", "http://127.0.0.1/api/models", nil), httptest.NewRequest("POST", "http://127.0.0.1/api/chat", strings.NewReader(body))} {
		request.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		dispatcher.ServeHTTP(w, request)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		if request.Method == "GET" && !strings.Contains(w.Body.String(), "1048576") {
			t.Fatal("gateway metadata was lost")
		}
	}
	if posts.Load() != 1 {
		t.Fatal("JSON did not reach the deployed gateway")
	}
}

func TestDispatcherRoutesOpenAIMultipartBeforeJSONGateway(t *testing.T) {
	var gatewayCalls, openAICalls atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gatewayCalls.Add(1)
		t.Error("OpenAI media reached the JSON gateway")
	}))
	defer gateway.Close()
	service := fixture(t, func(w http.ResponseWriter, r *http.Request) { openAICalls.Add(1); finish(w) })
	service.config.GatewayURL = gateway.URL
	body, kind := multipartBody(t, map[string]string{"model": "test-model", "prompt": "describe fixture", "instructions": "selected skill"}, []File{{Name: "image.png", Data: []byte("fixture image")}})
	r := httptest.NewRequest("POST", "http://127.0.0.1/api/chat", strings.NewReader(body))
	r.Header.Set("Content-Type", kind)
	w := httptest.NewRecorder()
	service.dispatcher().ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "event: done") || gatewayCalls.Load() != 0 || openAICalls.Load() != 1 {
		t.Fatal("multipart dispatch failed", w.Code, w.Body.String())
	}
}

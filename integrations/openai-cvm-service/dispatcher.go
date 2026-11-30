package main

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
)

// The deployed provider gateway accepts JSON. Keep its model metadata and
// provider-specific behavior, and route legacy OpenAI multipart requests to
// the OpenAI handler before they reach that JSON decoder.
func (s *Service) dispatcher() http.Handler {
	target, _ := url.Parse(s.config.GatewayURL)
	gateway := httputil.NewSingleHostReverseProxy(target)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	gateway.Transport = transport
	gateway.FlushInterval = -1
	gateway.ModifyResponse = s.augmentCatalog
	gateway.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		writeError(w, requestError{502, "gateway_unavailable", "AI 网关暂时无法连接，请稍后重试。"})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && (r.URL.Path == "/api/chat" || r.URL.Path == "/api/tokens") {
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
			if err != nil {
				writeError(w, requestError{413, "body_too_large", "请求过大。"})
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
			if s.tryContextRequest(w, r, data) {
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
		}
		if r.Method != "POST" || r.URL.Path != "/api/chat" {
			gateway.ServeHTTP(w, r)
			return
		}
		kind, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || kind != "multipart/form-data" {
			gateway.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		if err != nil {
			writeError(w, requestError{413, "body_too_large", "请求超过 20 MiB，请压缩附件或分次发送。"})
			return
		}
		reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		model, seen := "", false
		for {
			part, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				writeError(w, invalid("invalid_form", "附件表单格式有误。"))
				return
			}
			if part.FormName() != "model" {
				continue
			}
			value, err := io.ReadAll(io.LimitReader(part, 512))
			if err != nil || seen || len(value) >= 512 || part.FileName() != "" {
				writeError(w, invalid("invalid_model", "请选择有效的回复模型。"))
				return
			}
			model, seen = strings.TrimSpace(string(value)), true
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		for _, available := range s.models {
			if model == available {
				s.ServeHTTP(w, r)
				return
			}
		}
		gateway.ServeHTTP(w, r)
	})
}

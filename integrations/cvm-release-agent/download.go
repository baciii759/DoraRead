package main

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

func allowedArtifactURL(raw string) bool {
	if len(raw) > 16384 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, suffix := range []string{".blob.core.windows.net", ".githubusercontent.com", ".actions.githubusercontent.com"} {
		if strings.HasSuffix(host, suffix) && host != suffix[1:] {
			return true
		}
	}
	return false
}
func unpackDownload(file string, destination io.Writer) (int64, error) {
	archive, err := zip.OpenReader(file)
	if err != nil {
		return 0, errors.New("download is not a GitHub artifact ZIP")
	}
	defer archive.Close()
	seen := map[string]bool{}
	var copied int64
	for _, entry := range archive.File {
		if entry.Name != "artifact.json" && entry.Name != "doraread-release.tar.gz" {
			return 0, errors.New("downloaded artifact contains unexpected entries")
		}
		if seen[entry.Name] || !entry.Mode().IsRegular() || entry.UncompressedSize64 > maxArtifactBytes {
			return 0, errors.New("downloaded artifact entry is invalid")
		}
		seen[entry.Name] = true
		reader, err := entry.Open()
		if err != nil {
			return 0, errors.New("downloaded artifact cannot be opened")
		}
		if entry.Name == "artifact.json" {
			_, err = io.Copy(io.Discard, io.LimitReader(reader, (1<<20)+1))
		} else {
			copied, err = io.Copy(destination, io.LimitReader(reader, maxArtifactBytes+1))
		}
		reader.Close()
		if err != nil || copied > maxArtifactBytes {
			return 0, errors.New("downloaded artifact cannot be read")
		}
	}
	if !seen["doraread-release.tar.gz"] || copied < 1 {
		return 0, errors.New("downloaded artifact has no application archive")
	}
	return copied, nil
}
func downloadArtifact(ctx context.Context, cfg Config, raw string, destination io.Writer) (int64, error) {
	if !allowedArtifactURL(raw) {
		return 0, errors.New("artifact download URL is not an allowed HTTPS storage host")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	if cfg.JWKSProxyURL != "" {
		proxy, _ := url.Parse(cfg.JWKSProxyURL)
		transport.Proxy = http.ProxyURL(proxy)
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 20 * time.Minute, CheckRedirect: func(next *http.Request, previous []*http.Request) error {
		if len(previous) > 3 || !allowedArtifactURL(next.URL.String()) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	request, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return 0, errors.New("invalid artifact download request")
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, errors.New("artifact storage could not be reached")
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return 0, errors.New("artifact storage rejected download")
	}
	file, err := os.CreateTemp(cfg.DataDirectory, "download-*.zip")
	if err != nil {
		return 0, errors.New("cannot prepare artifact download")
	}
	name := file.Name()
	defer os.Remove(name)
	size, copyErr := io.Copy(file, io.LimitReader(response.Body, maxArtifactBytes+1))
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil || size < 1 || size > maxArtifactBytes {
		return 0, errors.New("artifact download was incomplete or too large")
	}
	return unpackDownload(name, destination)
}

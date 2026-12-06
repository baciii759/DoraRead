package main

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

type Config struct {
	Listen            string `json:"listen"`
	Repository        string `json:"repository"`
	RepositoryID      string `json:"repositoryId,omitempty"`
	Audience          string `json:"audience"`
	DataDirectory     string `json:"dataDirectory"`
	ReleasesDirectory string `json:"releasesDirectory"`
	CurrentLink       string `json:"currentLink"`
	BackupDirectory   string `json:"backupDirectory"`
	JWKSProxyURL      string `json:"jwksProxyURL,omitempty"`
	AppHealthURL      string `json:"appHealthURL"`
	OpenAIHealthURL   string `json:"openaiHealthURL"`
}

func defaults() Config {
	return Config{Listen: "127.0.0.1:4388", Audience: "doraread-cvm", DataDirectory: "/var/lib/doraread-deploy", ReleasesDirectory: "/opt/doraread/releases", CurrentLink: "/opt/doraread/current", BackupDirectory: "/var/backups/doraread", AppHealthURL: "http://127.0.0.1:4387/api/health", OpenAIHealthURL: "http://127.0.0.1:18790/health"}
}
func localURL(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "http" && u.User == nil && net.ParseIP(u.Hostname()) != nil && net.ParseIP(u.Hostname()).IsLoopback() && u.RawQuery == "" && u.Fragment == ""
}
func loadConfig(file string) (Config, error) {
	cfg := defaults()
	data, err := os.ReadFile(file)
	if err != nil {
		return cfg, errors.New("cannot read release receiver configuration")
	}
	if json.Unmarshal(data, &cfg) != nil {
		return cfg, errors.New("invalid release receiver configuration")
	}
	host, _, err := net.SplitHostPort(cfg.Listen)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		return cfg, errors.New("release receiver must listen on a loopback IP")
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`).MatchString(cfg.Repository) || !digitsPattern.MatchString(cfg.RepositoryID) || cfg.Audience == "" {
		return cfg, errors.New("repository, immutable repository ID and audience are required")
	}
	for _, value := range []string{cfg.DataDirectory, cfg.ReleasesDirectory, cfg.CurrentLink, cfg.BackupDirectory} {
		if !filepath.IsAbs(value) || filepath.Clean(value) == "/" {
			return cfg, errors.New("release directories must be absolute non-root paths")
		}
	}
	if !localURL(cfg.AppHealthURL) || !localURL(cfg.OpenAIHealthURL) {
		return cfg, errors.New("application health URLs must use loopback HTTP")
	}
	if cfg.JWKSProxyURL != "" && !localURL(cfg.JWKSProxyURL) {
		return cfg, errors.New("JWKS proxy must use loopback HTTP")
	}
	return cfg, nil
}
func oidcClient(cfg Config) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	if cfg.JWKSProxyURL != "" {
		proxy, _ := url.Parse(cfg.JWKSProxyURL)
		transport.Proxy = http.ProxyURL(proxy)
	}
	return &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

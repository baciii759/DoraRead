package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const oldConfig = `mixed-port: 17890
allow-lan: false
bind-address: 127.0.0.1
external-controller: 127.0.0.1:19091
secret: private-controller-secret
proxies: []
rules: [MATCH,DORAREAD-OPENAI]
`

func TestSubscriptionImportsOnlyMatchingNodes(t *testing.T) {
	input := `mixed-port: 9999
external-controller: 0.0.0.0:9090
secret: untrusted
tun: {enable: true}
proxy-providers: {untrusted: {url: 'https://untrusted.invalid'}}
proxies:
  - {name: 'US test', type: vmess, server: example.invalid, port: 443, uuid: fixture}
  - {name: 'US test', type: vmess, server: duplicate.invalid, port: 443}
  - {name: 'Other location', type: vmess, server: other.invalid, port: 443}
  - {name: 'US plugin', type: unsupported, server: example.invalid, port: 443}
`
	data, count, err := candidateConfig([]byte(oldConfig), []byte(input), "US")
	if err != nil || count != 1 {
		t.Fatal(count, err)
	}
	var cfg map[string]any
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg["mixed-port"] != 17890 || cfg["secret"] != "private-controller-secret" || cfg["external-controller"] != "127.0.0.1:19091" || cfg["tun"] != nil || cfg["proxy-providers"] != nil {
		t.Fatal("subscription replaced local infrastructure configuration")
	}
	group := cfg["proxy-groups"].([]any)[0].(map[string]any)
	if group["type"] != "fallback" || group["interval"] != 60 || group["expected-status"] != 401 || group["lazy"] != false {
		t.Fatal("failover checks are missing")
	}
	if _, _, err := candidateConfig([]byte(oldConfig), []byte("proxies: []"), "US"); err == nil {
		t.Fatal("empty subscription replaced working nodes")
	}
}

func TestCandidatePromotionAndRollback(t *testing.T) {
	for _, failure := range []string{"", "validation", "reload", "probe"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			cfg := settings{DataDirectory: dir, ConfigPath: filepath.Join(dir, "config.yaml")}
			if err := os.WriteFile(cfg.ConfigPath, []byte(oldConfig), 0600); err != nil {
				t.Fatal(err)
			}
			candidate := []byte("new working configuration")
			reloaded := ""
			calls := 0
			ops := operations{
				validate: func(file string) error {
					if failure == "validation" {
						return errors.New("fixture")
					}
					return nil
				},
				reload: func(file string) error {
					calls++
					reloaded = file
					if failure == "reload" && calls == 1 {
						return errors.New("connection lost after reload")
					}
					return nil
				},
				probe: func() error {
					if failure == "probe" {
						return errors.New("no OpenAI route")
					}
					return nil
				},
			}
			err := apply(cfg, []byte(oldConfig), candidate, ops)
			saved, _ := os.ReadFile(cfg.ConfigPath)
			if failure == "" {
				if err != nil || string(saved) != string(candidate) {
					t.Fatal("valid candidate not promoted", err)
				}
				backup, _ := os.ReadFile(cfg.ConfigPath + ".previous")
				if string(backup) != oldConfig {
					t.Fatal("previous configuration was not backed up")
				}
				info, _ := os.Stat(cfg.ConfigPath)
				if info.Mode().Perm() != 0600 {
					t.Fatal("proxy credentials are exposed")
				}
			} else {
				if err == nil || string(saved) != oldConfig {
					t.Fatal("failed candidate replaced the saved configuration")
				}
				if failure != "validation" && reloaded != cfg.ConfigPath {
					t.Fatal("previous runtime configuration was not reloaded")
				}
			}
			files, _ := filepath.Glob(filepath.Join(dir, ".candidate-*"))
			if len(files) != 0 {
				t.Fatal("candidate credentials remain after completion")
			}
		})
	}
}

func TestSubscriptionErrorsDoNotDiscloseTokens(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) }))
	defer server.Close()
	_, err := download(context.Background(), settings{SubscriptionURL: server.URL + "/?token=private-subscription-token", ProxyURL: "http://127.0.0.1:1"})
	if err == nil || strings.Contains(err.Error(), "private-subscription-token") || strings.Contains(err.Error(), server.URL) {
		t.Fatal("subscription error exposed a private URL")
	}
}

func TestPrivateSubscriptionSettings(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	cfg := settings{SubscriptionURL: "https://subscription.invalid/?token=private", ConfigPath: filepath.Join(dir, "config.yaml"), DataDirectory: dir, MihomoBinary: "/opt/doraread/bin/mihomo", ProxyURL: "http://127.0.0.1:17890", NodePattern: "US"}
	data, _ := json.Marshal(cfg)
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSettings(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSettings(file); err == nil {
		t.Fatal("publicly readable subscription settings accepted")
	}
	if err := os.Chmod(file, 0600); err != nil {
		t.Fatal(err)
	}
	cfg.ProxyURL = "http://public.invalid:17890"
	data, _ = json.Marshal(cfg)
	_ = os.WriteFile(file, data, 0600)
	if _, err := loadSettings(file); err == nil {
		t.Fatal("nonlocal proxy accepted")
	}
}

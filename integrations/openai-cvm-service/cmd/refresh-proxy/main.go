package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"
)

type settings struct {
	SubscriptionURL string `json:"subscriptionURL"`
	ConfigPath      string `json:"configPath"`
	DataDirectory   string `json:"dataDirectory"`
	MihomoBinary    string `json:"mihomoBinary"`
	ProxyURL        string `json:"proxyURL"`
	NodePattern     string `json:"nodePattern"`
}

func localURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "http" && u.User == nil && net.ParseIP(u.Hostname()) != nil && net.ParseIP(u.Hostname()).IsLoopback()
}

func loadSettings(file string) (settings, error) {
	var cfg settings
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return cfg, errors.New("subscription settings must be a private regular file")
	}
	data, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(data, &cfg) != nil {
		return cfg, errors.New("cannot read subscription settings")
	}
	u, err := url.Parse(cfg.SubscriptionURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return cfg, errors.New("subscription URL must use HTTPS")
	}
	if !localURL(cfg.ProxyURL) || !filepath.IsAbs(cfg.ConfigPath) || !filepath.IsAbs(cfg.DataDirectory) || !filepath.IsAbs(cfg.MihomoBinary) || filepath.Dir(cfg.ConfigPath) != filepath.Clean(cfg.DataDirectory) {
		return cfg, errors.New("configure absolute service paths and a loopback HTTP proxy")
	}
	if _, err := regexp.Compile(cfg.NodePattern); err != nil || cfg.NodePattern == "" {
		return cfg, errors.New("nodePattern must be a nonempty regular expression")
	}
	return cfg, nil
}

func download(ctx context.Context, cfg settings) ([]byte, error) {
	for _, proxyAddress := range []string{"", cfg.ProxyURL} {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		if proxyAddress != "" {
			proxy, _ := url.Parse(proxyAddress)
			transport.Proxy = http.ProxyURL(proxy)
		}
		client := &http.Client{Transport: transport, Timeout: 20 * time.Second, CheckRedirect: func(next *http.Request, previous []*http.Request) error {
			if next.URL.Scheme != "https" || next.URL.Host != previous[0].URL.Host || len(previous) > 4 {
				return http.ErrUseLastResponse
			}
			return nil
		}}
		r, err := http.NewRequestWithContext(ctx, "GET", cfg.SubscriptionURL, nil)
		if err != nil {
			return nil, errors.New("cannot create subscription request")
		}
		r.Header.Set("User-Agent", "clash.meta")
		response, err := client.Do(r)
		if err != nil {
			transport.CloseIdleConnections()
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(response.Body, (2<<20)+1))
		response.Body.Close()
		transport.CloseIdleConnections()
		if response.StatusCode == 200 && readErr == nil && len(data) > 0 && len(data) <= 2<<20 {
			return data, nil
		}
	}
	// HTTP errors can include the subscription token. Never include their text.
	return nil, errors.New("subscription download failed; the active configuration is unchanged")
}

func candidateConfig(current, subscription []byte, pattern string) ([]byte, int, error) {
	var base map[string]any
	var input struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if yaml.Unmarshal(current, &base) != nil || base == nil || yaml.Unmarshal(subscription, &input) != nil {
		return nil, 0, errors.New("proxy configuration or subscription is invalid YAML")
	}
	matcher, err := regexp.Compile(pattern)
	if err != nil {
		return nil, 0, errors.New("node filter is invalid")
	}
	allowed := map[string]bool{"vmess": true, "vless": true, "hysteria2": true, "ss": true, "trojan": true, "tuic": true}
	nodes := []map[string]any{}
	names := []string{}
	seen := map[string]bool{}
	for _, node := range input.Proxies {
		name, _ := node["name"].(string)
		kind, _ := node["type"].(string)
		if name == "" || len(name) > 500 || strings.ContainsAny(name, "\r\n") || !matcher.MatchString(name) || !allowed[kind] || seen[name] {
			continue
		}
		seen[name] = true
		nodes = append(nodes, node)
		names = append(names, name)
		if len(nodes) > 128 {
			return nil, 0, errors.New("subscription has too many matching nodes")
		}
	}
	if len(nodes) == 0 {
		return nil, 0, errors.New("subscription contains no eligible nodes; the active configuration is unchanged")
	}
	controller, _ := base["external-controller"].(string)
	secret, _ := base["secret"].(string)
	if !localURL("http://"+controller) || secret == "" {
		return nil, 0, errors.New("a private loopback proxy controller is required")
	}
	base["proxies"] = nodes
	base["proxy-groups"] = []map[string]any{{"name": "DORAREAD-OPENAI", "type": "fallback", "proxies": names, "url": "https://api.openai.com/v1/models", "expected-status": 401, "interval": 60, "timeout": 6000, "lazy": false}}
	// Only nodes are taken from the subscription. Its rules, listeners, providers,
	// DNS and controller settings never replace the locally managed configuration.
	data, err := yaml.Marshal(base)
	if err != nil {
		return nil, 0, errors.New("cannot encode the proxy configuration")
	}
	return data, len(nodes), nil
}

func atomicWrite(file string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(file), ".doraread-write-")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(name, file)
	}
	if err == nil {
		directory, e := os.Open(filepath.Dir(file))
		if e == nil {
			err = directory.Sync()
			directory.Close()
		} else {
			err = e
		}
	}
	return err
}

type operations struct {
	validate func(string) error
	reload   func(string) error
	probe    func() error
}

func apply(cfg settings, old, data []byte, ops operations) error {
	file, err := os.CreateTemp(cfg.DataDirectory, ".candidate-*.yaml")
	if err != nil {
		return errors.New("cannot prepare the proxy candidate")
	}
	candidate := file.Name()
	defer os.Remove(candidate)
	if err = file.Chmod(0600); err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return errors.New("cannot write the proxy candidate")
	}
	if err = ops.validate(candidate); err != nil {
		return errors.New("subscription configuration validation failed; the active configuration is unchanged")
	}
	rollback := func() error {
		if atomicWrite(cfg.ConfigPath, old) != nil {
			return errors.New("cannot restore the previous proxy configuration on disk")
		}
		if ops.reload(cfg.ConfigPath) != nil {
			return errors.New("proxy rollback failed; the previous configuration remains on disk")
		}
		return nil
	}
	if err = ops.reload(candidate); err != nil {
		if rollbackErr := rollback(); rollbackErr != nil {
			return rollbackErr
		}
		return errors.New("proxy did not confirm the new configuration; restored the previous configuration")
	}
	if err = ops.probe(); err != nil {
		if rollbackErr := rollback(); rollbackErr != nil {
			return rollbackErr
		}
		return errors.New("new nodes cannot reach OpenAI; restored the previous configuration")
	}
	if err = atomicWrite(cfg.ConfigPath+".previous", old); err == nil {
		err = atomicWrite(cfg.ConfigPath, data)
	}
	if err != nil {
		if rollbackErr := rollback(); rollbackErr != nil {
			return rollbackErr
		}
		return errors.New("cannot save the proxy configuration; restored the previous runtime configuration")
	}
	return nil
}

func runtimeOperations(ctx context.Context, cfg settings, current []byte) (operations, error) {
	var base struct {
		Controller string `yaml:"external-controller"`
		Secret     string `yaml:"secret"`
	}
	if yaml.Unmarshal(current, &base) != nil || !localURL("http://"+base.Controller) || base.Secret == "" {
		return operations{}, errors.New("invalid local controller configuration")
	}
	controller := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: nil}}
	proxy, _ := url.Parse(cfg.ProxyURL)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = http.ProxyURL(proxy)
	client := &http.Client{Timeout: 12 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return operations{
		validate: func(file string) error {
			return exec.CommandContext(ctx, cfg.MihomoBinary, "-t", "-d", cfg.DataDirectory, "-f", file).Run()
		},
		reload: func(file string) error {
			data, _ := json.Marshal(map[string]string{"path": file})
			r, err := http.NewRequestWithContext(ctx, "PUT", "http://"+base.Controller+"/configs?force=true", bytes.NewReader(data))
			if err != nil {
				return err
			}
			r.Header.Set("Authorization", "Bearer "+base.Secret)
			r.Header.Set("Content-Type", "application/json")
			response, err := controller.Do(r)
			if err != nil {
				return errors.New("controller request failed")
			}
			defer response.Body.Close()
			if response.StatusCode != 204 {
				return errors.New("controller rejected configuration")
			}
			return nil
		},
		probe: func() error {
			defer transport.CloseIdleConnections()
			for attempt := 0; attempt < 3; attempt++ {
				r, _ := http.NewRequestWithContext(ctx, "GET", "https://api.openai.com/v1/models", nil)
				response, err := client.Do(r)
				if err == nil {
					io.Copy(io.Discard, io.LimitReader(response.Body, 8192))
					response.Body.Close()
					if response.StatusCode == 401 {
						return nil
					}
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(2 * time.Second):
				}
			}
			return errors.New("OpenAI route is unavailable")
		},
	}, nil
}

func run(ctx context.Context, cfg settings) (int, string, error) {
	lock, err := os.OpenFile(filepath.Join(cfg.DataDirectory, ".refresh.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return 0, "", errors.New("cannot acquire subscription update lock")
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return 0, "", errors.New("another subscription update is in progress")
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	old, err := os.ReadFile(cfg.ConfigPath)
	if err != nil {
		return 0, "", errors.New("cannot read the current proxy configuration")
	}
	subscription, err := download(ctx, cfg)
	if err != nil {
		return 0, "", err
	}
	data, count, err := candidateConfig(old, subscription, cfg.NodePattern)
	if err != nil {
		return 0, "", err
	}
	ops, err := runtimeOperations(ctx, cfg, old)
	if err != nil {
		return 0, "", err
	}
	if bytes.Equal(data, old) {
		if err = ops.probe(); err != nil {
			return count, "", errors.New("subscription unchanged, but no OpenAI route is available")
		}
		return count, "unchanged", nil
	}
	if err = apply(cfg, old, data, ops); err != nil {
		return count, "", err
	}
	return count, "updated", nil
}

func main() {
	file := flag.String("config", "/var/lib/doraread/ai-proxy/subscription.json", "private subscription settings")
	flag.Parse()
	cfg, err := loadSettings(*file)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	count, status, err := run(ctx, cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	value := map[string]any{"status": status, "nodes": count, "time": time.Now().UTC().Format(time.RFC3339)}
	data, _ := json.Marshal(value)
	_ = atomicWrite(filepath.Join(cfg.DataDirectory, "last-update.json"), data)
	fmt.Println(string(data))
}

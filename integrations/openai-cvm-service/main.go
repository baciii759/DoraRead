package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Config struct {
	Listen             string   `json:"listen"`
	APIKeyFile         string   `json:"apiKeyFile"`
	APIBaseURL         string   `json:"apiBaseURL"`
	DefaultModel       string   `json:"defaultModel"`
	Models             []string `json:"models"`
	TranscriptionModel string   `json:"transcriptionModel"`
	ProxyURL           string   `json:"proxyURL,omitempty"`
	DispatchListen     string   `json:"dispatchListen,omitempty"`
	GatewayURL         string   `json:"gatewayURL,omitempty"`
}

func loadConfig(file string) (Config, string, error) {
	config := Config{Listen: "127.0.0.1:18790", APIBaseURL: "https://api.openai.com/v1", DefaultModel: "gpt-5.4-mini", TranscriptionModel: "gpt-transcribe"}
	data, err := os.ReadFile(file)
	if err != nil {
		return config, "", err
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return config, "", errors.New("invalid OpenAI service configuration")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return config, "", errors.New("configuration must contain one JSON object")
	}
	host, _, err := net.SplitHostPort(config.Listen)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		return config, "", errors.New("listen must use a loopback IP address")
	}
	base, err := url.Parse(config.APIBaseURL)
	if err != nil || base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" || (base.Scheme != "https" && !(base.Scheme == "http" && net.ParseIP(base.Hostname()).IsLoopback())) {
		return config, "", errors.New("apiBaseURL must use HTTPS without credentials or query parameters")
	}
	config.APIBaseURL = strings.TrimRight(config.APIBaseURL, "/")
	if config.DispatchListen != "" || config.GatewayURL != "" {
		dispatchHost, _, dispatchErr := net.SplitHostPort(config.DispatchListen)
		gateway, gatewayErr := url.Parse(config.GatewayURL)
		if dispatchErr != nil || net.ParseIP(dispatchHost) == nil || !net.ParseIP(dispatchHost).IsLoopback() || config.DispatchListen == config.Listen || gatewayErr != nil || gateway.Scheme != "http" || gateway.User != nil || net.ParseIP(gateway.Hostname()) == nil || !net.ParseIP(gateway.Hostname()).IsLoopback() || gateway.Host == config.DispatchListen || gateway.Host == config.Listen || gateway.Path != "" || gateway.RawQuery != "" || gateway.Fragment != "" {
			return config, "", errors.New("configure distinct loopback addresses for the dispatcher, gateway and OpenAI service")
		}
	}
	if strings.TrimSpace(config.DefaultModel) == "" || strings.TrimSpace(config.TranscriptionModel) == "" {
		return config, "", errors.New("defaultModel and transcriptionModel are required")
	}
	if config.ProxyURL != "" {
		proxy, err := url.Parse(config.ProxyURL)
		if err != nil || proxy.Hostname() == "" || !validProxyScheme(proxy.Scheme) {
			return config, "", errors.New("proxyURL must be an HTTP, HTTPS or SOCKS5 proxy URL")
		}
	}
	info, err := os.Stat(config.APIKeyFile)
	if err != nil {
		return config, "", errors.New("cannot read the configured API key file")
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return config, "", errors.New("API key file must be a private regular file with mode 0600 or 0400")
	}
	key, err := os.ReadFile(config.APIKeyFile)
	if err != nil || strings.TrimSpace(string(key)) == "" {
		return config, "", errors.New("API key file is empty or unreadable")
	}
	return config, strings.TrimSpace(string(key)), nil
}

func validProxyScheme(value string) bool {
	return value == "http" || value == "https" || value == "socks5" || value == "socks5h"
}

func newClient(config Config) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 120 * time.Second
	transport.DialContext = (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	if config.ProxyURL != "" {
		proxy, _ := url.Parse(config.ProxyURL)
		transport.Proxy = http.ProxyURL(proxy)
	}
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func main() {
	file := flag.String("config", "/var/lib/doraread/openai-service.json", "private service configuration")
	flag.Parse()
	config, key, err := loadConfig(*file)
	if err != nil {
		log.Fatal(err)
	}
	service := newService(config, key, newClient(config))
	if config.GatewayURL != "" {
		service.gateway = loadGatewaySettings(*file)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := service.refreshModels(ctx); err != nil {
		log.Print("OpenAI model catalog unavailable; retaining configured models")
	}
	cancel()
	makeServer := func(address string, handler http.Handler) *http.Server {
		return &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 6 * time.Minute, WriteTimeout: 7 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	}
	servers := []*http.Server{makeServer(config.Listen, service)}
	if config.DispatchListen != "" {
		servers = append(servers, makeServer(config.DispatchListen, service.dispatcher()))
	}
	listeners := []net.Listener{}
	for _, server := range servers {
		listener, err := net.Listen("tcp", server.Addr)
		if err != nil {
			for _, opened := range listeners {
				_ = opened.Close()
			}
			log.Fatal("OpenAI service listener failed")
		}
		listeners = append(listeners, listener)
	}
	shutdown, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-shutdown.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 7*time.Minute)
		defer cancel()
		var group sync.WaitGroup
		for _, server := range servers {
			group.Add(1)
			go func(server *http.Server) {
				defer group.Done()
				if server.Shutdown(ctx) != nil {
					_ = server.Close()
				}
			}(server)
		}
		group.Wait()
	}()
	failures := make(chan error, len(servers))
	for index, server := range servers {
		fmt.Println("DoraRead OpenAI service listening on " + server.Addr)
		go func(server *http.Server, listener net.Listener) { failures <- server.Serve(listener) }(server, listeners[index])
	}
	if err := <-failures; err != nil && !errors.Is(err, http.ErrServerClosed) {
		stop()
		<-drained
		log.Fatal("OpenAI service listener failed")
	}
	<-drained
}

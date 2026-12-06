package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type Receiver struct {
	cfg      Config
	verifier *Verifier
	deployer *Deployer
	uploads  chan struct{}
}

func respond(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}
func (r *Receiver) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	if request.Method == "GET" && request.URL.Path == "/_doraread/release/status" {
		respond(w, 200, map[string]bool{"ok": true})
		return
	}
	if request.Method != "POST" || request.URL.Path != "/_doraread/release" {
		respond(w, 404, map[string]string{"error": "not_found"})
		return
	}
	authorization := request.Header.Get("Authorization")
	if !strings.HasPrefix(authorization, "Bearer ") {
		respond(w, 401, map[string]string{"error": "unauthorized"})
		return
	}
	claims, err := r.verifier.Verify(request.Context(), strings.TrimPrefix(authorization, "Bearer "))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Rejected release identity: "+err.Error())
		respond(w, 401, map[string]string{"error": "unauthorized"})
		return
	}
	select {
	case r.uploads <- struct{}{}:
		defer func() { <-r.uploads }()
	default:
		respond(w, 429, map[string]string{"error": "release_receiver_busy"})
		return
	}
	// Public headers remain bounded by the server timeout. Only a verified main
	// workflow gets enough time to upload across a slow inter-region link.
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(15 * time.Minute))
	_ = controller.SetWriteDeadline(time.Now().Add(30 * time.Minute))
	digest := request.Header.Get("X-DoraRead-Artifact-SHA256")
	if !digestPattern.MatchString(digest) {
		respond(w, 400, map[string]string{"error": "artifact_digest_required"})
		return
	}
	archive, err := os.CreateTemp(r.cfg.DataDirectory, "upload-*.tar.gz")
	if err != nil {
		respond(w, 500, map[string]string{"error": "cannot_prepare_upload"})
		return
	}
	name := archive.Name()
	defer os.Remove(name)
	hash := sha256.New()
	var size int64
	var copyErr error
	artifactReference := strings.HasPrefix(request.Header.Get("Content-Type"), "application/json")
	if artifactReference {
		var input struct {
			URL string `json:"artifact_url"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, request.Body, 32<<10))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
			archive.Close()
			respond(w, 400, map[string]string{"error": "invalid_artifact_reference"})
			return
		}
		size, copyErr = downloadArtifact(request.Context(), r.cfg, input.URL, io.MultiWriter(archive, hash))
	} else {
		request.Body = http.MaxBytesReader(w, request.Body, maxArtifactBytes)
		size, copyErr = io.Copy(io.MultiWriter(archive, hash), request.Body)
	}
	closeErr := archive.Close()
	if copyErr != nil || closeErr != nil || size < 1 || hex.EncodeToString(hash.Sum(nil)) != digest {
		if artifactReference && copyErr != nil {
			fmt.Fprintln(os.Stderr, "Artifact download rejected: "+copyErr.Error())
		}
		respond(w, 400, map[string]string{"error": "artifact_upload_rejected"})
		return
	}
	staging, err := os.MkdirTemp(r.cfg.ReleasesDirectory, ".candidate-")
	if err != nil {
		respond(w, 500, map[string]string{"error": "cannot_prepare_release"})
		return
	}
	defer os.RemoveAll(staging)
	manifest, err := unpackArtifact(name, staging, claims)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Rejected release artifact: "+err.Error())
		respond(w, 400, map[string]string{"error": "artifact_validation_failed"})
		return
	}
	// Rerunning only the deploy job reuses a successfully built artifact from an
	// earlier attempt of the same run. Order deployments by the signed attempt.
	manifest.RunAttempt, _ = strconv.ParseInt(claims.RunAttempt, 10, 64)
	// A disconnected CI client cannot interrupt a database backup, code switch,
	// or recovery. Subsequent runs can inspect the committed receipt.
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	receipt, err := r.deployer.Apply(ctx, staging, manifest, digest)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		respond(w, 502, map[string]string{"error": "deployment_failed"})
		return
	}
	respond(w, 200, map[string]any{"status": receipt.Status, "commit": receipt.Manifest.Commit, "version": receipt.Manifest.Version, "run_number": receipt.Manifest.RunNumber})
}
func main() {
	configFile := flag.String("config", "/etc/doraread/release.json", "private release receiver configuration")
	check := flag.Bool("check", false, "validate configuration and GitHub signing key connectivity")
	flag.Parse()
	cfg, err := loadConfig(*configFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, dir := range []string{cfg.DataDirectory, cfg.ReleasesDirectory, cfg.BackupDirectory} {
		if err = os.MkdirAll(dir, 0700); err != nil {
			fmt.Fprintln(os.Stderr, "Cannot prepare release receiver directories")
			os.Exit(1)
		}
	}
	verifier := &Verifier{cfg: cfg, client: oidcClient(cfg)}
	if *check {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = verifier.key(ctx, "configuration-check")
		if len(verifier.keys) == 0 {
			fmt.Fprintln(os.Stderr, "GitHub signing keys could not be verified")
			os.Exit(1)
		}
		fmt.Println("Configuration and GitHub signing keys verified")
		return
	}
	deployer := &Deployer{cfg: cfg, ops: SystemOperations{cfg: cfg}}
	receiver := &Receiver{cfg: cfg, verifier: verifier, deployer: deployer, uploads: make(chan struct{}, 2)}
	server := &http.Server{Addr: cfg.Listen, Handler: receiver, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 4 * time.Minute, WriteTimeout: 15 * time.Minute, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32 << 10}
	shutdown, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-shutdown.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if server.Shutdown(ctx) != nil {
			_ = server.Close()
		}
	}()
	fmt.Println("DoraRead release receiver started")
	if err = server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(os.Stderr, "Release receiver listener failed")
		os.Exit(1)
	}
	<-drained
}

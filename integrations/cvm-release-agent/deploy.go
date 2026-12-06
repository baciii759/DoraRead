package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Receipt struct {
	Status         string   `json:"status"`
	Manifest       Manifest `json:"release"`
	ArtifactSHA256 string   `json:"artifact_sha256"`
	DeployedAt     string   `json:"deployed_at"`
}
type Operations interface {
	Acquire(context.Context) (func(), error)
	Stop(context.Context) error
	Start(context.Context) error
	Backup(context.Context, string) error
	Healthy(context.Context, *Manifest) error
}
type SystemOperations struct{ cfg Config }

func (o SystemOperations) Acquire(ctx context.Context) (func(), error) {
	files := []*os.File{}
	unlock := func() {
		for i := len(files) - 1; i >= 0; i-- {
			_ = syscall.Flock(int(files[i].Fd()), syscall.LOCK_UN)
			_ = files[i].Close()
		}
	}
	for _, spec := range []struct {
		path     string
		optional bool
	}{{filepath.Join(o.cfg.DataDirectory, "deploy.lock"), false}, {"/var/lib/doraread/ai-proxy/.refresh.lock", true}} {
		var file *os.File
		var err error
		if spec.optional {
			file, err = os.Open(spec.path)
		} else {
			file, err = os.OpenFile(spec.path, os.O_CREATE|os.O_RDWR, 0600)
		}
		if os.IsNotExist(err) && spec.optional {
			continue
		}
		if err != nil {
			unlock()
			return nil, errors.New("cannot open deployment coordination lock")
		}
		files = append(files, file)
		for {
			err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
			if err == nil {
				break
			}
			if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
				unlock()
				return nil, errors.New("cannot lock deployment")
			}
			select {
			case <-ctx.Done():
				unlock()
				return nil, ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	return unlock, nil
}

func systemctl(ctx context.Context, args ...string) error {
	if exec.CommandContext(ctx, "/usr/bin/systemctl", args...).Run() != nil {
		return errors.New("application service operation failed")
	}
	return nil
}
func (o SystemOperations) Stop(ctx context.Context) error {
	return systemctl(ctx, "stop", "doraread", "doraread-openai")
}
func (o SystemOperations) Start(ctx context.Context) error {
	return systemctl(ctx, "restart", "doraread-openai", "doraread")
}
func (o SystemOperations) Backup(ctx context.Context, file string) error {
	temp := file + ".tmp"
	defer os.Remove(temp)
	if exec.CommandContext(ctx, "/usr/bin/tar", "-czf", temp, "-C", "/var/lib", "doraread").Run() != nil {
		return errors.New("database and private configuration backup failed")
	}
	if err := os.Chmod(temp, 0600); err != nil {
		return err
	}
	fileHandle, err := os.Open(temp)
	if err != nil {
		return err
	}
	err = fileHandle.Sync()
	fileHandle.Close()
	if err != nil {
		return err
	}
	return os.Rename(temp, file)
}
func healthJSON(ctx context.Context, client *http.Client, url string) (map[string]any, error) {
	r, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	response, err := client.Do(r)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var data map[string]any
	if response.StatusCode != 200 || json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&data) != nil {
		return nil, errors.New("invalid health response")
	}
	return data, nil
}
func (o SystemOperations) Healthy(ctx context.Context, manifest *Manifest) error {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for attempt := 0; attempt < 45; attempt++ {
		app, errApp := healthJSON(ctx, client, o.cfg.AppHealthURL)
		ai, errAI := healthJSON(ctx, client, o.cfg.OpenAIHealthURL)
		valid := errApp == nil && errAI == nil && app["ok"] == true && ai["status"] == "ok"
		if manifest != nil {
			valid = valid && app["commit"] == manifest.Commit && ai["commit"] == manifest.Commit && app["version"] == manifest.Version && ai["version"] == manifest.Version
		}
		if valid && manifest != nil {
			u := strings.TrimSuffix(o.cfg.AppHealthURL, "/api/health") + "/"
			r, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
			response, err := client.Do(r)
			if err != nil {
				valid = false
			} else {
				data, readErr := io.ReadAll(io.LimitReader(response.Body, 128<<10))
				response.Body.Close()
				valid = readErr == nil && response.StatusCode == 200 && strings.Contains(string(data), `<meta name="doraread-build-commit" content="`+manifest.Commit+`">`)
			}
		}
		if valid && systemctl(ctx, "is-active", "doraread", "doraread-openai", "doraread-ai-gateway", "doraread-ai-proxy", "doraread-caddy", "doraread-proxy-refresh.timer") == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return errors.New("release health checks did not confirm the expected version and commit")
}

type Deployer struct {
	cfg Config
	ops Operations
	mu  sync.Mutex
}

func (d *Deployer) receipt() (Receipt, error) {
	var receipt Receipt
	data, err := os.ReadFile(filepath.Join(d.cfg.DataDirectory, "current.json"))
	if os.IsNotExist(err) {
		return receipt, nil
	}
	if err != nil || json.Unmarshal(data, &receipt) != nil {
		return receipt, errors.New("cannot read previous release receipt")
	}
	return receipt, nil
}
func newerOrEqual(current, incoming Manifest) bool {
	return current.RunNumber > incoming.RunNumber || (current.RunNumber == incoming.RunNumber && current.RunAttempt >= incoming.RunAttempt)
}
func switchLink(link, target string) error {
	file, err := os.CreateTemp(filepath.Dir(link), ".doraread-current-")
	if err != nil {
		return err
	}
	name := file.Name()
	file.Close()
	os.Remove(name)
	defer os.Remove(name)
	if err = os.Symlink(target, name); err != nil {
		return err
	}
	return os.Rename(name, link)
}
func within(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func (d *Deployer) Apply(ctx context.Context, staging string, manifest Manifest, digest string) (receipt Receipt, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	current, err := d.receipt()
	if err != nil {
		return receipt, err
	}
	if current.Manifest.Commit != "" && newerOrEqual(current.Manifest, manifest) {
		if current.Manifest.Commit == manifest.Commit && current.ArtifactSHA256 == digest {
			current.Status = "already_deployed"
		} else {
			current.Status = "superseded"
		}
		return current, nil
	}
	unlock, err := d.ops.Acquire(ctx)
	if err != nil {
		return receipt, err
	}
	defer unlock()
	previous, err := os.Readlink(d.cfg.CurrentLink)
	if err != nil {
		return receipt, errors.New("current release must be a symbolic link")
	}
	if !filepath.IsAbs(previous) {
		previous = filepath.Join(filepath.Dir(d.cfg.CurrentLink), previous)
	}
	previous = filepath.Clean(previous)
	if !within(d.cfg.ReleasesDirectory, previous) {
		return receipt, errors.New("previous release is outside the managed release directory")
	}
	if err = os.Chmod(staging, 0755); err != nil {
		return receipt, err
	}
	release := filepath.Join(d.cfg.ReleasesDirectory, manifest.ID())
	if _, statErr := os.Lstat(release); !os.IsNotExist(statErr) {
		return receipt, errors.New("release directory already exists; rerun the workflow with a new attempt")
	}
	if err = os.Rename(staging, release); err != nil {
		return receipt, errors.New("cannot prepare immutable release directory")
	}
	backup := filepath.Join(d.cfg.BackupDirectory, "release-before-"+manifest.ID()+".tar.gz")
	stopping := true
	switched := false
	defer func() {
		if err == nil || !stopping {
			return
		}
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
		defer cancel()
		if switched {
			if switchLink(d.cfg.CurrentLink, previous) != nil {
				err = errors.New("deployment failed and the previous release link could not be restored")
				return
			}
		}
		if d.ops.Start(rollbackCtx) != nil || d.ops.Healthy(rollbackCtx, nil) != nil {
			err = errors.New("deployment failed; previous code selected but service recovery needs attention")
			return
		}
		err = fmt.Errorf("deployment failed; previous code restored: %w", err)
	}()
	if err = d.ops.Stop(ctx); err != nil {
		return receipt, err
	}
	if err = d.ops.Backup(ctx, backup); err != nil {
		return receipt, err
	}
	if err = switchLink(d.cfg.CurrentLink, release); err != nil {
		return receipt, errors.New("cannot activate release")
	}
	switched = true
	if err = d.ops.Start(ctx); err != nil {
		return receipt, err
	}
	if err = d.ops.Healthy(ctx, &manifest); err != nil {
		return receipt, err
	}
	receipt = Receipt{Status: "deployed", Manifest: manifest, ArtifactSHA256: digest, DeployedAt: time.Now().UTC().Format(time.RFC3339)}
	if err = atomicJSON(filepath.Join(d.cfg.DataDirectory, "current.json"), receipt); err != nil {
		return receipt, errors.New("cannot save deployment receipt")
	}
	if err = atomicJSON(filepath.Join(d.cfg.DataDirectory, manifest.ID()+".json"), receipt); err != nil {
		fmt.Fprintln(os.Stderr, "Could not save a secondary deployment receipt")
	}
	// The primary receipt is authoritative. A secondary audit-write failure does
	// not undo an otherwise confirmed deployment or replace user data.
	err = nil
	stopping = false
	return receipt, nil
}

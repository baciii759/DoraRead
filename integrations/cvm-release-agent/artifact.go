package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const maxArtifactBytes = 128 << 20
const maxExpandedBytes = 512 << 20

var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var versionPattern = regexp.MustCompile(`^[0-9][A-Za-z0-9.+-]{0,79}$`)
var requiredFiles = []string{"doraread-server", "bin/doraread-openai", "bin/doraread-proxy-refresh", "dist/index.html"}

type ArtifactFile struct {
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}
type Manifest struct {
	Schema     int                     `json:"schema"`
	Repository string                  `json:"repository"`
	Commit     string                  `json:"commit"`
	Version    string                  `json:"version"`
	RunID      string                  `json:"run_id"`
	RunNumber  int64                   `json:"run_number"`
	RunAttempt int64                   `json:"run_attempt"`
	Files      map[string]ArtifactFile `json:"files"`
}

func (m Manifest) ID() string {
	return fmt.Sprintf("%s-%s-%s-%d", m.Version, m.Commit[:12], m.RunID, m.RunAttempt)
}
func (m Manifest) validate(claims Claims) error {
	run, _ := strconv.ParseInt(claims.RunNumber, 10, 64)
	attempt, _ := strconv.ParseInt(claims.RunAttempt, 10, 64)
	if m.Schema != 1 || m.Repository != claims.Repository || m.Commit != claims.SHA || m.RunID != claims.RunID || m.RunNumber != run || m.RunAttempt < 1 || m.RunAttempt > attempt || !versionPattern.MatchString(m.Version) || len(m.Files) < len(requiredFiles) || len(m.Files) > 5000 {
		return errors.New("artifact identity does not match the workflow")
	}
	for name, file := range m.Files {
		if !allowedFile(name) || !digestPattern.MatchString(file.SHA256) || file.Bytes < 1 || file.Bytes > 64<<20 {
			return errors.New("artifact file manifest is invalid")
		}
	}
	for _, name := range requiredFiles {
		if _, ok := m.Files[name]; !ok {
			return errors.New("artifact is missing required application files")
		}
	}
	return nil
}
func allowedFile(name string) bool {
	if name == "doraread-server" || name == "bin/doraread-openai" || name == "bin/doraread-proxy-refresh" {
		return true
	}
	if !(strings.HasPrefix(name, "dist/") || strings.HasPrefix(name, "examples/")) {
		return false
	}
	return name == path.Clean(name) && !strings.Contains(name, "\\") && !strings.HasPrefix(name, "/") && !strings.ContainsAny(name, "\x00\r\n") && !strings.Contains(name, "/../") && !strings.HasSuffix(name, "/")
}
func validDirectory(name string) bool {
	return name == "." || name == "dist" || name == "bin" || name == "examples" || strings.HasPrefix(name, "dist/") || strings.HasPrefix(name, "examples/")
}

func unpackArtifact(archive, staging string, claims Claims) (Manifest, error) {
	var manifest Manifest
	file, err := os.Open(archive)
	if err != nil {
		return manifest, err
	}
	defer file.Close()
	zipped, err := gzip.NewReader(file)
	if err != nil {
		return manifest, errors.New("artifact is not gzip")
	}
	defer zipped.Close()
	reader := tar.NewReader(zipped)
	seen := map[string]ArtifactFile{}
	allNames := map[string]bool{}
	var expanded int64
	var manifestData []byte
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return manifest, errors.New("artifact archive cannot be read")
		}
		name := strings.TrimPrefix(header.Name, "./")
		name = strings.TrimSuffix(name, "/")
		if name == "" {
			name = "."
		}
		if strings.Contains(name, "\\") || path.IsAbs(name) || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") || strings.ContainsAny(name, "\x00\r\n") {
			return manifest, errors.New("artifact contains an unsafe path")
		}
		if allNames[name] {
			return manifest, errors.New("artifact contains duplicate paths")
		}
		allNames[name] = true
		if len(allNames) > 6000 {
			return manifest, errors.New("artifact contains too many entries")
		}
		if header.Typeflag == tar.TypeDir {
			if !validDirectory(name) {
				return manifest, errors.New("artifact contains an unsupported directory")
			}
			continue
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			return manifest, errors.New("artifact links and special files are forbidden")
		}
		if name != "release.json" && !allowedFile(name) {
			return manifest, errors.New("artifact contains a file outside the application release")
		}
		if header.Size < 1 || header.Size > 64<<20 {
			return manifest, errors.New("artifact file is too large or empty")
		}
		expanded += header.Size
		if expanded > maxExpandedBytes {
			return manifest, errors.New("expanded artifact is too large")
		}
		if name == "release.json" {
			if header.Size > 1<<20 {
				return manifest, errors.New("release manifest is too large")
			}
			manifestData, err = io.ReadAll(reader)
			if err != nil {
				return manifest, err
			}
			continue
		}
		destination := filepath.Join(staging, filepath.FromSlash(name))
		if err = os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
			return manifest, err
		}
		mode := os.FileMode(0644)
		if name == "doraread-server" || strings.HasPrefix(name, "bin/") {
			mode = 0755
		}
		out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return manifest, errors.New("cannot create release file")
		}
		hash := sha256.New()
		size, copyErr := io.Copy(io.MultiWriter(out, hash), reader)
		if copyErr == nil {
			copyErr = out.Sync()
		}
		closeErr := out.Close()
		if copyErr != nil || closeErr != nil || size != header.Size {
			return manifest, errors.New("cannot save release file")
		}
		seen[name] = ArtifactFile{SHA256: hex.EncodeToString(hash.Sum(nil)), Bytes: size}
	}
	if len(manifestData) == 0 || json.Unmarshal(manifestData, &manifest) != nil {
		return manifest, errors.New("release manifest is missing or invalid")
	}
	if err = manifest.validate(claims); err != nil {
		return manifest, err
	}
	if len(seen) != len(manifest.Files) {
		return manifest, errors.New("release file list differs from the manifest")
	}
	for name, file := range manifest.Files {
		if seen[name] != file {
			return manifest, errors.New("release file digest verification failed")
		}
	}
	for _, name := range requiredFiles[:3] {
		file, err := os.Open(filepath.Join(staging, name))
		if err != nil {
			return manifest, err
		}
		magic := make([]byte, 4)
		_, err = io.ReadFull(file, magic)
		file.Close()
		if err != nil || string(magic) != "\x7fELF" {
			return manifest, errors.New("release binary is not a Linux executable")
		}
	}
	if err = os.WriteFile(filepath.Join(staging, "release.json"), manifestData, 0644); err != nil {
		return manifest, err
	}
	// The receiver intentionally runs with umask 0077. Application processes run
	// as doraread and need explicit modes after the complete bundle is verified.
	if err = filepath.WalkDir(staging, func(file string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		mode := os.FileMode(0644)
		rel, _ := filepath.Rel(staging, file)
		name := filepath.ToSlash(rel)
		if entry.IsDir() || name == "doraread-server" || name == "bin/doraread-openai" || name == "bin/doraread-proxy-refresh" {
			mode = 0755
		}
		return os.Chmod(file, mode)
	}); err != nil {
		return manifest, errors.New("cannot set application release permissions")
	}
	return manifest, nil
}

func atomicJSON(file string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(file), ".receipt-")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if err = temp.Chmod(0600); err == nil {
		_, err = temp.Write(data)
	}
	if err == nil {
		err = temp.Sync()
	}
	closeErr := temp.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(name, file)
	}
	return err
}

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

type tarEntry struct {
	Name string
	Data []byte
	Kind byte
	Link string
}

func fixtureManifest() (Manifest, []tarEntry) {
	claims := fixtureClaims()
	manifest := Manifest{Schema: 1, Repository: claims.Repository, Commit: claims.SHA, Version: "2.3.1+5.1.aaaaaaa", RunID: claims.RunID, RunNumber: 5, RunAttempt: 1, Files: map[string]ArtifactFile{}}
	entries := []tarEntry{}
	for _, name := range requiredFiles {
		data := []byte("\x7fELFfixture")
		if name == "dist/index.html" {
			data = []byte(`<head><meta name="doraread-build-commit" content="` + claims.SHA + `"></head>`)
		}
		hash := sha256.Sum256(data)
		manifest.Files[name] = ArtifactFile{SHA256: hex.EncodeToString(hash[:]), Bytes: int64(len(data))}
		entries = append(entries, tarEntry{Name: name, Data: data, Kind: tar.TypeReg})
	}
	return manifest, entries
}
func archiveFixture(t *testing.T, manifest Manifest, entries []tarEntry) string {
	t.Helper()
	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	writer := tar.NewWriter(gzipWriter)
	data, _ := json.Marshal(manifest)
	entries = append(entries, tarEntry{Name: "release.json", Data: data, Kind: tar.TypeReg})
	for _, entry := range entries {
		header := &tar.Header{Name: entry.Name, Mode: 0644, Typeflag: entry.Kind, Size: int64(len(entry.Data)), Linkname: entry.Link}
		if entry.Kind == tar.TypeSymlink || entry.Kind == tar.TypeLink {
			header.Size = 0
		}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Size > 0 {
			if _, err := writer.Write(entry.Data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "artifact.tar.gz")
	if err := os.WriteFile(file, buffer.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}
func TestReleaseArtifactValidation(t *testing.T) {
	manifest, entries := fixtureManifest()
	staging := t.TempDir()
	decoded, err := unpackArtifact(archiveFixture(t, manifest, entries), staging, fixtureClaims())
	if err != nil || decoded.Commit != manifest.Commit {
		t.Fatal(err)
	}
	info, _ := os.Stat(filepath.Join(staging, "doraread-server"))
	if info.Mode().Perm() != 0755 {
		t.Fatal("executable permissions missing")
	}
}

func TestReleasePermissionsWithPrivateReceiverUmask(t *testing.T) {
	previous := syscall.Umask(0077)
	defer syscall.Umask(previous)
	manifest, entries := fixtureManifest()
	staging := t.TempDir()
	if _, err := unpackArtifact(archiveFixture(t, manifest, entries), staging, fixtureClaims()); err != nil {
		t.Fatal(err)
	}
	for file, expected := range map[string]os.FileMode{".": 0755, "bin": 0755, "dist": 0755, "doraread-server": 0755, "bin/doraread-openai": 0755, "bin/doraread-proxy-refresh": 0755, "dist/index.html": 0644, "release.json": 0644} {
		info, err := os.Stat(filepath.Join(staging, file))
		if err != nil || info.Mode().Perm() != expected {
			t.Fatalf("%s must have mode %o", file, expected)
		}
	}
}

func TestPackagedArtifactContract(t *testing.T) {
	file := os.Getenv("DORAREAD_TEST_ARTIFACT")
	if file == "" {
		t.Skip("run after building a workflow artifact")
	}
	claims := fixtureClaims()
	claims.Repository = os.Getenv("GITHUB_REPOSITORY")
	claims.SHA = os.Getenv("GITHUB_SHA")
	claims.RunID = os.Getenv("GITHUB_RUN_ID")
	claims.RunNumber = os.Getenv("GITHUB_RUN_NUMBER")
	claims.RunAttempt = os.Getenv("GITHUB_RUN_ATTEMPT")
	manifest, err := unpackArtifact(file, t.TempDir(), claims)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Commit != claims.SHA {
		t.Fatal("packaged source identity differs")
	}
}
func TestReleaseRejectsUnsafeAndMismatchedArtifacts(t *testing.T) {
	for _, name := range []string{"../escape", "/absolute", "dist/../../escape", "private/account.json", "deploy/doraread.service", "dist/link"} {
		t.Run(name, func(t *testing.T) {
			manifest, entries := fixtureManifest()
			kind := byte(tar.TypeReg)
			if name == "dist/link" {
				kind = tar.TypeSymlink
			}
			entries = append(entries, tarEntry{Name: name, Data: []byte("unsafe"), Kind: kind, Link: "/etc/passwd"})
			if _, err := unpackArtifact(archiveFixture(t, manifest, entries), t.TempDir(), fixtureClaims()); err == nil {
				t.Fatal("unsafe artifact accepted")
			}
		})
	}
	for _, name := range []string{"wrong digest", "wrong commit", "duplicate", "missing file"} {
		t.Run(name, func(t *testing.T) {
			manifest, entries := fixtureManifest()
			switch name {
			case "wrong digest":
				v := manifest.Files["doraread-server"]
				v.SHA256 = strings.Repeat("0", 64)
				manifest.Files["doraread-server"] = v
			case "wrong commit":
				manifest.Commit = strings.Repeat("b", 40)
			case "duplicate":
				entries = append(entries, entries[0])
			case "missing file":
				entries = entries[1:]
			}
			if _, err := unpackArtifact(archiveFixture(t, manifest, entries), t.TempDir(), fixtureClaims()); err == nil {
				t.Fatal("invalid artifact accepted")
			}
		})
	}
}

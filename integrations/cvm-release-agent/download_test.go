package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func artifactZip(t *testing.T, names []string) string {
	t.Helper()
	var body bytes.Buffer
	writer := zip.NewWriter(&body)
	for _, name := range names {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if name == "doraread-release.tar.gz" {
			_, _ = file.Write([]byte("archive bytes"))
		} else {
			_, _ = file.Write([]byte(`{}`))
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "download.zip")
	if err := os.WriteFile(file, body.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}
func TestArtifactDownloadHosts(t *testing.T) {
	for _, raw := range []string{"https://storage.blob.core.windows.net/file?sig=fixture", "https://host.actions.githubusercontent.com/file", "https://host.githubusercontent.com/file"} {
		if !allowedArtifactURL(raw) {
			t.Fatal("valid storage host rejected")
		}
	}
	for _, raw := range []string{"http://storage.blob.core.windows.net/file", "https://127.0.0.1/file", "https://storage.blob.core.windows.net.attacker.invalid/file", "https://user:secret@storage.blob.core.windows.net/file"} {
		if allowedArtifactURL(raw) {
			t.Fatal("untrusted storage URL accepted")
		}
	}
}
func TestArtifactZipAllowsOnlyTheWorkflowPackage(t *testing.T) {
	var output bytes.Buffer
	size, err := unpackDownload(artifactZip(t, []string{"artifact.json", "doraread-release.tar.gz"}), &output)
	if err != nil || size != 13 || output.String() != "archive bytes" {
		t.Fatal(size, err)
	}
	for _, names := range [][]string{{"../escape", "doraread-release.tar.gz"}, {"private/key", "doraread-release.tar.gz"}, {"doraread-release.tar.gz", "doraread-release.tar.gz"}, {"artifact.json"}} {
		if _, err := unpackDownload(artifactZip(t, names), &bytes.Buffer{}); err == nil {
			t.Fatal("unexpected ZIP content accepted")
		}
	}
}

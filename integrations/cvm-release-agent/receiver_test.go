package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

type unreadableBody struct{}

func (unreadableBody) Read([]byte) (int, error) { panic("unauthorized request body was read") }
func (unreadableBody) Close() error             { return nil }
func TestReceiverAuthenticatesBeforeReadingArtifacts(t *testing.T) {
	verifier, _, _ := fixtureVerifier(t)
	deployer, ops, _, _ := deployFixture(t)
	receiver := &Receiver{cfg: deployer.cfg, verifier: verifier, deployer: deployer, uploads: make(chan struct{}, 2)}
	for _, authorization := range []string{"", "Bearer not-a-jwt"} {
		r := httptest.NewRequest("POST", "http://127.0.0.1/_doraread/release", nil)
		r.Body = unreadableBody{}
		r.Header.Set("Authorization", authorization)
		w := httptest.NewRecorder()
		receiver.ServeHTTP(w, r)
		if w.Code != 401 || ops.stops != 0 {
			t.Fatal("unauthorized deployment reached application services")
		}
	}
}
func TestReceiverBindsArtifactToSignedIdentityAndSupportsDeployRetries(t *testing.T) {
	verifier, key, _ := fixtureVerifier(t)
	deployer, ops, unused, _ := deployFixture(t)
	_ = os.RemoveAll(unused)
	receiver := &Receiver{cfg: deployer.cfg, verifier: verifier, deployer: deployer, uploads: make(chan struct{}, 2)}
	manifest, entries := fixtureManifest()
	file := archiveFixture(t, manifest, entries)
	data, _ := os.ReadFile(file)
	sum := sha256.Sum256(data)
	claims := fixtureClaims()
	claims.RunAttempt = "2"
	r := httptest.NewRequest("POST", "http://127.0.0.1/_doraread/release", bytes.NewReader(data))
	r.Header.Set("Authorization", "Bearer "+signedToken(t, key, claims, "RS256"))
	r.Header.Set("X-DoraRead-Artifact-SHA256", hex.EncodeToString(sum[:]))
	w := httptest.NewRecorder()
	receiver.ServeHTTP(w, r)
	if w.Code != 200 || ops.stops != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	state, err := deployer.receipt()
	if err != nil || state.Manifest.RunAttempt != 2 {
		t.Fatal("signed retry attempt was not used", err)
	}
	if _, err := os.Stat(filepath.Join(deployer.cfg.ReleasesDirectory, state.Manifest.ID(), "release.json")); err != nil {
		t.Fatal(err)
	}
	claims.RepositoryID = "987654"
	r = httptest.NewRequest("POST", "http://127.0.0.1/_doraread/release", io.NopCloser(bytes.NewReader(data)))
	r.Header.Set("Authorization", "Bearer "+signedToken(t, key, claims, "RS256"))
	r.Header.Set("X-DoraRead-Artifact-SHA256", hex.EncodeToString(sum[:]))
	w = httptest.NewRecorder()
	receiver.ServeHTTP(w, r)
	if w.Code != 401 || ops.stops != 1 {
		t.Fatal("identity substitution was accepted")
	}
}

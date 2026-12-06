package main

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fixtureClaims() Claims {
	now := time.Now().Unix()
	return Claims{Issuer: issuer, Audience: Audience{"doraread-cvm"}, Subject: "repo:owner/project:ref:refs/heads/main", Expires: now + 300, Issued: now - 5, NotBefore: now - 5, Repository: "owner/project", RepositoryID: "123456", Ref: "refs/heads/main", WorkflowRef: "owner/project/.github/workflows/release.yml@refs/heads/main", WorkflowSHA: strings.Repeat("a", 40), SHA: strings.Repeat("a", 40), Event: "push", RunID: "500", RunNumber: "5", RunAttempt: "1"}
}
func fixtureConfig() Config {
	cfg := defaults()
	cfg.Repository = "owner/project"
	cfg.RepositoryID = "123456"
	return cfg
}
func signedToken(t *testing.T, key *rsa.PrivateKey, claims Claims, alg string) string {
	t.Helper()
	header, _ := json.Marshal(map[string]string{"alg": alg, "typ": "JWT", "kid": "fixture-key"})
	payload, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	sum := sha256.Sum256([]byte(input))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(signature)
}
func fixtureVerifier(t *testing.T) (*Verifier, *rsa.PrivateKey, *atomic.Int32) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	calls := new(atomic.Int32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "fixture-key", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
	}))
	t.Cleanup(server.Close)
	return &Verifier{cfg: fixtureConfig(), client: server.Client(), url: server.URL}, key, calls
}

func TestOIDCTrustAndSignature(t *testing.T) {
	verifier, key, calls := fixtureVerifier(t)
	good := fixtureClaims()
	if _, err := verifier.Verify(context.Background(), signedToken(t, key, good, "RS256")); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*Claims){
		"wrong repository":          func(c *Claims) { c.Repository = "other/project" },
		"recreated repository":      func(c *Claims) { c.RepositoryID = "987654" },
		"feature branch":            func(c *Claims) { c.Ref = "refs/heads/feature" },
		"fork PR":                   func(c *Claims) { c.Event = "pull_request" },
		"privileged PR event":       func(c *Claims) { c.Event = "pull_request_target" },
		"other workflow":            func(c *Claims) { c.WorkflowRef = "owner/project/.github/workflows/other.yml@refs/heads/main" },
		"different workflow commit": func(c *Claims) { c.WorkflowSHA = strings.Repeat("b", 40) },
		"wrong audience":            func(c *Claims) { c.Audience = Audience{"other"} },
		"expired":                   func(c *Claims) { c.Issued -= 3600; c.NotBefore -= 3600; c.Expires -= 3600 },
		"future":                    func(c *Claims) { c.Issued += 600; c.NotBefore += 600; c.Expires += 600 },
		"long lived":                func(c *Claims) { c.Expires = c.Issued + 3600 },
		"bad run":                   func(c *Claims) { c.RunNumber = "-1" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			claims := fixtureClaims()
			change(&claims)
			if _, err := verifier.Verify(context.Background(), signedToken(t, key, claims, "RS256")); err == nil {
				t.Fatal("untrusted identity accepted")
			}
		})
	}
	if _, err := verifier.Verify(context.Background(), signedToken(t, key, good, "HS256")); err == nil {
		t.Fatal("alternate JWT algorithm accepted")
	}
	token := signedToken(t, key, good, "RS256")
	parts := strings.Split(token, ".")
	parts[1] = base64.RawURLEncoding.EncodeToString([]byte(`{"repository":"owner/project"}`))
	if _, err := verifier.Verify(context.Background(), strings.Join(parts, ".")); err == nil {
		t.Fatal("tampered JWT accepted")
	}
	if calls.Load() != 1 {
		t.Fatal("known signing keys were not cached")
	}
}

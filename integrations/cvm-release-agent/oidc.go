package main

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const issuer = "https://token.actions.githubusercontent.com"
const jwksURL = issuer + "/.well-known/jwks"

type Audience []string

func (a *Audience) UnmarshalJSON(data []byte) error {
	var one string
	if json.Unmarshal(data, &one) == nil {
		*a = []string{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(data, &many); err != nil {
		return err
	}
	*a = many
	return nil
}

type Claims struct {
	Issuer       string   `json:"iss"`
	Audience     Audience `json:"aud"`
	Subject      string   `json:"sub"`
	Expires      int64    `json:"exp"`
	Issued       int64    `json:"iat"`
	NotBefore    int64    `json:"nbf"`
	Repository   string   `json:"repository"`
	RepositoryID string   `json:"repository_id"`
	Ref          string   `json:"ref"`
	WorkflowRef  string   `json:"workflow_ref"`
	WorkflowSHA  string   `json:"workflow_sha"`
	SHA          string   `json:"sha"`
	Event        string   `json:"event_name"`
	RunID        string   `json:"run_id"`
	RunNumber    string   `json:"run_number"`
	RunAttempt   string   `json:"run_attempt"`
}

var commitPattern = regexp.MustCompile(`^[a-f0-9]{40}$`)
var digitsPattern = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)

func (c Claims) trusted(cfg Config, now time.Time) error {
	validTime := c.Expires > now.Unix()-30 && c.Issued <= now.Unix()+30 && c.Issued >= now.Add(-15*time.Minute).Unix() && c.NotBefore <= now.Unix()+30 && c.Expires > c.Issued && c.Expires-c.Issued <= 15*60
	if c.Issuer != issuer || len(c.Audience) != 1 || c.Audience[0] != cfg.Audience || c.Subject == "" || !validTime {
		return errors.New("invalid token identity or lifetime")
	}
	if c.Repository != cfg.Repository || (cfg.RepositoryID != "" && c.RepositoryID != cfg.RepositoryID) || c.Ref != "refs/heads/main" || c.WorkflowRef != cfg.Repository+"/.github/workflows/release.yml@refs/heads/main" || c.WorkflowSHA != c.SHA || !commitPattern.MatchString(c.SHA) || (c.Event != "push" && c.Event != "workflow_dispatch") {
		return errors.New("workflow is not authorized for deployment")
	}
	for _, value := range []string{c.RunID, c.RunNumber, c.RunAttempt} {
		if !digitsPattern.MatchString(value) {
			return errors.New("invalid workflow run identity")
		}
		if _, err := strconv.ParseInt(value, 10, 64); err != nil {
			return errors.New("workflow run identity overflow")
		}
	}
	return nil
}

type Verifier struct {
	cfg     Config
	client  *http.Client
	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	fetched time.Time
	url     string
}

func (v *Verifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if key := v.keys[kid]; key != nil && time.Since(v.fetched) < time.Hour {
		return key, nil
	}
	if !v.fetched.IsZero() && time.Since(v.fetched) < 30*time.Second {
		return nil, errors.New("unknown signing key")
	}
	v.fetched = time.Now()
	endpoint := v.url
	if endpoint == "" {
		endpoint = jwksURL
	}
	r, _ := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	response, err := v.client.Do(r)
	if err != nil {
		return nil, errors.New("OIDC signing keys unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, errors.New("OIDC signing key lookup failed")
	}
	var set struct {
		Keys []struct {
			Type      string `json:"kty"`
			Algorithm string `json:"alg"`
			Use       string `json:"use"`
			ID        string `json:"kid"`
			N         string `json:"n"`
			E         string `json:"e"`
		} `json:"keys"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&set) != nil || len(set.Keys) > 100 {
		return nil, errors.New("invalid OIDC signing key set")
	}
	keys := map[string]*rsa.PublicKey{}
	for _, item := range set.Keys {
		if item.Type != "RSA" || item.Algorithm != "RS256" || item.Use != "sig" || item.ID == "" {
			continue
		}
		n, errN := base64.RawURLEncoding.DecodeString(item.N)
		e, errE := base64.RawURLEncoding.DecodeString(item.E)
		if errN != nil || errE != nil || len(n) < 256 || len(n) > 1024 || len(e) == 0 || len(e) > 4 {
			continue
		}
		exponent := 0
		for _, b := range e {
			exponent = exponent<<8 | int(b)
		}
		if exponent < 3 || exponent%2 == 0 {
			continue
		}
		keys[item.ID] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: exponent}
	}
	v.keys = keys
	key := keys[kid]
	if key == nil {
		return nil, errors.New("OIDC signing key was not found")
	}
	return key, nil
}
func (v *Verifier) Verify(ctx context.Context, token string) (Claims, error) {
	var claims Claims
	if len(token) > 16384 {
		return claims, errors.New("token too large")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return claims, errors.New("invalid token")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return claims, errors.New("invalid token header")
	}
	var header struct {
		Algorithm string   `json:"alg"`
		ID        string   `json:"kid"`
		Type      string   `json:"typ"`
		Critical  []string `json:"crit"`
	}
	if json.Unmarshal(headerBytes, &header) != nil || header.Algorithm != "RS256" || header.Type != "JWT" || header.ID == "" || len(header.ID) > 200 || len(header.Critical) > 0 {
		return claims, errors.New("unsupported token header")
	}
	key, err := v.key(ctx, header.ID)
	if err != nil {
		return claims, err
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return claims, errors.New("invalid token signature")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], signature) != nil {
		return claims, errors.New("token signature rejected")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(payload, &claims) != nil {
		return claims, errors.New("invalid token claims")
	}
	return claims, claims.trusted(v.cfg, time.Now())
}

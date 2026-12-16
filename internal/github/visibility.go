// Package github looks up repository details with App credentials.
package github

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const cacheFor = 5 * time.Minute

type entry struct {
	private bool
	expires time.Time
}

// Visibility reports whether repositories are private.
type Visibility struct {
	appID   string
	key     *rsa.PrivateKey
	baseURL string
	timeout time.Duration
	now     func() time.Time

	mu    sync.Mutex
	cache map[string]entry
}

// NewVisibility returns a lookup that authenticates as the given GitHub App.
func NewVisibility(appID, privateKeyPEM string) (*Visibility, error) {
	key, err := jwt.ParseRSAPrivateKeyFromPEM([]byte(privateKeyPEM))
	if err != nil {
		return nil, fmt.Errorf("parse App private key: %w", err)
	}
	return &Visibility{
		appID: appID, key: key, baseURL: "https://api.github.com",
		timeout: 10 * time.Second, now: time.Now, cache: map[string]entry{},
	}, nil
}

// Private returns true only if GitHub says the repository is private. A failed
// lookup returns false, so a job never reaches the private caches by mistake.
func (v *Visibility) Private(ctx context.Context, owner, repo string, installationID int64) bool {
	name := owner + "/" + repo
	v.mu.Lock()
	cached, ok := v.cache[name]
	v.mu.Unlock()
	if ok && v.now().Before(cached.expires) {
		return cached.private
	}

	ctx, cancel := context.WithTimeout(ctx, v.timeout)
	defer cancel()
	private, err := v.lookup(ctx, owner, repo, installationID)
	if err != nil {
		slog.Warn("cannot read repository visibility, using public caches", "repo", name, "err", err)
		return false
	}
	v.mu.Lock()
	v.cache[name] = entry{private, v.now().Add(cacheFor)}
	v.mu.Unlock()
	return private
}

func (v *Visibility) lookup(ctx context.Context, owner, repo string, installationID int64) (bool, error) {
	now := v.now()
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer:    v.appID,
		IssuedAt:  jwt.NewNumericDate(now.Add(-time.Minute)), // Tolerates clock drift.
		ExpiresAt: jwt.NewNumericDate(now.Add(5 * time.Minute)),
	}).SignedString(v.key)
	if err != nil {
		return false, err
	}
	var token struct{ Token string }
	path := fmt.Sprintf("/app/installations/%d/access_tokens", installationID)
	if err := v.call(ctx, http.MethodPost, path, signed, http.StatusCreated, &token); err != nil {
		return false, err
	}
	var details struct{ Private bool }
	path = "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo)
	if err := v.call(ctx, http.MethodGet, path, token.Token, http.StatusOK, &details); err != nil {
		return false, err
	}
	return details.Private, nil
}

func (v *Visibility) call(ctx context.Context, method, path, bearer string, want int, into any) error {
	req, err := http.NewRequestWithContext(ctx, method, v.baseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		return fmt.Errorf("%s %s: unexpected status %s", method, path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(into)
}

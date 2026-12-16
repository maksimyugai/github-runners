package github

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testKey(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}

func newTestVisibility(t *testing.T, repo http.HandlerFunc) (v *Visibility, lookups *int, now *time.Time) {
	t.Helper()
	lookups, now = new(int), new(time.Time)
	*now = time.Now()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /app/installations/7/access_tokens", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ey") {
			t.Errorf("token request is not signed with a JWT")
		}
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"token":"ghs_test"}`)
	})
	mux.HandleFunc("GET /repos/o/r", func(w http.ResponseWriter, r *http.Request) {
		*lookups++
		if got := r.Header.Get("Authorization"); got != "Bearer ghs_test" {
			t.Errorf("Authorization = %q", got)
		}
		repo(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	v, err := NewVisibility("1", testKey(t))
	if err != nil {
		t.Fatal(err)
	}
	v.baseURL, v.now, v.timeout = srv.URL, func() time.Time { return *now }, 200*time.Millisecond
	return v, lookups, now
}

func TestPrivate(t *testing.T) {
	body := func(status int, s string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status); fmt.Fprint(w, s) }
	}
	for _, tt := range []struct {
		name    string
		handler http.HandlerFunc
		want    bool
	}{
		{"private", body(200, `{"private":true}`), true},
		{"public", body(200, `{"private":false}`), false},
		{"field missing", body(200, `{}`), false},
		{"not found", body(404, `{"private":true}`), false},
		{"invalid JSON", body(200, `{`), false},
		{"timeout", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v, _, _ := newTestVisibility(t, tt.handler)
			if got := v.Private(context.Background(), "o", "r", 7); got != tt.want {
				t.Errorf("Private = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPrivateCachesForFiveMinutes(t *testing.T) {
	v, lookups, now := newTestVisibility(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"private":true}`) })
	ask := func() { v.Private(context.Background(), "o", "r", 7) }
	ask()
	*now = now.Add(4 * time.Minute)
	ask()
	if *lookups != 1 {
		t.Errorf("lookups within five minutes = %d, want 1", *lookups)
	}
	*now = now.Add(2 * time.Minute)
	ask()
	if *lookups != 2 {
		t.Errorf("lookups after expiry = %d, want 2", *lookups)
	}
}

func TestPrivateDoesNotCacheFailures(t *testing.T) {
	fail := true
	v, _, _ := newTestVisibility(t, func(w http.ResponseWriter, _ *http.Request) {
		if fail {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		fmt.Fprint(w, `{"private":true}`)
	})
	v.Private(context.Background(), "o", "r", 7)
	fail = false
	if !v.Private(context.Background(), "o", "r", 7) {
		t.Error("a failed lookup was cached")
	}
}

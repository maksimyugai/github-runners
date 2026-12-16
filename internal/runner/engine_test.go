package runner

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeAPI struct {
	calls  []string
	routes map[string]http.HandlerFunc
}

var versionPrefix = regexp.MustCompile(`^/v[0-9.]+`)

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/_ping") {
		w.Header().Set("Api-Version", "1.41")
		return
	}
	key := r.Method + " " + versionPrefix.ReplaceAllString(r.URL.Path, "")
	f.calls = append(f.calls, key)
	w.Header().Set("Content-Type", "application/json")
	if h, ok := f.routes[key]; ok {
		h(w, r)
		return
	}
	http.Error(w, `{"message":"not found"}`, http.StatusNotFound)
}

func reply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}
}

func newTestEngine(t *testing.T, routes map[string]http.HandlerFunc) (*Engine, *fakeAPI) {
	t.Helper()
	api := &fakeAPI{routes: routes}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	e, err := NewEngine("tcp://" + srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return e, api
}

func TestStart(t *testing.T) {
	e, api := newTestEngine(t, map[string]http.HandlerFunc{
		"POST /containers/create":   reply(201, `{"Id":"c1"}`),
		"POST /containers/c1/start": reply(204, ""),
	})
	if err := e.Start(context.Background(), baseSpec()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"POST /containers/create", "POST /containers/c1/start"}; !slices.Equal(api.calls, want) {
		t.Errorf("calls = %v", api.calls)
	}
}

func TestStartFailureRemovesContainerAndHidesJITConfig(t *testing.T) {
	e, api := newTestEngine(t, map[string]http.HandlerFunc{
		"POST /containers/create":   reply(201, `{"Id":"c1"}`),
		"POST /containers/c1/start": reply(500, `{"message":"no such mount"}`),
		"DELETE /containers/c1":     reply(204, ""),
	})
	s := baseSpec()
	s.JITConfig = "SECRET"
	err := e.Start(context.Background(), s)
	if err == nil || !strings.Contains(err.Error(), "no such mount") || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("err = %v", err)
	}
	if !slices.Contains(api.calls, "DELETE /containers/c1") {
		t.Errorf("calls = %v", api.calls)
	}
}

func TestList(t *testing.T) {
	var query string
	e, _ := newTestEngine(t, map[string]http.HandlerFunc{
		"GET /containers/json": func(w http.ResponseWriter, r *http.Request) {
			query = r.URL.RawQuery
			fmt.Fprintf(w, `[
				{"Id":"a","Names":["/shared-runner-x-1"],"State":"running","Created":100,"Labels":{"%[1]s":"o/r","%[2]s":"general"}},
				{"Id":"b","Names":["/shared-runner-x-2"],"State":"exited","Created":100,"Labels":{"%[1]s":"o/r","%[2]s":"deploy"}},
				{"Id":"c","Names":["/shared-runner-x-3"],"State":"created","Created":100,"Labels":{"%[1]s":"o/r","%[2]s":"deploy"}}]`, labelRepo, labelTier)
		},
	})
	got, err := e.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(100, 0)
	want := []Container{
		{ID: "a", Name: "shared-runner-x-1", Repo: "o/r", Tier: "general", State: Running, Created: at},
		{ID: "b", Name: "shared-runner-x-2", Repo: "o/r", Tier: "deploy", State: Exited, Created: at},
		{ID: "c", Name: "shared-runner-x-3", Repo: "o/r", Tier: "deploy", State: Created, Created: at},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
	if !strings.Contains(query, "all=1") || !strings.Contains(query, managedBy) {
		t.Errorf("query = %s; must list stopped containers and filter on our label", query)
	}
}

func TestRemove(t *testing.T) {
	e, _ := newTestEngine(t, nil) // Every call returns 404.
	e.workRoot = t.TempDir()
	dir := filepath.Join(e.workRoot, "shared-runner-x-1")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := e.Remove(context.Background(), Container{ID: "gone", Name: "shared-runner-x-1"}); err != nil {
		t.Errorf("a container that is already gone is not an error: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("work folder still exists: %v", err)
	}
}

func TestResult(t *testing.T) {
	var logs bytes.Buffer
	for stream, text := range map[byte]string{2: "boom\n"} {
		header := make([]byte, 8)
		header[0] = stream
		binary.BigEndian.PutUint32(header[4:], uint32(len(text)))
		logs.Write(header)
		logs.WriteString(text)
	}
	e, _ := newTestEngine(t, map[string]http.HandlerFunc{
		"GET /containers/b/json": reply(200, `{"Id":"b","State":{"ExitCode":143},"Config":{"Tty":false}}`),
		"GET /containers/b/logs": reply(200, logs.String()),
	})
	code, tail, err := e.Result(context.Background(), "b", 20)
	if err != nil || code != 143 || tail != "boom\n" {
		t.Errorf("got %d, %q, %v", code, tail, err)
	}
}

func TestEnsureImagePullsOnlyWhenMissing(t *testing.T) {
	e, api := newTestEngine(t, map[string]http.HandlerFunc{
		"GET /images/base:1/json": reply(200, `{"Id":"sha256:1"}`),
		"POST /images/create":     reply(200, `{"status":"done"}`),
	})
	if err := e.EnsureImage(context.Background(), "base:1"); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(api.calls, "POST /images/create") {
		t.Error("pulled an image that exists")
	}
	if err := e.EnsureImage(context.Background(), "ghcr.io/o/missing:1"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(api.calls, "POST /images/create") {
		t.Error("did not pull a missing image")
	}
}

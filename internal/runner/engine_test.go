package runner

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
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

func TestMemory(t *testing.T) {
	e, _ := newTestEngine(t, map[string]http.HandlerFunc{
		"GET /containers/abc/stats": reply(200, `{"memory_stats":{"usage":1290240,"limit":1073741824}}`),
	})
	if got, err := e.Memory(t.Context(), "abc"); err != nil || got != 1290240 {
		t.Errorf("memory = %d, %v", got, err)
	}
	if _, err := e.Memory(t.Context(), "gone"); err == nil {
		t.Error("no error for a container that is gone")
	}
}

func TestStart(t *testing.T) {
	var request struct {
		Name   string            `json:"name"`
		DNS    *bool             `json:"dns_enabled"`
		Labels map[string]string `json:"labels"`
	}
	e, api := newTestEngine(t, map[string]http.HandlerFunc{
		"POST /libpod/networks/create": func(w http.ResponseWriter, r *http.Request) {
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			fmt.Fprint(w, `{}`)
		},
		"POST /containers/create":   reply(201, `{"Id":"c1"}`),
		"POST /containers/c1/start": reply(204, ""),
	})
	s := baseSpec()
	if err := e.Start(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if want := []string{"POST /libpod/networks/create", "POST /containers/create", "POST /containers/c1/start"}; !slices.Equal(api.calls, want) {
		t.Errorf("calls = %v", api.calls)
	}
	if request.Name != s.Name || request.Labels[labelManagedBy] != managedBy {
		t.Errorf("network = %+v", request)
	}
	if request.DNS == nil || *request.DNS {
		t.Error("Podman's DNS proxy would replace the pinned resolvers")
	}
}

func TestStartOnDocker(t *testing.T) {
	e, api := newTestEngine(t, map[string]http.HandlerFunc{
		"POST /networks/create":     reply(201, `{"Id":"n1"}`),
		"POST /containers/create":   reply(201, `{"Id":"c1"}`),
		"POST /containers/c1/start": reply(204, ""),
	})
	if err := e.Start(context.Background(), baseSpec()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"POST /libpod/networks/create", "POST /networks/create", "POST /containers/create", "POST /containers/c1/start"}; !slices.Equal(api.calls, want) {
		t.Errorf("calls = %v", api.calls)
	}
}

func TestStartWithoutNetworkCreatesNoContainer(t *testing.T) {
	e, api := newTestEngine(t, map[string]http.HandlerFunc{
		"POST /libpod/networks/create": reply(500, `{"message":"no free subnet"}`),
	})
	err := e.Start(context.Background(), baseSpec())
	if err == nil || !strings.Contains(err.Error(), "no free subnet") {
		t.Errorf("err = %v", err)
	}
	if want := []string{"POST /libpod/networks/create"}; !slices.Equal(api.calls, want) {
		t.Errorf("calls = %v", api.calls)
	}
}

func TestStartRemovesNetworkWithoutContainer(t *testing.T) {
	network := "DELETE /networks/" + baseSpec().Name
	e, api := newTestEngine(t, map[string]http.HandlerFunc{
		"POST /libpod/networks/create": reply(200, `{}`),
		"POST /containers/create":      reply(500, `{"message":"no such image"}`),
		network:                        reply(204, ""),
	})
	err := e.Start(context.Background(), baseSpec())
	if err == nil || !strings.Contains(err.Error(), "no such image") {
		t.Errorf("err = %v", err)
	}
	if !slices.Contains(api.calls, network) {
		t.Errorf("calls = %v", api.calls)
	}
}

func TestStartFailureRemovesContainerAndHidesJITConfig(t *testing.T) {
	e, api := newTestEngine(t, map[string]http.HandlerFunc{
		"POST /libpod/networks/create": reply(200, `{}`),
		"POST /containers/create":      reply(201, `{"Id":"c1"}`),
		"POST /containers/c1/start":    reply(500, `{"message":"no such mount"}`),
		"DELETE /containers/c1":        reply(204, ""),
	})
	s := baseSpec()
	s.JITConfig = "SECRET"
	err := e.Start(context.Background(), s)
	if err == nil || !strings.Contains(err.Error(), "no such mount") || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("err = %v", err)
	}
	if !slices.Contains(api.calls, "DELETE /containers/c1") || !slices.Contains(api.calls, "DELETE /networks/"+s.Name) {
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
	// The container is gone already, so its removal returns 404.
	e, _ := newTestEngine(t, map[string]http.HandlerFunc{"GET /containers/json": reply(200, "[]")})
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

func TestRemoveStopsRunningContainerFirst(t *testing.T) {
	e, api := newTestEngine(t, map[string]http.HandlerFunc{
		"POST /containers/a/stop": reply(204, ""),
		"DELETE /containers/a":    reply(204, ""),
	})
	e.workRoot = t.TempDir()
	if err := e.Remove(context.Background(), Container{ID: "a", Name: "shared-runner-x-1", State: Running}); err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /containers/a/stop", "DELETE /containers/a", "DELETE /networks/shared-runner-x-1", "POST /networks/prune"}
	if !slices.Equal(api.calls, want) {
		t.Errorf("calls = %v, want %v", api.calls, want)
	}
}

func TestRemoveDeletesOnlyLeftoversOfTheJob(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "shared-runner-x-1")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	e, api := newTestEngine(t, map[string]http.HandlerFunc{
		"DELETE /containers/a": reply(204, ""),
		"GET /containers/json": reply(200, fmt.Sprintf(`[
			{"Id":"a","Mounts":[{"Source":"%[1]s"}]},
			{"Id":"whole","Mounts":[{"Source":"/cache"},{"Source":"%[1]s"}]},
			{"Id":"inside","Mounts":[{"Source":"%[1]s/repo"}]},
			{"Id":"sibling","Mounts":[{"Source":"%[1]s0/repo"}]},
			{"Id":"parent","Mounts":[{"Source":"%[2]s"}]},
			{"Id":"other"}]`, dir, root)),
		"DELETE /containers/whole":  reply(204, ""),
		"DELETE /containers/inside": reply(204, ""),
	})
	e.workRoot = root
	if err := e.Remove(context.Background(), Container{ID: "a", Name: "shared-runner-x-1", State: Exited}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"GET /containers/json",
		"POST /containers/whole/kill", "DELETE /containers/whole",
		"POST /containers/inside/kill", "DELETE /containers/inside",
		"DELETE /containers/a",
		"DELETE /networks/shared-runner-x-1",
		"POST /networks/prune",
	}
	if !slices.Equal(api.calls, want) {
		t.Errorf("calls = %v, want %v", api.calls, want)
	}
}

func TestRemoveReportsNetworkThatStays(t *testing.T) {
	var filters string
	e, _ := newTestEngine(t, map[string]http.HandlerFunc{
		"DELETE /containers/a":               reply(204, ""),
		"DELETE /networks/shared-runner-x-1": reply(409, `{"message":"in use"}`),
		"POST /networks/prune": func(w http.ResponseWriter, r *http.Request) {
			filters = r.URL.Query().Get("filters")
			fmt.Fprint(w, `{}`)
		},
	})
	e.workRoot = t.TempDir()
	err := e.Remove(context.Background(), Container{ID: "a", Name: "shared-runner-x-1", State: Exited})
	if err == nil || !strings.Contains(err.Error(), "in use") {
		t.Errorf("err = %v", err)
	}
	// Without an age, this could take the network of a runner about to start.
	if !strings.Contains(filters, labelManagedBy+"="+managedBy) || !strings.Contains(filters, "until") {
		t.Errorf("prune filters = %s", filters)
	}
}

func TestRemoveWithoutNameTouchesNothingElse(t *testing.T) {
	e, api := newTestEngine(t, map[string]http.HandlerFunc{"DELETE /containers/a": reply(204, "")})
	e.workRoot = t.TempDir()
	if err := e.Remove(context.Background(), Container{ID: "a", State: Exited}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"DELETE /containers/a"}; !slices.Equal(api.calls, want) {
		t.Errorf("calls = %v, want %v", api.calls, want)
	}
	if _, err := os.Stat(e.workRoot); err != nil {
		t.Errorf("the folder of all jobs was removed: %v", err)
	}
}

func TestRemoveKeepsContainerWhenLeftoversRemain(t *testing.T) {
	e, api := newTestEngine(t, map[string]http.HandlerFunc{"GET /containers/json": reply(500, `{"message":"busy"}`)})
	e.workRoot = t.TempDir()
	if err := os.Mkdir(filepath.Join(e.workRoot, "shared-runner-x-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := e.Remove(context.Background(), Container{ID: "a", Name: "shared-runner-x-1", State: Exited}); err == nil {
		t.Error("want an error")
	}
	if slices.Contains(api.calls, "DELETE /containers/a") {
		t.Error("removed the container, so the cleanup would not be repeated")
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

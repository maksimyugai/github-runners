//go:build integration

package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// TestEngineIntegration runs a docker tier container with an invalid JIT config
// on a real engine. Set RUNNER_SOCKET and RUNNER_IMAGE.
func TestEngineIntegration(t *testing.T) {
	socket := os.Getenv("RUNNER_SOCKET")
	e, err := NewEngine("unix://" + socket)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s := Spec{
		Name: "shared-runner-integration", Image: os.Getenv("RUNNER_IMAGE"),
		Repo: "integration/test", Tier: "docker", JITConfig: "aW52YWxpZA==", SocketPath: socket,
	}
	s.WorkDir = filepath.Join(WorkRoot, s.Name)
	if err := e.EnsureImage(ctx, s.Image); err != nil {
		t.Fatal(err)
	}
	if err := e.Start(ctx, s); err != nil {
		t.Fatal(err)
	}
	for {
		all, err := e.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var found *Container
		for i := range all {
			if all[i].Name == s.Name {
				found = &all[i]
			}
		}
		if found == nil || found.Repo != s.Repo || found.Tier != s.Tier {
			t.Fatalf("container not listed correctly: %+v", all)
		}
		if found.State == Exited {
			code, tail, err := e.Result(ctx, found.ID, 20)
			t.Logf("exit code %d, err %v, tail:\n%s", code, err, tail)
			if err != nil || !strings.Contains(tail, "Runner listener exit") || strings.Contains(tail, "busy") {
				t.Error("want the runner's own error and no cleanup failure")
			}
			if err := e.Remove(ctx, *found); err != nil {
				t.Error(err)
			}
			if _, err := os.Stat(s.WorkDir); !os.IsNotExist(err) {
				t.Errorf("work folder remains: %v", err)
			}
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// TestRemoveIntegration stops a running container and deletes what its job left
// behind. The containers have no label, so a live orchestrator ignores them.
func TestRemoveIntegration(t *testing.T) {
	e, err := NewEngine("unix://" + os.Getenv("RUNNER_SOCKET"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	e.workRoot = t.TempDir()
	const name = "gr-integration-remove"
	dir := filepath.Join(e.workRoot, name)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(name, bind string) string {
		o := client.ContainerCreateOptions{
			Name:       name,
			Config:     &container.Config{Image: os.Getenv("RUNNER_IMAGE"), Entrypoint: []string{"sleep", "300"}},
			HostConfig: &container.HostConfig{Binds: []string{bind}},
		}
		c, err := e.api.ContainerCreate(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = e.api.ContainerRemove(context.Background(), c.ID, client.ContainerRemoveOptions{Force: true})
		})
		if _, err := e.api.ContainerStart(ctx, c.ID, client.ContainerStartOptions{}); err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	id := run(name, dir+":"+dir)
	leftover := run(name+"-leftover", dir+":/work")
	other := run(name+"-other", e.workRoot+":/work")

	if err := e.Remove(ctx, Container{ID: id, Name: name, State: Running}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{id: false, leftover: false, other: true} {
		_, err := e.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
		if got := err == nil; got != want {
			t.Errorf("container %s exists = %v, want %v", id, got, want)
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("work folder remains: %v", err)
	}
}

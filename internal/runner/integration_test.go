//go:build integration

package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

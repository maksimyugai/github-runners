//go:build integration

package runner

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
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

// TestPeerExitIntegration checks that a runner keeps its gateway's MAC address
// and its connections while other runners come and go. It needs internet access.
func TestPeerExitIntegration(t *testing.T) {
	e, err := NewEngine("unix://" + os.Getenv("RUNNER_SOCKET"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	run := func(name, script string) Container {
		if err := e.createNetwork(ctx, name); err != nil {
			t.Fatal(err)
		}
		c := Container{Name: name, State: Running}
		t.Cleanup(func() { _ = e.removeNetwork(context.Background(), name) })
		o := options(Spec{Name: name, Image: os.Getenv("RUNNER_IMAGE")})
		o.Config.Labels = nil // A live orchestrator must ignore it.
		o.Config.Entrypoint = []string{"bash", "-c", script}
		o.HostConfig.Binds = nil
		created, err := e.api.ContainerCreate(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		c.ID = created.ID
		t.Cleanup(func() {
			_, _ = e.api.ContainerRemove(context.Background(), c.ID, client.ContainerRemoveOptions{Force: true})
		})
		if _, err := e.api.ContainerStart(ctx, c.ID, client.ContainerStartOptions{}); err != nil {
			t.Fatal(err)
		}
		return c
	}
	survivor := run("gr-integration-survivor", `
grep nameserver /etc/resolv.conf
for _ in {1..40}; do
  timeout 2 bash -c '</dev/tcp/1.1.1.1/443' || echo LOST
  timeout 2 getent ahostsv4 github.com >/dev/null || echo NO-DNS
  echo "mac=$(ip neigh show dev eth0 | grep -o 'lladdr [^ ]*')"
  sleep 0.5
done
echo finished`)
	for i := range 5 {
		peer := run("gr-integration-peer-"+strconv.Itoa(i), "sleep 60")
		_, _ = e.api.ContainerKill(ctx, peer.ID, client.ContainerKillOptions{Signal: "KILL"})
		if err := e.Remove(ctx, peer); err != nil {
			t.Fatal(err)
		}
		if _, err := e.api.NetworkInspect(ctx, peer.Name, client.NetworkInspectOptions{}); err == nil {
			t.Errorf("network %s remains", peer.Name)
		}
	}
	wait := e.api.ContainerWait(ctx, survivor.ID, client.ContainerWaitOptions{})
	select {
	case <-wait.Result:
	case err := <-wait.Error:
		t.Fatal(err)
	}
	_, tail, err := e.Result(ctx, survivor.ID, 500)
	if err != nil {
		t.Fatal(err)
	}
	macs := map[string]bool{}
	for _, line := range strings.Split(tail, "\n") {
		if strings.HasPrefix(line, "mac=lladdr") {
			macs[line] = true
		}
	}
	if len(macs) != 1 || strings.Contains(tail, "LOST") || strings.Contains(tail, "NO-DNS") ||
		!strings.Contains(tail, "nameserver 1.1.1.1") || !strings.Contains(tail, "finished") {
		t.Errorf("gateway addresses %v, output:\n%s", macs, tail)
	}
}

// TestBlockLANIntegration runs a hostile job in place of the runner. It needs
// internet access and an image built from this checkout.
func TestBlockLANIntegration(t *testing.T) {
	e, err := NewEngine("unix://" + os.Getenv("RUNNER_SOCKET"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	run := func(name string, block bool, script string) string {
		file := filepath.Join(t.TempDir(), "run.sh")
		if err := os.WriteFile(file, []byte("#!/bin/bash\necho 'Running job: test'\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
		o := options(Spec{Name: name, Image: os.Getenv("RUNNER_IMAGE"), JITConfig: "x", BlockLAN: block})
		o.Config.Labels = nil // A live orchestrator must ignore it.
		// The peer must share a bridge with the probe, or it is out of reach anyway.
		o.HostConfig.NetworkMode = ""
		o.HostConfig.Binds = []string{file + ":/home/runner/actions-runner/run.sh:ro"}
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
	peer := run("gr-integration-peer", false, "node -e 'require(\"http\").createServer((q,r)=>r.end()).listen(8000)' & hostname -I; sleep 90\n")
	var address string
	for address == "" && ctx.Err() == nil {
		time.Sleep(time.Second)
		_, tail, _ := e.Result(ctx, peer, 20)
		for _, f := range strings.Fields(tail) {
			if strings.Count(f, ".") == 3 {
				address = f
			}
		}
	}
	const probe = `
p() { timeout 5 bash -c "</dev/tcp/$1/$2" 2>/dev/null && echo "$3=open" || echo "$3=closed"; }
p ADDRESS 8000 peer
p github.com 443 internet
sudo ip route flush type unreachable
sudo ip route add ADDRESS/32 dev eth0
p ADDRESS 8000 peer-after-escape
echo "user=$(id -un) home=$HOME"
echo "sudo=$(sudo id -un)"
`
	for _, block := range []bool{false, true} {
		id := run("gr-integration-probe", block, strings.ReplaceAll(probe, "ADDRESS", address))
		wait := e.api.ContainerWait(ctx, id, client.ContainerWaitOptions{})
		select {
		case <-wait.Result:
		case err := <-wait.Error:
			t.Fatal(err)
		}
		_, tail, err := e.Result(ctx, id, 50)
		if err != nil {
			t.Fatal(err)
		}
		peer := map[bool]string{false: "open", true: "closed"}[block]
		for _, want := range []string{"peer=" + peer, "peer-after-escape=" + peer, "internet=open", "user=runner home=/home/runner", "sudo=root"} {
			if !strings.Contains(tail, want) {
				t.Errorf("block=%v: want %q in:\n%s", block, want, tail)
			}
		}
		_, _ = e.api.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true})
	}
}

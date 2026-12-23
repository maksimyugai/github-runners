// Package runner starts and inspects the containers that execute jobs.
package runner

import (
	"net/netip"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

const (
	labelManagedBy = "github-runners.managed-by"
	labelRepo      = "github-runners.repo"
	labelTier      = "github-runners.tier"
	managedBy      = "scaleset"
)

// deployTier is the tier whose jobs hold production credentials.
const deployTier = "deploy"

// Spec describes one ephemeral runner.
type Spec struct {
	Name, Image, Repo, Tier, JITConfig string
	// Private selects the cache volumes that public repositories cannot write.
	Private bool
	// MemoryBytes and CPUs are limits, or 0 for none.
	MemoryBytes int64
	CPUs        int
	// BlockLAN keeps the runner from reaching private networks.
	BlockLAN bool

	// SocketPath is the host's container engine socket. It is mounted at the
	// same path in the container, because the host engine resolves the paths
	// that jobs pass to it. WorkDir, the runner's work folder, follows the same
	// rule so that "docker run -v $PWD:..." works. Both the group and the
	// folder are ignored without a socket.
	SocketPath, SocketGID, WorkDir string
}

func options(s Spec) client.ContainerCreateOptions {
	pool := "-public"
	if s.Private {
		pool = ""
	}
	// Jobs run the tools they find in these volumes without verifying them, so
	// a volume that CI can write must never reach a job with production access.
	if s.Tier == deployTier {
		pool += "-deploy"
	}
	cfg := &container.Config{
		Image:  s.Image,
		Env:    []string{"JIT_CONFIG=" + s.JITConfig},
		Labels: map[string]string{labelManagedBy: managedBy, labelRepo: s.Repo, labelTier: s.Tier},
	}
	host := &container.HostConfig{
		// Start creates this network, see createNetwork.
		NetworkMode: container.NetworkMode(s.Name),
		// Rootless Podman's default resolver setup fails intermittently under
		// load; see the DNS entry in deploy/RUNBOOK.md.
		DNS: []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("8.8.8.8")},
		Binds: []string{
			"deno-cache" + pool + ":/home/runner/.cache/deno",
			"npm-cache" + pool + ":/home/runner/.npm",
			"playwright-cache" + pool + ":/home/runner/.cache/ms-playwright",
			"toolcache-cache" + pool + ":/opt/hostedtoolcache",
			"cargo-cache" + pool + ":/home/runner/.cargo",
			"rustup-cache" + pool + ":/home/runner/.rustup",
		},
	}
	host.NanoCPUs = int64(s.CPUs) * 1e9
	if s.MemoryBytes > 0 {
		host.Memory = s.MemoryBytes
		host.MemorySwap = s.MemoryBytes // No swap, which would slow the whole host down.
	}
	if s.BlockLAN {
		// The entrypoint uses these rights to close the routes, then gives them
		// up for good before it starts the job.
		cfg.User = "root"
		cfg.Env = append(cfg.Env, "BLOCK_LAN=1")
		host.CapAdd = []string{"NET_ADMIN"}
	}
	if s.SocketPath != "" {
		cfg.Env = append(cfg.Env, "DOCKER_HOST=unix://"+s.SocketPath)
		host.Binds = append(host.Binds, s.SocketPath+":"+s.SocketPath)
		if s.SocketGID != "" {
			host.GroupAdd = []string{s.SocketGID}
		}
		if s.WorkDir != "" {
			cfg.Env = append(cfg.Env, "HOST_WORK_DIR="+s.WorkDir)
			host.Binds = append(host.Binds, s.WorkDir+":"+s.WorkDir)
		}
	}
	return client.ContainerCreateOptions{Name: s.Name, Config: cfg, HostConfig: host}
}

package runner

import (
	"net/netip"
	"slices"
	"testing"
)

func baseSpec() Spec {
	return Spec{Name: "shared-runner-example-bot-42", Image: "base:1", Repo: "example-org/example-bot", Tier: "general", JITConfig: "blob", Private: true}
}

func TestOptionsGeneral(t *testing.T) {
	o := options(baseSpec())
	if o.Name != "shared-runner-example-bot-42" || o.Config.Image != "base:1" {
		t.Errorf("name, image = %q, %q", o.Name, o.Config.Image)
	}
	if !slices.Equal(o.Config.Env, []string{"JIT_CONFIG=blob"}) {
		t.Errorf("env = %v", o.Config.Env)
	}
	want := []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("8.8.8.8")}
	if !slices.Equal(o.HostConfig.DNS, want) {
		t.Errorf("dns = %v", o.HostConfig.DNS)
	}
	if o.HostConfig.NetworkMode != "shared-runner-example-bot-42" {
		t.Errorf("network = %q, want one of its own", o.HostConfig.NetworkMode)
	}
	if o.HostConfig.AutoRemove {
		t.Error("AutoRemove would hide the exit code")
	}
	for k, v := range map[string]string{labelManagedBy: managedBy, labelRepo: "example-org/example-bot", labelTier: "general"} {
		if o.Config.Labels[k] != v {
			t.Errorf("label %s = %q, want %q", k, o.Config.Labels[k], v)
		}
	}
}

func TestOptionsCachePools(t *testing.T) {
	for _, tt := range []struct {
		tier    string
		private bool
		suffix  string
	}{
		{"general", true, ""},
		{"general", false, "-public"},
		{"docker", true, ""},
		{"docker", false, "-public"},
		{"deploy", true, "-deploy"},
		{"deploy", false, "-public-deploy"},
	} {
		s := baseSpec()
		s.Tier, s.Private = tt.tier, tt.private
		want := []string{
			"deno-cache" + tt.suffix + ":/home/runner/.cache/deno",
			"npm-cache" + tt.suffix + ":/home/runner/.npm",
			"playwright-cache" + tt.suffix + ":/home/runner/.cache/ms-playwright",
			"toolcache-cache" + tt.suffix + ":/opt/hostedtoolcache",
			"cargo-cache" + tt.suffix + ":/home/runner/.cargo",
			"rustup-cache" + tt.suffix + ":/home/runner/.rustup",
		}
		if got := options(s).HostConfig.Binds; !slices.Equal(got, want) {
			t.Errorf("tier=%s private=%v: binds = %v, want %v", tt.tier, tt.private, got, want)
		}
	}
}

func TestOptionsSocket(t *testing.T) {
	const socket, work = "/run/user/1000/podman/podman.sock", "/tmp/github-runners-work/x"
	s := baseSpec()
	s.SocketPath, s.SocketGID, s.WorkDir = socket, "988", work
	o := options(s)
	// Source and target must match: the host engine resolves the paths that
	// jobs pass to it, so a container-only path would not exist there.
	for _, bind := range []string{socket + ":" + socket, work + ":" + work} {
		if !slices.Contains(o.HostConfig.Binds, bind) {
			t.Errorf("binds = %v, want %q", o.HostConfig.Binds, bind)
		}
	}
	for _, env := range []string{"DOCKER_HOST=unix://" + socket, "HOST_WORK_DIR=" + work} {
		if !slices.Contains(o.Config.Env, env) {
			t.Errorf("env lacks %q", env)
		}
	}
	if !slices.Equal(o.HostConfig.GroupAdd, []string{"988"}) {
		t.Errorf("groups = %v", o.HostConfig.GroupAdd)
	}
	s.SocketGID = ""
	if got := options(s).HostConfig.GroupAdd; len(got) != 0 {
		t.Errorf("groups without a known gid = %v", got)
	}
}

func TestOptionsIgnoresSocketSettingsWithoutSocket(t *testing.T) {
	s := baseSpec()
	s.SocketGID, s.WorkDir = "988", "/tmp/github-runners-work/x"
	o := options(s)
	if len(o.HostConfig.Binds) != 6 || len(o.HostConfig.GroupAdd) != 0 || len(o.Config.Env) != 1 {
		t.Errorf("socket settings leaked: %v %v", o.HostConfig.Binds, o.HostConfig.GroupAdd)
	}
}

func TestOptionsLimits(t *testing.T) {
	s := baseSpec()
	if h := options(s).HostConfig; h.Memory != 0 || h.MemorySwap != 0 || h.NanoCPUs != 0 {
		t.Errorf("limit without a setting: %d, %d, %d", h.Memory, h.MemorySwap, h.NanoCPUs)
	}
	s.MemoryBytes, s.CPUs = 12<<30, 8
	if h := options(s).HostConfig; h.Memory != 12<<30 || h.MemorySwap != 12<<30 || h.NanoCPUs != 8e9 {
		t.Errorf("memory, swap, cpus = %d, %d, %d", h.Memory, h.MemorySwap, h.NanoCPUs)
	}
}

func TestOptionsBlockLAN(t *testing.T) {
	s := baseSpec()
	if o := options(s); o.Config.User != "" || len(o.HostConfig.CapAdd) != 0 {
		t.Errorf("rights without the setting: user %q, %v", o.Config.User, o.HostConfig.CapAdd)
	}
	s.BlockLAN = true
	o := options(s)
	if o.Config.User != "root" || !slices.Equal(o.HostConfig.CapAdd, []string{"NET_ADMIN"}) || !slices.Contains(o.Config.Env, "BLOCK_LAN=1") {
		t.Errorf("user %q, capabilities %v, env %v", o.Config.User, o.HostConfig.CapAdd, o.Config.Env)
	}
}

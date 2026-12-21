package orchestrator

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/actions/scaleset"
	"github.com/maksimyugai/github-runners/internal/budget"
	"github.com/maksimyugai/github-runners/internal/config"
	"github.com/maksimyugai/github-runners/internal/runner"
)

// sessionExpiry is how long GitHub kept the session of a killed host.
const sessionExpiry = 73 * time.Second

// fakeGitHub is what two hosts share: sessions and the handover request.
type fakeGitHub struct {
	mu       sync.Mutex
	holder   map[string]*fakeHost // by repository
	request  bool
	requests int
	stats    scaleset.RunnerScaleSetStatistic
}

func (g *fakeGitHub) Request(context.Context) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.request {
		g.requests++
	}
	g.request = true
	return nil
}

func (g *fakeGitHub) Take(context.Context) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	had := g.request
	g.request = false
	return had, nil
}

type fakeHost struct {
	github *fakeGitHub
	engine *fakeEngine
	dead   bool
	stop   func()
}

// hostSet is one host's view of a repository's scale set.
type hostSet struct {
	*fakeSet
	host *fakeHost
	repo string
}

func (s hostSet) Open(context.Context) (Session, error) {
	g := s.host.github
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.holder[s.repo] != nil {
		return nil, fmt.Errorf("open session: %w", scaleset.ConflictError)
	}
	g.holder[s.repo] = s.host
	return s, nil
}

func (s hostSet) Session() scaleset.RunnerScaleSetSession {
	s.host.github.mu.Lock()
	defer s.host.github.mu.Unlock()
	stats := s.host.github.stats
	return scaleset.RunnerScaleSetSession{Statistics: &stats}
}

func (s hostSet) Close(context.Context) error {
	g := s.host.github
	g.mu.Lock()
	defer g.mu.Unlock()
	if !s.host.dead {
		g.holder[s.repo] = nil
	}
	return nil
}

func newHost(t *testing.T, g *fakeGitHub, role config.Role) *fakeHost {
	t.Helper()
	h := &fakeHost{github: g, engine: &fakeEngine{containers: map[string]runner.Container{}}}
	cfg := config.Config{
		Tiers: map[string]config.Tier{"general": {Name: "general", Image: "base:1", Max: 4}}, MaxTotal: 4,
		Repos: []config.Repo{{Owner: "o", Name: "b", Tiers: []string{"general"}}, {Owner: "o", Name: "a", Tiers: []string{"general"}}},
	}
	sets := map[budget.Key]ScaleSet{}
	for _, r := range cfg.Repos {
		sets[budget.Key{Repo: r.FullName(), Tier: "general"}] = hostSet{newFakeSet(0), h, r.FullName()}
	}
	m := NewManager(cfg, h.engine, sets, func(context.Context, config.Repo) bool { return true }, "", h.engine)
	m.ShareWith(role, SignalRepo(cfg), g)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()
	h.stop = func() { cancel(); <-done }
	return h
}

// losePower ends a host without closing its sessions.
func (h *fakeHost) losePower() {
	h.github.mu.Lock()
	h.dead = true
	h.github.mu.Unlock()
	h.stop()
	go func() {
		time.Sleep(sessionExpiry)
		h.github.mu.Lock()
		defer h.github.mu.Unlock()
		for repo, holder := range h.github.holder {
			if holder == h {
				h.github.holder[repo] = nil
			}
		}
	}()
}

// serving returns how many of the two scale sets a host serves.
func (g *fakeGitHub) serving(h *fakeHost) (n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, holder := range g.holder {
		if holder == h {
			n++
		}
	}
	return n
}

func newFakeGitHub() *fakeGitHub { return &fakeGitHub{holder: map[string]*fakeHost{}} }

func TestStandbyTakesOverAndGivesBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newFakeGitHub()
		server := newHost(t, g, config.Primary)
		after(time.Second)
		laptop := newHost(t, g, config.Standby)
		defer func() { laptop.stop() }()

		after(time.Hour)
		if g.serving(server) != 2 || g.serving(laptop) != 0 || g.requests != 0 {
			t.Fatalf("server serves %d, laptop %d, requests %d; want 2, 0, 0", g.serving(server), g.serving(laptop), g.requests)
		}

		server.losePower()
		after(sessionExpiry)
		if g.serving(laptop) == 2 {
			t.Error("the standby stepped in as soon as the session expired")
		}
		after(2 * time.Minute)
		if g.serving(laptop) != 2 {
			t.Fatalf("laptop serves %d scale sets after the server lost power, want 2", g.serving(laptop))
		}
		after(10 * time.Hour)
		if g.serving(laptop) != 2 {
			t.Fatalf("laptop serves %d scale sets during a long outage, want 2", g.serving(laptop))
		}

		server = newHost(t, g, config.Primary)
		defer func() { server.stop() }()
		after(3 * time.Minute)
		if g.serving(server) != 2 || g.serving(laptop) != 0 {
			t.Fatalf("server serves %d, laptop %d after the server is back; want 2, 0", g.serving(server), g.serving(laptop))
		}
		after(time.Hour)
		if g.serving(server) != 2 || g.request {
			t.Errorf("server serves %d, open request %v; want 2 and none", g.serving(server), g.request)
		}
		if len(laptop.engine.notes) != 2 {
			t.Errorf("messages = %q, want one per switch", laptop.engine.notes)
		}
		if _, ever := laptop.engine.alerted(noSession); ever {
			t.Error("the standby reported its missing sessions as a problem")
		}

		// It works again the next time.
		server.losePower()
		after(sessionExpiry + 2*time.Minute)
		if g.serving(laptop) != 2 {
			t.Errorf("laptop serves %d scale sets in the second outage, want 2", g.serving(laptop))
		}
		server = newHost(t, g, config.Primary)
		after(3 * time.Minute)
		if g.serving(server) != 2 {
			t.Errorf("server serves %d scale sets after the second outage, want 2", g.serving(server))
		}
	})
}

func TestStandbyIgnoresPrimaryRestarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newFakeGitHub()
		server := newHost(t, g, config.Primary)
		after(time.Second)
		laptop := newHost(t, g, config.Standby)
		defer func() { laptop.stop() }()
		for range 20 {
			after(97 * time.Second)
			server.stop()
			after(20 * time.Second)
			server = newHost(t, g, config.Primary)
		}
		defer func() { server.stop() }()
		after(time.Minute)
		if g.serving(server) != 2 || len(laptop.engine.notes) != 0 || g.requests != 0 {
			t.Errorf("server serves %d, messages %q, requests %d; want 2 and none", g.serving(server), laptop.engine.notes, g.requests)
		}
	})
}

// If the primary asks for the jobs and then loses power again, the standby
// must not wait for it forever.
func TestStandbyResumesIfPrimaryDiesDuringHandover(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newFakeGitHub()
		laptop := newHost(t, g, config.Standby)
		defer func() { laptop.stop() }()
		after(3 * time.Minute)
		if g.serving(laptop) != 2 {
			t.Fatalf("laptop serves %d scale sets without a primary, want 2", g.serving(laptop))
		}
		_ = g.Request(t.Context())
		after(requestEvery + time.Second)
		if g.serving(laptop) != 0 {
			t.Fatalf("laptop serves %d scale sets after a request, want 0", g.serving(laptop))
		}
		after(handoverPause + takeoverAfter + 2*probeEvery)
		if g.serving(laptop) != 2 {
			t.Errorf("laptop serves %d scale sets although no primary came, want 2", g.serving(laptop))
		}
	})
}

func TestHandedOverJobsStartNoRunners(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newFakeGitHub()
		g.stats.TotalAssignedJobs = 1
		laptop := newHost(t, g, config.Standby)
		defer func() { laptop.stop() }()
		laptop.engine.mu.Lock()
		laptop.engine.failRepo = "o/a" // Its job keeps waiting on this host.
		laptop.engine.mu.Unlock()
		after(3 * time.Minute)
		_ = g.Request(t.Context())
		after(requestEvery + 15*time.Second)
		laptop.engine.mu.Lock()
		laptop.engine.failRepo = ""
		laptop.engine.mu.Unlock()
		before := laptop.engine.starts()
		after(time.Minute)
		if got := laptop.engine.starts(); got != before {
			t.Errorf("started %d runners for jobs that belong to the primary now", got-before)
		}
	})
}

func TestJobsOnTheOtherHostNeedNoRunner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newFakeGitHub()
		// Both repositories have a job on the other host and one that waits.
		g.stats = scaleset.RunnerScaleSetStatistic{TotalAssignedJobs: 2, TotalBusyRunners: 1}
		h := newHost(t, g, "")
		defer func() { h.stop() }()
		after(time.Minute)
		if h.engine.starts() != 2 {
			t.Fatalf("started %d runners, want one per repository", h.engine.starts())
		}
	})
}

func TestForeignCompletionFreesNothingTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, s := &fakeEngine{}, &busySet{newFakeSet(2), 1}
		stop := startSet(t, e, s)
		defer stop()
		after(time.Minute)
		if e.starts() != 1 {
			t.Fatalf("started %d runners, want 1", e.starts())
		}
		// The other host's job ends, and a new one arrives.
		m := message(1, 2, "other-host-runner")
		m.Statistics.TotalBusyRunners = 1
		s.messages <- m
		after(time.Second)
		if e.starts() != 2 {
			t.Errorf("started %d runners, want 2", e.starts())
		}
	})
}

// busySet is a scale set with runners that are busy when its session opens.
type busySet struct {
	*fakeSet
	busy int
}

func (s *busySet) Open(context.Context) (Session, error) { return s, nil }

func (s *busySet) Session() scaleset.RunnerScaleSetSession {
	return scaleset.RunnerScaleSetSession{Statistics: &scaleset.RunnerScaleSetStatistic{
		TotalAssignedJobs: s.initial, TotalBusyRunners: s.busy,
	}}
}

func startSet(t *testing.T, e *fakeEngine, s ScaleSet) (stop func()) {
	t.Helper()
	e.containers = map[string]runner.Container{}
	repo := config.Repo{Owner: "o", Name: "a", Tiers: []string{"general"}}
	cfg := config.Config{
		Tiers: map[string]config.Tier{"general": {Name: "general", Image: "base:1", Max: 4}}, MaxTotal: 4,
		Repos: []config.Repo{repo},
	}
	m := NewManager(cfg, e, map[budget.Key]ScaleSet{{Repo: "o/a", Tier: "general"}: s},
		func(context.Context, config.Repo) bool { return true }, "", e)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()
	return func() { cancel(); <-done }
}

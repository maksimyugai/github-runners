package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/actions/scaleset"
	"github.com/maksimyugai/github-runners/internal/budget"
	"github.com/maksimyugai/github-runners/internal/config"
)

// Two hosts can share the same scale sets: a primary, and a standby that works
// only while the primary is gone. They need no connection to each other.
//
// GitHub allows one session per scale set, so a session is the lock. The
// session of a host that lost power expires after about a minute. A primary
// that comes back finds the standby's sessions, leaves a request at GitHub,
// and the standby closes them.
const (
	probeEvery = 30 * time.Second
	// takeoverAfter is how long the primary must be gone, so that the standby
	// does not step in while the primary only restarts.
	takeoverAfter = time.Minute
	// requestAfter is how long the primary waits for its own session from
	// before a crash to expire, before it assumes the standby is working.
	requestAfter = 90 * time.Second
	requestEvery = 30 * time.Second
	// handoverPause gives the primary time to open its sessions.
	handoverPause = 2 * time.Minute
	signalTimeout = 30 * time.Second
)

// Handover carries the primary's request to the standby. *GitHubHandover
// implements it.
type Handover interface {
	// Request asks the standby to stop. Repeating it changes nothing.
	Request(ctx context.Context) error
	// Take reports whether there was a request, and removes it.
	Take(ctx context.Context) (bool, error)
}

// GitHubHandover implements Handover with a scale set that no workflow uses.
// Its existence is the request.
type GitHubHandover struct{ client *scaleset.Client }

// NewGitHubHandover returns a handover through the client's repository, which
// must be the same one on both hosts.
func NewGitHubHandover(client *scaleset.Client) *GitHubHandover {
	return &GitHubHandover{client: client}
}

const handoverName = "github-runners-handover"

// Request implements Handover.
func (h *GitHubHandover) Request(ctx context.Context) error {
	set, err := h.client.GetRunnerScaleSet(ctx, defaultGroup, handoverName)
	if err != nil {
		return fmt.Errorf("get handover request: %w", err)
	}
	if set != nil {
		return nil
	}
	if _, err := h.client.CreateRunnerScaleSet(ctx, &scaleset.RunnerScaleSet{
		Name: handoverName, RunnerGroupID: defaultGroup,
		Labels:        []scaleset.Label{{Name: handoverName}},
		RunnerSetting: scaleset.RunnerSetting{DisableUpdate: true},
	}); err != nil {
		return fmt.Errorf("create handover request: %w", err)
	}
	return nil
}

// Take implements Handover.
func (h *GitHubHandover) Take(ctx context.Context) (bool, error) {
	set, err := h.client.GetRunnerScaleSet(ctx, defaultGroup, handoverName)
	if err != nil {
		return false, fmt.Errorf("get handover request: %w", err)
	}
	if set == nil {
		return false, nil
	}
	if err := h.client.DeleteRunnerScaleSet(ctx, set.ID); err != nil {
		return false, fmt.Errorf("remove handover request: %w", err)
	}
	return true, nil
}

// SignalRepo returns the repository that carries the handover request, and
// whose first scale set tells the standby whether the primary works. It does
// not depend on the order in the configuration.
func SignalRepo(cfg config.Config) config.Repo {
	first := cfg.Repos[0]
	for _, r := range cfg.Repos[1:] {
		if strings.ToLower(r.FullName()) < strings.ToLower(first.FullName()) {
			first = r
		}
	}
	return first
}

// ShareWith makes the manager share its scale sets with another host. Call it
// before Run.
func (m *Manager) ShareWith(role config.Role, signal config.Repo, h Handover) {
	m.role, m.handover = role, h
	for key, p := range m.pools {
		if key.Repo == signal.FullName() && (m.canary == nil || key.Tier < m.canary.key.Tier) {
			m.canary = p
		}
	}
	m.waiting = role == config.Standby
}

// requestHandover asks the standby to stop while it holds sessions that this
// primary host needs.
func (m *Manager) requestHandover(ctx context.Context) {
	for sleep(ctx, requestEvery) {
		if !m.conflictOlderThan(requestAfter) {
			continue
		}
		signalCtx, cancel := context.WithTimeout(ctx, signalTimeout)
		err := m.handover.Request(signalCtx)
		cancel()
		if err != nil {
			slog.Error("cannot ask the standby host to stop", "err", err)
		} else {
			slog.Info("asked the standby host to stop")
		}
	}
}

func (m *Manager) conflictOlderThan(d time.Duration) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.pools {
		if !p.conflictSince.IsZero() && time.Since(p.conflictSince) >= d {
			return true
		}
	}
	return false
}

// standby serves jobs only while the primary host is gone.
func (m *Manager) standby(ctx context.Context) {
	slog.Info("standby, waiting until the primary host is gone")
	var goneSince time.Time
	for sleep(ctx, probeEvery) {
		// This also removes a request from a time when this host was not
		// working, which would otherwise end the next takeover at once.
		if m.requested(ctx) || !m.primaryGone(ctx) {
			goneSince = time.Time{}
			continue
		}
		if goneSince.IsZero() {
			goneSince = time.Now()
		}
		if time.Since(goneSince) < takeoverAfter {
			continue
		}
		goneSince = time.Time{}
		m.takeOver(ctx)
		sleep(ctx, handoverPause)
	}
}

// primaryGone reports whether no host holds the session of one scale set. It
// is false if GitHub cannot be reached, because then this host is of no use.
func (m *Manager) primaryGone(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, signalTimeout)
	defer cancel()
	s, err := m.canary.set.Open(ctx)
	if err != nil {
		if !errors.Is(err, scaleset.ConflictError) && ctx.Err() == nil {
			slog.Warn("cannot check the primary host", "err", err)
		}
		return false
	}
	closeCtx, cancelClose := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancelClose()
	if err := s.Close(closeCtx); err != nil {
		slog.Warn("cannot close session", "err", err)
	}
	return true
}

func (m *Manager) requested(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, signalTimeout)
	defer cancel()
	ok, err := m.handover.Take(ctx)
	if err != nil && ctx.Err() == nil {
		slog.Warn("cannot look for a handover request", "err", err)
	}
	return ok
}

// takeOver serves jobs until the primary asks for them or ctx is canceled.
func (m *Manager) takeOver(ctx context.Context) {
	slog.Warn("the primary host is gone, taking over")
	m.alerts.Note("🔁 The primary host is gone. The standby host runs the jobs now")
	m.setWaiting(false)
	serveCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	for _, p := range m.pools {
		wg.Go(func() { m.serve(serveCtx, p) })
	}
	for sleep(ctx, requestEvery) && !m.requested(ctx) {
	}
	cancel()
	wg.Wait()
	if ctx.Err() != nil {
		return
	}
	m.release()
	slog.Info("the primary host is back, standing by")
	m.alerts.Note("✅ The primary host is back and runs the new jobs")
}

// release forgets the assigned jobs, which are the primary's now. The runners
// of this host finish the jobs they have.
func (m *Manager) release() {
	m.setWaiting(true)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.pools {
		p.assigned, p.elsewhere, p.connected, p.conflictSince = 0, 0, false, time.Time{}
		m.alerts.Clear(noSession, p.name)
	}
}

func (m *Manager) setWaiting(waiting bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.waiting = waiting
}

// runElsewhere estimates how many of a pool's jobs run on the other host, or
// on runners that this host no longer knows. The caller holds m.mu.
func (p *pool) runElsewhere(b budget.Pool) int {
	if p.opened {
		// Only now is every busy runner that this host does not have a
		// foreign one. Later, one of its own may be busy or just starting.
		p.opened = false
		p.elsewhere = p.busy - b.Served
	}
	p.elsewhere = max(0, min(p.elsewhere, p.busy))
	return p.elsewhere
}

// sleep waits and reports whether ctx is still valid.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

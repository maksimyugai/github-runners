// Package orchestrator matches the jobs GitHub assigns with runner containers.
package orchestrator

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/actions/scaleset"
	"github.com/google/uuid"
	"github.com/maksimyugai/github-runners/internal/budget"
	"github.com/maksimyugai/github-runners/internal/config"
	"github.com/maksimyugai/github-runners/internal/runner"
)

const (
	reconcileEvery = 2 * time.Second
	// completionGrace is how long a finished runner keeps counting as serving
	// its job while GitHub has not reported the completion.
	completionGrace = time.Minute
	// lostGrace is the same for a runner stopped during a job, because GitHub
	// notices only after a while that it is gone.
	lostGrace    = 15 * time.Minute
	createdGrace = time.Minute
	startTimeout = 30 * time.Second
	startRetry   = 10 * time.Second
	logLines     = 50
)

// Problems that the operator hears about, and how long they must last. The
// messages leave the host, so they name repositories but no error details.
const (
	noSession      = "No connection to GitHub, jobs do not start"
	noSessionAfter = 5 * time.Minute
	cannotStart    = "Cannot start runners, see the log"
	cannotAfter    = time.Minute
	noSlot         = "Jobs wait longer than 15 minutes for a free slot"
	noSlotAfter    = 15 * time.Minute
	noJob          = "Runners start but run no job, see the log"
	noJobCount     = 3
	noEngine       = "The container engine does not respond"
	noEngineAfter  = time.Minute
)

// Alerts tells the operator about problems. *alert.Alerts implements it.
type Alerts interface {
	// Raise reports a problem to announce if it lasts, and Clear its absence.
	Raise(kind, subject string, after time.Duration)
	Clear(kind, subject string)
	// Note announces a single event.
	Note(text string)
	// Alive reports that the service works.
	Alive()
}

// Containers runs runner containers. *runner.Engine implements it.
type Containers interface {
	Start(ctx context.Context, s runner.Spec) error
	List(ctx context.Context) ([]runner.Container, error)
	Remove(ctx context.Context, c runner.Container) error
	// Memory returns how many bytes a running container uses.
	Memory(ctx context.Context, id string) (int64, error)
	Result(ctx context.Context, id string, lines int) (exitCode int, tail string, err error)
}

// pool is the state of one scale set. Manager.mu guards the mutable fields.
type pool struct {
	key  budget.Key
	repo config.Repo
	tier config.Tier
	set  ScaleSet
	log  *slog.Logger
	name string // for alerts

	assigned      int
	busy          int             // runners that run a job, on any host
	opened        bool            // a session was opened since the last look at the containers
	elsewhere     int             // assigned jobs that run on another host
	mine          map[string]bool // runners of this host seen at the last look
	conflictSince time.Time       // since when another session keeps this one from opening
	waitingSince  time.Time
	retryAt       time.Time
	finished      map[string]time.Time // runners that are gone but whose completion is not reported, until when to count them
	completed     map[string]bool      // reported completions whose container still exists
	capacity      int
	noJob         int           // consecutive runners that ran no job
	connected     bool          // whether the session works
	changed       chan struct{} // closed when capacity changes
}

// Manager serves a fixed group of scale sets within shared limits.
type Manager struct {
	limits     budget.Limits
	containers Containers
	alerts     Alerts
	private    func(context.Context, config.Repo) bool
	socketPath string
	socketGID  string
	memory     int64
	cpus       int
	lifetime   time.Duration
	blockLAN   bool
	wake       chan struct{}
	metrics    *metrics
	role       config.Role
	handover   Handover
	canary     *pool // tells the standby whether the primary works
	// statusFile receives a Status after each look at the containers, if set.
	statusFile string

	mu      sync.Mutex
	waiting bool // a standby whose primary works
	status  Status
	pools   map[budget.Key]*pool
	// exited holds containers already handled, in case removing one fails.
	exited map[string]bool
	// running holds the runners seen at the last look, and peaks the most
	// memory that each of them used, by name.
	running []runner.Container
	peaks   map[string]int64
}

// NewManager creates a manager. The sets must cover every tier of every
// repository in cfg.
func NewManager(cfg config.Config, c Containers, sets map[budget.Key]ScaleSet, private func(context.Context, config.Repo) bool, socketGID string, a Alerts) *Manager {
	m := &Manager{
		limits:     budget.Limits{Total: cfg.MaxTotal, Tier: map[string]int{}},
		containers: c, private: private, alerts: a,
		socketPath: cfg.HostSocketPath, socketGID: socketGID,
		memory: cfg.MemoryBytes, cpus: cfg.CPUs, lifetime: cfg.MaxLifetime,
		blockLAN: cfg.BlockLAN,
		wake:     make(chan struct{}, 1),
		pools:    map[budget.Key]*pool{}, exited: map[string]bool{},
	}
	for name, tier := range cfg.Tiers {
		m.limits.Tier[name] = tier.Max
	}
	for _, repo := range cfg.Repos {
		for _, tier := range repo.Tiers {
			key := budget.Key{Repo: repo.FullName(), Tier: tier}
			m.pools[key] = &pool{
				key: key, repo: repo, tier: cfg.Tiers[tier], set: sets[key],
				log:      slog.With("repo", key.Repo, "tier", tier),
				name:     key.Repo + " (" + tier + ")",
				finished: map[string]time.Time{}, completed: map[string]bool{},
				changed: make(chan struct{}), mine: map[string]bool{},
			}
		}
	}
	m.metrics, m.peaks = newMetrics(m.pools), map[string]int64{}
	return m
}

// WriteStatusTo makes the manager keep a Status in the file, for the status
// command.
func (m *Manager) WriteStatusTo(path string) { m.statusFile = path }

// Run serves jobs until ctx is canceled. Runners keep running after it
// returns, and the next process adopts them.
func (m *Manager) Run(ctx context.Context) {
	var wg sync.WaitGroup
	if m.role == config.Standby {
		wg.Go(func() { m.standby(ctx) })
	} else {
		for _, p := range m.pools {
			wg.Go(func() { m.serve(ctx, p) })
		}
	}
	wg.Go(func() { m.sampleMemory(ctx) })
	if m.role == config.Primary {
		wg.Go(func() { m.requestHandover(ctx) })
	}
	tick := time.NewTicker(reconcileEvery)
	defer tick.Stop()
	for ctx.Err() == nil {
		m.reconcile(ctx)
		select {
		case <-ctx.Done():
		case <-tick.C:
		case <-m.wake:
		}
	}
	wg.Wait()
}

// record stores what GitHub reported and wakes the reconcile loop. A session
// that was just opened has no message yet.
func (m *Manager) record(p *pool, stats *scaleset.RunnerScaleSetStatistic, msg *scaleset.RunnerScaleSetMessage) {
	m.mu.Lock()
	if stats != nil {
		p.assigned, p.busy = stats.TotalAssignedJobs, stats.TotalBusyRunners
	}
	if msg == nil {
		p.opened = true
	} else {
		for _, j := range msg.JobStartedMessages {
			p.log.Info("job started", "job", j.JobDisplayName, "runner", j.RunnerName, "run", j.WorkflowRunID,
				"queued", j.QueueTime, "assigned", j.ScaleSetAssignTime, "runner_assigned", j.RunnerAssignTime)
			m.metrics.jobStarted(p.key, j)
		}
		for _, j := range msg.JobCompletedMessages {
			p.log.Info("job completed", "job", j.JobDisplayName, "runner", j.RunnerName, "run", j.WorkflowRunID, "result", j.Result)
			m.metrics.jobCompleted(p.key, j)
			if j.RunnerName == "" {
				continue // The assignment ended before a runner took the job.
			}
			_, finished := p.finished[j.RunnerName]
			if !finished && !p.mine[j.RunnerName] {
				p.elsewhere = max(0, p.elsewhere-1)
			}
			if _, ok := p.finished[j.RunnerName]; ok {
				delete(p.finished, j.RunnerName)
			} else {
				p.completed[j.RunnerName] = true
			}
		}
	}
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// offer returns the capacity to report and a channel that closes when it
// changes.
func (m *Manager) offer(p *pool) (int, <-chan struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return p.capacity, p.changed
}

// reconcile is the only code that starts and removes containers.
func (m *Manager) reconcile(ctx context.Context) {
	listCtx, cancel := context.WithTimeout(ctx, startTimeout)
	containers, err := m.containers.List(listCtx)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("cannot list containers", "err", err)
			m.alerts.Raise(noEngine, "host", noEngineAfter)
		}
		return
	}

	m.alerts.Clear(noEngine, "host")
	m.alerts.Alive()

	starts, remove := m.plan(containers, time.Now())
	if m.statusFile != "" {
		m.mu.Lock()
		s := m.status
		m.mu.Unlock()
		if err := WriteStatus(m.statusFile, s); err != nil {
			slog.Warn("cannot write status", "err", err)
		}
	}
	var wg sync.WaitGroup
	for _, c := range remove {
		wg.Go(func() { m.remove(ctx, c) })
	}
	for _, p := range starts {
		wg.Go(func() { m.start(ctx, p) })
	}
	wg.Wait()
}

// plan updates the pools from the real containers, publishes new capacities,
// and returns the work to do.
func (m *Manager) plan(containers []runner.Container, now time.Time) (starts []*pool, remove []runner.Container) {
	m.mu.Lock()
	defer m.mu.Unlock()

	occupied, served := map[budget.Key]int{}, map[budget.Key]int{}
	present := map[string]bool{}
	for _, p := range m.pools {
		clear(p.mine)
	}
	var running []runner.Container
	for _, c := range containers {
		present[c.Name] = true
		key := budget.Key{Repo: c.Repo, Tier: c.Tier}
		p := m.pools[key] // nil if the repository has left the configuration
		if p != nil {
			p.mine[c.Name] = true
		}
		switch c.State {
		case runner.Running:
			running = append(running, c)
		case runner.Exited:
			m.recordPeak(p, c)
		}
		switch {
		case c.State == runner.Exited:
			remove = append(remove, c)
			if p != nil && !m.exited[c.Name] && !p.completed[c.Name] {
				p.finished[c.Name] = now.Add(completionGrace)
			}
			m.exited[c.Name] = true
		case c.State == runner.Created && now.Sub(c.Created) > createdGrace:
			remove = append(remove, c)
		case c.State == runner.Running && m.lifetime > 0 && now.Sub(c.Created) > m.lifetime:
			remove = append(remove, c)
			occupied[key]++ // Until it is really gone.
			if p != nil && !m.exited[c.Name] && !p.completed[c.Name] {
				p.finished[c.Name] = now.Add(lostGrace)
			}
			m.exited[c.Name] = true
		default:
			occupied[key]++
			if p != nil && !p.completed[c.Name] {
				served[key]++
			}
		}
	}
	m.running = running
	for name := range m.peaks {
		if !present[name] {
			delete(m.peaks, name)
		}
	}
	for name := range m.exited {
		if !present[name] {
			delete(m.exited, name)
		}
	}

	var states []budget.Pool
	for key, p := range m.pools {
		for name := range p.completed {
			if !present[name] {
				delete(p.completed, name)
			}
		}
		for name, until := range p.finished {
			if now.After(until) {
				delete(p.finished, name)
			}
		}
		s := budget.Pool{Key: key, Assigned: p.assigned, Occupied: occupied[key], Served: served[key] + len(p.finished)}
		s.Served += p.runElsewhere(s)
		if s.Assigned <= s.Served {
			p.waitingSince = time.Time{}
			m.alerts.Clear(noSlot, p.name)
			m.alerts.Clear(cannotStart, p.name)
		} else {
			if p.waitingSince.IsZero() {
				p.waitingSince = now
			}
			m.alerts.Raise(noSlot, p.name, noSlotAfter)
		}
		s.WaitingSince = p.waitingSince
		if now.Before(p.retryAt) {
			s.Served = max(s.Served, s.Assigned) // Do not hold a slot it cannot use.
		}
		states = append(states, s)
	}
	for key, n := range occupied {
		if m.pools[key] == nil {
			states = append(states, budget.Pool{Key: key, Assigned: n, Occupied: n, Served: n})
		}
	}

	connected := map[budget.Key]bool{}
	for key, p := range m.pools {
		connected[key] = p.connected
	}
	m.status = status(m.limits, states, connected, now)
	m.status.Role, m.status.Waiting = m.role, m.waiting

	keys, capacity := budget.Allocate(m.limits, states)
	for _, key := range keys {
		starts = append(starts, m.pools[key])
	}
	for key, p := range m.pools {
		c := capacity[key]
		if now.Before(p.retryAt) {
			c = p.assigned
		}
		if c != p.capacity {
			p.capacity = c
			close(p.changed)
			p.changed = make(chan struct{})
		}
	}
	return starts, remove
}

func (m *Manager) remove(ctx context.Context, c runner.Container) {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	log := slog.With("repo", c.Repo, "tier", c.Tier, "runner", c.Name)
	switch c.State {
	case runner.Exited:
		code, tail, err := m.containers.Result(ctx, c.ID, logLines)
		// The runner exits with code 0 even if it could not register, so also
		// report a runner that never ran a job.
		ranJob := strings.Contains(tail, "Running job:")
		if err == nil {
			m.countRun(c, ranJob)
		}
		if err != nil || code != 0 || !ranJob {
			log.Warn("runner failed", "exit_code", code, "log", tail, "err", err)
		} else {
			log.Info("runner finished")
		}
	case runner.Running:
		log.Warn("stopping a runner that exceeded its lifetime", "lifetime", m.lifetime.String())
		m.alerts.Note("⏱️ Stopped a runner of " + c.Repo + " (" + c.Tier + ") after " + m.lifetime.String())
	default:
		log.Warn("removing a container that never started")
	}
	if err := m.containers.Remove(ctx, c); err != nil {
		log.Error("cannot remove container", "err", err)
	}
}

// countRun watches for runners that keep exiting without a job, such as when
// they cannot register. A single one is normal: its job may have been canceled.
func (m *Manager) countRun(c runner.Container, ranJob bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.pools[budget.Key{Repo: c.Repo, Tier: c.Tier}]
	switch {
	case p == nil:
	case ranJob:
		p.noJob = 0
		m.alerts.Clear(noJob, p.name)
	default:
		p.noJob++
		if p.noJob >= noJobCount {
			m.alerts.Raise(noJob, p.name, 0)
		}
	}
}

func (m *Manager) start(ctx context.Context, p *pool) {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	s := runner.Spec{
		Name: runnerName(p.repo.Name), Image: p.tier.Image,
		Repo: p.key.Repo, Tier: p.key.Tier,
		Private: m.private(ctx, p.repo), MemoryBytes: m.memory, CPUs: m.cpus, BlockLAN: m.blockLAN,
	}
	workFolder := "_work"
	if p.tier.UseSocket {
		workFolder = runner.WorkRoot + "/" + s.Name
		s.SocketPath, s.SocketGID, s.WorkDir = m.socketPath, m.socketGID, workFolder
	}
	m.mu.Lock()
	p.mine[s.Name] = true
	m.mu.Unlock()
	jit, err := p.set.JITConfig(ctx, s.Name, workFolder)
	if err == nil {
		s.JITConfig = jit
		err = m.containers.Start(ctx, s)
	}
	if err != nil {
		p.log.Error("cannot start runner", "runner", s.Name, "err", err)
		m.alerts.Raise(cannotStart, p.name, cannotAfter)
		m.mu.Lock()
		p.retryAt = time.Now().Add(startRetry)
		m.mu.Unlock()
		return
	}
	m.alerts.Clear(cannotStart, p.name)
	p.log.Info("runner started", "runner", s.Name)
}

// runnerName returns a unique name within GitHub's limit of 64 characters.
func runnerName(repo string) string {
	return "shared-runner-" + repo[:min(len(repo), 40)] + "-" + uuid.NewString()[:8]
}

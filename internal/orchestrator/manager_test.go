package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/actions/scaleset"
	"github.com/google/uuid"
	"github.com/maksimyugai/github-runners/internal/budget"
	"github.com/maksimyugai/github-runners/internal/config"
	"github.com/maksimyugai/github-runners/internal/runner"
)

type fakeEngine struct {
	mu         sync.Mutex
	containers map[string]runner.Container // by name
	started    []runner.Spec
	results    []string
	failRepo   string
	listErr    error
	tail       string
	memory     int64 // of every runner, or 0 for an error

	problems  map[string]time.Time
	announced map[string]bool
	notes     []string
	alive     time.Time
}

func (f *fakeEngine) Start(_ context.Context, s runner.Spec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s.Repo == f.failRepo {
		return errors.New("engine refused")
	}
	f.started = append(f.started, s)
	f.containers[s.Name] = runner.Container{ID: s.Name, Name: s.Name, Repo: s.Repo, Tier: s.Tier, Created: time.Now()}
	return nil
}

func (f *fakeEngine) List(context.Context) ([]runner.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []runner.Container
	for _, c := range f.containers {
		out = append(out, c)
	}
	return out, nil
}

func (f *fakeEngine) Remove(_ context.Context, c runner.Container) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.containers, c.Name)
	return nil
}

func (f *fakeEngine) Result(_ context.Context, id string, _ int) (int, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.results = append(f.results, id)
	return 0, f.tail, nil
}

func (f *fakeEngine) Memory(_ context.Context, id string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.memory == 0 {
		return 0, errors.New("no stats")
	}
	return f.memory, nil
}

func (f *fakeEngine) use(bytes int64) { f.mu.Lock(); defer f.mu.Unlock(); f.memory = bytes }

func (f *fakeEngine) exit(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.containers[name]
	c.State = runner.Exited
	f.containers[name] = c
}

func (f *fakeEngine) starts() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.started) }

func (f *fakeEngine) spec(i int) runner.Spec { f.mu.Lock(); defer f.mu.Unlock(); return f.started[i] }

func (f *fakeEngine) name(i int) string { return f.spec(i).Name }

func (f *fakeEngine) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.containers) }

// The fake engine also records alerts: the problems that exist now, and every
// one that lasted long enough to be announced.
func (f *fakeEngine) Raise(kind, _ string, after time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.problems == nil {
		f.problems, f.announced = map[string]time.Time{}, map[string]bool{}
	}
	if _, ok := f.problems[kind]; !ok {
		f.problems[kind] = time.Now()
	}
	if time.Since(f.problems[kind]) >= after {
		f.announced[kind] = true
	}
}

func (f *fakeEngine) Clear(kind, _ string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.problems, kind)
}

func (f *fakeEngine) Note(text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notes = append(f.notes, text)
}

func (f *fakeEngine) Alive() { f.mu.Lock(); defer f.mu.Unlock(); f.alive = time.Now() }

// alerted returns whether a problem exists and whether it was ever announced.
func (f *fakeEngine) alerted(kind string) (now, ever bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, now = f.problems[kind]
	return now, f.announced[kind]
}

type poll struct{ last, capacity int }

// fakeSet is a scale set and its session.
type fakeSet struct {
	mu sync.Mutex
	setStats
	initial  int
	openErrs []error
	messages chan *scaleset.RunnerScaleSetMessage
}

type setStats struct {
	opens    int
	polls    []poll
	acked    []int
	acquired []int64
	closed   int
}

func (f *fakeSet) stats() setStats { f.mu.Lock(); defer f.mu.Unlock(); return f.setStats }

func newFakeSet(assigned int) *fakeSet {
	return &fakeSet{initial: assigned, messages: make(chan *scaleset.RunnerScaleSetMessage, 10)}
}

func (f *fakeSet) Open(context.Context) (Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opens++
	if len(f.openErrs) > 0 {
		err := f.openErrs[0]
		f.openErrs = f.openErrs[1:]
		return nil, err
	}
	return f, nil
}

func (f *fakeSet) JITConfig(_ context.Context, name, _ string) (string, error) {
	return "jit-" + name, nil
}

func (f *fakeSet) Session() scaleset.RunnerScaleSetSession {
	return scaleset.RunnerScaleSetSession{SessionID: uuid.New(), Statistics: &scaleset.RunnerScaleSetStatistic{TotalAssignedJobs: f.initial}}
}

func (f *fakeSet) GetMessage(ctx context.Context, last, capacity int) (*scaleset.RunnerScaleSetMessage, error) {
	f.mu.Lock()
	f.polls = append(f.polls, poll{last, capacity})
	f.mu.Unlock()
	select {
	case m := <-f.messages:
		if m.MessageID == 0 {
			return nil, errors.New("poll failed")
		}
		return m, nil
	case <-time.After(50 * time.Second):
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (f *fakeSet) DeleteMessage(_ context.Context, id int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acked = append(f.acked, id)
	return nil
}

func (f *fakeSet) AcquireJobs(_ context.Context, ids []int64) ([]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acquired = append(f.acquired, ids...)
	return ids, nil
}

func (f *fakeSet) Close(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed++
	return nil
}

func (f *fakeSet) lastPoll() poll {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.polls) == 0 {
		return poll{-1, -1}
	}
	return f.polls[len(f.polls)-1]
}

func message(id, assigned int, completed ...string) *scaleset.RunnerScaleSetMessage {
	m := &scaleset.RunnerScaleSetMessage{MessageID: id, Statistics: &scaleset.RunnerScaleSetStatistic{TotalAssignedJobs: assigned}}
	for _, name := range completed {
		m.JobCompletedMessages = append(m.JobCompletedMessages, &scaleset.JobCompleted{RunnerName: name, Result: "succeeded"})
	}
	return m
}

// start runs a manager with one general pool per set, named o/a, o/b, and so on.
func start(t *testing.T, engine *fakeEngine, limit int, sets ...*fakeSet) (stop func()) {
	t.Helper()
	return startWith(t, config.Config{}, engine, limit, "", sets...)
}

func startWith(t *testing.T, cfg config.Config, engine *fakeEngine, limit int, statusFile string, sets ...*fakeSet) (stop func()) {
	t.Helper()
	if engine.containers == nil {
		engine.containers = map[string]runner.Container{}
	}
	cfg.Tiers = map[string]config.Tier{"general": {Name: "general", Image: "base:1", Max: limit}}
	cfg.MaxTotal = 12
	byKey := map[budget.Key]ScaleSet{}
	for i, s := range sets {
		r := config.Repo{Owner: "o", Name: string(rune('a' + i)), Tiers: []string{"general"}}
		cfg.Repos = append(cfg.Repos, r)
		byKey[budget.Key{Repo: r.FullName(), Tier: "general"}] = s
	}
	m := NewManager(cfg, engine, byKey, func(context.Context, config.Repo) bool { return true }, "", engine)
	m.WriteStatusTo(statusFile)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()
	return func() { cancel(); <-done }
}

func after(d time.Duration) { time.Sleep(d); synctest.Wait() }

func TestStartsAssignedJobs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, s := &fakeEngine{}, newFakeSet(0)
		defer start(t, e, 7, s)()
		after(time.Second)
		s.messages <- message(1, 2)
		after(time.Second)
		if e.starts() != 2 {
			t.Fatalf("starts = %d, want 2", e.starts())
		}
		got := e.spec(0)
		if !strings.HasPrefix(got.Name, "shared-runner-a-") || got.Image != "base:1" || got.JITConfig != "jit-"+got.Name || !got.Private || got.SocketPath != "" {
			t.Errorf("spec = %+v", got)
		}
		after(time.Minute)
		if e.starts() != 2 {
			t.Errorf("starts = %d after a minute, want 2", e.starts())
		}
	})
}

func TestAdoptsRunningContainersAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &fakeEngine{containers: map[string]runner.Container{"old": {ID: "old", Name: "old", Repo: "o/a", Tier: "general"}}}
		s := newFakeSet(2) // One job runs in "old"; one was queued during the restart.
		defer start(t, e, 7, s)()
		after(5 * time.Second)
		if e.starts() != 1 {
			t.Errorf("starts = %d, want 1", e.starts())
		}
	})
}

func TestNoSpareRunnerBeforeCompletionArrives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, s := &fakeEngine{}, newFakeSet(1)
		defer start(t, e, 7, s)()
		after(time.Second)
		e.exit(e.name(0))
		after(50 * time.Second)
		if e.starts() != 1 {
			t.Fatalf("starts = %d before the grace period ends, want 1", e.starts())
		}
		if e.count() != 0 {
			t.Error("the finished container was not removed")
		}
		after(20 * time.Second)
		if e.starts() != 2 {
			t.Errorf("starts = %d after the grace period, want 2", e.starts())
		}
	})
}

func TestNextJobStartsWhenCompletionArrivesFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, s := &fakeEngine{}, newFakeSet(1)
		defer start(t, e, 1, s)()
		after(time.Second)
		first := e.name(0)
		// The first job is done and a second is assigned, but the first
		// container is still shutting down and holds the only slot.
		s.messages <- message(1, 1, first)
		after(10 * time.Second)
		if e.starts() != 1 {
			t.Fatalf("starts = %d, exceeding the limit of one container", e.starts())
		}
		e.exit(first)
		after(3 * time.Second)
		if e.starts() != 2 {
			t.Errorf("starts = %d after the slot was freed, want 2", e.starts())
		}
	})
}

func TestNextJobStartsWhenExitIsSeenFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, s := &fakeEngine{}, newFakeSet(1)
		defer start(t, e, 1, s)()
		after(time.Second)
		first := e.name(0)
		e.exit(first)
		after(3 * time.Second)
		s.messages <- message(1, 1, first)
		after(time.Second)
		if e.starts() != 2 {
			t.Errorf("starts = %d, want 2", e.starts())
		}
	})
}

func TestStartFailureDoesNotAffectOtherPools(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &fakeEngine{failRepo: "o/a"}
		a, b := newFakeSet(1), newFakeSet(0)
		defer start(t, e, 1, a, b)()
		after(time.Second)
		b.messages <- message(1, 1)
		after(3 * time.Second)
		if e.starts() != 1 || e.spec(0).Repo != "o/b" {
			t.Fatalf("starts = %d, want one runner for o/b", e.starts())
		}
	})
}

func TestFailedStartIsRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &fakeEngine{failRepo: "o/a"}
		defer start(t, e, 1, newFakeSet(1))()
		after(time.Second)
		e.mu.Lock()
		e.failRepo = ""
		e.mu.Unlock()
		after(5 * time.Second)
		if e.starts() != 0 {
			t.Error("retried without a delay")
		}
		after(10 * time.Second)
		if e.starts() != 1 {
			t.Errorf("starts = %d, want 1", e.starts())
		}
	})
}

func TestStuckCreatedContainerIsRemoved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &fakeEngine{containers: map[string]runner.Container{"stuck": {ID: "stuck", Name: "stuck", Repo: "o/a", Tier: "general", State: runner.Created, Created: time.Now()}}}
		defer start(t, e, 1, newFakeSet(0))()
		after(30 * time.Second)
		if e.count() != 1 {
			t.Error("removed a container that may still start")
		}
		after(40 * time.Second)
		if e.count() != 0 {
			t.Error("stuck container was not removed")
		}
	})
}

func TestRunnerIsStoppedAfterItsLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, s := &fakeEngine{}, newFakeSet(1)
		defer startWith(t, config.Config{MaxLifetime: time.Hour, MemoryBytes: 1 << 30, CPUs: 2, BlockLAN: true}, e, 1, "", s)()
		after(59 * time.Minute)
		if e.count() != 1 {
			t.Fatal("stopped before the limit")
		}
		if got := e.spec(0); got.MemoryBytes != 1<<30 || got.CPUs != 2 || !got.BlockLAN {
			t.Errorf("limits not passed on: %+v", got)
		}
		after(2 * time.Minute)
		if e.count() != 0 {
			t.Fatal("still running after the limit")
		}
		if len(e.notes) != 1 || !strings.Contains(e.notes[0], "o/a (general)") {
			t.Errorf("notes = %q", e.notes)
		}
		// GitHub still counts the job, but no runner can continue it.
		after(10 * time.Minute)
		if e.starts() != 1 {
			t.Errorf("starts = %d, want no runner for the lost job", e.starts())
		}
		// Once GitHub reports it, the next job gets the slot at once.
		s.messages <- message(1, 1, e.name(0))
		after(3 * time.Second)
		if e.starts() != 2 {
			t.Errorf("starts = %d after completion, want 2", e.starts())
		}
	})
}

func TestNoLifetimeLimitByDefault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &fakeEngine{}
		defer start(t, e, 1, newFakeSet(1))()
		after(48 * time.Hour)
		if e.count() != 1 || e.starts() != 1 {
			t.Errorf("containers, starts = %d, %d, want 1, 1", e.count(), e.starts())
		}
	})
}

func TestShutdownLeavesContainersRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, s := &fakeEngine{}, newFakeSet(2)
		stop := start(t, e, 7, s)
		after(time.Second)
		stop()
		if e.count() != 2 {
			t.Errorf("containers = %d, want 2", e.count())
		}
		if s.stats().closed != 1 {
			t.Errorf("session closed %d times, want 1", s.stats().closed)
		}
	})
}

func TestLimitHoldsDuringBurst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &fakeEngine{}
		var sets []*fakeSet
		for range 4 {
			sets = append(sets, newFakeSet(3))
		}
		defer start(t, e, 5, sets...)()
		for i := 1; i < 40; i++ {
			after(2 * time.Second)
			running := 0
			all, _ := e.List(t.Context())
			for _, c := range all {
				if c.State != runner.Exited {
					running++
				}
			}
			if running > 5 {
				t.Fatalf("%d containers run with a limit of 5", running)
			}
		}
		if e.starts() != 5 {
			t.Errorf("starts = %d, want 5", e.starts())
		}
	})
}

func TestRunnerNameFitsGitHubLimit(t *testing.T) {
	name := runnerName(strings.Repeat("x", 100))
	if len(name) > 64 {
		t.Errorf("%d characters: %s", len(name), name)
	}
	if fmt.Sprint(runnerName("a")) == runnerName("a") {
		t.Error("names must be unique")
	}
}

func TestAlertWhenSessionStaysBroken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, s := &fakeEngine{}, newFakeSet(0)
		for range 12 { // About eight minutes of retries.
			s.openErrs = append(s.openErrs, errors.New("refused"))
		}
		defer start(t, e, 1, s)()
		after(4 * time.Minute)
		if now, ever := e.alerted(noSession); !now || ever {
			t.Errorf("after 4 minutes: exists, announced = %v, %v, want true, false", now, ever)
		}
		after(16 * time.Minute)
		if now, ever := e.alerted(noSession); now || !ever {
			t.Errorf("after recovery: exists, announced = %v, %v, want false, true", now, ever)
		}
	})
}

func TestAlertWhenRunnersCannotStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &fakeEngine{failRepo: "o/a"}
		defer start(t, e, 1, newFakeSet(1))()
		after(3 * time.Minute)
		if _, ever := e.alerted(cannotStart); !ever {
			t.Error("not announced")
		}
		e.mu.Lock()
		e.failRepo = ""
		e.mu.Unlock()
		after(time.Minute)
		if now, _ := e.alerted(cannotStart); now {
			t.Error("not cleared after a successful start")
		}
	})
}

func TestAlertWhenJobWaitsForSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &fakeEngine{}
		s := newFakeSet(2)
		defer start(t, e, 1, s)()
		after(14 * time.Minute)
		if _, ever := e.alerted(noSlot); ever {
			t.Error("announced too early")
		}
		after(2 * time.Minute)
		if _, ever := e.alerted(noSlot); !ever {
			t.Error("not announced")
		}
		first := e.name(0)
		s.messages <- message(1, 1, first)
		e.exit(first)
		after(10 * time.Second)
		if now, _ := e.alerted(noSlot); now {
			t.Error("not cleared after the job got its slot")
		}
	})
}

func TestAlertWhenRunnersRunNoJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &fakeEngine{tail: "cannot register"}
		defer start(t, e, 1, newFakeSet(1))()
		after(time.Second)
		for i := range 3 {
			if _, ever := e.alerted(noJob); ever {
				t.Errorf("announced after %d runners", i)
			}
			e.exit(e.name(i))
			after(2 * time.Minute)
		}
		if _, ever := e.alerted(noJob); !ever {
			t.Error("not announced after three runners")
		}
		e.mu.Lock()
		e.tail = "Running job: x"
		e.mu.Unlock()
		e.exit(e.name(3))
		after(5 * time.Second)
		if now, _ := e.alerted(noJob); now {
			t.Error("not cleared after a job ran")
		}
	})
}

func TestAlertWhenEngineFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &fakeEngine{listErr: errors.New("no socket")}
		defer start(t, e, 1, newFakeSet(0))()
		after(2 * time.Minute)
		if _, ever := e.alerted(noEngine); !ever || !e.alive.IsZero() {
			t.Errorf("announced = %v, alive = %v", ever, e.alive)
		}
		e.mu.Lock()
		e.listErr = nil
		e.mu.Unlock()
		after(5 * time.Second)
		if now, _ := e.alerted(noEngine); now || e.alive.IsZero() {
			t.Errorf("after recovery: exists = %v, alive = %v", now, e.alive)
		}
	})
}

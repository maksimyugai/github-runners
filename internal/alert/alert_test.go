package alert

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type outbox struct {
	mu   sync.Mutex
	sent []string
	err  error
	hook func()
}

func (o *outbox) send(_ context.Context, text string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.hook != nil {
		o.hook()
	}
	if o.err != nil {
		return o.err
	}
	o.sent = append(o.sent, text)
	return nil
}

func (o *outbox) fail(err error) { o.mu.Lock(); defer o.mu.Unlock(); o.err = err }

func run(t *testing.T, f func(t *testing.T, a *Alerts, o *outbox)) {
	synctest.Test(t, func(t *testing.T) {
		o := &outbox{}
		a := New(o.send, "")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go a.Run(ctx)
		f(t, a, o)
	})
}

func after(d time.Duration) { time.Sleep(d); synctest.Wait() }

func (o *outbox) want(t *testing.T, want ...string) {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	if strings.Join(o.sent, "|") != strings.Join(want, "|") {
		t.Errorf("sent %q, want %q", o.sent, want)
	}
}

func TestLastingProblemIsAnnouncedOnceAndResolved(t *testing.T) {
	run(t, func(t *testing.T, a *Alerts, o *outbox) {
		for range 60 {
			a.Raise("Broken", "x", 5*time.Minute)
			after(4 * time.Second)
		}
		o.want(t)
		for range 1000 {
			a.Raise("Broken", "x", 5*time.Minute)
			after(4 * time.Second)
		}
		o.want(t, "⚠️ Broken: x")
		a.Clear("Broken", "x")
		a.Clear("Broken", "x")
		after(time.Hour)
		o.want(t, "⚠️ Broken: x", "✅ Resolved: Broken: x")
	})
}

func TestShortProblemIsNotAnnounced(t *testing.T) {
	run(t, func(t *testing.T, a *Alerts, o *outbox) {
		for range 10 {
			a.Raise("Broken", "x", 5*time.Minute)
			after(4 * time.Minute)
			a.Clear("Broken", "x")
		}
		after(time.Hour)
		o.want(t)
	})
}

func TestProblemsAreGrouped(t *testing.T) {
	run(t, func(t *testing.T, a *Alerts, o *outbox) {
		for _, s := range []string{"g", "f", "e", "d", "c", "b", "a"} {
			a.Raise("Broken", s, 0)
		}
		a.Raise("Another", "z", 0)
		a.Note("stopped a runner")
		after(time.Minute)
		o.want(t, "⚠️ Another: z\n⚠️ Broken: a, b, c, d, e and 2 more\nstopped a runner")
	})
}

func TestFailedMessageIsRetried(t *testing.T) {
	run(t, func(t *testing.T, a *Alerts, o *outbox) {
		o.fail(errors.New("offline"))
		a.Raise("Broken", "x", 0)
		a.Raise("Broken", "short", 0)
		a.Note("event")
		after(time.Minute)
		a.Clear("Broken", "short") // Never announced, so it must stay silent.
		o.fail(nil)
		after(10 * time.Minute)
		o.want(t, "⚠️ Broken: x\nevent")
	})
}

func TestProblemThatEndsWhileSending(t *testing.T) {
	run(t, func(t *testing.T, a *Alerts, o *outbox) {
		o.hook = func() { a.Clear("Broken", "x") }
		a.Raise("Broken", "x", 0)
		after(2 * time.Minute)
		o.want(t, "⚠️ Broken: x", "✅ Resolved: Broken: x")
	})
}

func TestAlive(t *testing.T) {
	file := filepath.Join(t.TempDir(), "new", "heartbeat")
	New(nil, file).Alive()
	if info, err := os.Stat(file); err != nil || time.Since(info.ModTime()) > time.Minute {
		t.Errorf("heartbeat: %v, %v", info, err)
	}
}

func TestRunWithoutSender(t *testing.T) {
	New(nil, "").Run(context.Background()) // Must return.
}

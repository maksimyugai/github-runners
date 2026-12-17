// Package alert tells the operator about problems that last. Each problem
// causes one message when it has lasted long enough and one when it is over.
package alert

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	checkEvery = 30 * time.Second
	sendRetry  = 5 * time.Minute
	// maxSubjects limits how many affected subjects a message names.
	maxSubjects = 5
	maxNotes    = 20
)

// Sender delivers a message.
type Sender func(ctx context.Context, text string) error

// id identifies a problem: what is wrong, and with what.
type id struct{ kind, subject string }

type problem struct {
	due   time.Time
	state state
	// over is set when the problem ended while its message was being sent.
	over bool
}

type state int

const (
	waiting state = iota
	sending
	reported
)

// Alerts collects problems and sends them in batches, so that an outage that
// affects every repository causes one message.
type Alerts struct {
	send      Sender
	heartbeat string

	mu       sync.Mutex
	problems map[id]*problem
	resolved []id
	notes    []string
	lastBeat time.Time
	retryAt  time.Time
}

// New returns alerts that send through send, which may be nil to send nothing.
// Alive updates the file named heartbeat.
func New(send Sender, heartbeat string) *Alerts {
	return &Alerts{send: send, heartbeat: heartbeat, problems: map[id]*problem{}}
}

// Raise reports that a problem exists. It is announced if it still exists after
// the given time. Raising it again changes nothing.
func (a *Alerts) Raise(kind, subject string, after time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := id{kind, subject}
	if p := a.problems[key]; p != nil {
		p.over = false
		return
	}
	a.problems[key] = &problem{due: time.Now().Add(after)}
}

// Clear reports that a problem does not exist, or not anymore.
func (a *Alerts) Clear(kind, subject string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := id{kind, subject}
	p := a.problems[key]
	switch {
	case p == nil:
	case p.state == sending:
		p.over = true
	case p.state == reported:
		a.resolved = append(a.resolved, key)
		delete(a.problems, key)
	default:
		delete(a.problems, key)
	}
}

// Note announces a single event.
func (a *Alerts) Note(text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.notes) < maxNotes {
		a.notes = append(a.notes, text)
	}
}

// Alive records that the service works. scripts/check-service.sh reads the
// file's age from outside this process.
func (a *Alerts) Alive() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.lastBeat.IsZero() && time.Since(a.lastBeat) < checkEvery {
		return
	}
	a.lastBeat = time.Now()
	err := os.MkdirAll(filepath.Dir(a.heartbeat), 0o755)
	if err == nil {
		err = os.WriteFile(a.heartbeat, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644)
	}
	if err != nil {
		slog.Warn("cannot write heartbeat", "err", err)
	}
}

// Run sends messages until ctx is canceled.
func (a *Alerts) Run(ctx context.Context) {
	if a.send == nil {
		return
	}
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			a.flush(ctx)
		}
	}
}

func (a *Alerts) flush(ctx context.Context) {
	a.mu.Lock()
	now := time.Now()
	if now.Before(a.retryAt) {
		a.mu.Unlock()
		return
	}
	var due []id
	for key, p := range a.problems {
		if p.state == waiting && !now.Before(p.due) {
			p.state = sending
			due = append(due, key)
		}
	}
	resolved, notes := a.resolved, a.notes
	a.resolved, a.notes = nil, nil
	a.mu.Unlock()

	text := strings.Join(slices.Concat(lines("⚠️ ", due), notes, lines("✅ Resolved: ", resolved)), "\n")
	if text == "" {
		return
	}
	err := a.send(ctx, text)

	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		slog.Error("cannot send alert", "err", err)
		a.retryAt = now.Add(sendRetry)
		a.resolved = append(resolved, a.resolved...)
		a.notes = append(notes, a.notes...)
	}
	for _, key := range due {
		p := a.problems[key]
		switch {
		case err == nil && p.over:
			a.resolved = append(a.resolved, key)
			delete(a.problems, key)
		case err == nil:
			p.state = reported
		case p.over:
			delete(a.problems, key) // Nobody heard of it, so drop it.
		default:
			p.state = waiting
		}
	}
}

// lines returns one line for each kind of problem.
func lines(prefix string, ids []id) []string {
	subjects := map[string][]string{}
	for _, i := range ids {
		subjects[i.kind] = append(subjects[i.kind], i.subject)
	}
	var out []string
	for _, kind := range slices.Sorted(maps.Keys(subjects)) {
		s := subjects[kind]
		slices.Sort(s)
		s = slices.Compact(s)
		list := strings.Join(s[:min(len(s), maxSubjects)], ", ")
		if more := len(s) - maxSubjects; more > 0 {
			list += fmt.Sprintf(" and %d more", more)
		}
		out = append(out, prefix+kind+": "+list)
	}
	return out
}

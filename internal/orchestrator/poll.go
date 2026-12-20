package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/actions/scaleset"
)

const (
	// After a crash GitHub keeps the old session for a minute or so and
	// rejects a new one, so a conflict is expected.
	conflictRetry = 10 * time.Second
	minBackoff    = time.Second
	maxBackoff    = time.Minute
	closeTimeout  = 10 * time.Second
)

// Session receives messages for one scale set.
// *scaleset.MessageSessionClient implements it.
type Session interface {
	GetMessage(ctx context.Context, lastMessageID, maxCapacity int) (*scaleset.RunnerScaleSetMessage, error)
	DeleteMessage(ctx context.Context, messageID int) error
	AcquireJobs(ctx context.Context, requestIDs []int64) ([]int64, error)
	Session() scaleset.RunnerScaleSetSession
	Close(ctx context.Context) error
}

// ScaleSet is one tier of one repository at GitHub.
type ScaleSet interface {
	// Open starts a session, creating the scale set if it does not exist.
	Open(ctx context.Context) (Session, error)
	JITConfig(ctx context.Context, runnerName, workFolder string) (string, error)
}

// serve keeps a session open for one pool until ctx is canceled.
func (m *Manager) serve(ctx context.Context, p *pool) {
	backoff := minBackoff
	for ctx.Err() == nil {
		healthy, err := m.session(ctx, p)
		if ctx.Err() != nil {
			return
		}
		if healthy {
			backoff = minBackoff
		}
		m.alerts.Raise(noSession, p.name, noSessionAfter)
		m.setConnected(p, false)
		wait := backoff
		if errors.Is(err, scaleset.ConflictError) {
			wait = conflictRetry
			m.conflict(p)
			p.log.Warn("another session is still open, waiting for it to expire")
		} else {
			backoff = min(2*backoff, maxBackoff)
			p.log.Error("scale set session failed", "err", err, "retry_in", wait.String())
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

func (m *Manager) setConnected(p *pool, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p.connected = ok
	if ok {
		p.conflictSince = time.Time{}
	}
}

// conflict records that another session serves the pool. Its jobs are not
// this host's to start.
func (m *Manager) conflict(p *pool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p.assigned = 0
	if p.conflictSince.IsZero() {
		p.conflictSince = time.Now()
	}
}

// session opens a session and polls it until an error. It reports whether any
// poll succeeded.
func (m *Manager) session(ctx context.Context, p *pool) (healthy bool, err error) {
	s, err := p.set.Open(ctx)
	if err != nil {
		return false, err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
		defer cancel()
		if err := s.Close(closeCtx); err != nil {
			p.log.Warn("cannot close session", "err", err)
		}
	}()
	p.log.Info("session opened")
	m.setConnected(p, true)
	m.record(p, s.Session().Statistics, nil)

	last := 0
	for {
		msg, err := m.poll(ctx, p, s, last)
		if err != nil {
			return healthy, err
		}
		healthy = true
		m.alerts.Clear(noSession, p.name)
		if msg == nil {
			continue
		}
		if err := m.handle(ctx, p, s, msg); err != nil {
			return healthy, err
		}
		last = msg.MessageID
	}
}

// poll waits for a message. It returns nil without an error if none arrived or
// the capacity changed, in which case the caller polls again. GitHub delivers
// messages until they are acknowledged, so an interrupted poll loses nothing.
func (m *Manager) poll(ctx context.Context, p *pool, s Session, last int) (*scaleset.RunnerScaleSetMessage, error) {
	capacity, changed := m.offer(p)
	pollCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-changed:
			cancel()
		case <-pollCtx.Done():
		}
	}()
	msg, err := s.GetMessage(pollCtx, last, capacity)
	if err != nil && pollCtx.Err() != nil && ctx.Err() == nil {
		return nil, nil
	}
	return msg, err
}

func (m *Manager) handle(ctx context.Context, p *pool, s Session, msg *scaleset.RunnerScaleSetMessage) error {
	if len(msg.JobAvailableMessages) > 0 {
		ids := make([]int64, 0, len(msg.JobAvailableMessages))
		for _, j := range msg.JobAvailableMessages {
			ids = append(ids, j.RunnerRequestID)
		}
		if _, err := s.AcquireJobs(ctx, ids); err != nil {
			return fmt.Errorf("acquire jobs: %w", err)
		}
	}
	m.record(p, msg.Statistics, msg)
	// The message has been handled, so acknowledge it even during shutdown.
	ackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancel()
	if err := s.DeleteMessage(ackCtx, msg.MessageID); err != nil {
		return fmt.Errorf("acknowledge message: %w", err)
	}
	return nil
}

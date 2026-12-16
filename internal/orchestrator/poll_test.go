package orchestrator

import (
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/actions/scaleset"
)

func TestCapacityChangeRepeatsPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &fakeEngine{}
		a, b := newFakeSet(0), newFakeSet(0)
		defer start(t, e, 4, a, b)()
		after(time.Second)
		if got := a.lastPoll(); got != (poll{0, 2}) {
			t.Fatalf("first poll = %+v, want half of the four slots", got)
		}
		a.messages <- message(7, 0)
		after(time.Second)
		b.messages <- message(1, 4)
		after(time.Second)
		if got := a.lastPoll(); got != (poll{7, 0}) {
			t.Errorf("poll after the tier filled up = %+v, want capacity 0 and last message 7", got)
		}
	})
}

func TestMessagesAreAcknowledgedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newFakeSet(0)
		defer start(t, &fakeEngine{}, 4, s)()
		s.messages <- message(1, 1)
		s.messages <- message(2, 2)
		after(5 * time.Second)
		if !slices.Equal(s.stats().acked, []int{1, 2}) {
			t.Errorf("acknowledged = %v", s.stats().acked)
		}
	})
}

func TestAvailableJobsAreAcquired(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newFakeSet(0)
		defer start(t, &fakeEngine{}, 4, s)()
		m := message(1, 0)
		m.JobAvailableMessages = []*scaleset.JobAvailable{{JobMessageBase: scaleset.JobMessageBase{RunnerRequestID: 42}}}
		s.messages <- m
		after(time.Second)
		if !slices.Equal(s.stats().acquired, []int64{42}) {
			t.Errorf("acquired = %v", s.stats().acquired)
		}
	})
}

func TestSessionConflictRetriesEveryTenSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newFakeSet(0)
		conflict := fmt.Errorf("create session: %w", scaleset.ConflictError)
		s.openErrs = []error{conflict, conflict, conflict}
		defer start(t, &fakeEngine{}, 4, s)()
		after(25 * time.Second)
		if s.stats().opens != 3 {
			t.Errorf("opens after 25 seconds = %d, want 3", s.stats().opens)
		}
		after(6 * time.Second)
		if s.stats().opens != 4 || len(s.stats().polls) == 0 {
			t.Errorf("opens = %d, polls = %d; want a working session", s.stats().opens, len(s.stats().polls))
		}
	})
}

func TestPollFailureReopensSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newFakeSet(0)
		defer start(t, &fakeEngine{}, 4, s)()
		after(time.Second)
		s.messages <- message(0, 0) // The fake turns ID 0 into an error.
		after(5 * time.Second)
		if s.stats().opens != 2 || s.stats().closed != 1 {
			t.Errorf("opens = %d, closed = %d, want 2 and 1", s.stats().opens, s.stats().closed)
		}
	})
}

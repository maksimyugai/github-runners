// Package budget divides the host's runner slots between scale sets.
package budget

import (
	"slices"
	"time"
)

// Key identifies a pool: one tier of one "owner/name" repository.
type Key struct{ Repo, Tier string }

// Pool is the current state of one scale set.
type Pool struct {
	Key Key
	// Assigned is the number of jobs GitHub assigned, running ones included.
	Assigned int
	// Occupied is the number of containers holding a slot.
	Occupied int
	// Served is the number of assigned jobs that already have a runner. This
	// includes finished runners whose completion GitHub has not reported yet,
	// and excludes runners that are shutting down after a reported completion.
	Served int
	// WaitingSince is when Assigned first exceeded Served.
	WaitingSince time.Time
}

// Limits caps the number of containers.
type Limits struct {
	Total int
	Tier  map[string]int
}

// Allocate returns the runners to start, in order, and the capacity that each
// pool should report to GitHub.
//
// The pool that has waited longest is served fully before the next. GitHub
// knows nothing about the shared limits, so offering every free slot to every
// pool would let a simultaneous burst assign many more jobs than fit, and
// GitHub withdraws an assignment without a runner after five minutes. Each pool
// is therefore offered only its share of the free slots, but at least one, so
// that no pool has to wait for its turn. Once a job is assigned the next call
// makes a new offer, so a burst still fills the host within seconds.
func Allocate(l Limits, pools []Pool) (start []Key, capacity map[Key]int) {
	total := l.Total
	tier := map[string]int{}
	sharing := map[string]int{}
	for name, limit := range l.Tier {
		tier[name] = limit
	}
	for _, p := range pools {
		total -= p.Occupied
		tier[p.Key.Tier] -= p.Occupied
		sharing[p.Key.Tier]++
	}

	waiting := slices.Clone(pools)
	slices.SortStableFunc(waiting, func(a, b Pool) int { return a.WaitingSince.Compare(b.WaitingSince) })
	for _, p := range waiting {
		for need := p.Assigned - p.Served; need > 0 && total > 0 && tier[p.Key.Tier] > 0; need-- {
			start = append(start, p.Key)
			total--
			tier[p.Key.Tier]--
		}
	}

	capacity = make(map[Key]int, len(pools))
	for _, p := range pools {
		capacity[p.Key] = p.Assigned
		if free := min(total, tier[p.Key.Tier]); free > 0 {
			capacity[p.Key] += max(1, free/sharing[p.Key.Tier])
		}
	}
	return start, capacity
}

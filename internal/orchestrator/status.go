package orchestrator

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/maksimyugai/github-runners/internal/budget"
	"github.com/maksimyugai/github-runners/internal/config"
)

// Status is what the service is doing, for the status command.
type Status struct {
	Updated time.Time `json:"updated"`
	// Role is empty for a single host. Waiting means that this is the standby
	// and the primary runs the jobs.
	Role    config.Role  `json:"role,omitempty"`
	Waiting bool         `json:"waiting,omitempty"`
	Total   Slots        `json:"total"`
	Tiers   []TierStatus `json:"tiers"`
	Pools   []PoolStatus `json:"pools"`
}

// Slots counts runner containers against a limit.
type Slots struct {
	Used  int `json:"used"`
	Limit int `json:"limit"`
}

// TierStatus is the use of one tier.
type TierStatus struct {
	Name string `json:"name"`
	Slots
}

// PoolStatus is the state of one tier of one repository.
type PoolStatus struct {
	Repo      string `json:"repo"`
	Tier      string `json:"tier"`
	Connected bool   `json:"connected"`
	// Runners is the number of its containers, and Waiting the number of
	// assigned jobs that have no runner yet.
	Runners      int       `json:"runners"`
	Waiting      int       `json:"waiting"`
	WaitingSince time.Time `json:"waitingSince,omitzero"`
}

// status builds a Status from the pool states that plan computed.
func status(l budget.Limits, states []budget.Pool, connected map[budget.Key]bool, now time.Time) Status {
	s := Status{Updated: now, Total: Slots{Limit: l.Total}}
	used := map[string]int{}
	for _, p := range states {
		s.Total.Used += p.Occupied
		used[p.Key.Tier] += p.Occupied
		ps := PoolStatus{
			Repo: p.Key.Repo, Tier: p.Key.Tier, Connected: connected[p.Key],
			Runners: p.Occupied, Waiting: max(0, p.Assigned-p.Served),
		}
		if ps.Waiting > 0 {
			ps.WaitingSince = p.WaitingSince
		}
		s.Pools = append(s.Pools, ps)
	}
	for name, limit := range l.Tier {
		s.Tiers = append(s.Tiers, TierStatus{Name: name, Slots: Slots{Used: used[name], Limit: limit}})
	}
	slices.SortFunc(s.Tiers, func(a, b TierStatus) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortFunc(s.Pools, func(a, b PoolStatus) int {
		return cmp.Or(cmp.Compare(a.Repo, b.Repo), cmp.Compare(a.Tier, b.Tier))
	})
	return s
}

// WriteStatus replaces the file atomically, so that a reader never sees half of it.
func WriteStatus(path string, s Status) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".status-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ReadStatus reads a file written by WriteStatus.
func ReadStatus(path string) (Status, error) {
	var s Status
	data, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(data, &s)
}

// stale is when the status is too old to describe the present.
const stale = time.Minute

func (s Status) age(now time.Time) time.Duration {
	return now.Sub(s.Updated).Round(time.Second)
}

// Check reports the same problems as the status table. A waiting standby
// leaves the GitHub sessions to the primary.
func (s Status) Check(now time.Time) error {
	if age := s.age(now); age > stale {
		return fmt.Errorf("status is stale (last updated %s ago)", age)
	}
	if !s.Waiting {
		for _, p := range s.Pools {
			if !p.Connected {
				return fmt.Errorf("%s %s is disconnected from GitHub", p.Repo, p.Tier)
			}
		}
	}
	return nil
}

// PrintStatus writes s as a table. Without all, it leaves out idle repositories.
func PrintStatus(w io.Writer, s Status, now time.Time, all bool) error {
	if age := s.age(now); age > stale {
		fmt.Fprintf(w, "⚠️ Last updated %s ago: the service is stopped, paused, or stuck.\n\n", age)
	}
	switch {
	case s.Waiting:
		fmt.Fprintln(w, "Standby: the primary host runs the jobs.")
	case s.Role == config.Standby:
		fmt.Fprintln(w, "Standby: working, because the primary host is gone.")
	}
	var tiers []string
	for _, t := range s.Tiers {
		tiers = append(tiers, fmt.Sprintf("%s %d/%d", t.Name, t.Used, t.Limit))
	}
	fmt.Fprintf(w, "Runners: %d of %d (%s)\n", s.Total.Used, s.Total.Limit, strings.Join(tiers, ", "))

	var rows []string
	hidden := 0
	for _, p := range s.Pools {
		if !all && (p.Connected || s.Waiting) && p.Runners == 0 && p.Waiting == 0 {
			hidden++
			continue
		}
		waiting := fmt.Sprint(p.Waiting)
		if p.Waiting > 0 && !p.WaitingSince.IsZero() {
			waiting += fmt.Sprintf(" for %s", s.Updated.Sub(p.WaitingSince).Round(time.Second))
		}
		connection := "connected"
		if s.Waiting {
			connection = "standby"
		} else if !p.Connected {
			connection = "NOT CONNECTED"
		}
		rows = append(rows, fmt.Sprintf("%s\t%s\t%d\t%s\t%s\n", p.Repo, p.Tier, p.Runners, waiting, connection))
	}
	if len(rows) > 0 {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "\nREPOSITORY\tTIER\tRUNNING\tWAITING\tGITHUB")
		for _, row := range rows {
			fmt.Fprint(tw, row)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if hidden > 0 {
		_, err := fmt.Fprintf(w, "\n%d idle scale sets not shown, see --all.\n", hidden)
		return err
	}
	return nil
}

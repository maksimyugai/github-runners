package orchestrator

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/maksimyugai/github-runners/internal/budget"
	"github.com/maksimyugai/github-runners/internal/config"
)

var at = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

func TestStatusFromPools(t *testing.T) {
	l := budget.Limits{Total: 12, Tier: map[string]int{"general": 7, "docker": 3}}
	a, b := budget.Key{Repo: "o/b", Tier: "general"}, budget.Key{Repo: "o/a", Tier: "docker"}
	got := status(l, []budget.Pool{
		{Key: a, Assigned: 5, Occupied: 3, Served: 3, WaitingSince: at.Add(-time.Minute)},
		// A finished runner counts as served until GitHub reports it.
		{Key: b, Assigned: 1, Occupied: 0, Served: 2, WaitingSince: at.Add(-time.Hour)},
	}, map[budget.Key]bool{a: true}, at)
	want := Status{
		Updated: at, Total: Slots{Used: 3, Limit: 12},
		Tiers: []TierStatus{{"docker", Slots{0, 3}}, {"general", Slots{3, 7}}},
		Pools: []PoolStatus{
			{Repo: "o/a", Tier: "docker"},
			{Repo: "o/b", Tier: "general", Connected: true, Runners: 3, Waiting: 2, WaitingSince: at.Add(-time.Minute)},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func example() Status {
	return Status{
		Updated: at, Total: Slots{Used: 3, Limit: 12},
		Tiers: []TierStatus{{"deploy", Slots{0, 2}}, {"general", Slots{3, 7}}},
		Pools: []PoolStatus{
			{Repo: "example-org/example-web", Tier: "deploy", Connected: true},
			{Repo: "example-org/example-api", Tier: "general"},
			{Repo: "example-user/example-pdf", Tier: "general", Connected: true, Runners: 3, Waiting: 2, WaitingSince: at.Add(-90 * time.Second)},
		},
	}
}

func TestPrintStatus(t *testing.T) {
	var out strings.Builder
	if err := PrintStatus(&out, example(), at.Add(2*time.Second), false); err != nil {
		t.Fatal(err)
	}
	want := `Runners: 3 of 12 (deploy 0/2, general 3/7)

REPOSITORY                TIER     RUNNING  WAITING      GITHUB
example-org/example-api   general  0        0            NOT CONNECTED
example-user/example-pdf  general  3        2 for 1m30s  connected

1 idle scale sets not shown, see --all.
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}

	out.Reset()
	if err := PrintStatus(&out, example(), at.Add(10*time.Minute), true); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "⚠️ Last updated 10m0s ago") || !strings.Contains(out.String(), "example-org/example-web") || strings.Contains(out.String(), "not shown") {
		t.Errorf("stale, all:\n%s", out.String())
	}
}

func TestStatusFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	for range 2 { // The second write replaces the first.
		if err := WriteStatus(path, example()); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ReadStatus(path)
	if err != nil || !reflect.DeepEqual(got, example()) {
		t.Errorf("got %+v, %v", got, err)
	}
	if matches, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".status-*")); len(matches) != 0 {
		t.Errorf("temporary files left: %v", matches)
	}
}

func TestManagerWritesStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "status.json")
		e := &fakeEngine{}
		s := newFakeSet(2)
		stop := startWith(t, config.Config{}, e, 1, path, s)
		defer stop()
		after(3 * time.Second)
		got, err := ReadStatus(path)
		if err != nil {
			t.Fatal(err)
		}
		if got.Total != (Slots{Used: 1, Limit: 12}) || len(got.Pools) != 1 {
			t.Fatalf("status = %+v", got)
		}
		if p := got.Pools[0]; p.Repo != "o/a" || !p.Connected || p.Runners != 1 || p.Waiting != 1 {
			t.Errorf("pool = %+v", p)
		}
	})
}

// An idle scale set waits about 50 seconds for its first message.
func TestStatusConnectedBeforeFirstMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "status.json")
		stop := startWith(t, config.Config{}, &fakeEngine{}, 1, path, newFakeSet(0))
		defer stop()
		after(3 * time.Second)
		got, err := ReadStatus(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Pools) != 1 || !got.Pools[0].Connected {
			t.Errorf("pools = %+v", got.Pools)
		}
	})
}

func TestPrintStatusAllIdle(t *testing.T) {
	s := example()
	for i := range s.Pools {
		s.Pools[i] = PoolStatus{Repo: s.Pools[i].Repo, Tier: s.Pools[i].Tier, Connected: true}
	}
	s.Total.Used, s.Tiers[1].Used = 0, 0
	var out strings.Builder
	if err := PrintStatus(&out, s, at, false); err != nil {
		t.Fatal(err)
	}
	want := `Runners: 0 of 12 (deploy 0/2, general 0/7)

3 idle scale sets not shown, see --all.
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestPrintStatusStandby(t *testing.T) {
	s := Status{Updated: at, Role: config.Standby, Waiting: true, Pools: []PoolStatus{{Repo: "o/a", Tier: "general"}}}
	var out strings.Builder
	if err := PrintStatus(&out, s, at, false); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "Standby: the primary host runs the jobs.") || strings.Contains(out.String(), "NOT CONNECTED") {
		t.Errorf("waiting standby:\n%s", out.String())
	}

	out.Reset()
	s.Waiting = false
	if err := PrintStatus(&out, s, at, false); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "Standby: working") || !strings.Contains(out.String(), "NOT CONNECTED") {
		t.Errorf("working standby:\n%s", out.String())
	}
}

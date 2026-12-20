package orchestrator

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/maksimyugai/github-runners/internal/budget"
	"github.com/maksimyugai/github-runners/internal/config"
	"github.com/maksimyugai/github-runners/internal/runner"
)

func TestMemoryPeaks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config.Config{
			Tiers: map[string]config.Tier{"general": {Name: "general", Image: "base:1", Max: 2}}, MaxTotal: 2, MemoryBytes: 4 << 30,
			Repos: []config.Repo{{Owner: "o", Name: "a", Tiers: []string{"general"}}},
		}
		e := &fakeEngine{containers: map[string]runner.Container{}, tail: "Running job: x"}
		m := NewManager(cfg, e, map[budget.Key]ScaleSet{{Repo: "o/a", Tier: "general"}: newFakeSet(1)},
			func(context.Context, config.Repo) bool { return true }, "", e)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); m.Run(ctx) }()
		defer func() { cancel(); <-done }()

		for _, mb := range []int64{300, 2500, 100, 0} { // The last one fails.
			e.use(mb << 20)
			after(5 * time.Second)
		}
		scrape := func() string {
			w := httptest.NewRecorder()
			m.MetricsHandler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
			return w.Body.String()
		}
		if body := scrape(); !strings.Contains(body, `github_runners_job_memory_peak_bytes_count{repo="o/a",tier="general"} 0`+"\n") {
			t.Errorf("a running job was counted:\n%s", body)
		}
		e.exit(e.name(0))
		after(10 * time.Second)
		body := scrape()
		for _, want := range []string{
			`github_runners_job_memory_peak_bytes_count{repo="o/a",tier="general"} 1`,
			`github_runners_job_memory_peak_bytes_sum{repo="o/a",tier="general"} 2.62144e+09`,
			`github_runners_job_memory_peak_bytes_bucket{repo="o/a",tier="general",le="2.147483648e+09"} 0`,
			`github_runners_job_memory_peak_bytes_bucket{repo="o/a",tier="general",le="2.68435456e+09"} 1`,
			`github_runners_runner_memory_limit_bytes 4.294967296e+09`,
		} {
			if !strings.Contains(body, want+"\n") {
				t.Errorf("missing %s", want)
			}
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if len(m.peaks) != 0 {
			t.Errorf("peaks of runners that are gone: %v", m.peaks)
		}
	})
}

func TestParseMemInfo(t *testing.T) {
	total, available, err := parseMemInfo(strings.NewReader("MemTotal:       24614612 kB\nMemFree:         8579000 kB\nMemAvailable:   21845984 kB\nHugePages_Total:       0\n"))
	if err != nil || total != 24614612<<10 || available != 21845984<<10 {
		t.Errorf("got %d, %d, %v", total, available, err)
	}
	for _, bad := range []string{"", "MemTotal: 5 kB\n", "MemTotal: many kB\n"} {
		if _, _, err := parseMemInfo(strings.NewReader(bad)); err == nil {
			t.Errorf("no error for %q", bad)
		}
	}
}

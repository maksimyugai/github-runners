package orchestrator

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/actions/scaleset"
	"github.com/maksimyugai/github-runners/internal/budget"
	"github.com/maksimyugai/github-runners/internal/config"
	"github.com/maksimyugai/github-runners/internal/runner"
)

func TestMetrics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := config.Repo{Owner: "o", Name: "a", Tiers: []string{"general"}}
		cfg := config.Config{
			Tiers: map[string]config.Tier{"general": {Name: "general", Image: "base:1", Max: 1}}, MaxTotal: 12,
			Repos: []config.Repo{repo},
		}
		e, s := &fakeEngine{containers: map[string]runner.Container{}}, newFakeSet(3)
		m := NewManager(cfg, e, map[budget.Key]ScaleSet{{Repo: "o/a", Tier: "general"}: s},
			func(context.Context, config.Repo) bool { return true }, "", e)
		scrape := func(path string) (int, string) {
			w := httptest.NewRecorder()
			m.MetricsHandler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			return w.Code, w.Body.String()
		}
		if code, body := scrape("/metrics"); code != 200 || strings.Contains(body, "github_runners_runners{") {
			t.Errorf("before the first look: %d\n%s", code, body)
		}

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); m.Run(ctx) }()
		defer func() { cancel(); <-done }()
		after(time.Second)

		queued := time.Now()
		job := func(result, runner string, wait, run time.Duration) *scaleset.JobCompleted {
			return &scaleset.JobCompleted{Result: result, RunnerName: runner, JobMessageBase: scaleset.JobMessageBase{
				JobDisplayName: "secret job name", WorkflowRunID: 987654,
				RunnerAssignTime: queued.Add(wait), FinishTime: queued.Add(wait + run),
			}}
		}
		started := func(queue, assign, runner time.Time) *scaleset.JobStarted {
			return &scaleset.JobStarted{JobMessageBase: scaleset.JobMessageBase{
				QueueTime: queue, ScaleSetAssignTime: assign, RunnerAssignTime: runner,
			}}
		}
		msg := message(1, 3)
		msg.JobCompletedMessages = []*scaleset.JobCompleted{
			job("succeeded", "x", 8*time.Second, 90*time.Second),
			job("failed", "y", 40*time.Second, 5*time.Second),
			job("canceled", "", 0, 0),
			job("abandoned", "z", 0, -time.Hour),
		}
		msg.JobStartedMessages = []*scaleset.JobStarted{
			started(queued, queued.Add(5*time.Second), queued.Add(8*time.Second)),
			started(time.Time{}, queued, queued.Add(40*time.Second)), // No queue time.
			started(time.Time{}, time.Time{}, queued),                // Nothing to measure from.
			started(queued, queued, time.Time{}),
		}
		s.messages <- msg
		after(3 * time.Second)

		code, body := scrape("/metrics")
		for _, want := range []string{
			`github_runners_runners{repo="o/a",tier="general"} 1`,
			`github_runners_jobs_waiting{repo="o/a",tier="general"} 2`,
			`github_runners_connected{repo="o/a",tier="general"} 1`,
			`github_runners_tier_runners_limit{tier="general"} 1`,
			`github_runners_runners_limit 12`,
			`github_runners_standby 0`,
			`github_runners_jobs_completed_total{repo="o/a",result="succeeded",tier="general"} 1`,
			`github_runners_jobs_completed_total{repo="o/a",result="failed",tier="general"} 1`,
			`github_runners_jobs_completed_total{repo="o/a",result="canceled",tier="general"} 1`,
			`github_runners_jobs_completed_total{repo="o/a",result="other",tier="general"} 1`,
			`github_runners_job_wait_seconds_bucket{repo="o/a",tier="general",le="10"} 1`,
			`github_runners_job_wait_seconds_sum{repo="o/a",tier="general"} 48`,
			`github_runners_job_wait_seconds_count{repo="o/a",tier="general"} 2`,
			`github_runners_job_duration_seconds_sum{repo="o/a",tier="general"} 95`,
			`github_runners_job_duration_seconds_count{repo="o/a",tier="general"} 2`,
		} {
			if !strings.Contains(body, want+"\n") {
				t.Errorf("missing %s", want)
			}
		}
		if code != 200 || strings.Contains(body, "secret") || strings.Contains(body, "987654") {
			t.Errorf("status %d, or job details in:\n%s", code, body)
		}
		if code, _ := scrape("/"); code != 404 {
			t.Errorf("/ = %d, want 404", code)
		}
	})
}

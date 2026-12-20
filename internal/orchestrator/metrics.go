package orchestrator

import (
	"net/http"
	"time"

	"github.com/actions/scaleset"
	"github.com/maksimyugai/github-runners/internal/budget"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Labels are limited to the configured repositories and tiers and to a few
// results. Anything that differs per job would add time series without end.
var poolLabels = []string{"repo", "tier"}

// results are the values of the result label. Anything else becomes "other".
var results = []string{"succeeded", "failed", "canceled", "other"}

// metrics counts finished jobs. The current state comes from the manager when
// Prometheus asks.
type metrics struct {
	completed      *prometheus.CounterVec
	wait, duration *prometheus.HistogramVec
}

func newMetrics(pools map[budget.Key]*pool) *metrics {
	x := &metrics{
		completed: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "github_runners_jobs_completed_total", Help: "Finished jobs.",
		}, append([]string{"result"}, poolLabels...)),
		wait: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "github_runners_job_wait_seconds", Help: "Time from queueing a job, or from its assignment if GitHub does not say, until a runner took it.",
			Buckets: []float64{5, 10, 20, 30, 60, 120, 300, 600, 1800, 3600},
		}, poolLabels),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "github_runners_job_duration_seconds", Help: "Time a job ran on its runner.",
			Buckets: []float64{10, 30, 60, 120, 300, 600, 1200, 1800, 3600, 7200},
		}, poolLabels),
	}
	// Start at zero, so that the first job of a kind shows up as an increase.
	for key := range pools {
		for _, result := range results {
			x.completed.WithLabelValues(result, key.Repo, key.Tier)
		}
		x.wait.WithLabelValues(key.Repo, key.Tier)
		x.duration.WithLabelValues(key.Repo, key.Tier)
	}
	return x
}

// jobStarted records the wait. The message about the completed job comes
// without a usable queue time.
func (x *metrics) jobStarted(key budget.Key, j *scaleset.JobStarted) {
	from := j.QueueTime
	if from.IsZero() {
		from = j.ScaleSetAssignTime
	}
	observe(x.wait.WithLabelValues(key.Repo, key.Tier), from, j.RunnerAssignTime)
}

func (x *metrics) jobCompleted(key budget.Key, j *scaleset.JobCompleted) {
	result := j.Result
	switch result {
	case "succeeded", "failed", "canceled":
	case "succeededWithIssues":
		result = "succeeded"
	default:
		result = "other"
	}
	x.completed.WithLabelValues(result, key.Repo, key.Tier).Inc()
	if j.RunnerName == "" {
		return // It ended before a runner took it.
	}
	observe(x.duration.WithLabelValues(key.Repo, key.Tier), j.RunnerAssignTime, j.FinishTime)
}

// observe ignores times that GitHub left out or that make no sense.
func observe(o prometheus.Observer, from, to time.Time) {
	if !from.IsZero() && !to.Before(from) {
		o.Observe(to.Sub(from).Seconds())
	}
}

var (
	runnersDesc   = prometheus.NewDesc("github_runners_runners", "Runner containers on this host, one per job.", poolLabels, nil)
	waitingDesc   = prometheus.NewDesc("github_runners_jobs_waiting", "Assigned jobs without a runner.", poolLabels, nil)
	connectedDesc = prometheus.NewDesc("github_runners_connected", "Whether the session with GitHub works.", poolLabels, nil)
	tierLimitDesc = prometheus.NewDesc("github_runners_tier_runners_limit", "Most runners of a tier at once.", []string{"tier"}, nil)
	limitDesc     = prometheus.NewDesc("github_runners_runners_limit", "Most runners of all tiers at once.", nil, nil)
	standbyDesc   = prometheus.NewDesc("github_runners_standby", "1 on a standby host while the primary runs the jobs.", nil, nil)
	updatedDesc   = prometheus.NewDesc("github_runners_status_timestamp_seconds", "When the service last looked at its runners.", nil, nil)
)

// stateCollector reports the manager's latest status.
type stateCollector struct{ m *Manager }

func (c stateCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{runnersDesc, waitingDesc, connectedDesc, tierLimitDesc, limitDesc, standbyDesc, updatedDesc} {
		ch <- d
	}
}

func (c stateCollector) Collect(ch chan<- prometheus.Metric) {
	c.m.mu.Lock()
	s := c.m.status // Replaced as a whole, never changed.
	c.m.mu.Unlock()
	if s.Updated.IsZero() {
		return // It has not looked yet.
	}
	gauge := func(d *prometheus.Desc, v float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...)
	}
	for _, p := range s.Pools {
		gauge(runnersDesc, float64(p.Runners), p.Repo, p.Tier)
		gauge(waitingDesc, float64(p.Waiting), p.Repo, p.Tier)
		gauge(connectedDesc, boolValue(p.Connected), p.Repo, p.Tier)
	}
	for _, t := range s.Tiers {
		gauge(tierLimitDesc, float64(t.Limit), t.Name)
	}
	gauge(limitDesc, float64(s.Total.Limit))
	gauge(standbyDesc, boolValue(s.Waiting))
	gauge(updatedDesc, float64(s.Updated.UnixMilli())/1000)
}

func boolValue(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// MetricsHandler serves the manager's metrics for Prometheus.
func (m *Manager) MetricsHandler() http.Handler {
	r := prometheus.NewRegistry()
	r.MustRegister(stateCollector{m}, m.metrics.completed, m.metrics.wait, m.metrics.duration)
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(r, promhttp.HandlerOpts{}))
	return mux
}

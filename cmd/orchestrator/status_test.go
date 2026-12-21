package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/maksimyugai/github-runners/internal/config"
	"github.com/maksimyugai/github-runners/internal/orchestrator"
)

func TestRunStatus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	now := time.Now()
	for _, tc := range []struct {
		name, args   string
		age          time.Duration
		disconnected bool
		role         config.Role
		waiting      bool
		wantErr      bool
		contains     string
	}{
		{name: "ordinary", age: 2 * time.Minute, disconnected: true, contains: "NOT CONNECTED"},
		{name: "all", args: "--all", disconnected: true, contains: "o/idle"},
		{name: "fresh", args: "--check", age: time.Minute, contains: "idle scale sets"},
		{name: "stale", args: "--check", age: 61 * time.Second, wantErr: true, contains: "Last updated"},
		{name: "disconnected", args: "--check", disconnected: true, wantErr: true, contains: "NOT CONNECTED"},
		{name: "standby", args: "--check --all", role: config.Standby, waiting: true, disconnected: true, contains: "o/idle"},
		{name: "stale standby", args: "--all --check", age: 2 * time.Minute, role: config.Standby, waiting: true, wantErr: true, contains: "Last updated"},
		{name: "after failover", args: "--check", role: config.Standby, disconnected: true, wantErr: true, contains: "NOT CONNECTED"},
		{name: "unknown", args: "--check --bad", wantErr: true},
		{name: "duplicate", args: "--all --all", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := orchestrator.Status{Updated: now.Add(-tc.age), Role: tc.role, Waiting: tc.waiting, Pools: []orchestrator.PoolStatus{
				{Repo: "o/idle", Tier: "general", Connected: true},
				{Repo: "o/test", Tier: "docker", Connected: !tc.disconnected},
			}}
			if err := orchestrator.WriteStatus(path, s); err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			err := runStatus(&out, path, strings.Fields(tc.args), now)
			if (err != nil) != tc.wantErr || !strings.Contains(out.String(), tc.contains) {
				t.Fatalf("err = %v, output = %q", err, out.String())
			}
		})
	}
}

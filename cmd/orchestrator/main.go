// Command orchestrator runs GitHub Actions jobs in local containers.
//
// Usage:
//
//	orchestrator                               serve the repositories in GITHUB_REPOS
//	orchestrator delete-scale-sets owner/repo  stop offering runners to a repository
//	orchestrator test-alert                    send a test message
//	orchestrator status [--all] [--check]      show what the service is doing
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/maksimyugai/github-runners/internal/alert"
	"github.com/maksimyugai/github-runners/internal/budget"
	"github.com/maksimyugai/github-runners/internal/config"
	"github.com/maksimyugai/github-runners/internal/github"
	"github.com/maksimyugai/github-runners/internal/orchestrator"
	"github.com/maksimyugai/github-runners/internal/runner"
)

// localSocket is where Compose mounts the host's container engine socket.
const localSocket = "/var/run/docker.sock"

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		slog.Error("cannot run", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	// Before loading the configuration: reading a file needs none.
	if len(args) > 0 && args[0] == "status" {
		return runStatus(os.Stdout, runner.StatusFile, args[1:], time.Now())
	}
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	switch {
	case len(args) == 0:
		return serve(ctx, cfg)
	case len(args) == 2 && args[0] == "delete-scale-sets":
		return deleteScaleSets(ctx, cfg, args[1])
	case len(args) == 1 && args[0] == "test-alert":
		if cfg.TelegramToken == "" {
			return errors.New("TELEGRAM_BOT_TOKEN and TELEGRAM_CHAT_ID are not set")
		}
		return alert.Telegram(cfg.TelegramToken, cfg.TelegramChat)(ctx, "✅ Alerts work")
	default:
		return errors.New("usage: orchestrator [delete-scale-sets owner/repo | test-alert | status [--all] [--check]]")
	}
}

func runStatus(w io.Writer, path string, args []string, now time.Time) error {
	var all, check bool
	for _, arg := range args {
		switch {
		case arg == "--all" && !all:
			all = true
		case arg == "--check" && !check:
			check = true
		default:
			return errors.New("usage: orchestrator status [--all] [--check]")
		}
	}
	s, err := orchestrator.ReadStatus(path)
	if err != nil {
		return fmt.Errorf("no status, is the service running? %w", err)
	}
	if err := orchestrator.PrintStatus(w, s, now, all); err != nil {
		return err
	}
	if check {
		return s.Check(now)
	}
	return nil
}

func serve(ctx context.Context, cfg config.Config) error {
	if len(cfg.Repos) == 0 {
		return errors.New("GITHUB_REPOS is empty")
	}
	visibility, err := github.NewVisibility(cfg.AppID, cfg.PrivateKey)
	if err != nil {
		return err
	}
	engine, err := runner.NewEngine("unix://" + localSocket)
	if err != nil {
		return err
	}

	sets := map[budget.Key]orchestrator.ScaleSet{}
	signal := orchestrator.SignalRepo(cfg)
	var handover orchestrator.Handover
	images := map[string]bool{}
	for _, repo := range cfg.Repos {
		client, err := orchestrator.NewClient(cfg, repo.Owner, repo.Name, repo.InstallationID)
		if err != nil {
			return fmt.Errorf("%s: %w", repo.FullName(), err)
		}
		if repo.FullName() == signal.FullName() {
			handover = orchestrator.NewGitHubHandover(client)
		}
		for _, tier := range repo.Tiers {
			sets[budget.Key{Repo: repo.FullName(), Tier: tier}] = orchestrator.NewGitHubScaleSet(client, tier)
			images[cfg.Tiers[tier].Image] = true
		}
	}
	for image := range images {
		if err := engine.EnsureImage(ctx, image); err != nil {
			return err
		}
	}

	private := func(ctx context.Context, r config.Repo) bool {
		return visibility.Private(ctx, r.Owner, r.Name, r.InstallationID)
	}
	slog.Info("serving", "repositories", len(cfg.Repos), "scale_sets", len(sets), "max_total", cfg.MaxTotal)
	var send alert.Sender
	if cfg.TelegramToken != "" {
		send = alert.Telegram(cfg.TelegramToken, cfg.TelegramChat)
	}
	alerts := alert.New(send, runner.Heartbeat)
	go alerts.Run(ctx)
	manager := orchestrator.NewManager(cfg, engine, sets, private, socketGID(), alerts)
	if cfg.Role != "" {
		slog.Info("sharing the repositories with another host", "role", cfg.Role)
		manager.ShareWith(cfg.Role, signal, handover)
	}
	manager.WriteStatusTo(runner.StatusFile)
	if cfg.MetricsPort != 0 {
		// Jobs matter more than metrics, so a failure only logs.
		server := &http.Server{
			Addr: fmt.Sprintf(":%d", cfg.MetricsPort), Handler: manager.MetricsHandler(),
			ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second,
		}
		go func() {
			if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				slog.Error("cannot serve metrics", "err", err)
			}
		}()
		defer server.Close()
	}
	manager.Run(ctx)
	slog.Info("stopped")
	return nil
}

func deleteScaleSets(ctx context.Context, cfg config.Config, name string) error {
	owner, repo, ok := strings.Cut(name, "/")
	if !ok {
		return fmt.Errorf("want owner/repo, got %q", name)
	}
	installation := cfg.Installations[strings.ToLower(owner)]
	if installation == 0 {
		return fmt.Errorf("no installation for %s in GITHUB_INSTALLATIONS", owner)
	}
	client, err := orchestrator.NewClient(cfg, owner, repo, installation)
	if err != nil {
		return err
	}
	deleted, err := orchestrator.DeleteScaleSets(ctx, client, cfg)
	slog.Info("deleted scale sets", "repo", name, "tiers", deleted)
	return err
}

// socketGID returns the group that owns the engine socket, so that the docker
// tier's non-root user can reach it, or "" if it is unknown.
func socketGID() string {
	info, err := os.Stat(localSocket)
	if err != nil {
		return ""
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return strconv.FormatUint(uint64(stat.Gid), 10)
}

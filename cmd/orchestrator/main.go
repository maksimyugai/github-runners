// Command orchestrator runs GitHub Actions jobs in local containers.
//
// Usage:
//
//	orchestrator                               serve the repositories in GITHUB_REPOS
//	orchestrator delete-scale-sets owner/repo  stop offering runners to a repository
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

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
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	switch {
	case len(args) == 0:
		return serve(ctx, cfg)
	case len(args) == 2 && args[0] == "delete-scale-sets":
		return deleteScaleSets(ctx, cfg, args[1])
	default:
		return errors.New("usage: orchestrator [delete-scale-sets owner/repo]")
	}
}

func serve(ctx context.Context, cfg config.Config) error {
	if len(cfg.Repos) == 0 {
		return errors.New(`no entry in GITHUB_REPOS has "tiers"`)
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
	images := map[string]bool{}
	for _, repo := range cfg.Repos {
		client, err := orchestrator.NewClient(cfg, repo.Owner, repo.Name, repo.InstallationID)
		if err != nil {
			return fmt.Errorf("%s: %w", repo.FullName(), err)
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
	orchestrator.NewManager(cfg, engine, sets, private, socketGID()).Run(ctx)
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

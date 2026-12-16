package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/actions/scaleset"
	"github.com/maksimyugai/github-runners/internal/config"
)

// defaultGroup is the only runner group a repository has.
const defaultGroup = 1

// NewClient returns a scale set client for one repository.
func NewClient(cfg config.Config, owner, repo string, installationID int64) (*scaleset.Client, error) {
	return scaleset.NewClientWithGitHubApp(scaleset.ClientWithGitHubAppConfig{
		GitHubConfigURL: "https://github.com/" + owner + "/" + repo,
		GitHubAppAuth: scaleset.GitHubAppAuth{
			ClientID: cfg.AppID, InstallationID: installationID, PrivateKey: cfg.PrivateKey,
		},
		SystemInfo: scaleset.SystemInfo{System: "github-runners"},
	})
}

// GitHubScaleSet implements ScaleSet. The scale set is named after its tier.
type GitHubScaleSet struct {
	client *scaleset.Client
	tier   string
	id     atomic.Int64
}

// NewGitHubScaleSet returns the scale set that serves a tier.
func NewGitHubScaleSet(client *scaleset.Client, tier string) *GitHubScaleSet {
	return &GitHubScaleSet{client: client, tier: tier}
}

// Open implements ScaleSet.
func (g *GitHubScaleSet) Open(ctx context.Context) (Session, error) {
	set, err := g.client.GetRunnerScaleSet(ctx, defaultGroup, g.tier)
	if err != nil {
		return nil, fmt.Errorf("get scale set: %w", err)
	}
	if set == nil {
		set, err = g.client.CreateRunnerScaleSet(ctx, &scaleset.RunnerScaleSet{
			Name:          g.tier,
			RunnerGroupID: defaultGroup,
			Labels:        []scaleset.Label{{Name: "self-hosted"}, {Name: g.tier}},
			RunnerSetting: scaleset.RunnerSetting{DisableUpdate: true},
		})
		if err != nil {
			return nil, fmt.Errorf("create scale set: %w", err)
		}
	}
	g.id.Store(int64(set.ID))
	session, err := g.client.MessageSessionClient(ctx, set.ID, "github-runners")
	if err != nil {
		return nil, fmt.Errorf("open session: %w", err)
	}
	if session.Session().Statistics == nil {
		return nil, errors.New("open session: GitHub sent no statistics")
	}
	return session, nil
}

// JITConfig implements ScaleSet.
func (g *GitHubScaleSet) JITConfig(ctx context.Context, runnerName, workFolder string) (string, error) {
	jit, err := g.client.GenerateJitRunnerConfig(ctx,
		&scaleset.RunnerScaleSetJitRunnerSetting{Name: runnerName, WorkFolder: workFolder}, int(g.id.Load()))
	if err != nil {
		return "", fmt.Errorf("generate runner config: %w", err)
	}
	return jit.EncodedJITConfig, nil
}

// DeleteScaleSets removes a repository's scale sets for the configured tiers
// and returns the names it deleted.
func DeleteScaleSets(ctx context.Context, client *scaleset.Client, cfg config.Config) ([]string, error) {
	var deleted []string
	for tier := range cfg.Tiers {
		set, err := client.GetRunnerScaleSet(ctx, defaultGroup, tier)
		if err != nil {
			return deleted, fmt.Errorf("get scale set %s: %w", tier, err)
		}
		if set == nil {
			continue
		}
		if err := client.DeleteRunnerScaleSet(ctx, set.ID); err != nil {
			return deleted, fmt.Errorf("delete scale set %s: %w", tier, err)
		}
		deleted = append(deleted, tier)
	}
	return deleted, nil
}

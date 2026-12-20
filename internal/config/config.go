// Package config reads the orchestrator's settings from the environment.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Tier is a class of runner, selected by a workflow's runs-on label.
type Tier struct {
	Name, Image string
	Max         int
	// UseSocket gives jobs the host's container engine, which is equivalent to
	// full access to the host user's account.
	UseSocket bool
}

// Repo is a repository this orchestrator serves.
type Repo struct {
	Owner, Name    string
	InstallationID int64
	Tiers          []string
}

// FullName returns "owner/name".
func (r Repo) FullName() string { return r.Owner + "/" + r.Name }

// Role says how this host shares its repositories with another one.
type Role string

// Without a role, the host is the only one.
const (
	Primary Role = "primary"
	Standby Role = "standby"
)

// Config holds validated settings.
type Config struct {
	AppID, PrivateKey string
	Repos             []Repo
	// Installations maps a lowercase owner to its App installation ID.
	Installations map[string]int64
	Tiers         map[string]Tier
	MaxTotal      int
	// HostSocketPath is the container engine socket as the host sees it.
	HostSocketPath string
	// MemoryBytes and CPUs limit each runner, and MaxLifetime is when a runner is stopped
	// even if its job is still running. Zero means no limit.
	MemoryBytes int64
	CPUs        int
	MaxLifetime time.Duration
	// BlockLAN keeps runners from reaching private networks.
	BlockLAN bool
	// Role is empty unless two hosts serve the same repositories.
	Role Role
	// MetricsPort is where Prometheus can read metrics, or 0 for nowhere.
	MetricsPort int
	// TelegramToken and TelegramChat select where alerts go. Both are empty if
	// there are none.
	TelegramToken, TelegramChat string
}

// Load reads and validates the configuration, reporting every problem at once.
func Load(getenv func(string) string) (Config, error) {
	var errs []error
	required := func(key string) string {
		v := getenv(key)
		if v == "" {
			errs = append(errs, fmt.Errorf("%s is required", key))
		}
		return v
	}
	limit := func(key string) int {
		v := required(key)
		if v == "" {
			return 0
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			errs = append(errs, fmt.Errorf("%s must be a positive number, got %q", key, v))
		}
		return n
	}
	decode := func(key string, into any) {
		if v := required(key); v != "" {
			if err := json.Unmarshal([]byte(v), into); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", key, err))
			}
		}
	}

	base, docker := required("IMAGE_RUNNER_BASE"), required("IMAGE_RUNNER_DOCKER")
	cfg := Config{
		AppID: required("GITHUB_APP_ID"),
		// Env files do not support multi-line values, so the key is stored
		// with literal "\n" sequences.
		PrivateKey:    strings.ReplaceAll(required("GITHUB_APP_PRIVATE_KEY"), `\n`, "\n"),
		Installations: map[string]int64{},
		Tiers: map[string]Tier{
			"general": {Name: "general", Image: base, Max: limit("TIER_GENERAL_MAX_CONCURRENT")},
			"docker":  {Name: "docker", Image: docker, Max: limit("TIER_DOCKER_MAX_CONCURRENT"), UseSocket: true},
			"deploy":  {Name: "deploy", Image: base, Max: limit("TIER_DEPLOY_MAX_CONCURRENT")},
		},
		MaxTotal:       limit("MAX_CONCURRENT_TOTAL"),
		HostSocketPath: getenv("HOST_DOCKER_SOCKET_PATH"),
		TelegramToken:  getenv("TELEGRAM_BOT_TOKEN"), TelegramChat: getenv("TELEGRAM_CHAT_ID"),
	}
	if cfg.HostSocketPath == "" {
		cfg.HostSocketPath = "/var/run/docker.sock"
	}

	if (cfg.TelegramToken == "") != (cfg.TelegramChat == "") {
		errs = append(errs, errors.New("set both TELEGRAM_BOT_TOKEN and TELEGRAM_CHAT_ID, or neither"))
	}
	switch role := Role(getenv("HOST_ROLE")); role {
	case "", Primary, Standby:
		cfg.Role = role
	default:
		errs = append(errs, fmt.Errorf("HOST_ROLE must be primary, standby, or empty, got %q", role))
	}
	if v := getenv("RUNNER_MEMORY_GB"); v != "" {
		gb, err := strconv.Atoi(v)
		if err != nil || gb < 1 {
			errs = append(errs, fmt.Errorf("RUNNER_MEMORY_GB must be a positive number, got %q", v))
		}
		cfg.MemoryBytes = int64(gb) << 30
	}
	if v := getenv("RUNNER_CPUS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			errs = append(errs, fmt.Errorf("RUNNER_CPUS must be a positive number, got %q", v))
		}
		cfg.CPUs = n
	}
	if v := getenv("METRICS_PORT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1024 || n > 65535 {
			errs = append(errs, fmt.Errorf("METRICS_PORT must be between 1024 and 65535, got %q", v))
		}
		cfg.MetricsPort = n
	}
	if v := getenv("RUNNER_BLOCK_LAN"); v != "" {
		block, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("RUNNER_BLOCK_LAN must be true or false, got %q", v))
		}
		cfg.BlockLAN = block
	}
	if v := getenv("RUNNER_MAX_LIFETIME"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Minute {
			errs = append(errs, fmt.Errorf("RUNNER_MAX_LIFETIME must be at least 1m, such as 2h, got %q", v))
		}
		cfg.MaxLifetime = d
	}

	var installations []struct {
		Owner          string `json:"owner"`
		InstallationID int64  `json:"installationId"`
	}
	decode("GITHUB_INSTALLATIONS", &installations)
	for _, i := range installations {
		cfg.Installations[strings.ToLower(i.Owner)] = i.InstallationID
	}

	var repos []struct {
		Owner string   `json:"owner"`
		Repo  string   `json:"repo"`
		Tiers []string `json:"tiers"`
	}
	decode("GITHUB_REPOS", &repos)
	seen := map[string]bool{}
	for _, r := range repos {
		repo := Repo{
			Owner: r.Owner, Name: r.Repo, Tiers: r.Tiers,
			InstallationID: cfg.Installations[strings.ToLower(r.Owner)],
		}
		name := repo.FullName()
		if key := strings.ToLower(name); seen[key] {
			errs = append(errs, fmt.Errorf("GITHUB_REPOS: duplicate repository %s", name))
		} else {
			seen[key] = true
		}
		if repo.InstallationID == 0 {
			errs = append(errs, fmt.Errorf("GITHUB_REPOS: %s: no installation for this owner in GITHUB_INSTALLATIONS", name))
		}
		if len(r.Tiers) == 0 {
			errs = append(errs, fmt.Errorf("GITHUB_REPOS: %s: no tiers", name))
		}
		for i, tier := range r.Tiers {
			if _, ok := cfg.Tiers[tier]; !ok {
				errs = append(errs, fmt.Errorf("GITHUB_REPOS: %s: unknown tier %q", name, tier))
			}
			if slices.Contains(r.Tiers[:i], tier) {
				errs = append(errs, fmt.Errorf("GITHUB_REPOS: %s: duplicate tier %q", name, tier))
			}
		}
		cfg.Repos = append(cfg.Repos, repo)
	}

	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}
	return cfg, nil
}

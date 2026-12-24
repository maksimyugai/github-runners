package config

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func validEnv() map[string]string {
	return map[string]string{
		"GITHUB_APP_ID":               "123",
		"GITHUB_APP_PRIVATE_KEY":      `-----BEGIN\nkey\n-----END`,
		"GITHUB_INSTALLATIONS":        `[{"owner":"example-org","installationId":1},{"owner":"example-user","installationId":2}]`,
		"GITHUB_REPOS":                `[{"owner":"example-org","repo":"example-bot","tiers":["general"]},{"owner":"example-user","repo":"example-pdf","tiers":["general","docker","deploy"]}]`,
		"MAX_CONCURRENT_TOTAL":        "12",
		"TIER_GENERAL_MAX_CONCURRENT": "7",
		"TIER_DOCKER_MAX_CONCURRENT":  "3",
		"TIER_DEPLOY_MAX_CONCURRENT":  "2",
		"IMAGE_RUNNER_BASE":           "base:1",
		"IMAGE_RUNNER_DOCKER":         "docker:1",
	}
}

func load(env map[string]string) (Config, error) {
	return Load(func(k string) string { return env[k] })
}

func TestLoad(t *testing.T) {
	got, err := load(validEnv())
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		AppID:      "123",
		PrivateKey: "-----BEGIN\nkey\n-----END",
		Repos: []Repo{
			{Owner: "example-org", Name: "example-bot", InstallationID: 1, Tiers: []string{"general"}},
			{Owner: "example-user", Name: "example-pdf", InstallationID: 2, Tiers: []string{"general", "docker", "deploy"}},
		},
		Installations: map[string]int64{"example-org": 1, "example-user": 2},
		Tiers: map[string]Tier{
			"general": {Name: "general", Image: "base:1", Max: 7},
			"docker":  {Name: "docker", Image: "docker:1", Max: 3, UseSocket: true},
			"deploy":  {Name: "deploy", Image: "base:1", Max: 2},
		},
		MaxTotal:       12,
		HostSocketPath: "/var/run/docker.sock",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestLoadRunnerLimits(t *testing.T) {
	env := validEnv()
	env["RUNNER_MEMORY_GB"], env["RUNNER_CPUS"], env["RUNNER_MAX_LIFETIME"] = "12", "8", "2h"
	got, err := load(env)
	if err != nil {
		t.Fatal(err)
	}
	if got.MemoryBytes != 12<<30 || got.CPUs != 8 || got.MaxLifetime != 2*time.Hour {
		t.Errorf("memory, cpus, lifetime = %d, %d, %v", got.MemoryBytes, got.CPUs, got.MaxLifetime)
	}
}

func TestLoadBlockLAN(t *testing.T) {
	for value, want := range map[string]bool{"": false, "false": false, "true": true} {
		env := validEnv()
		env["RUNNER_BLOCK_LAN"] = value
		if got, err := load(env); err != nil || got.BlockLAN != want {
			t.Errorf("%q: BlockLAN = %v, err = %v", value, got.BlockLAN, err)
		}
	}
}

func TestLoadRole(t *testing.T) {
	for value, want := range map[string]Role{"": "", "primary": Primary, "standby": Standby} {
		env := validEnv()
		env["HOST_ROLE"] = value
		if got, err := load(env); err != nil || got.Role != want {
			t.Errorf("%q: role %q, %v", value, got.Role, err)
		}
	}
	env := validEnv()
	env["HOST_ROLE"] = "backup"
	if _, err := load(env); err == nil || !strings.Contains(err.Error(), "HOST_ROLE") {
		t.Errorf("unknown role: %v", err)
	}
}

func TestLoadMetricsPort(t *testing.T) {
	for value, want := range map[string]int{"": 0, "9464": 9464} {
		env := validEnv()
		env["METRICS_PORT"] = value
		if got, err := load(env); err != nil || got.MetricsPort != want {
			t.Errorf("%q: port %d, %v", value, got.MetricsPort, err)
		}
	}
	for _, value := range []string{"80", "70000", "on"} {
		env := validEnv()
		env["METRICS_PORT"] = value
		if _, err := load(env); err == nil || !strings.Contains(err.Error(), "METRICS_PORT") {
			t.Errorf("%q: %v", value, err)
		}
	}
}

func TestLoadTelegram(t *testing.T) {
	env := validEnv()
	env["TELEGRAM_BOT_TOKEN"], env["TELEGRAM_CHAT_ID"] = "1:secret", "-42"
	got, err := load(env)
	if err != nil || got.TelegramToken != "1:secret" || got.TelegramChat != "-42" {
		t.Errorf("token, chat = %q, %q, err = %v", got.TelegramToken, got.TelegramChat, err)
	}
}

func TestLoadErrors(t *testing.T) {
	for _, tt := range []struct{ name, key, value, want string }{
		{"missing app id", "GITHUB_APP_ID", "", "GITHUB_APP_ID"},
		{"invalid JSON", "GITHUB_REPOS", "{", "GITHUB_REPOS"},
		{"zero limit", "TIER_DEPLOY_MAX_CONCURRENT", "0", "TIER_DEPLOY_MAX_CONCURRENT"},
		{"text limit", "MAX_CONCURRENT_TOTAL", "abc", "MAX_CONCURRENT_TOTAL"},
		{"telegram token without a chat", "TELEGRAM_BOT_TOKEN", "1:secret", "TELEGRAM_CHAT_ID"},
		{"telegram chat without a token", "TELEGRAM_CHAT_ID", "7", "TELEGRAM_BOT_TOKEN"},
		{"unclear network setting", "RUNNER_BLOCK_LAN", "on", "RUNNER_BLOCK_LAN"},
		{"zero memory", "RUNNER_MEMORY_GB", "0", "RUNNER_MEMORY_GB"},
		{"negative cpus", "RUNNER_CPUS", "-1", "RUNNER_CPUS"},
		{"lifetime without a unit", "RUNNER_MAX_LIFETIME", "2", "RUNNER_MAX_LIFETIME"},
		{"short lifetime", "RUNNER_MAX_LIFETIME", "5s", "RUNNER_MAX_LIFETIME"},
		{"no tiers", "GITHUB_REPOS", `[{"owner":"example-org","repo":"x"}]`, "example-org/x: no tiers"},
		{"unknown tier", "GITHUB_REPOS", `[{"owner":"example-org","repo":"x","tiers":["gpu"]}]`, `example-org/x: unknown tier "gpu"`},
		{"duplicate tier", "GITHUB_REPOS", `[{"owner":"example-org","repo":"x","tiers":["deploy","deploy"]}]`, `example-org/x: duplicate tier "deploy"`},
		{"no installation", "GITHUB_REPOS", `[{"owner":"other","repo":"x","tiers":["general"]}]`, "other/x: no installation"},
		{"duplicate repo", "GITHUB_REPOS", `[{"owner":"example-org","repo":"x","tiers":["general"]},{"owner":"Example-Org","repo":"X","tiers":["deploy"]}]`, "duplicate"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := validEnv()
			env[tt.key] = tt.value
			_, err := load(env)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestLoadReportsAllProblems(t *testing.T) {
	_, err := load(nil)
	for _, want := range []string{"GITHUB_APP_ID", "GITHUB_APP_PRIVATE_KEY", "IMAGE_RUNNER_BASE", "MAX_CONCURRENT_TOTAL"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to mention %s", err, want)
		}
	}
}

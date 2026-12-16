package config

import (
	"reflect"
	"strings"
	"testing"
)

func validEnv() map[string]string {
	return map[string]string{
		"GITHUB_APP_ID":               "123",
		"GITHUB_APP_PRIVATE_KEY":      `-----BEGIN\nkey\n-----END`,
		"GITHUB_INSTALLATIONS":        `[{"owner":"iumalabs","installationId":1},{"owner":"maksimyugai","installationId":2}]`,
		"GITHUB_REPOS":                `[{"owner":"iumalabs","repo":"example-bot","tiers":["general"]},{"owner":"maksimyugai","repo":"example-pdf","tiers":["general","docker","deploy"]}]`,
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
			{Owner: "iumalabs", Name: "example-bot", InstallationID: 1, Tiers: []string{"general"}},
			{Owner: "maksimyugai", Name: "example-pdf", InstallationID: 2, Tiers: []string{"general", "docker", "deploy"}},
		},
		Installations: map[string]int64{"iumalabs": 1, "maksimyugai": 2},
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

func TestLoadSkipsReposWithoutTiers(t *testing.T) {
	env := validEnv()
	env["GITHUB_REPOS"] = `[{"owner":"iumalabs","repo":"example-web"},{"owner":"iumalabs","repo":"example-bot","tiers":["general"]}]`
	got, err := load(env)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Repos) != 1 || got.Repos[0].Name != "example-bot" {
		t.Errorf("repos = %+v", got.Repos)
	}
}

func TestLoadErrors(t *testing.T) {
	for _, tt := range []struct{ name, key, value, want string }{
		{"missing app id", "GITHUB_APP_ID", "", "GITHUB_APP_ID"},
		{"invalid JSON", "GITHUB_REPOS", "{", "GITHUB_REPOS"},
		{"zero limit", "TIER_DEPLOY_MAX_CONCURRENT", "0", "TIER_DEPLOY_MAX_CONCURRENT"},
		{"text limit", "MAX_CONCURRENT_TOTAL", "abc", "MAX_CONCURRENT_TOTAL"},
		{"unknown tier", "GITHUB_REPOS", `[{"owner":"iumalabs","repo":"x","tiers":["gpu"]}]`, `iumalabs/x: unknown tier "gpu"`},
		{"duplicate tier", "GITHUB_REPOS", `[{"owner":"iumalabs","repo":"x","tiers":["deploy","deploy"]}]`, `iumalabs/x: duplicate tier "deploy"`},
		{"no installation", "GITHUB_REPOS", `[{"owner":"other","repo":"x","tiers":["general"]}]`, "other/x: no installation"},
		{"duplicate repo", "GITHUB_REPOS", `[{"owner":"iumalabs","repo":"x","tiers":["general"]},{"owner":"IumaLabs","repo":"X","tiers":["deploy"]}]`, "duplicate"},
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

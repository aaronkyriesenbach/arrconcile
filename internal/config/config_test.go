package config

import (
	"strings"
	"testing"
	"time"

	"holyarrs-declarative/internal/manifest"
	"holyarrs-declarative/internal/secrets"
)

func parse(t *testing.T, text string, env map[string]string) (*Config, error) {
	t.Helper()
	reg, err := manifest.Default()
	if err != nil {
		t.Fatal(err)
	}
	return Parse([]byte(text), reg, secrets.NewResolver(), func(k string) string { return env[k] })
}

func TestDefaultsAndEnvFallbacks(t *testing.T) {
	cfg, err := parse(t, "{}", map[string]string{
		"HOLYARRS_URL":                     "http://holyarrs:6262",
		"HOLYARRS_API_KEY_FILE":            "/run/secrets/k",
		"HOLYARRS_DECLARATIVE_HEALTH_ADDR": ":8080",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Connection.URL != "http://holyarrs:6262" || cfg.Connection.APIKeyFile != "/run/secrets/k" {
		t.Fatalf("env fallbacks not applied: %+v", cfg.Connection)
	}
	if cfg.Watch.Interval != DefaultInterval || cfg.Watch.Poll != DefaultPoll || cfg.Watch.HealthAddr != ":8080" {
		t.Fatalf("watch defaults wrong: %+v", cfg.Watch)
	}
	if cfg.Connection.ReadyTimeout != DefaultReadyTimeout {
		t.Fatalf("ready timeout %v", cfg.Connection.ReadyTimeout)
	}
}

func TestFileValuesBeatEnv(t *testing.T) {
	cfg, err := parse(t, "holyarrs:\n  url: http://a:1\n  apiKeyFile: /k\nwatch:\n  interval: 30s\n  poll: 2s\n", map[string]string{"HOLYARRS_URL": "http://env:2"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Connection.URL != "http://a:1" || cfg.Watch.Interval != 30*time.Second || cfg.Watch.Poll != 2*time.Second {
		t.Fatalf("unexpected: %+v %+v", cfg.Connection, cfg.Watch)
	}
}

func TestConnectionFieldsCanComeFromSecrets(t *testing.T) {
	res := secrets.NewResolver()
	res.LookupEnv = func(k string) (string, bool) { return "http://from-env:6262", k == "HA_URL" }
	reg, err := manifest.Default()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse([]byte("holyarrs:\n  url: ${env:HA_URL}\n  apiKeyFile: /k\n"), reg, res, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Connection.URL != "http://from-env:6262" {
		t.Fatalf("got %q", cfg.Connection.URL)
	}
}

func TestRejectsBadInput(t *testing.T) {
	cases := map[string]string{
		"unknown top-level key":  "sourcez: []\n",
		"unknown holyarrs key":   "holyarrs:\n  urll: x\n",
		"both key forms":         "holyarrs:\n  apiKey: a\n  apiKeyFile: /b\n",
		"bad duration":           "watch:\n  interval: soon\n",
		"negative duration":      "watch:\n  interval: -5s\n",
		"unknown option":         "options:\n  loud: true\n",
		"prune unknown resource": "prune:\n  nothing: true\n",
		"prune singleton":        "prune:\n  naming: true\n",
		"prune non bool":         "prune:\n  sources: maybe\n",
		"top level list":         "- a\n- b\n",
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := parse(t, text, nil); err == nil {
				t.Fatalf("expected an error for %q", text)
			}
		})
	}
}

func TestUnknownKeyErrorListsValidResources(t *testing.T) {
	_, err := parse(t, "sourcez: []\n", nil)
	if err == nil || !strings.Contains(err.Error(), "sources") {
		t.Fatalf("error should list valid names, got %v", err)
	}
}

func TestPrune(t *testing.T) {
	cfg, err := parse(t, "prune:\n  sources: true\n  alerts: false\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.PruneEnabled("sources") || cfg.PruneEnabled("alerts") || cfg.PruneEnabled("downloaders") {
		t.Fatalf("prune map wrong: %+v", cfg.Prune)
	}
	all, err := parse(t, "prune: true\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !all.PruneEnabled("downloaders") {
		t.Fatal("prune: true should apply to everything")
	}
	none, err := parse(t, "{}", nil)
	if err != nil {
		t.Fatal(err)
	}
	if none.PruneEnabled("sources") {
		t.Fatal("prune must default to off")
	}
}

func TestSecretDigestChangesWithSecretsButNotOnRepeat(t *testing.T) {
	reg, err := manifest.Default()
	if err != nil {
		t.Fatal(err)
	}
	value := "one"
	res := secrets.NewResolver()
	res.LookupEnv = func(string) (string, bool) { return value, true }
	cfg, err := Parse([]byte("sources:\n  - name: a\n    api_key: ${env:K}\n"), reg, res, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	d1, err := SecretDigest(cfg, res)
	if err != nil {
		t.Fatal(err)
	}
	d1b, _ := SecretDigest(cfg, res)
	value = "two"
	d2, _ := SecretDigest(cfg, res)
	if d1 != d1b || d1 == d2 {
		t.Fatalf("digest should be stable until a secret changes: %s %s %s", d1, d1b, d2)
	}
}

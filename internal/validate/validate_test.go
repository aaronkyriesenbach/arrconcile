package validate

import (
	"strings"
	"testing"

	"holyarrs-declarative/internal/config"
	"holyarrs-declarative/internal/manifest"
	"holyarrs-declarative/internal/secrets"
)

func check(t *testing.T, text string, env map[string]string) *Result {
	t.Helper()
	reg, err := manifest.Default()
	if err != nil {
		t.Fatal(err)
	}
	res := secrets.NewResolver()
	res.LookupEnv = func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
	cfg, err := config.Parse([]byte(text), reg, res, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	return Check(cfg, reg, res, nil)
}

func joined(r *Result) string {
	return strings.Join(append(append([]string{}, r.Errors...), r.Warnings...), "\n")
}

func TestValidConfig(t *testing.T) {
	r := check(t, "sources:\n  - name: a\n    api_key: ${env:K}\n    state: disabled\n", map[string]string{"K": "abcdef"})
	if !r.OK() || len(r.Warnings) != 0 {
		t.Fatalf("unexpected: %s", joined(r))
	}
}

func TestMissingSecretIsAnError(t *testing.T) {
	r := check(t, "sources:\n  - name: a\n    api_key: ${env:NOPE}\n", nil)
	if r.OK() || !strings.Contains(joined(r), "NOPE") {
		t.Fatalf("want missing env error: %s", joined(r))
	}
}

func TestLiteralSecretWarns(t *testing.T) {
	r := check(t, "downloaders:\n  - name: d\n    kind: sabnzbd\n    secret: hunter2hunter2\n", nil)
	if !r.OK() || !strings.Contains(joined(r), "written literally") {
		t.Fatalf("want a warning: %s", joined(r))
	}
	if strings.Contains(joined(r), "hunter2hunter2") {
		t.Fatal("the warning must not print the secret")
	}
}

func TestStructuralErrors(t *testing.T) {
	cases := map[string]string{
		"missing key":      "sources:\n  - url: http://x\n",
		"duplicate key":    "sources:\n  - name: a\n  - name: a\n",
		"yaml boolean":     "sources:\n  - name: true\n",
		"not a list":       "sources:\n  name: a\n",
		"bad state":        "sources:\n  - name: a\n    state: paused\n",
		"inline ref":       "libraryFolders:\n  - path: /a\n    kind: movie\n    label: x-${ref:pickRules/Standard}\n",
		"unknown ref type": "libraryFolders:\n  - path: /a\n    kind: movie\n    default_pick_rules_id: ${ref:naming/x}\n",
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			if r := check(t, text, nil); r.OK() {
				t.Fatalf("expected an error for %q", text)
			}
		})
	}
}

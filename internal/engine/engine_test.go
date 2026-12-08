package engine

import (
	"context"
	"strings"
	"testing"

	"holyarrs-declarative/internal/config"
	"holyarrs-declarative/internal/jsonx"
	"holyarrs-declarative/internal/manifest"
	"holyarrs-declarative/internal/secrets"
)

func testRegistry(t *testing.T) *manifest.Registry {
	t.Helper()
	reg, err := manifest.NewRegistry([]manifest.Resource{
		{Name: "naming", Path: "/settings/naming", Kind: manifest.Singleton, ViewPath: "naming"},
		{Name: "search", Path: "/settings/search", Kind: manifest.Singleton, Secrets: []string{"token"}},
		{Name: "pickRules", Path: "/pick-rules", Kind: manifest.Collection, ListKey: "pick_rules", Key: "name", Preset: "preset"},
		{Name: "folders", Path: "/folders", Kind: manifest.Collection, ListKey: "folders", Key: "path", KeyNorm: manifest.NormPath, Immutable: []string{"kind"}, Refs: map[string]string{"default_pick_rules_id": "pickRules"}},
		{Name: "sources", Path: "/sources", Kind: manifest.Collection, ListKey: "sources", Key: "name", Secrets: []string{"api_key"}, State: &manifest.State{Field: "state", Actions: map[string]string{"enabled": "resume", "disabled": "pause"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func testServer(t *testing.T) *fakeServer {
	t.Helper()
	f := newFake(t)
	f.singletons["/settings/naming"] = jsonx.Object{"naming": raw(`{"episode_pattern":"{title}","season_folders":true}`)}
	f.singletons["/settings/naming"] = jsonx.Object{"episode_pattern": raw(`"{title}"`), "season_folders": raw(`true`)}
	f.wraps["/settings/naming"] = "naming"
	f.singletons["/settings/search"] = jsonx.Object{"limit": raw(`10`), "token": raw(`""`)}
	pr := f.addCollection("/pick-rules", "pick_rules", jsonx.Object{"preset": raw(`false`)})
	pr.items = append(pr.items, jsonx.Object{"id": raw(`1`), "name": raw(`"Standard"`), "preset": raw(`true`)})
	pr.nextID = 2
	f.addCollection("/folders", "folders", jsonx.Object{"label": raw(`""`)})
	f.addCollection("/sources", "sources", jsonx.Object{"state": raw(`"enabled"`), "priority": raw(`25`), "use_for": raw(`{"feed":true,"auto_search":true}`)}, "api_key")
	return f
}

func parseCfg(t *testing.T, res *secrets.Resolver, reg *manifest.Registry, yamlText string) *config.Config {
	t.Helper()
	cfg, err := config.Parse([]byte(yamlText), reg, res, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func testResolver(env map[string]string) *secrets.Resolver {
	r := secrets.NewResolver()
	r.LookupEnv = func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
	return r
}

func run(t *testing.T, e *Engine, cfg *config.Config) *Report {
	t.Helper()
	return e.Reconcile(context.Background(), cfg)
}

const baseConfig = `
holyarrs:
  url: http://unused
naming:
  episode_pattern: "{title} - {episode}"
pickRules:
  - name: Mine
folders:
  - path: /data/movies
    kind: movie
    default_pick_rules_id: ${ref:pickRules/Standard}
sources:
  - name: tz
    url: http://indexer
    priority: 10
    api_key: ${env:TZ_KEY}
  - name: "off"
    state: disabled
`

func TestCreateThenIdempotent(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(map[string]string{"TZ_KEY": "secret-key-1"})
	cfg := parseCfg(t, res, reg, baseConfig)
	e := New(f.client(t), reg, res, nil, true)
	rep := run(t, e, cfg)
	if !rep.OK() {
		t.Fatalf("errors: %s", rep.Text())
	}
	if got := rep.Drift(); got != 5 {
		t.Fatalf("want 5 drifting changes (naming, pick rule, folder, 2 sources) got %d\n%s", got, rep.Text())
	}
	if f.collections["/folders"].items[0]["default_pick_rules_id"] == nil || jsonx.Scalar(f.collections["/folders"].items[0]["default_pick_rules_id"]) != "1" {
		t.Fatalf("ref not resolved: %s", f.collections["/folders"].items[0].Raw())
	}
	if jsonx.Scalar(f.collections["/sources"].items[1]["state"]) != "disabled" {
		t.Fatalf("state not applied: %s", f.collections["/sources"].items[1].Raw())
	}
	before := f.writes()
	rep2 := run(t, e, cfg)
	if rep2.Drift() != 0 || len(rep2.Changes) != 0 || !rep2.OK() {
		t.Fatalf("second pass not clean:\n%s", rep2.Text())
	}
	if f.writes() != before {
		t.Fatalf("second pass wrote %d times", f.writes()-before)
	}
}

func TestPlanDoesNotWrite(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(map[string]string{"TZ_KEY": "secret-key-1"})
	cfg := parseCfg(t, res, reg, baseConfig)
	e := New(f.client(t), reg, res, nil, false)
	rep := run(t, e, cfg)
	if !rep.OK() {
		t.Fatalf("errors: %s", rep.Text())
	}
	if rep.Drift() != 5 {
		t.Fatalf("plan should show 5 changes, got %d\n%s", rep.Drift(), rep.Text())
	}
	if f.writes() != 0 {
		t.Fatalf("plan wrote %d times", f.writes())
	}
}

func TestColdStartResendsSecretsOnceWithoutDrift(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(map[string]string{"TZ_KEY": "secret-key-1"})
	cfg := parseCfg(t, res, reg, baseConfig)
	if rep := run(t, New(f.client(t), reg, res, nil, true), cfg); !rep.OK() {
		t.Fatal(rep.Text())
	}
	cold := New(f.client(t), reg, res, nil, true)
	rep := run(t, cold, cfg)
	if rep.Drift() != 0 {
		t.Fatalf("cold start must not report drift:\n%s", rep.Text())
	}
	resent := 0
	for _, c := range rep.Changes {
		if c.Op == "resend" {
			resent++
		}
	}
	if resent != 1 {
		t.Fatalf("want 1 resend, got %d\n%s", resent, rep.Text())
	}
	before := f.writes()
	if rep := run(t, cold, cfg); len(rep.Changes) != 0 || f.writes() != before {
		t.Fatalf("warm pass should be silent:\n%s", rep.Text())
	}
}

func TestSecretRotationPropagates(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	env := map[string]string{"TZ_KEY": "secret-key-1"}
	res := testResolver(env)
	cfg := parseCfg(t, res, reg, baseConfig)
	e := New(f.client(t), reg, res, nil, true)
	if rep := run(t, e, cfg); !rep.OK() {
		t.Fatal(rep.Text())
	}
	env["TZ_KEY"] = "secret-key-2"
	rep := run(t, e, cfg)
	if rep.Drift() != 1 {
		t.Fatalf("rotation should be one change:\n%s", rep.Text())
	}
	if got := jsonx.Scalar(f.collections["/sources"].items[0]["api_key"]); got != "secret-key-2" {
		t.Fatalf("server holds %q", got)
	}
	if strings.Contains(rep.Text(), "secret-key") {
		t.Fatalf("report leaks a secret:\n%s", rep.Text())
	}
}

func TestSecretsNeverAppearInOutput(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(map[string]string{"TZ_KEY": "secret-key-1"})
	cfg := parseCfg(t, res, reg, baseConfig)
	rep := run(t, New(f.client(t), reg, res, nil, false), cfg)
	if strings.Contains(rep.Text(), "secret-key-1") {
		t.Fatalf("leak:\n%s", rep.Text())
	}
	text, err := rep.JSON()
	if err != nil || strings.Contains(string(text), "secret-key-1") {
		t.Fatalf("json leak or error: %v", err)
	}
}

func TestUpdateReportsFieldDiffOnly(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(map[string]string{"TZ_KEY": "secret-key-1"})
	cfg := parseCfg(t, res, reg, baseConfig)
	e := New(f.client(t), reg, res, nil, true)
	run(t, e, cfg)
	f.collections["/sources"].items[0]["priority"] = raw(`3`)
	rep := run(t, e, cfg)
	if rep.Drift() != 1 || len(rep.Changes[0].Details) != 1 || !strings.Contains(rep.Changes[0].Details[0], "priority: 3 → 10") {
		t.Fatalf("unexpected report:\n%s", rep.Text())
	}
}

func TestPruneDefaultsOffAndSkipsPresets(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(map[string]string{"TZ_KEY": "k-1234"})
	f.collections["/sources"].items = append(f.collections["/sources"].items, jsonx.Object{"id": raw(`9`), "name": raw(`"stray"`), "state": raw(`"enabled"`)})
	cfgOff := parseCfg(t, res, reg, baseConfig)
	if rep := run(t, New(f.client(t), reg, res, nil, true), cfgOff); !rep.OK() {
		t.Fatal(rep.Text())
	}
	if len(f.collections["/sources"].items) != 3 {
		t.Fatalf("stray source was removed without prune")
	}
	cfgOn := parseCfg(t, res, reg, baseConfig+"\nprune:\n  sources: true\n  pickRules: true\n")
	rep := run(t, New(f.client(t), reg, res, nil, false), cfgOn)
	deletes := 0
	for _, c := range rep.Changes {
		if c.Op == "delete" {
			deletes++
			if c.Key == "Standard" {
				t.Fatal("preset must never be pruned")
			}
		}
	}
	if deletes != 1 || f.count("DELETE") != 0 {
		t.Fatalf("plan should list 1 delete and do none, got %d / %d", deletes, f.count("DELETE"))
	}
	if rep := run(t, New(f.client(t), reg, res, nil, true), cfgOn); !rep.OK() {
		t.Fatal(rep.Text())
	}
	if len(f.collections["/sources"].items) != 2 {
		t.Fatalf("prune did not delete the stray source")
	}
}

func TestImmutableFieldChangeIsAnError(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	cfg := parseCfg(t, res, reg, "folders:\n  - path: /data/x\n    kind: movie\n")
	e := New(f.client(t), reg, res, nil, true)
	if rep := run(t, e, cfg); !rep.OK() {
		t.Fatal(rep.Text())
	}
	bad := parseCfg(t, res, reg, "folders:\n  - path: /data/x\n    kind: show\n")
	rep := run(t, e, bad)
	if rep.OK() || !strings.Contains(rep.Errors[0].Message, "cannot be changed") {
		t.Fatalf("want immutable error:\n%s", rep.Text())
	}
}

func TestVerifyWarnsWhenServerIgnoresField(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	f.collections["/sources"].ignore["priority"] = true
	cfg := parseCfg(t, res, reg, "sources:\n  - name: s\n    priority: 7\n")
	rep := run(t, New(f.client(t), reg, res, nil, true), cfg)
	if !rep.OK() || !strings.Contains(strings.Join(rep.Warnings, "|"), "did not keep priority") {
		t.Fatalf("want verify warning:\n%s", rep.Text())
	}
	strict := parseCfg(t, res, reg, "options:\n  strict: true\nsources:\n  - name: s2\n    priority: 7\n")
	rep = run(t, New(f.client(t), reg, res, nil, true), strict)
	if rep.OK() {
		t.Fatalf("strict mode must fail:\n%s", rep.Text())
	}
}

func TestUnknownFieldWarnsAndStrictFails(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	f.collections["/sources"].items = append(f.collections["/sources"].items, jsonx.Object{"id": raw(`5`), "name": raw(`"seed"`), "priority": raw(`1`), "state": raw(`"enabled"`)})
	cfg := parseCfg(t, res, reg, "sources:\n  - name: seed\n    priorty: 3\n")
	rep := run(t, New(f.client(t), reg, res, nil, false), cfg)
	if len(rep.Warnings) == 0 || !strings.Contains(rep.Warnings[0], "priorty") {
		t.Fatalf("want unknown field warning:\n%s", rep.Text())
	}
	strict := parseCfg(t, res, reg, "options:\n  strict: true\nsources:\n  - name: seed\n    priorty: 3\n")
	if rep := run(t, New(f.client(t), reg, res, nil, false), strict); rep.OK() {
		t.Fatalf("strict must fail:\n%s", rep.Text())
	}
}

func TestNestedObjectOmissionWarns(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	f.collections["/sources"].items = append(f.collections["/sources"].items, jsonx.Object{
		"id": raw(`4`), "name": raw(`"nested"`), "state": raw(`"enabled"`),
		"use_for": raw(`{"feed":true,"auto_search":true}`),
	})
	cfg := parseCfg(t, res, reg, "sources:\n  - name: nested\n    use_for:\n      feed: false\n")
	rep := run(t, New(f.client(t), reg, res, nil, false), cfg)
	found := false
	for _, w := range rep.Warnings {
		if strings.Contains(w, "use_for omits auto_search") {
			found = true
		}
	}
	if !found {
		t.Fatalf("want nested omission warning:\n%s", rep.Text())
	}
}

func TestSingletonWrappedViewAndLiteralSecretWarning(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	cfg := parseCfg(t, res, reg, "naming:\n  episode_pattern: x\nsearch:\n  token: plaintext-token\n")
	e := New(f.client(t), reg, res, nil, true)
	rep := run(t, e, cfg)
	if !rep.OK() {
		t.Fatal(rep.Text())
	}
	if jsonx.Scalar(f.singletons["/settings/naming"]["episode_pattern"]) != "x" {
		t.Fatalf("naming not written")
	}
	literal := false
	for _, w := range rep.Warnings {
		if strings.Contains(w, "written literally") {
			literal = true
		}
	}
	if !literal {
		t.Fatalf("want literal secret warning:\n%s", rep.Text())
	}
	if strings.Contains(rep.Text(), "plaintext-token") {
		t.Fatalf("literal secret leaked in report")
	}
}

func TestMissingRefIsAnError(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	cfg := parseCfg(t, res, reg, "folders:\n  - path: /a\n    kind: movie\n    default_pick_rules_id: ${ref:pickRules/Nope}\n")
	rep := run(t, New(f.client(t), reg, res, nil, true), cfg)
	if rep.OK() || !strings.Contains(rep.Errors[0].Message, "no pickRules with name") {
		t.Fatalf("want ref error:\n%s", rep.Text())
	}
}

func TestMissingEnvSecretIsAnErrorAndNothingIsWritten(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	cfg := parseCfg(t, res, reg, "sources:\n  - name: a\n    api_key: ${env:ABSENT}\n")
	rep := run(t, New(f.client(t), reg, res, nil, true), cfg)
	if rep.OK() || f.writes() != 0 {
		t.Fatalf("want error and no writes:\n%s", rep.Text())
	}
}

func TestDuplicateKeyInConfigIsAnError(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	cfg := parseCfg(t, res, reg, "sources:\n  - name: a\n  - name: a\n")
	rep := run(t, New(f.client(t), reg, res, nil, true), cfg)
	if rep.OK() {
		t.Fatalf("duplicate must fail:\n%s", rep.Text())
	}
}

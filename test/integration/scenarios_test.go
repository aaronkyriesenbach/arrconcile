package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"holyarrs-declarative/internal/jsonx"
)

const baseResources = `
pickRules:
  - name: Mine
    extends: Standard
    body:
      good_enough_at: 1080p_bluray
      min_points: 5

libraryFolders:
  - path: /data/movies
    kind: movie
    label: Movies
    default_pick_rules_id: ${ref:pickRules/Mine}
  - path: /data/tv
    kind: show
    label: TV Shows
    default_pick_rules_id: ${ref:pickRules/Standard}

downloaders:
  - name: usenet
    kind: sabnzbd
    url: http://sab:8080
    secret: ${env:SAB_API_KEY}
    allow_local_network: true

sources:
  - name: tz
    format: torznab
    protocol: torrent
    url: http://fakeindexer:9117/api
    api_key: ${file:%s}
    kinds: [movie, tv]
    priority: 10
    allow_local_network: true
  - name: nzb
    format: newznab
    protocol: usenet
    url: http://fakeindexer:9117/api
    api_key: ${env:NZB_API_KEY}
    allow_local_network: true
    state: disabled

naming:
  episode_pattern: "{title} - S{season}E{episode}"
  season_folders: true
`

var baseEnv = env{"SAB_API_KEY": "sab-secret-value-123", "NZB_API_KEY": "nzb-secret-value-456"}

func resetNaming(t *testing.T) {
	t.Helper()
	call(t, "PUT", "/settings/naming", `{"episode_pattern":""}`)
}

func setup(t *testing.T) (cfg string, tzKey string) {
	t.Helper()
	wipe(t)
	resetNaming(t)
	tzKey = writeSecret(t, "tz-secret-key-1")
	cfg = writeConfig(t, strings.Replace(baseResources, "%s", tzKey, 1))
	t.Cleanup(func() {
		wipe(t)
		resetNaming(t)
	})
	return cfg, tzKey
}

func TestFreshApplyConvergesAndIsIdempotent(t *testing.T) {
	cfg, _ := setup(t)
	rep, code := plan(t, baseEnv, cfg)
	if code != 2 || rep.drift() == 0 {
		t.Fatalf("a fresh server must show drift, exit %d: %+v", code, rep.Changes)
	}
	for _, want := range [][2]string{{"create", "pickRules"}, {"create", "libraryFolders"}, {"create", "downloaders"}, {"create", "sources"}} {
		if !rep.has(want[0], want[1], "") {
			t.Fatalf("plan lacks %v: %+v", want, rep.Changes)
		}
	}
	applied := apply(t, baseEnv, cfg)
	if len(applied.Errors) != 0 || len(applied.Warnings) != 0 {
		t.Fatalf("apply should be clean: %+v %v", applied.Errors, applied.Warnings)
	}
	again, code := plan(t, baseEnv, cfg)
	if code != 0 || again.drift() != 0 || len(again.Changes) != 0 {
		t.Fatalf("converged state must plan clean, exit %d: %+v", code, again.Changes)
	}
	second := apply(t, baseEnv, cfg)
	if second.drift() != 0 {
		t.Fatalf("second apply drifted: %+v", second.Changes)
	}
	if mine := findByName(t, "/pick-rules", "pick_rules", "Mine"); mine == nil {
		t.Fatal("pick rule Mine missing")
	}
	folder := listItems(t, "/library-folders", "library_folders")
	if len(folder) != 2 || jsonx.Scalar(folder[0]["default_pick_rules_id"]) == "" || jsonx.Scalar(folder[0]["default_pick_rules_id"]) == "null" {
		t.Fatalf("references were not resolved: %+v", folder)
	}
	nzb := findByName(t, "/sources", "sources", "nzb")
	if jsonx.Scalar(nzb["state"]) != "disabled" {
		t.Fatalf("nzb should be disabled: %s", nzb.Raw())
	}
}

func TestDriftFromTheUIIsCorrected(t *testing.T) {
	cfg, _ := setup(t)
	apply(t, baseEnv, cfg)
	tz := findByName(t, "/sources", "sources", "tz")
	id := jsonx.Scalar(tz["id"])
	call(t, "PUT", "/sources/"+id, `{"name":"tz","priority":3,"min_seeders":9}`)
	call(t, "POST", "/sources/"+jsonx.Scalar(findByName(t, "/sources", "sources", "nzb")["id"])+"/resume", "")
	rep, code := plan(t, baseEnv, cfg)
	if code != 2 || !rep.has("update", "sources", "tz") || !rep.has("update", "sources", "nzb") {
		t.Fatalf("drift not detected (exit %d): %+v", code, rep.Changes)
	}
	apply(t, baseEnv, cfg)
	tz = findByName(t, "/sources", "sources", "tz")
	if jsonx.Scalar(tz["priority"]) != "10" {
		t.Fatalf("priority not restored: %s", tz["priority"])
	}
	if jsonx.Scalar(findByName(t, "/sources", "sources", "nzb")["state"]) != "disabled" {
		t.Fatal("state not restored")
	}
	if rep, code := plan(t, baseEnv, cfg); code != 0 || rep.drift() != 0 {
		t.Fatalf("still drifting: %+v", rep.Changes)
	}
}

func TestSecretsReachTheServerAndRotate(t *testing.T) {
	cfg, tzKey := setup(t)
	apply(t, baseEnv, cfg)
	id := jsonx.Scalar(findByName(t, "/sources", "sources", "tz")["id"])
	call(t, "POST", "/sources/"+id+"/test", "")
	if !strings.Contains(fakeIndexerLog(t), "apikey=tz-secret-key-1") {
		t.Fatal("the indexer never saw the key from the file")
	}
	if err := os.WriteFile(tzKey, []byte("tz-rotated-key-2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	apply(t, baseEnv, cfg)
	call(t, "POST", "/sources/"+id+"/test", "")
	if !strings.Contains(fakeIndexerLog(t), "apikey=tz-rotated-key-2") {
		t.Fatal("the rotated key did not reach the server")
	}
	downloader := findByName(t, "/downloaders", "downloaders", "usenet")
	if jsonx.Scalar(downloader["secret"]) != "••••••••" {
		t.Fatalf("the downloader secret should be stored and masked: %s", downloader["secret"])
	}
}

func TestSecretsNeverAppearInOutput(t *testing.T) {
	cfg, _ := setup(t)
	for _, args := range [][]string{{"plan", "-config", cfg}, {"apply", "-config", cfg}, {"apply", "-json", "-config", cfg}, {"validate", "-config", cfg}} {
		res := runTool(t, baseEnv, args...)
		all := res.Stdout + res.Stderr
		for _, secret := range []string{"sab-secret-value-123", "nzb-secret-value-456", "tz-secret-key-1"} {
			if strings.Contains(all, secret) {
				t.Fatalf("%v leaked %q:\n%s", args, secret, all)
			}
		}
	}
}

func TestMissingSecretFailsBeforeWriting(t *testing.T) {
	cfg, _ := setup(t)
	res := runTool(t, env{"SAB_API_KEY": "x"}, "apply", "-config", cfg)
	if res.Code == 0 {
		t.Fatalf("missing NZB_API_KEY must fail:\n%s", res.Stdout)
	}
	if got := listItems(t, "/sources", "sources"); len(got) != 0 {
		t.Fatalf("sources were written even though a secret was missing: %d", len(got))
	}
	if !strings.Contains(res.Stdout+res.Stderr, "NZB_API_KEY") {
		t.Fatalf("the error should name the variable:\n%s%s", res.Stdout, res.Stderr)
	}
}

func TestPruneIsOffByDefaultAndOptIn(t *testing.T) {
	cfg, _ := setup(t)
	apply(t, baseEnv, cfg)
	call(t, "POST", "/sources", `{"name":"stray","format":"site","site":"yts","protocol":"torrent"}`)
	apply(t, baseEnv, cfg)
	if findByName(t, "/sources", "sources", "stray") == nil {
		t.Fatal("a stray source must survive when prune is off")
	}
	pruneCfg := filepath.Join(t.TempDir(), "prune.yaml")
	body, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pruneCfg, append(body, []byte("\nprune:\n  sources: true\n  pickRules: true\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, code := plan(t, baseEnv, pruneCfg)
	if code != 2 || !rep.has("delete", "sources", "stray") {
		t.Fatalf("plan should list the delete (exit %d): %+v", code, rep.Changes)
	}
	if findByName(t, "/sources", "sources", "stray") == nil {
		t.Fatal("plan must not delete")
	}
	for _, c := range rep.Changes {
		if c.Op == "delete" && c.Resource == "pickRules" {
			t.Fatalf("presets must never be pruned: %+v", c)
		}
	}
	apply(t, baseEnv, pruneCfg)
	if findByName(t, "/sources", "sources", "stray") != nil {
		t.Fatal("prune did not delete the stray source")
	}
	if findByName(t, "/sources", "sources", "tz") == nil || findByName(t, "/pick-rules", "pick_rules", "Standard") == nil {
		t.Fatal("prune removed something it should not have")
	}
}

func TestUnknownFieldsAndIgnoredValuesAreReported(t *testing.T) {
	setup(t)
	cfg := writeConfig(t, "sources:\n  - name: typo\n    format: site\n    site: yts\n    protocol: torrent\n    priorty: 5\n")
	rep, _ := plan(t, nil, cfg)
	if !rep.warned("priorty") {
		t.Fatalf("a typo should be reported: %v", rep.Warnings)
	}
	strict := writeConfig(t, "options:\n  strict: true\nsources:\n  - name: typo\n    format: site\n    site: yts\n    protocol: torrent\n    priorty: 5\n")
	res := runTool(t, nil, "plan", "-json", "-config", strict)
	if res.Code != 1 {
		t.Fatalf("strict mode must fail, got exit %d:\n%s", res.Code, res.Stdout)
	}
	if got := listItems(t, "/sources", "sources"); len(got) != 0 {
		t.Fatal("nothing should have been created")
	}
}

func TestEditorSchemaAndOfflineValidation(t *testing.T) {
	cfg, _ := setup(t)
	if res := runTool(t, baseEnv, "validate", "-live", "-config", cfg); res.Code != 0 {
		t.Fatalf("validate -live failed:\n%s%s", res.Stdout, res.Stderr)
	}
	bad := writeConfig(t, "sourcez: []\n")
	if res := runTool(t, nil, "validate", "-config", bad); res.Code == 0 {
		t.Fatal("an unknown top-level key must fail validation")
	}
	res := runTool(t, nil, "schema", "-live", "-config", cfg)
	if res.Code != 0 {
		t.Fatalf("schema failed: %s", res.Stderr)
	}
	root, err := jsonx.ParseObject([]byte(res.Stdout))
	if err != nil {
		t.Fatal(err)
	}
	props, _ := jsonx.ParseObject(root["properties"])
	for _, k := range []string{"sources", "downloaders", "naming", "libraryFolders", "pickRules"} {
		if _, ok := props[k]; !ok {
			t.Fatalf("schema lacks %s", k)
		}
	}
	srcSchema, _ := jsonx.ParseObject(props["sources"])
	items, _ := jsonx.ParseObject(srcSchema["items"])
	itemProps, _ := jsonx.ParseObject(items["properties"])
	if _, ok := itemProps["use_for"]; !ok || len(itemProps) < 10 {
		t.Fatalf("the live API description should supply the source fields, got %d", len(itemProps))
	}
}

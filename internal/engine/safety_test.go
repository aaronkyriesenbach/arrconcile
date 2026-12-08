package engine

import (
	"strings"
	"testing"

	"holyarrs-declarative/internal/jsonx"
)

func TestPruneNeverRunsWhenAnEntryOfThatResourceFailed(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	f.collections["/folders"].items = append(f.collections["/folders"].items, jsonx.Object{
		"id": raw(`3`), "path": raw(`"/data/tv"`), "kind": raw(`"show"`),
	})
	f.collections["/folders"].items = append(f.collections["/folders"].items, jsonx.Object{
		"id": raw(`4`), "path": raw(`"/data/movies"`), "kind": raw(`"movie"`),
	})
	cfg := parseCfg(t, res, reg, "prune:\n  folders: true\nfolders:\n  - path: /data/tv\n    kind: show\n    default_pick_rules_id: ${ref:pickRules/DoesNotExist}\n")
	rep := run(t, New(f.client(t), reg, res, nil, true), cfg)
	if rep.OK() {
		t.Fatalf("the unresolvable reference must be reported:\n%s", rep.Text())
	}
	if f.count("DELETE") != 0 || len(f.collections["/folders"].items) != 2 {
		t.Fatalf("a failed entry must never cause a delete:\n%s", rep.Text())
	}
	if !strings.Contains(strings.Join(rep.Warnings, "|"), "not pruning") {
		t.Fatalf("the skipped prune should be explained: %v", rep.Warnings)
	}
}

func TestPruneStillRunsForResourcesWithoutFailures(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	f.collections["/sources"].items = append(f.collections["/sources"].items, jsonx.Object{
		"id": raw(`9`), "name": raw(`"stray"`), "state": raw(`"enabled"`),
	})
	cfg := parseCfg(t, res, reg, "prune:\n  sources: true\nsources:\n  - name: keep\nfolders:\n  - path: /x\n    kind: movie\n    default_pick_rules_id: ${ref:pickRules/Nope}\n")
	rep := run(t, New(f.client(t), reg, res, nil, true), cfg)
	if rep.OK() {
		t.Fatalf("the folder failure must be reported:\n%s", rep.Text())
	}
	for _, it := range f.collections["/sources"].items {
		if jsonx.Scalar(it["name"]) == "stray" {
			t.Fatalf("sources had no failures, so the stray source should have been pruned:\n%s", rep.Text())
		}
	}
}

func TestDuplicateKeysInTheServerViewStopTheResource(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	f.collections["/sources"].items = append(f.collections["/sources"].items,
		jsonx.Object{"id": raw(`1`), "name": raw(`"pod"`), "state": raw(`"enabled"`)},
		jsonx.Object{"id": raw(`2`), "name": raw(`"POD"`), "state": raw(`"enabled"`)},
	)
	cfg := parseCfg(t, res, reg, "prune:\n  sources: true\nsources:\n  - name: pod\n    priority: 5\n")
	rep := run(t, New(f.client(t), reg, res, nil, true), cfg)
	if rep.OK() || !strings.Contains(rep.Errors[0].Message, "differ only by case or spaces") {
		t.Fatalf("want an error about the ambiguous entries:\n%s", rep.Text())
	}
	if f.writes() != 0 {
		t.Fatalf("nothing may be written when the view is ambiguous, got %d writes", f.writes())
	}
}

func TestCaseOnlyNameDifferencesDoNotRename(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	f.collections["/sources"].items = append(f.collections["/sources"].items, jsonx.Object{
		"id": raw(`7`), "name": raw(`"My Source"`), "state": raw(`"enabled"`), "priority": raw(`25`),
	})
	cfg := parseCfg(t, res, reg, "sources:\n  - name: my source\n    priority: 25\n")
	rep := run(t, New(f.client(t), reg, res, nil, true), cfg)
	if rep.Drift() != 0 || f.writes() != 0 {
		t.Fatalf("a case-only name difference is not drift:\n%s", rep.Text())
	}
}

func TestSecretsThatLookLikeReferencesAreNotResolved(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(map[string]string{"TRICKY": "${ref:pickRules/Standard}"})
	cfg := parseCfg(t, res, reg, "sources:\n  - name: s\n    api_key: ${env:TRICKY}\n")
	rep := run(t, New(f.client(t), reg, res, nil, true), cfg)
	if !rep.OK() {
		t.Fatalf("a secret value is data, not a reference:\n%s", rep.Text())
	}
	if got := jsonx.Scalar(f.collections["/sources"].items[0]["api_key"]); got != "${ref:pickRules/Standard}" {
		t.Fatalf("the secret was altered: %q", got)
	}
}

func TestLiteralSecretsAreRedactedFromWarningsAndErrors(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	cfg := parseCfg(t, res, reg, "search:\n  token: literal-secret-value\nsources:\n  - name: s\n    api_key: literal-api-key-value\n    ref_typo: literal-api-key-value\n")
	rep := run(t, New(f.client(t), reg, res, nil, true), cfg)
	text := rep.Text()
	if strings.Contains(text, "literal-secret-value") || strings.Contains(text, "literal-api-key-value") {
		t.Fatalf("a literal secret appeared in the report:\n%s", text)
	}
}

func TestUrlsInDiffsHideQueryStringsAndPasswords(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	f.collections["/sources"].items = append(f.collections["/sources"].items, jsonx.Object{
		"id": raw(`7`), "name": raw(`"u"`), "state": raw(`"enabled"`), "url": raw(`"http://old.example/api"`),
	})
	cfg := parseCfg(t, res, reg, "sources:\n  - name: u\n    url: https://user:hunter2@new.example/api?apikey=abc123\n")
	rep := run(t, New(f.client(t), reg, res, nil, false), cfg)
	text := rep.Text()
	if strings.Contains(text, "hunter2") || strings.Contains(text, "abc123") {
		t.Fatalf("a URL credential appeared in the report:\n%s", text)
	}
	if !strings.Contains(text, "new.example") {
		t.Fatalf("the host should still show:\n%s", text)
	}
}

func TestEntriesWithoutAnIDAreAnErrorNotARequestToTheCollection(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	f.collections["/sources"].items = append(f.collections["/sources"].items, jsonx.Object{
		"name": raw(`"noid"`), "state": raw(`"enabled"`), "priority": raw(`1`),
	})
	cfg := parseCfg(t, res, reg, "sources:\n  - name: noid\n    priority: 9\n")
	rep := run(t, New(f.client(t), reg, res, nil, true), cfg)
	if rep.OK() || f.writes() != 0 {
		t.Fatalf("a missing id must be an error before any write:\n%s", rep.Text())
	}
}

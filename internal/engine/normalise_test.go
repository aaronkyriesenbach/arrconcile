package engine

import (
	"strings"
	"testing"

	"holyarrs-declarative/internal/jsonx"
)

func TestNamesMatchIgnoringCaseAndSpaces(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	f.collections["/sources"].items = append(f.collections["/sources"].items, jsonx.Object{
		"id": raw(`7`), "name": raw(`"My Source"`), "state": raw(`"enabled"`), "priority": raw(`25`),
	})
	cfg := parseCfg(t, res, reg, "sources:\n  - name: \"  my source \"\n    priority: 25\n")
	rep := run(t, New(f.client(t), reg, res, nil, true), cfg)
	if !rep.OK() {
		t.Fatalf("errors: %s", rep.Text())
	}
	for _, c := range rep.Changes {
		if c.Op == "create" {
			t.Fatalf("a name differing only in case or spaces must not create a duplicate:\n%s", rep.Text())
		}
	}
	if len(f.collections["/sources"].items) != 1 {
		t.Fatalf("duplicate created: %d items", len(f.collections["/sources"].items))
	}
}

func TestReferencesIgnoreCase(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	cfg := parseCfg(t, res, reg, "folders:\n  - path: /a\n    kind: movie\n    default_pick_rules_id: ${ref:pickRules/standard}\n")
	rep := run(t, New(f.client(t), reg, res, nil, true), cfg)
	if !rep.OK() {
		t.Fatalf("errors: %s", rep.Text())
	}
	if jsonx.Scalar(f.collections["/folders"].items[0]["default_pick_rules_id"]) != "1" {
		t.Fatalf("ref not resolved: %s", f.collections["/folders"].items[0].Raw())
	}
}

func TestPathKeysAreCleaned(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	f.collections["/folders"].items = append(f.collections["/folders"].items, jsonx.Object{
		"id": raw(`3`), "path": raw(`"/data/tv"`), "kind": raw(`"show"`),
	})
	cfg := parseCfg(t, res, reg, "folders:\n  - path: /data/tv/\n    kind: show\n")
	rep := run(t, New(f.client(t), reg, res, nil, false), cfg)
	for _, c := range rep.Changes {
		if c.Op == "create" {
			t.Fatalf("a trailing slash must not make a new folder:\n%s", rep.Text())
		}
	}
}

func TestNormalisedValuesProduceGuidance(t *testing.T) {
	f := testServer(t)
	reg := testRegistry(t)
	res := testResolver(nil)
	f.collections["/sources"].ignore["priority"] = true
	cfg := parseCfg(t, res, reg, "sources:\n  - name: s\n    priority: 9\n")
	rep := run(t, New(f.client(t), reg, res, nil, true), cfg)
	joined := strings.Join(rep.Warnings, "|")
	if !strings.Contains(joined, "priority (HolyArrs has 25)") || !strings.Contains(joined, "the way HolyArrs stores it") {
		t.Fatalf("want guidance with the stored value:\n%s", rep.Text())
	}
}

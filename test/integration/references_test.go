package integration

import (
	"testing"

	"holyarrs-declarative/internal/jsonx"
)

const listsConfig = `
pickRules:
  - name: Lists
    extends: Standard
    body:
      min_points: 2

libraryFolders:
  - path: /data/movies
    kind: movie
    label: Movies
    default_pick_rules_id: ${ref:pickRules/Lists}

outsideLists:
  - name: weekly
    kind: tmdb_list
    ref: "8133"
    enabled: false
    library_folder_id: ${ref:libraryFolders//data/movies}
    pick_rules_id: ${ref:pickRules/lists}
    sync_every_hours: 24
`

func TestReferencesBetweenResourcesResolveAndConverge(t *testing.T) {
	wipe(t)
	t.Cleanup(func() { wipe(t) })
	cfg := writeConfig(t, listsConfig)
	rep, code := plan(t, nil, cfg)
	if code != 2 || len(rep.Errors) != 0 {
		t.Fatalf("plan failed (exit %d): %+v", code, rep.Errors)
	}
	for _, res := range []string{"pickRules", "libraryFolders", "outsideLists"} {
		if !rep.has("create", res, "") {
			t.Fatalf("plan should create %s even though it refers to items that do not exist yet: %+v", res, rep.Changes)
		}
	}
	applied := apply(t, nil, cfg)
	if len(applied.Warnings) != 0 {
		t.Fatalf("warnings: %v", applied.Warnings)
	}
	lists := listItems(t, "/outside-lists", "outside_lists")
	folders := listItems(t, "/library-folders", "library_folders")
	rule := findByName(t, "/pick-rules", "pick_rules", "Lists")
	if len(lists) != 1 || len(folders) != 1 || rule == nil {
		t.Fatalf("missing items: %d lists, %d folders", len(lists), len(folders))
	}
	if jsonx.Scalar(lists[0]["library_folder_id"]) != jsonx.Scalar(folders[0]["id"]) || jsonx.Scalar(lists[0]["pick_rules_id"]) != jsonx.Scalar(rule["id"]) {
		t.Fatalf("references not resolved: %s", lists[0].Raw())
	}
	if jsonx.Scalar(folders[0]["default_pick_rules_id"]) != jsonx.Scalar(rule["id"]) {
		t.Fatalf("folder default rule not resolved: %s", folders[0].Raw())
	}
	if again, code := plan(t, nil, cfg); code != 0 || again.drift() != 0 {
		t.Fatalf("must converge: %+v", again.Changes)
	}
}

func TestNullClearsAPickRuleReference(t *testing.T) {
	wipe(t)
	t.Cleanup(func() { wipe(t) })
	apply(t, nil, writeConfig(t, "libraryFolders:\n  - path: /data/tv\n    kind: show\n    default_pick_rules_id: ${ref:pickRules/Standard}\n"))
	folder := listItems(t, "/library-folders", "library_folders")[0]
	if jsonx.Scalar(folder["default_pick_rules_id"]) == "null" {
		t.Fatal("setup failed to set the rule")
	}
	clear := writeConfig(t, "libraryFolders:\n  - path: /data/tv\n    kind: show\n    default_pick_rules_id: null\n")
	rep, code := plan(t, nil, clear)
	if code != 2 || !rep.has("update", "libraryFolders", "") {
		t.Fatalf("clearing should show a change (exit %d): %+v", code, rep.Changes)
	}
	apply(t, nil, clear)
	if got := jsonx.Scalar(listItems(t, "/library-folders", "library_folders")[0]["default_pick_rules_id"]); got != "null" {
		t.Fatalf("the rule was not cleared: %s", got)
	}
	if rep, code := plan(t, nil, clear); code != 0 || rep.drift() != 0 {
		t.Fatalf("must converge: %+v", rep.Changes)
	}
}

func TestFolderPathVariantsMatchTheSameFolder(t *testing.T) {
	wipe(t)
	t.Cleanup(func() { wipe(t) })
	apply(t, nil, writeConfig(t, "libraryFolders:\n  - path: /data/tv\n    kind: show\n"))
	slash := writeConfig(t, "libraryFolders:\n  - path: /data/tv/\n    kind: show\n")
	rep, code := plan(t, nil, slash)
	if code != 0 || rep.drift() != 0 {
		t.Fatalf("a trailing slash is the same folder (exit %d): %+v", code, rep.Changes)
	}
}

func TestChangingAnImmutableFieldIsRefused(t *testing.T) {
	wipe(t)
	t.Cleanup(func() { wipe(t) })
	apply(t, nil, writeConfig(t, "libraryFolders:\n  - path: /data/tv\n    kind: show\n"))
	res := runTool(t, nil, "apply", "-json", "-config", writeConfig(t, "libraryFolders:\n  - path: /data/tv\n    kind: movie\n"))
	if res.Code != 1 {
		t.Fatalf("changing kind must fail, got exit %d\n%s", res.Code, res.Stdout)
	}
	if got := jsonx.Scalar(listItems(t, "/library-folders", "library_folders")[0]["kind"]); got != "show" {
		t.Fatalf("the folder was changed: %s", got)
	}
}

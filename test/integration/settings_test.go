package integration

import (
	"strings"
	"testing"

	"holyarrs-declarative/internal/jsonx"
	"holyarrs-declarative/internal/manifest"
)

func settingsResource(t *testing.T, name string) *manifest.Resource {
	t.Helper()
	reg, err := manifest.Default()
	if err != nil {
		t.Fatal(err)
	}
	r, ok := reg.Get(name)
	if !ok {
		t.Fatalf("no resource %s", name)
	}
	return r
}

func TestNestedSettingsObjectsApplyAsWritten(t *testing.T) {
	setup(t)
	r := settingsResource(t, "titleDefaults")
	original := singletonView(t, r)
	movie, err := jsonx.ParseObject(original["movie"])
	if err != nil {
		t.Fatal(err)
	}
	flipped := movie.Clone()
	if string(movie["keep_up_to_date"]) == "true" {
		flipped["keep_up_to_date"] = []byte("false")
	} else {
		flipped["keep_up_to_date"] = []byte("true")
	}
	cfg := writeConfig(t, "titleDefaults:\n  movie: "+string(flipped.Raw())+"\n")
	rep, code := plan(t, nil, cfg)
	if code != 2 || !rep.has("update", "titleDefaults", "") {
		t.Fatalf("flipping a nested value must show drift (exit %d): %+v %+v", code, rep.Changes, rep.Errors)
	}
	applied := apply(t, nil, cfg)
	if len(applied.Warnings) != 0 {
		t.Fatalf("warnings: %v", applied.Warnings)
	}
	after := singletonView(t, r)
	if !jsonx.Subset(flipped.Raw(), after["movie"], true) {
		t.Fatalf("nested object not applied: %s", after["movie"])
	}
	if !jsonx.Subset(original["show"], after["show"], true) {
		t.Fatalf("the show object must be untouched: %s", after["show"])
	}
	restore := writeConfig(t, "titleDefaults:\n  movie: "+string(movie.Raw())+"\n")
	apply(t, nil, restore)
	if final := singletonView(t, r); !jsonx.Subset(movie.Raw(), final["movie"], true) {
		t.Fatalf("not restored: %s", final["movie"])
	}
}

func TestNumberAndEnumSettingsApply(t *testing.T) {
	setup(t)
	r := settingsResource(t, "alertSettings")
	original := singletonView(t, r)
	cfg := writeConfig(t, "alertSettings:\n  each_limit: 31\n  pack_alerts: each\n")
	apply(t, nil, cfg)
	after := singletonView(t, r)
	if jsonx.Scalar(after["each_limit"]) != "31" || jsonx.Scalar(after["pack_alerts"]) != "each" {
		t.Fatalf("not applied: %s", after.Raw())
	}
	if rep, code := plan(t, nil, cfg); code != 0 || rep.drift() != 0 {
		t.Fatalf("still drifting: %+v", rep.Changes)
	}
	restore := writeConfig(t, "alertSettings:\n  each_limit: "+jsonx.Scalar(original["each_limit"])+"\n  pack_alerts: "+jsonx.Scalar(original["pack_alerts"])+"\n")
	apply(t, nil, restore)
	if jsonx.Scalar(singletonView(t, r)["each_limit"]) != jsonx.Scalar(original["each_limit"]) {
		t.Fatal("not restored")
	}
}

func TestDefaultTracksNeedALanguageWhenEnabled(t *testing.T) {
	setup(t)
	r := settingsResource(t, "defaultTracks")
	original := singletonView(t, r)
	cfg := writeConfig(t, "defaultTracks:\n  enabled: true\n  audio: [en]\n  subtitles: [en]\n")
	apply(t, nil, cfg)
	after := singletonView(t, r)
	if jsonx.Scalar(after["enabled"]) != "true" || !jsonx.Subset([]byte(`["en"]`), after["audio"], true) {
		t.Fatalf("not applied: %s", after.Raw())
	}
	if rep, code := plan(t, nil, cfg); code != 0 || rep.drift() != 0 {
		t.Fatalf("still drifting: %+v", rep.Changes)
	}
	apply(t, nil, writeConfig(t, "defaultTracks: "+string(original.Raw())+"\n"))
	if jsonx.Scalar(singletonView(t, r)["enabled"]) != "false" {
		t.Fatal("not restored")
	}
}

func TestImportFoldersList(t *testing.T) {
	setup(t)
	r := settingsResource(t, "importFolders")
	cfg := writeConfig(t, "importFolders:\n  extra_folders: [/data/downloads]\n")
	apply(t, nil, cfg)
	if !jsonx.Subset([]byte(`["/data/downloads"]`), singletonView(t, r)["extra_folders"], true) {
		t.Fatalf("not applied: %s", singletonView(t, r).Raw())
	}
	if rep, code := plan(t, nil, cfg); code != 0 || rep.drift() != 0 {
		t.Fatalf("still drifting: %+v", rep.Changes)
	}
	apply(t, nil, writeConfig(t, "importFolders:\n  extra_folders: []\n"))
	if !jsonx.Subset([]byte(`[]`), singletonView(t, r)["extra_folders"], true) {
		t.Fatal("not restored")
	}
}

func TestMetadataModeAndKeys(t *testing.T) {
	setup(t)
	r := settingsResource(t, "metadata")
	original := getObject(t, r.Path)
	keyEnv := env{"TMDB_TEST_TOKEN": "tmdb-test-token-value"}
	cfg := writeConfig(t, "metadata:\n  mode: own\n  keys:\n    tmdb_token: ${env:TMDB_TEST_TOKEN}\n")
	applied := apply(t, keyEnv, cfg)
	if len(applied.Warnings) != 0 {
		t.Fatalf("warnings: %v", applied.Warnings)
	}
	after := getObject(t, r.Path)
	keys, _ := jsonx.ParseObject(after["keys"])
	if jsonx.Scalar(after["mode"]) != "own" || jsonx.Scalar(keys["tmdb_token"]) != "true" {
		t.Fatalf("not applied: %s", after.Raw())
	}
	if rep, code := plan(t, keyEnv, cfg); code != 0 || rep.drift() != 0 {
		t.Fatalf("still drifting: %+v", rep.Changes)
	}
	res := runTool(t, keyEnv, "apply", "-config", cfg)
	if res.Code != 0 || strings.Contains(res.Stdout+res.Stderr, "tmdb-test-token-value") {
		t.Fatalf("re-apply failed or leaked: %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	apply(t, nil, writeConfig(t, "metadata:\n  mode: "+jsonx.Scalar(original["mode"])+"\n  keys:\n    tmdb_token: \"\"\n"))
	final := getObject(t, r.Path)
	finalKeys, _ := jsonx.ParseObject(final["keys"])
	if jsonx.Scalar(final["mode"]) != jsonx.Scalar(original["mode"]) || jsonx.Scalar(finalKeys["tmdb_token"]) != "false" {
		t.Fatalf("not restored: %s", final.Raw())
	}
}

func TestSettingsChangesTakeEffectAndRevert(t *testing.T) {
	setup(t)
	cfg := writeConfig(t, "naming:\n  episode_pattern: \"{title} (x) {episode}\"\n  season_folders: false\n")
	rep, code := plan(t, nil, cfg)
	if code != 2 || !rep.has("update", "naming", "") {
		t.Fatalf("expected a naming change: %+v", rep.Changes)
	}
	apply(t, nil, cfg)
	naming := getObject(t, "/settings/naming")
	inner, _ := jsonx.ParseObject(naming["naming"])
	if jsonx.Scalar(inner["episode_pattern"]) != "{title} (x) {episode}" || jsonx.Scalar(inner["season_folders"]) != "false" {
		t.Fatalf("naming not applied: %s", inner.Raw())
	}
	if rep2, code := plan(t, nil, cfg); code != 0 || rep2.drift() != 0 {
		t.Fatalf("converged settings drift: %+v", rep2.Changes)
	}
}

func singletonView(t *testing.T, r *manifest.Resource) jsonx.Object {
	t.Helper()
	view := getObject(t, r.Path)
	if r.ViewPath != "" {
		inner, err := jsonx.ParseObject(view[r.ViewPath])
		if err != nil {
			t.Fatalf("view path %q: %v", r.ViewPath, err)
		}
		view = inner
	}
	for _, k := range r.ReadOnly {
		delete(view, k)
	}
	return view
}

func toggleableField(view jsonx.Object) (string, string) {
	for _, k := range view.SortedKeys() {
		switch strings.TrimSpace(string(view[k])) {
		case "true":
			return k, "false"
		case "false":
			return k, "true"
		}
	}
	return "", ""
}

func TestEverySingletonRoundTripsItsOwnView(t *testing.T) {
	reg, err := manifest.Default()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range reg.Ordered() {
		if r.Kind != manifest.Singleton {
			continue
		}
		t.Run(r.Name, func(t *testing.T) {
			view := singletonView(t, r)
			cfg := writeConfig(t, r.Name+": "+string(view.Raw())+"\n")
			rep, code := plan(t, nil, cfg)
			if len(rep.Errors) != 0 {
				t.Fatalf("plan errors: %+v", rep.Errors)
			}
			if code != 0 || rep.drift() != 0 {
				t.Fatalf("a view sent back unchanged must not drift (exit %d): %+v", code, rep.Changes)
			}
		})
	}
}

func TestEverySingletonWithABooleanAppliesAChangeAndRestores(t *testing.T) {
	reg, err := manifest.Default()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range reg.Ordered() {
		if r.Kind != manifest.Singleton {
			continue
		}
		t.Run(r.Name, func(t *testing.T) {
			original := singletonView(t, r)
			field, flipped := toggleableField(original)
			if field == "" || r.Name == "defaultTracks" {
				t.Skipf("%s has no top-level boolean; covered by a dedicated test", r.Name)
			}
			change := writeConfig(t, r.Name+":\n  "+field+": "+flipped+"\n")
			rep, code := plan(t, nil, change)
			if code != 2 || !rep.has("update", r.Name, "") {
				t.Fatalf("flipping %s must show drift (exit %d): %+v %+v", field, code, rep.Changes, rep.Errors)
			}
			applied := apply(t, nil, change)
			if len(applied.Warnings) != 0 {
				t.Fatalf("warnings: %v", applied.Warnings)
			}
			after := singletonView(t, r)
			if strings.TrimSpace(string(after[field])) != flipped {
				t.Fatalf("%s did not change: %s", field, after[field])
			}
			if rep2, code := plan(t, nil, change); code != 0 || rep2.drift() != 0 {
				t.Fatalf("applied change still drifts: %+v", rep2.Changes)
			}
			restore := writeConfig(t, r.Name+":\n  "+field+": "+strings.TrimSpace(string(original[field]))+"\n")
			apply(t, nil, restore)
			final := singletonView(t, r)
			if strings.TrimSpace(string(final[field])) != strings.TrimSpace(string(original[field])) {
				t.Fatalf("%s not restored", field)
			}
		})
	}
}

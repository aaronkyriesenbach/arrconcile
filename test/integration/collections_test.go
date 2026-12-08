package integration

import (
	"testing"

	"holyarrs-declarative/internal/jsonx"
)

type collectionCase struct {
	name     string
	section  string
	path     string
	listKey  string
	keyField string
	create   string
	update   string
	check    func(t *testing.T, item jsonx.Object)
	checkUp  func(t *testing.T, item jsonx.Object)
}

func itemByKey(t *testing.T, c collectionCase, key string) jsonx.Object {
	t.Helper()
	for _, it := range listItems(t, c.path, c.listKey) {
		if v, ok := jsonx.Get(it, c.keyField); ok && jsonx.Scalar(v) == key {
			return it
		}
	}
	return nil
}

func TestEveryCollectionCreatesUpdatesAndPrunes(t *testing.T) {
	cases := []collectionCase{
		{
			name: "downloader sabnzbd", section: "downloaders", path: "/downloaders", listKey: "downloaders", keyField: "name",
			create: "  - name: sab\n    kind: sabnzbd\n    url: http://sab:8080\n    secret: ${env:SAB_API_KEY}\n    allow_local_network: true\n    priority: 3\n    category: tv-hd\n",
			update: "  - name: sab\n    kind: sabnzbd\n    url: http://sab:8080\n    secret: ${env:SAB_API_KEY}\n    allow_local_network: true\n    priority: 4\n    category: tv-hd\n",
			check: func(t *testing.T, it jsonx.Object) {
				if jsonx.Scalar(it["priority"]) != "3" || jsonx.Scalar(it["secret"]) != "••••••••" {
					t.Fatalf("unexpected: %s", it.Raw())
				}
			},
			checkUp: func(t *testing.T, it jsonx.Object) {
				if jsonx.Scalar(it["priority"]) != "4" {
					t.Fatalf("not updated: %s", it.Raw())
				}
			},
		},
		{
			name: "downloader qbittorrent", section: "downloaders", path: "/downloaders", listKey: "downloaders", keyField: "name",
			create: "  - name: qbit\n    kind: qbittorrent\n    url: http://qbit:8080\n    username: admin\n    secret: ${env:SAB_API_KEY}\n    allow_local_network: true\n    tags: [alpha, beta]\n",
			update: "  - name: qbit\n    kind: qbittorrent\n    url: http://qbit:8080\n    username: admin2\n    secret: ${env:SAB_API_KEY}\n    allow_local_network: true\n    tags: [alpha, beta]\n",
			check: func(t *testing.T, it jsonx.Object) {
				if jsonx.Scalar(it["username"]) != "admin" {
					t.Fatalf("unexpected: %s", it.Raw())
				}
			},
			checkUp: func(t *testing.T, it jsonx.Object) {
				if jsonx.Scalar(it["username"]) != "admin2" {
					t.Fatalf("not updated: %s", it.Raw())
				}
			},
		},
		{
			name: "source with nested objects", section: "sources", path: "/sources", listKey: "sources", keyField: "name",
			create: "  - name: full\n    format: torznab\n    protocol: torrent\n    url: http://fakeindexer:9117/api\n    api_key: ${env:NZB_API_KEY}\n    allow_local_network: true\n    kinds: [movie]\n    tags: [a, b]\n    use_for:\n      feed: true\n      auto_search: false\n      hand_search: true\n",
			update: "  - name: full\n    format: torznab\n    protocol: torrent\n    url: http://fakeindexer:9117/api\n    api_key: ${env:NZB_API_KEY}\n    allow_local_network: true\n    kinds: [movie]\n    tags: [a, b]\n    use_for:\n      feed: false\n      auto_search: false\n      hand_search: true\n",
			check: func(t *testing.T, it jsonx.Object) {
				if !jsonx.Subset([]byte(`{"feed":true,"auto_search":false,"hand_search":true}`), it["use_for"], true) {
					t.Fatalf("use_for wrong: %s", it["use_for"])
				}
			},
			checkUp: func(t *testing.T, it jsonx.Object) {
				if !jsonx.Subset([]byte(`{"feed":false,"auto_search":false,"hand_search":true}`), it["use_for"], true) {
					t.Fatalf("use_for not updated: %s", it["use_for"])
				}
			},
		},
		{
			name: "media server jellyfin", section: "mediaServers", path: "/media-servers", listKey: "media_servers", keyField: "name",
			create: "  - name: jf\n    kind: jellyfin\n    url: http://jellyfin:8096\n    token: ${env:SAB_API_KEY}\n    enabled: false\n    allow_local_network: true\n    on_import: true\n",
			update: "  - name: jf\n    kind: jellyfin\n    url: http://jellyfin:8096\n    token: ${env:SAB_API_KEY}\n    enabled: false\n    allow_local_network: true\n    on_import: false\n",
			check: func(t *testing.T, it jsonx.Object) {
				if jsonx.Scalar(it["on_import"]) != "true" || jsonx.Scalar(it["enabled"]) != "false" {
					t.Fatalf("unexpected: %s", it.Raw())
				}
			},
			checkUp: func(t *testing.T, it jsonx.Object) {
				if jsonx.Scalar(it["on_import"]) != "false" {
					t.Fatalf("not updated: %s", it.Raw())
				}
			},
		},
		{
			name: "alert discord", section: "alerts", path: "/alerts", listKey: "alerts", keyField: "name",
			create: "  - name: disc\n    kind: discord\n    url: https://discord.com/api/webhooks/1/${env:SAB_API_KEY}\n    enabled: false\n    moments: [grab, import]\n    allow_local_network: false\n",
			update: "  - name: disc\n    kind: discord\n    url: https://discord.com/api/webhooks/1/${env:SAB_API_KEY}\n    enabled: false\n    moments: [grab, import, delete]\n    allow_local_network: false\n",
			check: func(t *testing.T, it jsonx.Object) {
				if !jsonx.Subset([]byte(`["grab","import"]`), it["moments"], true) {
					t.Fatalf("unexpected: %s", it.Raw())
				}
			},
			checkUp: func(t *testing.T, it jsonx.Object) {
				if !jsonx.Subset([]byte(`["grab","import","delete"]`), it["moments"], true) {
					t.Fatalf("not updated: %s", it.Raw())
				}
			},
		},
		{
			name: "alert ntfy", section: "alerts", path: "/alerts", listKey: "alerts", keyField: "name",
			create: "  - name: nt\n    kind: ntfy\n    topic: mytopic\n    app_token: tk_${env:SAB_API_KEY}\n    enabled: false\n    moments: [grab]\n",
			update: "  - name: nt\n    kind: ntfy\n    topic: othertopic\n    app_token: tk_${env:SAB_API_KEY}\n    enabled: false\n    moments: [grab]\n",
			check: func(t *testing.T, it jsonx.Object) {
				if jsonx.Scalar(it["topic"]) != "mytopic" {
					t.Fatalf("unexpected: %s", it.Raw())
				}
			},
			checkUp: func(t *testing.T, it jsonx.Object) {
				if jsonx.Scalar(it["topic"]) != "othertopic" {
					t.Fatalf("not updated: %s", it.Raw())
				}
			},
		},
		{
			name: "subtitle site podnapisi", section: "subtitleSites", path: "/subtitle-sites", listKey: "sites", keyField: "name",
			create: "  - name: pod\n    kind: podnapisi\n    enabled: false\n    priority: 5\n",
			update: "  - name: pod\n    kind: podnapisi\n    enabled: true\n    priority: 6\n",
			check: func(t *testing.T, it jsonx.Object) {
				if jsonx.Scalar(it["state"]) != "disabled" || jsonx.Scalar(it["priority"]) != "5" {
					t.Fatalf("unexpected: %s", it.Raw())
				}
			},
			checkUp: func(t *testing.T, it jsonx.Object) {
				if jsonx.Scalar(it["state"]) != "enabled" || jsonx.Scalar(it["priority"]) != "6" {
					t.Fatalf("not updated: %s", it.Raw())
				}
			},
		},
		{
			name: "own trait", section: "ownTraits", path: "/own-traits", listKey: "own_traits", keyField: "name",
			create: "  - name: mytrait\n    match: name\n    terms: [foo, bar]\n",
			update: "  - name: mytrait\n    match: group\n    terms: [foo, bar, baz]\n",
			check: func(t *testing.T, it jsonx.Object) {
				if jsonx.Scalar(it["match"]) != "name" {
					t.Fatalf("unexpected: %s", it.Raw())
				}
			},
			checkUp: func(t *testing.T, it jsonx.Object) {
				if jsonx.Scalar(it["match"]) != "group" || !jsonx.Subset([]byte(`["foo","bar","baz"]`), it["terms"], true) {
					t.Fatalf("not updated: %s", it.Raw())
				}
			},
		},
		{
			name: "never add", section: "neverAdd", path: "/never-add", listKey: "never_add", keyField: "ids.tmdb",
			create: "  - tmdb_id: \"603\"\n    name: The Matrix\n    reason: seen it\n",
			check: func(t *testing.T, it jsonx.Object) {
				if jsonx.Scalar(it["name"]) != "The Matrix" {
					t.Fatalf("unexpected: %s", it.Raw())
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wipe(t)
			t.Cleanup(func() { wipe(t) })
			e := baseEnv
			cfg := writeConfig(t, c.section+":\n"+c.create)
			rep, code := plan(t, e, cfg)
			if code != 2 || !rep.has("create", c.section, "") || len(rep.Errors) != 0 {
				t.Fatalf("plan should show a create (exit %d): %+v %+v", code, rep.Changes, rep.Errors)
			}
			applied := apply(t, e, cfg)
			if len(applied.Warnings) != 0 {
				t.Fatalf("warnings on create: %v", applied.Warnings)
			}
			items := listItems(t, c.path, c.listKey)
			if len(items) == 0 {
				t.Fatalf("nothing was created")
			}
			c.check(t, items[0])
			again, code := plan(t, e, cfg)
			if code != 0 || again.drift() != 0 || len(again.Errors) != 0 {
				t.Fatalf("converged state must plan clean (exit %d): %+v %+v", code, again.Changes, again.Errors)
			}
			if c.update != "" {
				upCfg := writeConfig(t, c.section+":\n"+c.update)
				rep, code := plan(t, e, upCfg)
				if code != 2 || !rep.has("update", c.section, "") {
					t.Fatalf("plan should show an update (exit %d): %+v %+v", code, rep.Changes, rep.Errors)
				}
				upApplied := apply(t, e, upCfg)
				if len(upApplied.Warnings) != 0 {
					t.Fatalf("warnings on update: %v", upApplied.Warnings)
				}
				c.checkUp(t, listItems(t, c.path, c.listKey)[0])
				if rep, code := plan(t, e, upCfg); code != 0 || rep.drift() != 0 {
					t.Fatalf("updated state must plan clean: %+v", rep.Changes)
				}
			}
			prune := writeConfig(t, "prune:\n  "+c.section+": true\n"+c.section+": []\n")
			prep, code := plan(t, e, prune)
			if code != 2 || !prep.has("delete", c.section, "") {
				t.Fatalf("empty list with prune must plan a delete (exit %d): %+v %+v", code, prep.Changes, prep.Errors)
			}
			apply(t, e, prune)
			for _, it := range listItems(t, c.path, c.listKey) {
				if string(it["preset"]) != "true" {
					t.Fatalf("prune left %s behind", it.Raw())
				}
			}
		})
	}
}

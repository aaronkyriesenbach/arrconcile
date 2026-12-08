package manifest

func settings(name, path, desc string) Resource {
	return Resource{Name: name, Path: path, Kind: Singleton, Description: desc}
}

func withView(r Resource, viewPath string) Resource {
	r.ViewPath = viewPath
	return r
}

func withSecrets(r Resource, secrets ...string) Resource {
	r.Secrets = secrets
	return r
}

func withReadOnly(r Resource, fields ...string) Resource {
	r.ReadOnly = fields
	return r
}

func Default() (*Registry, error) {
	sourceState := &State{Field: "state", Actions: map[string]string{"enabled": "resume", "disabled": "pause"}}
	enabledAlias := map[string]Alias{"enabled": {View: "state", Values: map[string]string{"true": "enabled", "false": "disabled"}}}
	metadata := withSecrets(settings("metadata", "/settings/metadata", "Where details come from, and your own metadata keys"), "keys")
	metadata.PartialPut = true
	metadata.ReadOnly = []string{"locked", "keys", "tmdb_key_from_docker", "sources", "hosts", "own_keys_note"}
	translator := withSecrets(settings("subtitleTranslator", "/settings/subtitles/translator", "Subtitle translator"), "key")
	translator.Extra = []string{"clear_key", "has_key"}
	translator.ReadOnly = []string{"has_key"}
	list := []Resource{
		{Name: "pickRules", Path: "/pick-rules", Kind: Collection, ListKey: "pick_rules", Key: "name", Preset: "preset", Detail: true, Extend: &Extend{Field: "extends", Patch: "body", Inherit: []string{"kinds"}}, Extra: []string{"extends"}, Description: "Pick rules (quality profiles)"},
		{Name: "libraryFolders", Path: "/library-folders", Kind: Collection, ListKey: "library_folders", Key: "path", KeyNorm: NormPath, NullAsZero: []string{"default_pick_rules_id"}, Immutable: []string{"kind"}, Refs: map[string]string{"default_pick_rules_id": "pickRules"}, Description: "Library folders"},
		{Name: "downloaders", Path: "/downloaders", Kind: Collection, ListKey: "downloaders", Key: "name", Immutable: []string{"kind"}, Secrets: []string{"secret"}, Description: "Downloaders (qBittorrent, SABnzbd, ...)"},
		{Name: "sources", Path: "/sources", Kind: Collection, ListKey: "sources", Key: "name", Secrets: []string{"api_key", "proxy_password"}, State: sourceState, Description: "Sources (indexers)"},
		{Name: "mediaServers", Path: "/media-servers", Kind: Collection, ListKey: "media_servers", Key: "name", Immutable: []string{"kind"}, Secrets: []string{"token"}, Description: "Media servers (Plex, Jellyfin, Emby)"},
		{Name: "alerts", Path: "/alerts", Kind: Collection, ListKey: "alerts", Key: "name", Immutable: []string{"kind"}, Secrets: []string{"url", "secret", "app_token", "bot_token", "smtp_pass", "user_key"}, Description: "Alerts (Discord, email, webhook, ...)"},
		{Name: "subtitleSites", Path: "/subtitle-sites", Kind: Collection, ListKey: "sites", Key: "name", Immutable: []string{"kind"}, Secrets: []string{"api_key", "password"}, IDField: "ID", Aliases: enabledAlias, Description: "Subtitle sites"},
		{Name: "outsideLists", Path: "/outside-lists", Kind: Collection, ListKey: "outside_lists", Key: "name", Refs: map[string]string{"pick_rules_id": "pickRules", "library_folder_id": "libraryFolders"}, Description: "Outside lists (Trakt, MDBList, ...)"},
		{Name: "ownTraits", Path: "/own-traits", Kind: Collection, ListKey: "own_traits", Key: "name", Description: "Own traits for pick rules"},
		{Name: "neverAdd", Path: "/never-add", Kind: Collection, ListKey: "never_add", Key: "tmdb_id", KeyNorm: NormExact, KeyView: "ids.tmdb", Aliases: map[string]Alias{"tmdb_id": {View: "ids.tmdb"}}, CreateOnly: true, Description: "Never-add list"},
		withView(settings("naming", "/settings/naming", "File and folder naming"), "naming"),
		settings("search", "/settings/search", "Search behaviour"),
		settings("shows", "/settings/shows", "Show settings"),
		settings("music", "/settings/music", "Music settings"),
		settings("releaseGate", "/settings/release-gate", "Release gate defaults"),
		settings("titleDefaults", "/settings/title-defaults", "Defaults for new titles"),
		settings("files", "/settings/files", "File rules"),
		settings("sideFiles", "/settings/side-files", "Side files"),
		settings("subtitles", "/settings/subtitles", "Subtitle settings"),
		translator,
		settings("proxy", "/settings/proxy", "Outbound proxy"),
		settings("healthSettings", "/settings/health", "Health and update-check settings"),
		settings("alertSettings", "/settings/alerts", "Alert settings"),
		settings("asks", "/settings/asks", "Request (ask) settings"),
		settings("downloaderSettings", "/settings/downloaders", "Shared downloader settings"),
		settings("ui", "/settings/ui", "Interface settings"),
		metadata,
		withReadOnly(settings("oldAppApi", "/settings/old-app-api", "Sonarr and Radarr compatible API for Seerr and similar apps"), "pushed", "sides", "versions"),
		withReadOnly(settings("importFolders", "/settings/import-folders", "Extra folders to import from"), "library_folders", "downloader_folders"),
		settings("defaultTracks", "/settings/default-tracks", "Default audio and subtitle tracks"),
		settings("plexLabels", "/settings/plex-labels", "Plex labels"),
		settings("watchHistory", "/settings/watch-history", "Watch history"),
	}
	return NewRegistry(list)
}

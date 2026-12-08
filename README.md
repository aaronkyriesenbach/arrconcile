# holyarrs-declarative

Declarative configuration for [HolyArrs](https://holyarrs.com). Describe your sources, downloaders, library folders, pick rules, naming and the rest in one YAML file. `holyarrs-declarative` reads that file and makes a running HolyArrs match it through HolyArrs' own HTTP API.

- One static Go binary, no dependencies. The container image is `FROM scratch`, about 11 MB, and runs as `1000:1000`.
- Built to run as a sidecar next to HolyArrs (Kubernetes pod or compose), or as a one-shot job.
- Secrets (usenet provider keys, indexer keys, passwords) come from environment variables or files, never from the YAML.
- Safe by default: nothing is ever deleted unless you turn pruning on for that resource.

Tested against HolyArrs 1.3.28.

## Quick start

1. Give HolyArrs an owner and an API key at start, so no browser setup is needed. Make the files, readable by the HolyArrs user:

   ```sh
   printf '%s\n' 'a long owner password' > holyarrs_owner
   echo "hak_$(head -c 32 /dev/urandom | base64 | tr '+/' '-_' | tr -d '=')" > holyarrs_api_key
   ```

   ```yaml
   services:
     holyarrs:
       image: holyarrs/holyarrs:latest
       environment:
         - HOLYARRS_OWNER_NAME=admin
         - HOLYARRS_OWNER_PASSWORD_FILE=/run/secrets/holyarrs_owner
         - HOLYARRS_API_KEY_FILE=/run/secrets/holyarrs_api_key
         - HOLYARRS_API_KEY_SCOPES=all
   ```

2. Run the sidecar with the same key file and your config:

   ```yaml
     declarative:
       image: ghcr.io/OWNER/holyarrs-declarative:latest
       user: "1000:1000"
       read_only: true
       cap_drop: [ALL]
       environment:
         - HOLYARRS_URL=http://holyarrs:6262
         - HOLYARRS_API_KEY_FILE=/run/secrets/holyarrs_api_key
         - SAB_API_KEY            # passed through from your shell or .env
       volumes:
         - ./config.yaml:/etc/holyarrs-declarative/config.yaml:ro
         - ./holyarrs_api_key:/run/secrets/holyarrs_api_key:ro
   ```

3. Write `config.yaml`:

   ```yaml
   libraryFolders:
     - path: /data/media/movies
       kind: movie
       default_pick_rules_id: ${ref:pickRules/Standard}

   downloaders:
     - name: usenet
       kind: sabnzbd
       url: http://sabnzbd:8080
       secret: ${env:SAB_API_KEY}
       allow_local_network: true

   sources:
     - name: my-indexer
       format: newznab
       protocol: usenet
       url: https://indexer.example.com/api
       api_key: ${file:/run/secrets/indexer_key}

   naming:
     episode_pattern: "{title} - S{season}E{episode} - {episode_title}"
   ```

Kubernetes: see [deploy/kubernetes/holyarrs-with-declarative.yaml](deploy/kubernetes/holyarrs-with-declarative.yaml). Two things in it matter: `enableServiceLinks: false`, because a Service named `holyarrs` makes Kubernetes inject a `HOLYARRS_PORT` variable that HolyArrs refuses to start with, and an init container that creates the library folders, because HolyArrs only accepts folders that already exist.

## Commands

| Command | What it does |
|---|---|
| `plan` | Show what would change. Exit `0` clean, `2` drift, `1` error. |
| `apply` | Make HolyArrs match the file, then exit. Use for a Job or initContainer. |
| `watch` | `apply`, then keep reconciling (the sidecar mode, and the container default). |
| `validate` | Check the file and that every secret can be read. Add `-live` or `-spec openapi.json` to also check field names. |
| `schema` | Print a JSON Schema for the config file (`-live` or `-spec`) for editor completion. |
| `healthcheck` | Query a running `watch` (`-addr`, `-ready`). For container health checks. |

Flags: `-config PATH` (default `$HOLYARRS_DECLARATIVE_CONFIG`, else `/etc/holyarrs-declarative/config.yaml`), `-json` for machine-readable `plan` and `apply` output.

`watch` reconciles at start, whenever the config file or any secret it reads changes, on `SIGHUP`, and every `watch.interval` (default 5 minutes) to correct drift. It polls files rather than using inotify, so Kubernetes ConfigMap and Secret updates are picked up.

Environment: `HOLYARRS_URL`, `HOLYARRS_API_KEY_FILE` (preferred) or `HOLYARRS_API_KEY`, `HOLYARRS_DECLARATIVE_CONFIG`, `HOLYARRS_DECLARATIVE_HEALTH_ADDR`, `HOLYARRS_DECLARATIVE_LOG` (`debug`, `info`, `warn`, `error`), `HOLYARRS_DECLARATIVE_LOG_FORMAT=json`.

A rotated API key file is picked up on the next request, so a HolyArrs restart with a new key needs no restart of the sidecar. A key given as `apiKey` or `HOLYARRS_API_KEY` is fixed for the life of the process.

## Config file

Top-level keys are either settings for the tool or HolyArrs resources. Field names inside a resource are exactly HolyArrs' own API field names; see HolyArrs' API description (Settings > API) or run `schema`.

```yaml
holyarrs:
  url: http://127.0.0.1:6262        # or HOLYARRS_URL
  apiKeyFile: /run/secrets/api_key  # or HOLYARRS_API_KEY_FILE
  readyTimeout: 5m                  # how long to wait for HolyArrs at start

watch:
  interval: 5m                      # drift check; 0 turns the timer off
  poll: 5s                          # how often files are checked for changes
  healthAddr: ":8080"               # /healthz, /readyz, /status; empty turns it off

options:
  strict: false                     # true turns warnings about unknown fields and ignored values into errors

prune: false                        # true, false, or per resource: { sources: true }

# resources, see the table below
```

### What a missing field means

Only the fields you write are managed. A field you leave out keeps whatever HolyArrs has. To reset something, set it explicitly. A resource section you leave out entirely is not touched at all.

Nested objects (for example a source's `use_for`) are sent exactly as written, and HolyArrs may reset the keys you omit from them. Write the whole object. `plan` and `watch` warn when a nested object omits keys that the server has.

### Secrets

Any value may use these forms. Values from them are write-only: they are sent to HolyArrs but never compared, printed, or logged.

| Form | Meaning |
|---|---|
| `${env:NAME}` | Environment variable. Error if unset or empty. |
| `${env:NAME:-default}` | Same, with a fallback. |
| `${file:/path}` | File contents. One trailing newline is removed. Works with Kubernetes Secret volumes and Docker secrets. |
| `${env:PORT\|int}` | Type filter for a whole value: `int`, `float`, `bool`, `json`, `string`. |
| `$${...}` | A literal `${...}`. |
| `${ref:resource/key}` | Not a secret: the id of another resource. See References. |

Secrets can be embedded in a longer string (`https://host/api?key=${env:KEY}`). Error messages and reports have every resolved secret value replaced with `[hidden]`. If a known secret field (for example `api_key`) holds a literal value, `validate`, `plan` and `apply` warn you to move it out of the file.

How secrets are kept in sync: HolyArrs returns secrets masked, so they cannot be compared. The tool sends them whenever it creates or updates an item, once after it starts, and again whenever the secret's value changes (including a rotated file) or when HolyArrs shows the field as empty. Sending the same value again is a no-op in HolyArrs.

### References

Some fields hold the numeric id of another item. Write the item's name instead:

```yaml
default_pick_rules_id: ${ref:pickRules/Standard}
```

The format is `${ref:<resource>/<key>}` where the key is the target's key field (a pick rule's `name`, a library folder's `path`). Targets are created first.

### Pick rules

A pick rule's `body` is large. Start from an existing rule and change only what you need:

```yaml
pickRules:
  - name: Mine
    extends: Standard          # copies kinds and body
    body:
      good_enough_at: 1080p_bluray
      min_points: 5            # objects merge; lists and values are replaced
```

### Pausing sources

`state: enabled` or `state: disabled` on a source is applied with HolyArrs' resume and pause actions.

### Resources

| Config key | HolyArrs area | Matched by |
|---|---|---|
| `pickRules` | Pick rules | `name` (built-in presets are never changed by prune) |
| `libraryFolders` | Library folders | `path` |
| `downloaders` | Downloaders | `name` |
| `sources` | Sources (indexers) | `name` |
| `mediaServers` | Media servers | `name` |
| `alerts` | Alerts | `name` |
| `subtitleSites` | Subtitle sites | `name` |
| `outsideLists` | Outside lists | `name` |
| `ownTraits` | Own traits | `name` |
| `neverAdd` | Never-add list | `tmdb_id` (create only) |
| `naming`, `search`, `shows`, `music`, `releaseGate`, `titleDefaults`, `files`, `sideFiles`, `subtitles`, `subtitleTranslator`, `proxy`, `healthSettings`, `alertSettings`, `asks`, `downloaderSettings`, `ui`, `metadata`, `oldAppApi`, `importFolders`, `defaultTracks`, `plexLabels`, `watchHistory` | Settings pages | a single object |

Names match ignoring case and surrounding spaces, as HolyArrs does, so `my source` and `My Source` are the same source. Library folder paths match after cleaning (`/data/tv/` is `/data/tv`). Fields that HolyArrs only stores in a changed form (URLs, tags) are reported by `plan` and `apply` together with the stored value, so you can write them the way HolyArrs keeps them.

Out of scope on purpose: users and invites, requests and titles, plugins, and the sign-in and single sign-on settings. HolyArrs only lets a signed-in browser session change some of those, or takes them from its own environment variables.

### YAML gotchas

The file is read as YAML 1.2: only `true` and `false` are booleans, so `on`, `off`, `yes`, `no`, `y` and `n` stay text (a field named `on` works as a key). A name that is exactly `true` or `false` would become a boolean, so quote it; the tool reports this in a key field. Duplicate keys are an error. Anchors and `<<` merge keys work, which helps when several entries share settings.

## Pruning

By default the tool only creates and updates. Turn pruning on per resource:

```yaml
prune:
  sources: true
```

With pruning on, items HolyArrs has that your list does not are deleted. A resource section that is not in the file is never pruned, and an empty list (`sources: []`) deletes everything of that kind. Presets are skipped. Deletes happen after all creates and updates, dependents first, so a folder is freed before its pick rule is deleted. If any entry of a resource failed in a run (a bad reference, a missing secret, a rejected value), that resource is not pruned in that run. Use `plan` first.

## Health and status

With `watch.healthAddr` set, the process serves three endpoints. The container image defaults it to `127.0.0.1:8080`, so they are reachable only inside the pod; set `HOLYARRS_DECLARATIVE_HEALTH_ADDR=:8080` if you want kubelet `httpGet` probes or other pods to reach them, and put `healthAddr: ""` in the file to turn them off.

- `/healthz`: the process is alive.
- `/readyz`: `200` once the last reconcile finished without errors, `503` otherwise, with a JSON status.
- `/status`: the same JSON. It names resources and error text, never secrets.

For Kubernetes use an exec probe, which works with the image's `healthcheck` command and needs no open port (see the example manifest). Decide whether you want `/readyz` to gate the pod's readiness; the example does not.

## Development

```sh
make test              # unit tests
make image             # container image
make integration       # real HolyArrs in Docker (needs Docker)
make k8s-test          # the example pod in a throwaway kind cluster (needs kind and kubectl)
```

`make integration` starts a real HolyArrs container with `test/compose.yaml` and runs the tests in `test/integration` against it. [DESIGN.md](DESIGN.md) holds the design and the findings behind it; [docs/api-behaviour](docs/api-behaviour) has what was measured about the HolyArrs API.

HolyArrs is AGPL-3.0. This tool only talks to it over HTTP and does not include its code. Do not commit copies of HolyArrs' OpenAPI file; fetch it from a running instance.

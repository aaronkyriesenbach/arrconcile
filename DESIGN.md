# holyarrs-declarative: design

A sidecar that makes a running HolyArrs match a YAML file by calling HolyArrs' own HTTP API. Built and tested against HolyArrs 1.3.28 (API description 5.15). What was measured about the API is in [docs/api-behaviour](docs/api-behaviour/README.md); how to use the tool is in the [README](README.md).

## Goals

- Small and quick: one static Go binary, a `FROM scratch` image of about 11 MB that runs as `1000:1000`.
- The YAML file is the source of truth for everything it covers. Anything not in the file is left alone unless pruning is turned on for that resource.
- Secrets come only from environment variables or files, and never appear in output.
- Kubernetes first: runs as a sidecar, follows ConfigMap and Secret updates, survives HolyArrs restarts and API key rotation.
- Little to maintain when HolyArrs changes.

## How it stays in step with HolyArrs

HolyArrs publishes an OpenAPI description at `/api/v1/openapi.json` (generated from its route table, with a promise not to rename fields). The tool fetches it at every start of a reconcile and uses it for:

- checking that each configured resource still has its routes (`GET`, `POST`, `PUT`),
- the list of known field names, used to flag typos as warnings (errors with `options.strict`),
- the `schema` command, which emits a JSON Schema of the config file for editors.

Config values are passed through as raw JSON, so a field HolyArrs adds later works with no change here. The spec is not enough on its own, because it does not say which field is the key, which fields are secrets, or which resources are safe to prune, and some request schemas omit fields the server accepts. A small hand-kept manifest (`internal/manifest`) supplies that for about 30 resources. A new resource is one manifest entry; a renamed or removed route is reported at start, per resource, without affecting the others.

No client is generated: the tool uses about 60 of 533 routes, and the spec mixes OpenAPI 3.0 and 3.1 syntax that generators handle poorly.

## Reconcile

For each resource in manifest order (referenced resources first):

1. Read the current state (`GET`). Collections are matched by key, with names compared ignoring case and spaces and paths cleaned.
2. Resolve `${ref:resource/key}` to ids, then `${env}` / `${file}` secrets. Refs resolve first, so a secret value is never taken for a reference.
3. Diff only the fields written in the file against the view: nested objects and arrays by subset or exact element, `null` equal to absent, masked values skipped.
4. Write with `POST` (create) or `PUT`, then run action fields (`state` through pause or resume).
5. Verify against the answer to the write. A value the server changed or ignored is reported with the value HolyArrs stored.
6. After all resources: prune (when enabled), in reverse order, skipping presets and skipping any resource that had a failure in this run.

Before anything is written, every `${env}` / `${file}` in the file must resolve; otherwise the run stops with no writes.

### Choices that follow from measured API behaviour

- **Omitted top-level fields keep their stored value**, so the file manages only the fields it names. Singletons that validate the whole object get the current values sent back for the fields you did not write.
- **Nested objects are sent exactly as written.** Their handling varies by field (replace or merge), so the tool warns when an object omits keys the server holds.
- **Secrets are write-only.** HolyArrs returns them masked, so they cannot be compared. They are sent on create and update, once after the process starts, and again when their value changes (also when a mounted Secret file is rotated) or when HolyArrs shows the field empty. Re-sending an unchanged secret is harmless. No state is persisted.
- **Case and spacing differences are not drift.** A name that differs only in case or spaces, or a path with a trailing slash, matches the same item.
- **Immutable fields** (kind, path) are checked: a config that changes one on an existing item is an error rather than a silent no-op.
- **Pick rules** are large. `extends: <name>` copies `kinds` and `body` from another rule and merges the `body` you write over it (JSON merge patch). The list view omits `body`, so matched rules are fetched individually.
- **`null`** clears a library folder's pick rule (sent as `0`, which is what HolyArrs needs).

## Modes

| Mode | Use |
|---|---|
| `plan` | Diff, exit 2 on drift |
| `apply` | One pass, for a Job or initContainer |
| `watch` | Sidecar: a pass at start, on any change to the file or a secret it reads, on `SIGHUP`, and every `watch.interval` (default 5 minutes) to correct drift |
| `validate` | File and secret checks, optionally field checks against the API description |
| `schema` | JSON Schema of the config file |
| `healthcheck` | Exit status for container and exec probes |

Files are polled, not watched, so Kubernetes ConfigMap and Secret symlink swaps are seen. In `watch`, an invalid config is reported once, keeps the last applied state, and the process stays unready until the file is fixed. A failed pass is retried with backoff. A changed `holyarrs.url` or API key file rebuilds the connection. The API key file is re-read after a 401.

## Safety

- Prune is off by default and opt-in per resource.
- No redirects are followed, so the API key cannot be sent to another host. Writes are not retried after a gateway error, so a create cannot happen twice.
- Secrets are redacted from every message, including HolyArrs error bodies; URL passwords and query strings are hidden in diffs.
- A YAML file with a second document (`---`) or duplicate keys is an error instead of being partly ignored.
- The image has no shell, runs as `1000:1000`, and the example pod uses a read-only root file system, no capabilities, a default seccomp profile and no service account token.

## Verified

- Unit tests for each package, including a fake HolyArrs for the engine.
- Integration tests against a real HolyArrs container (`make integration`): creation, idempotence, drift, secrets and rotation, prune, references, every settings page, every collection, watch mode, restart, API key rotation.
- The example pod in a kind cluster (`make k8s-test`), including a ConfigMap edit.
- The container as a compose sidecar with a read-only root file system and all capabilities dropped.

## Not covered

Users and invites, requests and titles, plugins, sign-in and single sign-on, cleanup rules and schedules (cleanup rules delete media and their names are not unique), the MDBList and Trakt keys, which HolyArrs only accepts from a password session, and media server library mappings, which need a live Plex or Jellyfin.

An `authoritative` mode that resets omitted fields to their defaults is possible but not built.

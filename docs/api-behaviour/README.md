# HolyArrs API behaviour that matters for reconciling

Measured against HolyArrs 1.3.28 (API description 5.15) on 2026-12-07 with an API key of scope `all`. The raw request and answer transcripts of the probes are in [transcripts](transcripts). The integration tests in [test/integration](../../test/integration) re-check the behaviours that the tool depends on.

## Matching

- Names (sources, downloaders, media servers, alerts, subtitle sites, outside lists, own traits, pick rules) are unique ignoring case and surrounding spaces. A second item whose name differs only in case is refused with 409 for most kinds. Subtitle sites and cleanup rules are the exception and accept such duplicates.
- Library folder paths are normalised: a trailing slash is dropped, and the same folder, or one inside or around it, cannot be added twice (409).
- Never-add entries are matched on `ids.tmdb`. Adding the same id again answers 201 with `id: 0` and changes nothing. They cannot be updated, only added and deleted.
- Subtitle sites use `ID` (capital) as the id field and `state` instead of the `enabled` flag you send.

## What PUT does with fields you leave out

- Top-level fields you leave out keep their stored value on every resource tested, except that some settings validate the whole object, so the tool sends the current value back for the fields you did not write.
- `null` is ignored by most fields. A library folder's `default_pick_rules_id` is cleared only by sending `0`; the tool maps `null` to `0` there.
- Nested objects differ by field: `use_for` on a source replaces the object (missing keys become false), while `movie` in title defaults merges. The tool sends nested objects as written and warns when an object omits keys that the server has.

## Normalisation (what the server stores differs from what you sent)

- Names are trimmed. URLs are trimmed, and several kinds also drop a trailing slash (media servers do, subtitle sites keep it). Tags are normalised to lower-case labels. Own-trait terms are trimmed and empty ones dropped. Alert moments are validated. Import folders are trimmed, de-duplicated and cleaned.
- Write values the way HolyArrs stores them, or the next run reports the field again. The warning names the stored value.

## Secrets

- A secret that is set reads back as `••••••••`; an unset one as `""`. Translator and metadata keys are never returned (`has_key`, or a boolean per key).
- Omitting the field, or sending the masked value, keeps the stored secret. Sending the same value again changes nothing visible.
- A new host without the key again is refused with 409 (sources, translator).
- Clearing: `clear_key` / `clear_secret`, an empty string for some fields, or an empty key in `metadata.keys`.

## Singleton settings

- 16 of the settings pages accept their own view back unchanged. `metadata` needs a different body (`mode` and `keys`) and refuses its full view with 400.
- `naming` wraps its settings in `{"naming": {...}}` in the GET answer and uses the flat object on PUT. Its view also carries examples and word lists.
- Several settings validate the entire object on PUT (release gate, health, downloader settings, side files). Writing only one field returns 400 unless the other fields are sent too, so the tool sends the current values of the fields you did not write.
- Enabling default tracks needs at least one language.

## Presets and references

- Pick rule presets (`preset: true`) can be edited, and every PUT bumps `revision` even when nothing changed. The tool never PUTs without a difference and never deletes presets.
- A pick rule's `body` must be complete on create (a partial body returns 400); its list view omits `body`, so the item itself is fetched for diffing.
- References are numeric ids: library folder `default_pick_rules_id`, outside list `pick_rules_id` and `library_folder_id`. Deleting a referenced item is refused with 409, so deletes run last and in reverse order.

## Reachability checks

- Creating or updating a downloader makes HolyArrs try to reach it. An unreachable address makes the call take about 15 seconds.
- Library folders must already exist on disk when added.

## Access

- An API key of scope `all` can change everything the tool manages. Some security settings (trusted proxies, single sign-on, the MDBList and Trakt keys) are refused to API keys ("sign in with your password"), so they are out of scope.

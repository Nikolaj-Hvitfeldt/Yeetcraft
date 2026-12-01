# API

Yeetcraft exposes a small JSON HTTP API from the Go server (`backend/cmd/server`). Public reads require no auth. Writes require a shared API key.

## Base URL

| Environment | Base |
| ----------- | ---- |
| Local | `http://localhost:8080` (Vite proxies `/api` → this host) |
| Production | Set `VITE_API_BASE_URL` on the frontend to the API origin |

## Routes

| Method | Path | Auth | Description |
| ------ | ---- | ---- | ----------- |
| `GET` | `/api/health` | No | Health check |
| `GET` | `/api/players` | No | Player roster with characters |
| `GET` | `/api/seasons` | No | List seasons |
| `GET` | `/api/seasons/leaders?seasonId=` | No | Season leaderboard and crown players |
| `GET` | `/api/seasons/current/dungeons?seasonId=` | No | Dungeons for a season |
| `GET` | `/api/players/{playerId}/stats?seasonId=` | No | Player stats by dungeon |
| `GET` | `/api/players/by-slug/{playerSlug}/stats?seasonId=` | No | Player stats by display-name slug |
| `GET` | `/api/seasons/{seasonId}/dungeons/{dungeonId}/leaderboard` | No | Dungeon leaderboard |
| `GET` | `/api/deaths?seasonId=&playerId=&dungeonId=&runId=` | No | Recent accepted deaths, GUID-free (Phase 7) |
| `GET` | `/api/runs?seasonId=&playerId=&dungeonId=` | No | Run history with deaths per run (Phase 7) |
| `GET` | `/api/players/{playerId}/nemesis-boss?seasonId=` | No | Nemesis Boss for a player (Phase 7) |
| `PATCH` | `/api/stats/batch` | Yes* | Batch update player dungeon stats (optional `expectedRevision`) |
| `POST` | `/api/death-events/{eventId}/corrections` | Yes* | Website reclassification of one ingested death event |
| `GET` | `/api/death-events` | Yes* | Editor feed of ingested deaths (filters, cursor) |
| `GET` | `/api/death-events/{eventId}` | Yes* | One ingested death with its current revision |
| `GET` | `/api/review-items` | Yes* | Held (quarantined) companion uploads |
| `POST` | `/api/review-items/reprocess` | Yes* | Re-check held uploads against current mappings |
| `POST` | `/api/review-items/{itemId}/assign-character` | Yes* | Link the held GUID to an existing character, then re-check |
| `POST` | `/api/review-items/{itemId}/assign-dungeon` | Yes* | Link the held challenge map to an existing dungeon, then re-check |
| `POST` | `/api/companion/v1/deaths/batch` | Companion key | Companion death-event ingest (contract v1) |

Empty `seasonId` on optional query params resolves to the current season (`is_current = true`). The review routes are the exception: there an empty `seasonId` means all seasons.

### Player roster

`GET /api/players` returns all players and their characters. Players are ordered by `displayName`. Characters are ordered by `displayOrder`, then `name`. Character `guid` values are never included in the response.

```json
{
  "players": [
    {
      "id": "<uuid>",
      "displayName": "Seb",
      "avatarUrl": null,
      "characters": [
        {
          "id": "<uuid>",
          "name": "Testchar A1",
          "realm": null,
          "region": null,
          "classKey": "warlock",
          "active": true,
          "displayOrder": 0
        }
      ]
    }
  ]
}
```

`characters` is always an array (empty when a player has no characters).

## Public event views (Phase 7)

Three public, unauthenticated reads built from canonical companion events.
They sit next to the leaderboards and never change them: every route above
keeps its path and JSON shape.

What every public event read guarantees (enforced in
`internal/repository/public_events.go`, proven by repository and handler
integration tests over HTTP):

- **Only accepted events.** Held companion uploads (`companion_review_items`,
  any reason) are never read. Events the editor marked `ignored` are never
  returned and never counted. `death` and `yeet` both appear, labelled.
- **No private identifiers.** No character GUID, realm, region, client run or
  event id (they hash the GUID), fingerprint, event revision, or correction
  audit. A response carries only what the public roster already shows (player
  and character names and ids, class) plus random server UUIDs (event, run) and
  game ids (dungeon, journal encounter, spell, creature).
- **Season.** Empty `seasonId` means the current season. An unknown season
  (or no current season) is 404, like the other public reads. A known season
  or filter with nothing to show is 200 with an empty list.
- **Paging.** `limit` 1–50 (default 20), newest first, keyset `before` cursor
  (`nextCursor`, `null` on the last page). An invalid UUID, limit, or cursor
  is 400.
- **Names.** Encounter, spell, and creature names come from the
  owner-maintained catalogs added in migration 008 (`encounters`,
  `spell_names`, `creature_names`). The companion v1 wire carries ids only, so
  an id without a catalog row comes back with `name: null` and the website
  shows the id ("Spell 4321", "NPC 77", "Unnamed boss").

### Recent deaths

`GET /api/deaths?seasonId=&playerId=&dungeonId=&runId=&limit=&before=`

```json
{
  "deaths": [
    {
      "id": "<uuid>",
      "category": "death",
      "diedAt": "2025-03-01T20:10:00Z",
      "player": { "id": "<uuid>", "displayName": "Seb" },
      "character": { "id": "<uuid>", "name": "Testchar A1", "classKey": "warlock" },
      "dungeon": { "id": "<uuid>", "name": "Test Dungeon Alpha", "shortName": "Alpha" },
      "run": { "id": "<uuid>", "keystoneLevel": 12 },
      "encounter": { "id": 90011, "name": "Test Boss Alpha One" },
      "cause": {
        "sourceType": "spell",
        "spellId": 1234, "spellName": "Test Searing Bolt",
        "creatureId": 165251, "creatureName": "Test Gargoyle",
        "environmentalType": null
      }
    }
  ],
  "nextCursor": null
}
```

`encounter` is `null` for trash. `cause` is the rank-1 cause without damage
numbers or confidence (`null` when the companion sent none).

### Run history

`GET /api/runs?seasonId=&playerId=&dungeonId=&limit=&before=` (`runId` is
ignored here).

```json
{
  "runs": [
    {
      "id": "<uuid>",
      "startedAt": "2025-03-01T20:00:00Z",
      "keystoneLevel": 12,
      "dungeon": { "id": "<uuid>", "name": "Test Dungeon Alpha", "shortName": "Alpha" },
      "deaths": 2,
      "yeets": 1,
      "players": [{ "id": "<uuid>", "displayName": "Martin", "deaths": 1, "yeets": 0 }]
    }
  ],
  "nextCursor": null
}
```

- Ordered by run start. A run is known only from an accepted, non-ignored
  death: a clean run, or one whose deaths are all ignored or held, is not
  listed.
- `playerId` / `dungeonId` select runs that contain a matching death; the
  counts stay run-wide, with `players` (by display name) for the breakdown.
- **Not available: completed or abandoned.** Companion contract v1 sends no run
  outcome (no `CHALLENGE_MODE_END` result), so the website does not show one.
  Adding it needs a coordinated contract change in both repositories.
- Two companion installations in the same key produce two run rows, for the
  same reason they would double-count a death
  ([operating rule](#companion-ingest)).

### Nemesis Boss

`GET /api/players/{playerId}/nemesis-boss?seasonId=` → 404 for an unknown
player, otherwise:

```json
{
  "nemesisBoss": {
    "encounter": { "id": 90011, "name": "Test Boss Alpha One" },
    "dungeon": { "id": "<uuid>", "name": "Test Dungeon Alpha", "shortName": "Alpha" },
    "deaths": 2, "yeets": 1, "totalMistakes": 3,
    "bossMistakes": 4, "sharePercent": 75,
    "lastDiedAt": "2025-03-01T20:21:00Z"
  }
}
```

`nemesisBoss` is `null` when the player has no accepted boss death that
season, or when their top-ranked boss encounter is not in the catalog yet;
the profile then hides the card. 404 for an unknown player or season.
`bossMistakes` counts every accepted boss death, catalogued or not. Rules and the tie rule:
[CHARACTERS_AND_BOSS_NEMESIS.md](./CHARACTERS_AND_BOSS_NEMESIS.md#nemesis-boss-implemented-phase-7).

## Write authentication

\*Write auth requires an `API_KEY` of at least 32 characters on the server
(generate one with `openssl rand -hex 32`), the same rule as `COMPANION_API_KEY`.

- An empty, missing, or shorter `API_KEY` does **not** open writes — the server returns **503** on every `API_KEY` route (fail-closed) and logs a warning at startup. Failed attempts are not rate limited, so the key length is what makes guessing infeasible.
- The frontend unlocks editing with a `#token=` editor link (legacy `?token=` links still work). How the link is handled, and the remaining browser-history risk: [ARCHITECTURE.md](./ARCHITECTURE.md#auth-model).
- `PATCH` requests send `X-API-Key`. The backend also accepts `Authorization: Bearer <token>` (scheme matched case-insensitively). A non-empty Bearer token takes precedence over `X-API-Key`; an empty Bearer token or another scheme falls back to `X-API-Key`.
- Query `?token=` on **API** routes is **not** supported.
- Token comparison uses constant-time equality of SHA-256 digests, so timing reveals neither the key nor its length.
- JSON bodies on `API_KEY` routes are limited to **64 KiB**; larger bodies return **413** `Payload Too Large`.

### Batch body

```json
{
  "playerId": "<uuid>",
  "seasonId": "<uuid>",
  "stats": [{ "dungeonId": "<uuid>", "deaths": 0, "yeets": 0 }]
}
```

Validation includes UUID format, 1–64 dungeon updates, no duplicate dungeon IDs
(compared case-insensitively; the server lowercases every ID), and deaths/yeets
from 0 to 1,000,000. Violations return **400**, as does a database numeric
overflow (SQLSTATE `22003`).

The values are **absolute entered totals**. Since Phase 3 the server does not
store them directly: per player × season × dungeon cell it replaces one manual
adjustment per category so that
`event-derived + legacy baseline + manual = entered total` ([ADR 002](./adr/002-revision-protected-adjustment-ledger.md)).
The whole batch is one transaction.

### Aggregate revision (`expectedRevision`)

Each cell has a non-negative `revision`. It increments by one on every PATCH of
that cell, every companion ingest batch that accepts events into it, and every
correction that touches it.

- Editor reads return it: each `dungeons[]` item of
  `GET /api/players/{playerId}/stats` and `/by-slug/{playerSlug}/stats` has
  `revision` (`0` for a never-written cell).
- PATCH rows accept optional `expectedRevision` (integer ≥ 0):

```json
{
  "playerId": "<uuid>",
  "seasonId": "<uuid>",
  "stats": [{ "dungeonId": "<uuid>", "deaths": 3, "yeets": 1, "expectedRevision": 2 }]
}
```

- If any row's `expectedRevision` differs from the stored revision, the whole
  batch is rejected and nothing is written:

```http
HTTP/1.1 409 Conflict

{
  "error": "stale_revision",
  "message": "One or more stats were changed on the server since they were loaded.",
  "conflicts": [{ "dungeonId": "<uuid>", "expectedRevision": 2, "currentRevision": 3 }]
}
```

- **Back-compatible:** a row without `expectedRevision` is last-writer-wins, as
  before. The website sends it for every row whose loaded stats carry a
  `revision`, which this backend always returns (Phase 4). Making it required,
  as ADR 002 intends, is still an open change.
- The 200 response rows gain `revision` (the new value after the write).

## Website corrections

`POST /api/death-events/{eventId}/corrections` reclassifies one canonical
companion-ingested event ([ADR 001](./adr/001-post-ingest-classification-and-corrections.md)).
It uses the browser `API_KEY` write auth. `eventId` is the `serverEventId`
returned by ingest.

```json
{
  "idempotencyKey": "<uuid>",
  "actor": "website-operator",
  "expectedEventRevision": 1,
  "toCategory": "yeet"
}
```

- `toCategory` is `death`, `yeet`, or `ignored`. Any change between those is
  allowed; same-category requests are rejected. The server derives the current
  category; clients never send `fromCategory`.
- Totals: `death ↔ yeet` keeps `deaths + yeets`; to/from `ignored` changes it by
  exactly one. The event update, the append-only audit row, and the aggregate
  revision bump commit in one transaction.
- Replaying the same `idempotencyKey` with the same body returns the stored
  outcome (`"replayed": true`) without applying deltas again.

200 response:

```json
{
  "correction": {
    "serverEventId": "<uuid>",
    "idempotencyKey": "<uuid>",
    "actor": "website-operator",
    "fromCategory": "death",
    "toCategory": "yeet",
    "eventRevisionBefore": 1,
    "eventRevisionAfter": 2,
    "appliedAt": "2026-02-11T10:00:00Z"
  },
  "aggregate": { "playerId": "<uuid>", "seasonId": "<uuid>", "dungeonId": "<uuid>", "deaths": 2, "yeets": 2, "totalMistakes": 4, "revision": 5 },
  "replayed": false
}
```

Errors keep the `{ "error", "message" }` shape with stable codes:

| HTTP | `error` | When |
| ---- | ------- | ---- |
| 400 | `Bad Request` | Invalid UUIDs, JSON, `actor` (1–128 chars), `expectedEventRevision` (< 1), or `toCategory` |
| 404 | `Not Found` | Unknown event |
| 409 | `stale_event_revision` | `expectedEventRevision` is not the stored revision (body adds `currentRevision`) |
| 409 | `correction_idempotency_conflict` | `idempotencyKey` reused with a different body |
| 409 | `negative_aggregate` | The change would make a displayed total negative (for example after a manual PATCH lowered the cell); adjust totals first |
| 422 | `transition_not_allowed` | `toCategory` equals the current category |

The website reads events and the review queue through the editor routes below
(Phase 5).

## Website review (Phase 5)

Editor-only routes behind the same `API_KEY` as browser writes, **reads
included**. Decision: the review queue carries raw character GUIDs, and the
event feed carries `ignored` events and correction audit, which are editor
data rather than public leaderboard data. A public event feed can be added
later as a separate, GUID-free decision; Phase 7 did that
([public event views](#public-event-views-phase-7)). Missing `API_KEY` → 503 like every
write; no `?token=` on API routes. Errors use `{ "error", "message" }`.

### Event feed

`GET /api/death-events?seasonId=&playerId=&dungeonId=&category=&limit=&before=`

- All filters are optional (UUIDs; `category` is `death`, `yeet`, or
  `ignored`). Newest first by `diedAt`, then id. `limit` 1–200 (default 50).
- `before` is the opaque `nextCursor` of the previous page (keyset paging);
  `nextCursor` is `null` on the last page.
- Each event has the `revision` a correction must send as
  `expectedEventRevision`, the run, encounter id (`null` = trash), the
  rank-1 cause (ids only), and the latest correction. **Never a GUID.**

```json
{
  "events": [
    {
      "serverEventId": "<uuid>",
      "category": "death",
      "revision": 1,
      "deathInstant": "2025-03-01T20:10:00.000000000Z",
      "diedAt": "2025-03-01T20:10:00Z",
      "ordinal": 0,
      "encounterId": 2093,
      "player": { "id": "<uuid>", "displayName": "Seb" },
      "character": { "id": "<uuid>", "name": "Testchar A1", "classKey": "warlock" },
      "season": { "id": "<uuid>", "name": "..." },
      "dungeon": { "id": "<uuid>", "name": "...", "shortName": null },
      "run": { "id": "<uuid>", "keystoneLevel": 12, "startedAt": "2025-03-01T20:00:00Z", "challengeMapId": 9001 },
      "primaryCause": { "sourceType": "spell", "spellId": 1234, "creatureId": null, "environmentalType": null, "amount": 120000, "overkill": 5000, "confidence": "medium" },
      "lastCorrection": null
    }
  ],
  "nextCursor": null
}
```

`GET /api/death-events/{eventId}` returns `{ "event": { ... } }` (same shape)
or 404. The website uses it to re-apply a correction after
`stale_event_revision`.

### Review queue

`GET /api/review-items?status=open|resolved|all&limit=` (default `open`,
limit 1–500, default 100; the website asks for 500), most recently uploaded first:

```json
{
  "items": [
    {
      "id": "<uuid>",
      "reasonCode": "unknown_character",
      "status": "open",
      "characterGuid": "Player-...",
      "deathInstant": "...", "ordinal": 0, "encounterId": null,
      "run": { "challengeMapId": 9001, "keystoneLevel": 12, "startedAt": "..." },
      "seasonHint": null,
      "dungeon": { "id": "<uuid>", "name": "...", "shortName": null },
      "character": null,
      "primaryCause": null,
      "firstSeenAt": "...", "lastSeenAt": "...",
      "resolvedEventId": null
    }
  ],
  "total": 1,
  "openCounts": { "unknown_character": 1, "unmapped_challenge_map": 0, "season_needs_review": 0 },
  "assignableCharacters": [{ "id": "<uuid>", "name": "...", "classKey": null, "playerId": "<uuid>", "playerDisplayName": "..." }],
  "assignableDungeons": [{ "id": "<uuid>", "name": "...", "shortName": null }]
}
```

`dungeon` / `character` are what the held map id / GUID resolve to **now**
(`null` while still unknown). `firstSeenAt` / `lastSeenAt` are the receive times of
the first and the latest companion batch that delivered the event, so a
website re-check never looks like a new upload. `total` counts every item
matching `status`; when it exceeds `items.length` the list is capped and the
page says so. `assignableCharacters` are characters without a
GUID; `assignableDungeons` are dungeons without a `challenge_map_id`.

### Resolving held uploads

The smallest safe path: the editor names an **existing** character or dungeon;
the GUID or map id always comes from the held event, never from the request.
Then the held events are re-evaluated with exactly the ingest rules (same
planner, precedence, season resolution, and aggregate refresh).

| Route | Body | Effect |
| ----- | ---- | ------ |
| `POST /api/review-items/{itemId}/assign-character` | `{ "characterId": "<uuid>" }` | Sets that character's `guid` to the item's GUID, then re-checks every open item with that GUID |
| `POST /api/review-items/{itemId}/assign-dungeon` | `{ "dungeonId": "<uuid>" }` | Sets that dungeon's `challenge_map_id` to the item's map id, then re-checks every open item from that map |
| `POST /api/review-items/reprocess` | `{ "reviewItemIds": ["<uuid>"] }` (empty or omitted = every open item) | Re-checks only; use after fixing season bounds or season pools in the database |

All three return `{ "results": [{ "reviewItemId", "outcome", "code", "serverEventId"? }] }`
with `outcome` `accepted`, `duplicate` (already canonical; the item is closed
against it), `needs_review` (still held, `code` = current reason), or
`rejected` (stored payload no longer passes semantic checks; still held).

- Never creates players, characters, or dungeons, and never picks between
  players.
- Refuses to overwrite: 409 `character_guid_conflict` (character already has a
  different GUID), `guid_already_assigned` (GUID is on another character; use
  reprocess), `dungeon_map_conflict`, `map_id_already_assigned`. 404 for an
  unknown item, character, or dungeon. Assigning what is already assigned is
  idempotent (re-checks whatever is still open).
- **A held item never silently disappears.** It leaves `open` only by becoming
  a canonical event (`status = resolved`, `resolvedEventId` set); resolved
  items stay listed under `status=resolved`.
- One transaction; advisory locks per `clientEventId` in ingest order, so a
  concurrent companion upload of the same death yields exactly one event.
- The accepted event keeps the batch that last delivered it as
  `first_batch_id`. Stored batch results are not rewritten: replaying that
  batch byte for byte still returns its original `needs_review`.
- Season bounds and season pools have no website route (owner ops via SQL;
  `starts_at`/`ends_at` must stay non-overlapping). Re-check afterwards. The
  companion's re-upload (`requeue`) also works: a new batch re-evaluates held
  events.
- Logs record outcome counts only (no GUIDs or payloads).

## Companion ingest

`POST /api/companion/v1/deaths/batch` implements the companion v1 contract.
The normative wire spec, schemas, error codes, and examples are in
[`contracts/companion/v1/`](../contracts/companion/v1/CONTRACT.md); this section
only records server behavior and decisions.

- **Auth:** `COMPANION_API_KEY` via `X-API-Key` or `Authorization: Bearer`. It is
  separate from `API_KEY` (neither key works on the other's routes). Empty or
  missing `COMPANION_API_KEY`, or one shorter than 32 characters, → **503** `companion_api_unconfigured` on this route
  only; browser writes are unaffected.
- **Rate limit:** in-memory token bucket per client address, applied after auth so unauthenticated traffic (401) never drains it. Behind a proxy all callers share one address, so the bucket is effectively shared by all companions.
  Defaults 30 requests/minute with burst 10
  (`COMPANION_RATE_LIMIT_PER_MINUTE`, `COMPANION_RATE_LIMIT_BURST`). **429**
  `rate_limit_exceeded` with `Retry-After`. Not shared across server instances.
- **Errors:** the contract envelope `{ "error": { "code", "message", "retryable" } }`
  (this route only).
- **Envelope checks before any transaction:** `Content-Encoding` identity only,
  `Content-Type: application/json` (optional `charset=utf-8`), 1 MiB body, one
  JSON document, depth ≤ 16, duplicate object keys rejected, JSON Schema
  structure, `schemaVersion: 1`, `batchId`, 1–500 events, and the same
  `clientEventId` twice with different content (**409** `event_id_conflict`).
- **Per-event semantics** (HTTP 200 `rejected`): `clientRunId` / `clientEventId`
  hash recomputation, real calendar instants, `death_before_run_start`, cause
  rank duplicates/gaps, ordinal ≤ 2³¹−1 (any larger schema-valid ordinal is a per-event `invalid_ordinal`).
- **One transaction per batch.** Results are in input order:
  - `accepted` — canonical `death_events` row with `category = death`,
    `revision = 1`; the aggregate cell is re-derived and its revision bumped once
    per batch.
  - `duplicate` — same `clientEventId` and immutable fingerprint as a stored
    event; never touches the event (corrections survive) or totals.
  - `needs_review` — persisted in quarantine (`companion_review_items`), never
    aggregated. Precedence: `unknown_character` (GUID not on any
    `characters.guid`), then `unmapped_challenge_map` (no
    `dungeons.challenge_map_id`; no dungeon is ever created), then
    `season_needs_review` (run start not inside exactly one bounded season, the
    `seasonId` hint disagrees, or the dungeon is not in that season's pool).
    `is_current` is never used.
- **Replay:** same `batchId` + byte-identical body returns the stored results
  (200). Different body → **409** `batch_conflict`. A changed immutable
  fingerprint for a known `clientEventId` → **409** `event_id_conflict` and the
  whole batch rolls back.
- **Quarantine re-upload:** uploading a quarantined event again re-evaluates it.
  If the GUID/map/season now resolves (for example after an operator set
  `characters.guid`), it is accepted and the review item is marked `resolved`.
- **Concurrency:** uploads of the same `clientEventId` may race (for example a
  retry overlapping the original request). Each `clientEventId` is serialized
  with a transaction-scoped advisory lock, so exactly one upload accepts it and
  the others get `duplicate`.
- **Operating rule: one companion installation per tracked character.** Each
  character GUID must be listed in `YEETCRAFT_TRACKED_GUIDS` on exactly one PC.
  `clientRunId` and `clientEventId` hash the run-start and death instants that
  each PC reads from its own combat log, at millisecond precision. Those are
  local wall-clock times (converted with that PC's `WOW_LOG_TIMEZONE`), so two
  PCs that saw the same death almost never produce the same IDs: a clock a few
  milliseconds apart, or a different timezone setting, gives a different
  `clientRunId` and therefore different `clientEventId`s. The server then
  accepts both copies and the death is counted twice. The duplicate handling
  above only covers the same installation (or byte-identical IDs) uploading
  again; it cannot merge two observers. Track your own characters only.
- **Failure:** any database error rolls back the batch (nothing stored, not even
  the `batchId`) and returns **503** `ingest_temporarily_unavailable`; retrying
  the same batch is safe.
- **Audit:** one log line per request with `batchId`, event count, outcome counts
  or the stable error code. No bodies, GUIDs, causes, or credentials.

The ADR 002 rollout precondition (the website sends `expectedRevision`) is met.
On a hosted database, set `COMPANION_API_KEY` only after migrations 005 and 006
are applied and the current backend is deployed
([deploy order](../backend/db/migrations/README.md)).

## CORS

`CORS_ALLOWED_ORIGINS` is a comma-separated allowlist. Defaults cover local Vite/E2E origins. Production must include the deployed frontend origin.

Every response carries `Vary: Origin` (with an allowed, disallowed, or no
`Origin`), so shared and browser caches never serve a response fetched without
CORS headers to the allowed frontend.

## Server behaviour

- **Timeouts:** read header 5 s, read 15 s, write 30 s, idle 60 s, so slow
  clients cannot hold connections open.
- **Shutdown:** on `SIGINT`/`SIGTERM` the server stops accepting connections and
  waits up to 20 s for in-flight requests (then force-closes any left) before
  closing the database pool.
- **Panics:** a handler panic returns **500** `{ "error", "message" }` and logs
  the panic with its stack. If the handler had already started its response, the
  panic is logged and the connection is aborted (no second body), so a truncated
  response never looks complete to the client.
- **Logs:** unexpected database errors are logged by SQLSTATE, constraint, and
  table only; PostgreSQL message and detail text (which can quote row values
  such as character GUIDs) is never logged.

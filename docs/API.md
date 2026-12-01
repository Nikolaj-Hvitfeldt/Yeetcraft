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
| `PATCH` | `/api/stats/batch` | Yes* | Batch update player dungeon stats (optional `expectedRevision`) |
| `POST` | `/api/death-events/{eventId}/corrections` | Yes* | Website reclassification of one ingested death event |
| `POST` | `/api/companion/v1/deaths/batch` | Companion key | Companion death-event ingest (contract v1) |

Empty `seasonId` on optional query params resolves to the current season (`is_current = true`).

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
          "name": "MostDope",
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

## Write authentication

\*Write auth requires a non-empty `API_KEY` on the server.

- An empty or missing `API_KEY` does **not** open writes — the server returns **503** on mutation requests (fail-closed).
- The frontend unlocks editing via `?token=` on page URLs (stored in `localStorage`, then stripped from the URL).
- `PATCH` requests send `X-API-Key`. The backend also accepts `Authorization: Bearer <token>`.
- Query `?token=` on **API** routes is **not** supported.
- Token comparison uses constant-time equality.

### Batch body

```json
{
  "playerId": "<uuid>",
  "seasonId": "<uuid>",
  "stats": [{ "dungeonId": "<uuid>", "deaths": 0, "yeets": 0 }]
}
```

Validation includes UUID format, at least one dungeon update, no duplicate dungeon IDs, and non-negative deaths/yeets.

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
  before. ADR 002 makes it required once the frontend sends it; that switch is a
  later change.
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

There is no website read route for events or the review queue yet (Phase 4).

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
- **Concurrency:** several installations may upload the same deaths at once.
  Each `clientEventId` is serialized with a transaction-scoped advisory lock, so
  exactly one upload accepts it and the others get `duplicate`.
- **Failure:** any database error rolls back the batch (nothing stored, not even
  the `batchId`) and returns **503** `ingest_temporarily_unavailable`; retrying
  the same batch is safe.
- **Audit:** one log line per request with `batchId`, event count, outcome counts
  or the stable error code. No bodies, GUIDs, causes, or credentials.

Do not enable companion writes in production until the frontend sends
`expectedRevision` (ADR 002 rollout order).

## CORS

`CORS_ALLOWED_ORIGINS` is a comma-separated allowlist. Defaults cover local Vite/E2E origins. Production must include the deployed frontend origin.

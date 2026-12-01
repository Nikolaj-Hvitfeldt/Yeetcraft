# Architecture

Yeetcraft is a Vite React PWA talking to a Go (chi) API backed by PostgreSQL (typically Supabase). The browser never talks to Supabase directly.

## System context

```mermaid
flowchart TB
  spa[ViteReactPWA] -->|public GET /api| api[GoChiAPI]
  spa -->|PATCH X-API-Key| api
  api --> pg[(SupabasePostgres)]
  spa -.->|IndexedDB cache + outbox| idb[(BrowserStorage)]
  vercel[Vercel] --> spa
  render[Render] --> api
```

## Backend layers

```text
cmd/server          HTTP entrypoint
internal/handler    Request validation, JSON mapping
internal/middleware CORS, recover, API key, companion key + rate limit
internal/repository SQL (pgx), season/leader logic, ingest, ledger, corrections
internal/companion  Companion v1 wire parsing, schema + semantic checks, IDs
internal/slug       Display-name slug helpers (mirrored on FE)
db/schema.sql       Source of truth for tables
```

Each handler depends on a small repository interface (`StatsRepository`, `PlayersRepository`, `CorrectionsRepository`, `ReviewRepository`, `CompanionIngestRepository`, `PublicEventsRepository`) so unit tests can use fakes without Postgres.

## Data model (summary)

| Table | Role |
| ----- | ---- |
| `seasons` | Named seasons; optional non-overlapping `starts_at`/`ends_at`; partial unique index enforces one `is_current` (`is_current` is never ingest authority) |
| `players` | Display names (+ optional `avatar_url`); stored unique `slug` (same rule as `toSlug`) used for profile lookups |
| `characters` | Server-owned WoW character metadata per player |
| `dungeons` | Canonical dungeon list; nullable unique `challenge_map_id` |
| `season_dungeons` | Which dungeons belong to a season (+ order) |
| `player_dungeon_stats` | Aggregate cell revision per player×season×dungeon (ADR 002). Stores no totals (the old columns are unused after 005 and dropped by 007); a cell without a row has revision 0 |
| `stat_adjustments` | Ledger: immutable `legacy_import` baseline and one replaceable `manual` row per cell × category |
| `player_dungeon_totals` (view) | Displayed totals = accepted events by category + baseline + manual. Public reads use this |
| `companion_ingest_batches` | One row per `batchId`: body fingerprint, outcome counts, ordered results for replay |
| `companion_runs` | Immutable Mythic+ run context keyed by `client_run_id` |
| `death_events` | Canonical accepted deaths: `client_event_id`, fingerprint, character/player, season, dungeon, website-owned `category`, event `revision` |
| `death_event_causes` | Up to three ranked causes per event (no names, realms, or player GUIDs) |
| `companion_review_items` | Quarantine for `needs_review` events; never aggregated |
| `death_event_corrections` | Append-only correction audit, also the correction idempotency store |
| `encounters` | Boss catalog per dungeon (journal encounter id, name, order); owner-maintained, migration 008 |
| `spell_names`, `creature_names` | Display names for rank-1 cause ids; owner-maintained, migration 008 |

Stats rows FK into `season_dungeons`, so you cannot record stats for a dungeon outside that season. Canonical `death_events` and their correction audit deliberately do **not** cascade: deleting a player, season, or season dungeon link that has ingested history fails instead of erasing it. Full DDL: [`backend/db/schema.sql`](../backend/db/schema.sql).

Security helpers and RPCs live in [`backend/db/migrations/002_functions_and_security.sql`](../backend/db/migrations/002_functions_and_security.sql). App writes go through repository transactions, not PostgREST. `schema.sql` carries 002's helpers too, so `set_current_season` exists on a fresh database. Migration 007 drops 002's `increment_player_dungeon_stats`, which wrote the old totals columns.

## Derived aggregates (ADR 002)

```text
displayed deaths = count(death_events where category = 'death')
                 + legacy_import death baseline + manual death adjustment
displayed yeets  = count(death_events where category = 'yeet')
                 + legacy_import yeet baseline  + manual yeet adjustment
ignored events count toward neither
```

- `player_dungeon_totals` (view) computes this live; every public aggregate read
  uses it, so JSON shapes are unchanged and cannot drift from the ledger.
- `player_dungeon_stats` stores only the cell `revision`. Every write path
  (PATCH, ingest, correction) bumps it in the same transaction and refuses the
  change (`negative_aggregate`) if the derived totals would go below zero.
- A deferred constraint trigger (`enforce_non_negative_cell_totals`) on
  `stat_adjustments` and `death_events` is the database backstop: any
  transaction, including manual SQL, that leaves a cell with negative derived
  totals fails at commit with 23514.
  Totals exist in exactly one place, so nothing can drift.
- Migration 005 imports every existing `player_dungeon_stats` row as an
  immutable `legacy_import` baseline, checks that every cell's derived total
  equals its old absolute value (and rolls back otherwise). It is additive: the
  old `player_dungeon_stats.deaths/yeets` stay so the previous backend keeps
  working, and a temporary bridge trigger turns its writes into `manual`
  adjustments. Migration 007 drops the old columns once the new backend is live.
  No runs or timestamps are fabricated. Deploy order:
  [`backend/db/migrations/README.md`](../backend/db/migrations/README.md).
  Integration tests apply the frozen pre-005 schema plus the real migrations in
  scratch schemas (happy path, a failing parity guard, the bridge, and
  `schema.sql` equality), and run the pre-Phase-3 read SQL over the old
  absolutes to compare with the new reads.

## Companion ingest

```mermaid
flowchart LR
  companion[Companion app] -->|POST /api/companion/v1/deaths/batch COMPANION_API_KEY| auth[Companion auth]
  auth --> rl[Rate limit]
  rl --> handler[companion_ingest handler: transport + envelope checks]
  handler --> repo[IngestRepository: one transaction]
  repo --> events[(death_events)]
  repo --> review[(companion_review_items)]
  repo --> cells[(player_dungeon_stats revision)]
```

`internal/companion` validates the wire format (mirroring the v1 JSON Schema)
and recomputes `clientRunId`/`clientEventId`. The repository claims the
`batchId`, takes advisory locks per `clientEventId`, resolves GUID → character,
`challengeMapId` → dungeon, and run start → season, then writes accepted
events, quarantine rows, and refreshed aggregate cells in one transaction.
Behavior and error codes: [API.md](./API.md#companion-ingest).

Run **one companion installation per tracked character**: two installations
that track the same character produce different IDs for the same death, and
the server counts it twice. Why:
[API.md](./API.md#companion-ingest) (operating rule).

## Auth model

- **Reads:** public, except the Phase 5 review routes. The Phase 7 public event reads (`/api/deaths`, `/api/runs`, `/api/players/{playerId}/nemesis-boss`) are public and GUID-free
- **Browser writes and editor reads:** shared secret (`API_KEY`) on `PATCH /api/stats/batch`, `POST /api/death-events/{eventId}/corrections`, and every `/api/death-events` / `/api/review-items` route (reads included: GUIDs and correction audit are editor data)
- **Companion ingest:** separate `COMPANION_API_KEY` on `POST /api/companion/v1/deaths/batch` only, behind a route rate limit. The keys are not interchangeable
- **Fail-closed:** missing `API_KEY` or one shorter than 32 characters → 503 on browser writes and review routes; missing `COMPANION_API_KEY` → 503 `companion_api_unconfigured` on ingest only
- **Frontend unlock:** `#token=` link → `localStorage` → `X-API-Key` header
  - The key rides in the URL **fragment**, which browsers never send to the server, so it stays out of hosting and proxy logs. Legacy `?token=` links are still read during the transition; share only `#token=` links. Both are stripped from the address bar before anything else runs (also when storage is blocked), and `<meta name="referrer" content="strict-origin-when-cross-origin">` keeps cross-site referrers to the origin.
  - A link key is adopted automatically only when no key is stored or it equals the stored one. A different key shows an in-page prompt ("Use new link" / "Keep current") and warns when queued edits were saved under the current key, so a stray link cannot silently swap keys.
  - On a 401 the client clears the stored key only if it is the key that request sent, and records the rejection. The Review page and profile then say "This editor link is no longer valid. Ask for a new one." Opening a new valid link clears that state.
  - Write access follows other tabs through the `storage` event. When `localStorage` is blocked, or saving fails while reading still works (for example Safari private mode or a full quota), the key is kept in memory for the tab.
  - **Remaining risk: browser history.** Stripping the URL cleans the address bar and the tab's Back/Forward entry, but the browser records the visit before any page script runs. Global history, history sync (for example Chrome Sync) and address-bar suggestions can therefore still hold the full `#token=` URL, including the key. Anyone who can read that browser profile, or a synced device, can recover the key. Open editor links only on your own devices, use a private window on shared ones, and rotate `API_KEY` (then send new links) if a device may be exposed. Removing this risk would need a different unlock design (for example exchanging a one-time code for the key); that is not implemented.
  - **Noted low risk: router memory.** When a `#token=` link is pasted into a tab already on the same page, the key is captured and stripped from the address bar, but React Router is not told about the `replaceState`, so its in-memory location keeps the old `#token=` hash until the next in-app navigation. No code reads or stores the router hash today. Code that serializes the router location (back-state, analytics, error reports) must not include `location.hash`.

Details: [API.md](./API.md).

## Season resolution

Empty `seasonId` query params resolve to the current season (`is_current`). Optional `starts_at` / `ends_at` bounds are non-overlapping when both are set (`[)` ranges). Companion ingest resolves a run's season only from these bounds (plus the `seasonId` hint and `season_dungeons` membership as corroboration), never from `is_current`; a season without bounds never receives ingested events. Website reads do not use the bounds. Crowns (King of Yeets / King of Deaths / Top Player) are computed in Go (`ComputeSeasonLeaders`) and covered by unit tests.

Switching the current season is a DB ops concern today (`set_current_season` SQL function) — there is no public admin HTTP endpoint.

## Slug parity

Player, dungeon, and season URL slugs are derived from display names in both:

- `backend/internal/slug`
- `frontend/src/utils/slug.ts`

Players have a stored, generated, unique `players.slug` column (migration 006) computed with the same rule; `GET /api/players/by-slug/{playerSlug}/stats` looks players up by it, and an integration test checks it against `slug.ToSlug`. Season and dungeon slugs have no column: the frontend matches them against the loaded season and dungeon lists.

## Offline write path

```mermaid
sequenceDiagram
  participant User
  participant UI
  participant Outbox
  participant API
  User->>UI: Edit deaths/yeets
  UI->>Outbox: Queue PATCH when offline
  Outbox->>API: Flush when online
  API-->>UI: Confirm / reconcile cache
```

See [OFFLINE.md](./OFFLINE.md) for service worker, query persistence, and connection UX.

## Character metadata and planned event evolution

Characters are **server-owned presentation metadata**. Public `GET /api/players`
returns ordered characters (never GUIDs). Profile tags use that roster;
`classKey` maps to existing `wowClass`. Statistics remain owned by players at
season × dungeon granularity — there are no per-character stats.

The frontend still uses `PLAYERS_BY_KEY` for **roles and avatar keys**. Hardcoded
character lists are a **temporary fallback** only when the roster query has no
persisted cache (offline first visit or a failed fetch). Guest/unknown players
keep a synthetic `{ name: displayName }` tag.

Companion ingest, canonical death events, website corrections, and the
adjustment ledger are implemented in the backend (Phase 3; see
[`contracts/companion/v1/IMPLEMENTATION_MAP.md`](../contracts/companion/v1/IMPLEMENTATION_MAP.md)).
The frontend sends `expectedRevision` (Phase 4), so companion writes can be
enabled once migrations 005 and 006 are applied to the hosted database and the
current backend is deployed
([deploy order](../backend/db/migrations/README.md)).
**Nemesis Boss** is implemented (Phase 7); see
[`CHARACTERS_AND_BOSS_NEMESIS.md`](./CHARACTERS_AND_BOSS_NEMESIS.md).

## Website review (Phase 5)

```mermaid
flowchart LR
  editor[Editor on /review] -->|GET with X-API-Key| reads[death-events and review-items reads]
  editor -->|outbox write| corr[POST corrections]
  editor -->|online only| fix[assign-character, assign-dungeon, reprocess]
  fix --> planner[Ingest planner: same rules as an upload]
  planner --> events[(death_events)]
  planner --> review[(companion_review_items)]
```

- `internal/repository/review.go` (reads) and `review_resolve.go` (fixes) hold
  the SQL; `internal/handler/review.go` validates and maps errors.
- Resolution reuses `prepareIngestState` / `plan` / `writeIngestPlan` from
  ingest, so a held event is accepted under exactly the rules a fresh upload
  would face. Nothing creates players, characters, or dungeons.
- The `/review` page is editor-only (`#token=` editor link unlock). Reclassification is a
  `correct-death-event` outbox write ([OFFLINE.md](./OFFLINE.md)). Mapping
  fixes are online-only mutations. Review queries are never persisted.
- Routes and decisions: [API.md](./API.md#website-review-phase-5).

## Public event views (Phase 7)

```mermaid
flowchart LR
  companion[Companion upload] --> events[(death_events)]
  editor[Editor correction] -->|category| events
  events -->|accepted, not ignored| reads[PublicEventsRepository]
  catalogs[(encounters, spell_names, creature_names)] --> reads
  reads --> deaths[GET /api/deaths]
  reads --> runs[GET /api/runs]
  reads --> nemesis[GET /api/players/id/nemesis-boss]
  deaths --> page[/season/deaths and /season/runs pages]
  runs --> page
  nemesis --> card[NemesisBossCard on the profile]
```

- Public, unauthenticated, read-only. `internal/repository/public_events.go`
  selects an explicit column list that never includes `character_guid`,
  `client_event_id`, `client_run_id`, realms, revisions, or correction audit,
  and filters `category <> 'ignored'`. Held uploads are in another table and
  never read. Route behavior: [API.md](./API.md#public-event-views-phase-7).
- The leaderboards are untouched: totals still come only from
  `player_dungeon_totals`; the new reads never write and add no index or lock
  on existing tables (migration 008 only adds catalog tables).
- Keyset paging (`limit` ≤ 50, default 20) keeps payloads small. The deaths
  feed reuses the `death_events (died_at desc, id desc)` index; runs page by
  run start over the season's visible events (a few hundred rows at this
  group's scale).
- Frontend: `/:seasonSlug/deaths` and `/:seasonSlug/runs` (one lazy-loaded
  `ActivityPage`, filters as slugs in the URL), links from the profile and
  dungeon pages (`ActivityLinks`), and `NemesisBossCard` on the profile. The
  queries persist like the leaderboards ([OFFLINE.md](./OFFLINE.md)), and
  editor corrections and held-upload fixes invalidate them.
- Editor-only "Review" links appear only while the editor link is unlocked;
  they open `/review?seasonId=&playerId=&dungeonId=` with those filters set.
- Not shown: whether a key was completed. Contract v1 has no run outcome, so
  that needs a coordinated contract change.

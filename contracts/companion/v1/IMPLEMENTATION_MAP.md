# Companion v1 — Phase 3 implementation file map

> **Status: Phase 3 backend implemented; Phase 5 website review implemented** ([Phase 5](#phase-5-website-review)).
> Hosted rollout is an owner step: migrations 005 and 006, then the current
> backend (`COMPANION_API_KEY` can be set from here on), then 007 once no old
> backend serves traffic ([deploy order](../../../backend/db/migrations/README.md)).
> Per-path status is in the tables below.

| Field | Value |
| ----- | ----- |
| Work package | WP5 |
| Owner | Yeetcraft |
| Phase mapped here | **Phase 3** (backend ingest, schema, handlers, guarded tests, docs) |
| Sibling map | `yeetcraft-companion/docs/PHASE_2_FILE_MAP.md` (companion Phase 2; not in this repository) |
| Canonical contract | [`CONTRACT.md`](./CONTRACT.md), [`schema/`](./schema/), [`examples/`](./examples/) |

This document is a **file map**, not a new protocol. WP1–WP4 semantics remain frozen in this directory and in [`docs/adr/`](../../../docs/adr/README.md).

Phase 3 landed every path marked `implemented (Phase 3)` or `extended (Phase 3)`. Verified behavior is documented in [`docs/API.md`](../../../docs/API.md) and [`docs/ARCHITECTURE.md`](../../../docs/ARCHITECTURE.md). Implementation decisions that the frozen texts left open are recorded in [Phase 3 decisions](#phase-3-decisions-implementation-not-wire-changes) below.

---

## Frozen inputs (do not rewrite)

| Artifact | Role |
| -------- | ---- |
| [`README.md`](./README.md) | Ownership, versioning, privacy, sequencing |
| [`CONTRACT.md`](./CONTRACT.md) | Normative ingest wire contract |
| [`schema/`](./schema/) | Request, response, and error JSON Schema |
| [`examples/`](./examples/) | Synthetic fixtures |
| [ADR 001](../../../docs/adr/001-post-ingest-classification-and-corrections.md) | Website classification and corrections |
| [ADR 002](../../../docs/adr/002-revision-protected-adjustment-ledger.md) | Derived aggregates and revision-protected PATCH |
| [`docs/CHARACTERS_AND_BOSS_NEMESIS.md`](../../../docs/CHARACTERS_AND_BOSS_NEMESIS.md) | Character-slice brief (separate Yeetcraft work) |

---

## Sequencing blockers (resolved)

Both prerequisites landed in `backend/db/schema.sql` and numbered migrations before ingest code.

### 1. Character slice — resolved by `003_characters.sql`

Nullable unique `characters.guid`, the public roster (GUIDs never returned), and frontend character tags landed from [`docs/CHARACTERS_AND_BOSS_NEMESIS.md`](../../../docs/CHARACTERS_AND_BOSS_NEMESIS.md).

**Migration numbering (actual):** `003_characters.sql` (character slice), `004_season_bounds_and_challenge_map_id.sql` (blocker 2), `005_companion_ingest_and_adjustment_ledger.sql` (ingest, events, ledger, corrections, aggregate revision).

### 2. Season bounds and dungeon map ID — resolved by `004_season_bounds_and_challenge_map_id.sql`

These columns were the **blockers for ingest implementation** (season resolution and challenge `MapID` lookup in [`CONTRACT.md`](./CONTRACT.md)):

| Change | Table / column | Constraint |
| ------ | -------------- | ---------- |
| Non-overlapping season bounds | `seasons.starts_at`, `seasons.ends_at` | Required for timestamp-based season resolution; `is_current` is never ingest authority |
| Challenge map identity | `dungeons.challenge_map_id` | Nullable unique; unmapped map IDs → persisted `needs_review`, never auto-create a dungeon |

Land these in `schema.sql` **and** in the first Phase 3 numbered migration (number determined after the character slice) **before** writing ingest repositories or wiring `POST /api/companion/v1/deaths/batch`.

Ingest-time-current assignment on missing, overlapping, or contradictory evidence is forbidden.

---

## testdb applies `schema.sql`, not numbered migrations

**Verified current behavior**

| Component | Path | What it does today |
| --------- | ---- | ------------------ |
| Prepare | [`backend/internal/testdb/client.go`](../../../backend/internal/testdb/client.go) `Prepare` | Applies [`backend/db/schema.sql`](../../../backend/db/schema.sql) once on an empty `_test` database, then seeds. Does **not** iterate `backend/db/migrations/`. |
| Schema path helper | [`backend/internal/testdb/paths.go`](../../../backend/internal/testdb/paths.go) | `SchemaSQLPath`, `SeedSQLPath`, `ResetStatsSQLPath` only. No migrations directory helper. |
| Table probe | [`backend/internal/testdb/guard.go`](../../../backend/internal/testdb/guard.go) `ApplicationTables` | All application tables, including `characters` and the Phase 3 tables. |
| Docs | [`docs/TESTING.md`](../../../docs/TESTING.md) | Documents `prepare` as “apply `schema.sql` once, then seed”. Local testdb Postgres is [`docker-compose.yml`](../../../docker-compose.yml) (`127.0.0.1:55432`), not hosted Supabase. |

Consequence: a table or function that exists **only** in a numbered migration never appears in testdb or `go test ./internal/repository -tags=integration`. That gap already applies to [`002_functions_and_security.sql`](../../../backend/db/migrations/002_functions_and_security.sql) relative to `schema.sql`.

**Phase 3 decision: keep schema.sql-only testdb**

Phase 3 ingest does **not** teach `Prepare` to iterate `backend/db/migrations/`. That would be a separate later task (ordering, idempotency, non-empty databases).

1. Land every table/column Phase 3 tests need in [`backend/db/schema.sql`](../../../backend/db/schema.sql) (fresh-database source of truth) **and** in the next numbered migration after the character slice (hosted/Supabase). Do **not** guess `003`.
2. Numbered migrations must not be the sole copy of test-required DDL.
3. Recorded in [`docs/TESTING.md`](../../../docs/TESTING.md). Do not assume testdb equals a migrated hosted database; `TestSchemaSQLMatchesMigrationChain` checks that `schema.sql` equals the migration chain.
4. Season bounds, `dungeons.challenge_map_id`, ingest/event/quarantine/adjustment/correction columns, and aggregate revision all follow this dual-write rule.

---

## Phase 3 file map (Yeetcraft)

**Owner** is this repository unless noted. **Status:** `implemented (Phase 3)` = created in Phase 3; `extended (Phase 3)` = existing file changed in Phase 3; `existing` = present and not changed by Phase 3.

### Schema, seed, testdb

| Path | Status | Phase | Role |
| ---- | ------ | ----- | ---- |
| `backend/db/schema.sql` | extended (Phase 3) | 3 (after character slice) | Fresh-database DDL: season bounds, `dungeons.challenge_map_id`, ingest/event/quarantine/adjustment/correction tables. Must stay aligned with numbered migrations. |
| `backend/db/migrations/002_functions_and_security.sql` | existing — do not renumber | pre-Phase 3 | Leave in place. Migration 005 drops its `increment_player_dungeon_stats`. |
| `backend/db/migrations/004_season_bounds_and_challenge_map_id.sql` | implemented (Phase 3) | 3 | `starts_at`/`ends_at` (non-overlapping) and `challenge_map_id`. |
| `backend/db/migrations/005_companion_ingest_and_adjustment_ledger.sql` | implemented (Phase 3) | 3 | Additive: aggregate `revision`, `stat_adjustments` + legacy baseline import + parity guard, `companion_ingest_batches`, `companion_runs`, `death_events`, `death_event_causes`, `companion_review_items`, `death_event_corrections`, `player_dungeon_totals` view (`security_invoker`), RLS on new tables and `characters`, and a temporary bridge trigger that turns the older backend's PATCH writes into `manual` adjustments. Keeps `player_dungeon_stats.deaths/yeets`. |
| `backend/db/migrations/006_core_rls_player_slug_and_event_feed_index.sql` | implemented (review fixes; not in the original map) | review fixes | Additive and idempotent: RLS on the pre-Phase 3 tables, stored unique `players.slug`, event feed index. |
| `backend/db/migrations/007_drop_legacy_stat_columns.sql` | implemented (review fixes; not in the original map) | review fixes | **Destructive**: drops `player_dungeon_stats.deaths/yeets`, `increment_player_dungeon_stats`, and the 005 bridge. Applied only after the current backend is live ([deploy order](../../../backend/db/migrations/README.md)). |
| `backend/db/testdata/seed.sql` | extended (Phase 3) | 3 | Synthetic season bounds, challenge map IDs, character GUIDs (after character slice), ingest/quarantine/adjustment fixtures. No real GUIDs, names, realms, credentials, or URLs. |
| `backend/db/testdata/reset_stats.sql` | extended (Phase 3) | 3 | Restore derived aggregates, revisions, and replaceable adjustments to the seeded baseline. |
| `backend/internal/testdb/client.go` | extended (Phase 3) | 3 | `Prepare` / seed / reset / verify. Keep applying `schema.sql` only; do not iterate numbered migrations in Phase 3. |
| `backend/internal/testdb/paths.go` | existing (unchanged) | 3 | Keep schema/seed/reset paths. No migrations helper in Phase 3. |
| `backend/internal/testdb/guard.go` | extended (Phase 3) | 3 | Expand `ApplicationTables` when new public tables exist. |
| `backend/internal/testdb/fixtures.go` | extended (Phase 3) | 3 | Synthetic IDs only. Isolation-season insert currently uses `(id, name, expansion, is_current)` — must gain bounds after `starts_at`/`ends_at`. |
| `backend/internal/testdb/integration.go` | extended (Phase 3) | 3 | `EnsureIsolationSeasonFixtures` SQL must match the new `seasons` shape. |
| `backend/cmd/testdb/main.go` | existing — touch only if Prepare CLI semantics change | 3 | testdb entrypoint. |
| `docker-compose.yml`, `Makefile`, `scripts/testdb.ps1` | existing — do not treat as ingest | DX | Local `yeetcraft_test` on `127.0.0.1:55432`. Not hosted Supabase. |

Exact PostgreSQL table names for ingest batches, runs, death events, causes, quarantine, adjustments, and correction audit are **Phase 3 DDL**. Semantics are frozen: [`CONTRACT.md`](./CONTRACT.md) (batch fingerprint, `needs_review` persistence, GUID resolution) and [ADR 001](../../../docs/adr/001-post-ingest-classification-and-corrections.md) / [ADR 002](../../../docs/adr/002-revision-protected-adjustment-ledger.md) (event revision, audit row, replaceable adjustment, aggregate revision, legacy baseline).

### Focused repositories (SQL and transactions)

Keep handlers thin. Put SQL, joins, aggregation, and transactions in `internal/repository` (existing layout). Do not grow [`backend/internal/repository/stats.go`](../../../backend/internal/repository/stats.go) into the ingest pipeline.

| Path | Status | Phase | Role |
| ---- | ------ | ----- | ---- |
| `backend/internal/repository/stats.go` | extended (Phase 3) | 3 | Public reads and `SetStatsBatch`. Evolve PATCH to revision-protected adjustment replace ([ADR 002](../../../docs/adr/002-revision-protected-adjustment-ledger.md)); keep current JSON read shapes unless a later task changes them. |
| `backend/internal/repository/leaders.go` | existing — touch only if derived totals change leader SQL | 3 | Season leaders. Preserve public behavior. |
| `backend/internal/repository/season_resolve.go` | implemented (Phase 3) | 3 | Resolve run-start instant against non-overlapping `starts_at`/`ends_at`; validate companion `seasonId` hint; corroborate `(seasonId, dungeonId)` membership. Dungeon membership never establishes a season alone. |
| `backend/internal/repository/ingest.go` | implemented (Phase 3) | 3 | Envelope already validated: one transaction, `batchId` fingerprint replay/`batch_conflict`, ordered per-event accept/duplicate/`needs_review`/reject, GUID → character, map ID → dungeon. |
| `backend/internal/repository/events.go` | implemented (Phase 3) | 3 | Canonical event rows (`clientEventId`, server default `category = death`, event revision). Duplicate identical fingerprint must not reset website corrections. |
| `backend/internal/repository/adjustments.go` | implemented (Phase 3) | 3 | Cell locking and revision bump, view-based negative guard, one replaceable manual adjustment per player × season × dungeon × category, aggregate revision. |
| `backend/internal/repository/corrections.go` | implemented (Phase 3) | 3 | Allowed transition matrix, `expectedEventRevision`, correction idempotency, audit insert, aggregate side effects ([ADR 001](../../../docs/adr/001-post-ingest-classification-and-corrections.md)). |
| `backend/internal/companion/` | implemented (Phase 3; not in the original map) | 3 | Wire package with no DB/HTTP deps: single-document JSON decode with depth and duplicate-key checks, structural validation mirroring the request JSON Schema, semantic checks, `clientRunId`/`clientEventId` recomputation, immutable event fingerprint. Keeps the handler thin. |

### Handlers, config, auth, server wiring

| Path | Status | Phase | Role |
| ---- | ------ | ----- | ---- |
| `backend/internal/config/config.go` | extended (Phase 3) | 3 | Load `COMPANION_API_KEY` separately from `API_KEY`. Empty companion key fails closed on the ingest route only. |
| `backend/.env.example` | extended (Phase 3) | 3 | Placeholder `COMPANION_API_KEY` comment; no real secrets. |
| `backend/internal/middleware/auth.go` | existing — do not reuse for companion | 3 | Browser `API_KEY` for `PATCH /api/stats/batch` and website corrections. |
| `backend/internal/middleware/companion_auth.go` | implemented (Phase 3) | 3 | **Second** middleware instance: `COMPANION_API_KEY`, `X-API-Key` or `Authorization: Bearer`, no `?token=`, **503** `companion_api_unconfigured` when empty. |
| `backend/internal/middleware/companion_ratelimit.go` | implemented (Phase 3) | 3 | Route-level rate limit on ingest; **429** `rate_limit_exceeded`. |
| `backend/internal/handler/response.go` | existing — do not change public error shape by default | 3 | Current `{error, message}` helpers for existing routes. |
| `backend/internal/handler/companion_errors.go` | implemented (Phase 3) | 3 | Contract error envelope (`error.code` / `message` / `retryable`) for ingest only. Do not silently replace existing public API errors. |
| `backend/internal/handler/companion_ingest.go` | implemented (Phase 3) | 3 | `POST /api/companion/v1/deaths/batch`: decode, limits, schema/version checks, call ingest repository, map outcomes. Never reuse `PATCH /api/stats/batch`. UUID check: see [UUID validation](#uuid-validation). |
| `backend/internal/handler/corrections.go` | implemented (Phase 3) | 3 | Website correction route (not companion wire). Protect with existing `API_KEY` middleware. |
| `backend/internal/handler/stats.go` | extended (Phase 3) | 3 | Optional `expectedRevision` on PATCH (ADR 002); revision on editor reads. |
| `backend/cmd/server/main.go` | extended (Phase 3) | 3 | Wire companion auth + ingest route; keep public GETs and `API_KEY` PATCH. Audit accepted/rejected **batch metadata** without payloads or credentials. |

### Guarded tests and fixtures

| Path | Status | Phase | Role |
| ---- | ------ | ----- | ---- |
| `backend/internal/handler/companion_ingest_test.go` | implemented (Phase 3) | 3 | Status codes, auth fail-closed, limits, version mismatch, ordered results. Synthetic bodies only. |
| `backend/internal/handler/corrections_test.go` | implemented (Phase 3) | 3 | Transition matrix, stale event revision, idempotency conflict. |
| `backend/internal/handler/stats_batch_test.go` | existing (unchanged); sibling `stats_batch_revision_test.go` added | 3 | `expectedRevision` / `stale_revision` tests live in the sibling. |
| `backend/internal/middleware/auth_routes_test.go` | sibling added: `companion_auth_test.go` (Phase 3) | 3 | Prove companion key ≠ `API_KEY`; empty companion key → 503 on ingest only. |
| `backend/internal/middleware/companion_auth_test.go` | implemented (Phase 3) | 3 | Companion auth unit tests. |
| `backend/internal/repository/stats_integration_test.go` | extended (Phase 3) | 3 | Rollback test moved to the ledger helpers. Adjustment/revision parity lives in the sibling `ledger_integration_test.go` (old-vs-new read parity, manual replace, stale batch, legacy import). |
| `backend/internal/repository/ingest_integration_test.go` | implemented (Phase 3) | 3 | `-tags=integration`, `YEETCRAFT_TEST_MODE=1`, `TEST_DATABASE_URL`. Atomic batch, replay, `batch_conflict`, `event_id_conflict`, unknown GUID quarantine, unmapped map ID, season `needs_review`, rollback. |
| `backend/internal/repository/season_resolve_test.go` | implemented (Phase 3) | 3 | Bounds gaps/overlaps, stale hint, out-of-pool dungeon. Unit and/or integration as appropriate. |
| `backend/internal/repository/migration_integration_test.go` + `backend/db/testdata/pre_005_schema.sql` | implemented (Phase 3; not in the original map) | 3 | Applies the frozen pre-005 schema and the real migrations 005–007 in rolled-back scratch schemas: the parity guard, the 005 bridge, 006 idempotency, the 007 drop, and `TestSchemaSQLMatchesMigrationChain` (`schema.sql` equals the chain). |
| `backend/internal/repository/corrections_integration_test.go` | implemented (Phase 3) | 3 | Correction + aggregate revision in one transaction. |
| `contracts/companion/v1/examples/` | existing — assert against, do not fork | 3 | Handler tests may load these synthetic examples. They remain the canonical fixtures. |

### Documentation (Phase 3 updates)

| Path | Status | Phase | Role |
| ---- | ------ | ----- | ---- |
| `docs/API.md` | extended (Phase 3) | 3 | Ingest and correction routes, PATCH `expectedRevision`. |
| `docs/ARCHITECTURE.md` | extended (Phase 3) | 3 | Companion ingest layer, derived aggregates, separate companion key. |
| `docs/TESTING.md` | extended (Phase 3) | 3 | Phase 3 **keeps schema.sql-only testdb** (decision above); new integration test files. |
| `docs/OFFLINE.md` | extended (Phase 4) | enablement (see below) | Browser outbox `stale_revision` handling. |
| `docs/DEVELOPMENT.md` | extended (Phase 3) | 3 | `COMPANION_API_KEY` placeholder in the env table. |
| `docs/adr/README.md` | existing | 1 (done) | Points here. |
| `contracts/companion/v1/*` | existing | 1 (frozen) | Do not rewrite protocol in Phase 3 except compatibility amendments. |

---

## Explicitly out of this Phase 3 map

| Item | Why |
| ---- | --- |
| Character-slice Go/SQL/frontend files | Separate Yeetcraft work; blocker, not ingest implementation. See [`docs/CHARACTERS_AND_BOSS_NEMESIS.md`](../../../docs/CHARACTERS_AND_BOSS_NEMESIS.md). |
| Companion `internal/parser`, SQLite, watcher, uploader | Companion Phase 2 / 4. See sibling `yeetcraft-companion/docs/PHASE_2_FILE_MAP.md`. |
| Copying this contract into the companion repo as source of truth | Forbidden. Companion records [`CHECKSUMS.sha256`](./CHECKSUMS.sha256) and may generate derived copies in Phase 2 tests. |
| Frontend revision / outbox (ADR 002 enablement) | Not Phase 3 backend. Required before companion event writes are enabled; **done in Phase 4** ([`docs/OFFLINE.md`](../../../docs/OFFLINE.md#revision-protected-edits-adr-002-frontend-side)). |
| CI jobs, Wails, addon, real GUIDs/PII | Out of WP5 and out of Phase 3 ingest. CI was added later ([`docs/TESTING.md`](../../../docs/TESTING.md#ci)). |
| Per-installation companion principals | Deferred past the fixed-group MVP (`installationId` is diagnostics only). |

Rollout reminder from the ADRs (not new protocol): frontend `expectedRevision` support lands before enabling companion event writes. The character slice, season/dungeon columns, ingest, corrections, and frontend revision handling have all shipped; what remains is the hosted migration order linked at the top.

---

## Phase 3 implementation notes (not wire changes)

These are implementation constraints. They do **not** amend [`CONTRACT.md`](./CONTRACT.md) or JSON Schema.

### UUID validation

[`CONTRACT.md`](./CONTRACT.md#wire-formats) and [`schema/ingest-batch-request.schema.json`](./schema/ingest-batch-request.schema.json) accept a lowercase hyphenated `8-4-4-4-12` hex UUID. That pattern is **looser** than existing browser/API `isValidUUID` (RFC 4122 version nibble `[1-5]` and variant `[89ab]`).

- Phase 3 ingest must **not** silently reuse `isValidUUID` or tighten the schema `pattern`.
- Companion and server **generators** should emit RFC 4122 version-4 UUIDs, matching the synthetic examples (`…-4000-8000-…`).
- Rejecting nil UUIDs or non-v4 IDs on the wire requires an explicit v1 contract amendment, not a handler-only surprise.

Implemented as specified: ingest validates UUIDs with the schema pattern in `internal/companion/schema.go`, not `isValidUUID`. The website correction route, which is not companion wire, keeps `isValidUUID`.

### Phase 3 decisions (implementation, not wire changes)

Choices the frozen contract and ADRs left open, made while the owner was unavailable. Revisit any of them as a separate change.

| Topic | Decision |
| ----- | -------- |
| Derived read model | `player_dungeon_totals` view (events + `legacy_import` + `manual`) backs every public aggregate read. `player_dungeon_stats` stores only `revision` (the application stops using its `deaths`/`yeets` columns after 005; 007 drops them), so totals exist in one place. Negative derived totals are refused from the view (`negative_aggregate`). |
| Aggregate revision granularity | One bump per cell per ingest batch (not per event), per PATCH row, per correction. A never-written cell reports `0`. |
| PATCH `expectedRevision` | Optional. Absent = legacy last-writer-wins so the current frontend keeps working. Any stale row rejects the whole batch with 409 `{ error: "stale_revision", message, conflicts[] }`. The frontend sends it since Phase 4; making it required is still open. |
| Manual adjustment rows | PATCH always upserts both `death` and `yeet` manual rows (amount may be 0 or negative). Legacy rows are only inserted, never updated by application code; no trigger enforces that (a check constraint keeps legacy amounts non-negative). |
| Legacy import | Migration 005 imports every pre-existing cell as `legacy_import` and verifies derived totals equal the old absolutes (raises otherwise, rolling back). It keeps the old columns; 007 drops them. There is no runtime import path. |
| Event identity storage | `death_events` stores the observed GUID, canonical instant text, `died_at` (floored to µs), `player_id` at accept time (aggregation does not follow later character reassignment), and the `seasonId` hint. |
| Fingerprints | Batch: SHA-256 of the raw body bytes. Event: SHA-256 over the contract's immutable tuple with the same length-prefixed encoding as the ID recipes (tag `yeetcraft-event-fingerprint-v1`); `seasonId` hint excluded. |
| Concurrency | Transaction-scoped advisory locks per `clientEventId` (key = first 8 bytes of the digest), taken in sorted order, so concurrent installations uploading the same death accept it once. |
| needs_review precedence | `unknown_character`, then `unmapped_challenge_map`, then `season_needs_review`. |
| Quarantine re-upload | Re-uploading an open review item re-evaluates it; if it now resolves it is accepted and the item is marked `resolved`. A changed fingerprint for a quarantined `clientEventId` is `event_id_conflict`. |
| Deletes | `death_events` and `death_event_corrections` foreign keys do not cascade: deleting a player, season, `season_dungeons` link, or event that has ingested history fails (23503) instead of silently erasing events and audit. Causes still cascade with their event. |
| Write shape | Events are decided in memory from prefetched state, then written with bulk `unnest` statements (runs, events, causes, review upserts, review resolution), so round trips do not grow with batch size. Verified under pgx simple-protocol mode (Supabase pooler). |
| Key strength | `COMPANION_API_KEY` must be at least 32 characters or ingest stays 503 `companion_api_unconfigured`. Failed attempts are not rate limited (auth runs first so unauthenticated traffic cannot drain the shared bucket), so the key length is what prevents guessing. Route wiring is shared (`middleware.RegisterCompanionIngestRoute`) so tests cover the real order. |
| Negative totals | Repository writes refuse negative derived totals before commit; a deferred constraint trigger on `stat_adjustments` and `death_events` rejects any transaction (including manual SQL) that leaves a negative cell, at commit with 23514. |
| Large ordinals | Ordinals have no schema maximum; values above 2^31-1 (clamped above int64) are a per-event `invalid_ordinal`, never a whole-request 422. |
| Envelope strictness | Duplicate JSON object keys → `schema_validation_failed`. Integral JSON numbers (for example `1.0`, `1e2`) satisfy `integer`; integrality is decided exactly from the decimal literal, so `9001.000…0001` is rejected however many digits it has. `environmentalType` is limited to 64 UTF-8 bytes (CONTRACT limits) which is never looser than the schema's 64 characters. Invalid UTF-8 → `invalid_json`. |
| Rate limit | In-memory token bucket per TCP peer address, after companion auth (unauthenticated requests cannot drain it); 30/min, burst 10, configurable. Not shared across instances; `X-Forwarded-For` is not trusted. |
| Errors | Ingest uses the contract envelope; the correction route and PATCH keep `{error, message}` with stable codes (`stale_revision`, `stale_event_revision`, `correction_idempotency_conflict`, `transition_not_allowed`, `negative_aggregate`). |
| Corrections route | `POST /api/death-events/{eventId}/corrections` behind `API_KEY`; `actor` is client-supplied (1–128 chars). A correction that would make a displayed total negative (for example after a manual PATCH lowered the cell) is rejected with 409 `negative_aggregate`. |
| Supabase exposure | RLS enabled on new tables and on `characters` (GUIDs); the view is `security_invoker`. |

### Left after Phase 3 (status)

- Frontend `expectedRevision` + outbox `stale_revision` handling: **done (Phase 4)**. Making `expectedRevision` required: open.
- Enabling companion writes in production (`COMPANION_API_KEY`) and running migrations 005–007 on the hosted database: **open (owner rollout step)**. Back up first, apply 005 and 006 before deploying the current backend and 007 after it is live; the [deploy order](../../../backend/db/migrations/README.md) keeps a working backend at every step. Phase 5 adds no migration.
- Website read routes and UI for death events, the review queue (`companion_review_items`), and corrections; operator flow to map GUIDs: **done (Phase 5, below)**. Season bounds stay an owner SQL step followed by a re-check.
- Hosted data setup: real `seasons.starts_at/ends_at`, `dungeons.challenge_map_id`, and `characters.guid` (never committed): open. GUIDs and map ids can now be attached from held uploads on the Review page.
- Optional: persistent/shared rate limiting if the API runs on more than one instance; Nemesis Boss statistics.

---

## Phase 5 website review

**Status: implemented (Phase 5).** Behavior: [`docs/API.md`](../../../docs/API.md#website-review-phase-5), [`docs/OFFLINE.md`](../../../docs/OFFLINE.md), [`docs/ARCHITECTURE.md`](../../../docs/ARCHITECTURE.md#website-review-phase-5). No schema change and no wire change.

| Path | Status | Role |
| ---- | ------ | ---- |
| `backend/internal/repository/review.go` | implemented (Phase 5) | Event feed (filters, keyset cursor, rank-1 cause, last correction, revision; no GUID), single event, review queue with resolved dungeon/character, open counts, assignable characters/dungeons |
| `backend/internal/repository/review_resolve.go` | implemented (Phase 5) | Assign GUID to an existing character / map id to an existing dungeon, re-check held items through the ingest planner |
| `backend/internal/handler/review.go` | implemented (Phase 5) | Validation, error mapping, `RegisterReviewRoutes` |
| `backend/cmd/server/main.go` | extended (Phase 5) | Mounts the review routes behind `API_KEY` |
| `backend/internal/repository/review_integration_test.go`, `backend/internal/handler/review_test.go`, `backend/internal/middleware/review_auth_test.go` | implemented (Phase 5) | Integration, handler, and auth tests |
| `frontend/src/components/review/`, `frontend/src/hooks/useReview.ts`, `frontend/src/utils/review-format.ts` | implemented (Phase 5) | Editor-only `/review` page |
| `frontend/src/lib/write-outbox/` (`types.ts`, `store.ts`, `sync.ts`, `resolve-conflict.ts`, `handlers/`, `reconcile-corrections.ts`) | extended (Phase 5) | `correct-death-event` outbox write, `stale_event_revision` conflicts |
| `frontend/src/api/schemas.ts`, `frontend/src/api/api.ts` | extended (Phase 5) | Review schemas and editor fetches |
| `frontend/e2e/tests/write/review.spec.ts`, `frontend/e2e/helpers/companion.ts` | implemented (Phase 5) | Playwright: uploads synthetic deaths, reclassifies, held item stays |

Decisions made while the owner was unavailable (revisit as separate changes):

| Topic | Decision |
| ----- | -------- |
| Read auth | Every review route, reads included, is behind `API_KEY`. The queue carries raw GUIDs; the feed carries ignored events and correction audit. No public event feed yet. |
| GUID exposure | GUIDs appear only in `GET /api/review-items` (editor evidence for linking). The event feed never includes them. Review queries are never persisted in the browser. |
| Resolution path | Server-side re-check through the existing ingest planner instead of relying on the companion to resend. The companion's re-upload still works. |
| What an editor can change | Attach a held GUID to an **existing** character without a GUID, or a held map id to an **existing** dungeon without one. Never overwrite a different value, never create rows, never choose between players. |
| Season bounds | No website route (overlapping bounds and pool membership are owner decisions). Fix in SQL, then re-check. |
| Accepted event batch | `first_batch_id` = the batch that last delivered the held event. Stored batch results stay unchanged, so replay stays byte-stable. |
| Lock order | All per-event advisory locks are taken up front in sorted order, like ingest, so a concurrent upload cannot deadlock a re-check. |
| Correction actor | `website-editor` (single shared `API_KEY` principal). |
| Offline | Reclassification is an outbox write (`correct-death-event`), new idempotency key per body; `stale_event_revision` → `conflict` (re-apply on fresh revision or discard). Mapping fixes are online-only. |
| 422 | Browser treats 422 as non-retryable (`validation`). |
| Season filter | Empty `seasonId` on review routes means all seasons, unlike public reads. |

---

## Validate package

Phase 1 machine checks: [`VALIDATION.md`](./VALIDATION.md) and
[`scripts/validate-contract.ps1`](./scripts/validate-contract.ps1). This map
is included in relative-link resolution. Protocol text in [`CONTRACT.md`](./CONTRACT.md)
stays frozen.

**CI (added after Phase 1):** the Yeetcraft `Contract` job runs the Validate
script and the checksum check; the `Backend` and `Integration` jobs run the
ingest handler and repository suites; companion CI checks its derived-fixture
drift ([`VALIDATION.md`](./VALIDATION.md#ci)).

Do not require Go or npm runtime suites for Validate unless those trees are edited.

---

## Related documentation

| Document | Role |
| -------- | ---- |
| [`CONTRACT.md`](./CONTRACT.md) | Normative ingest contract |
| [`README.md`](./README.md) | Contract ownership |
| [`docs/TESTING.md`](../../../docs/TESTING.md) | Verified testdb behavior (schema.sql only today) |
| [`docs/CHARACTERS_AND_BOSS_NEMESIS.md`](../../../docs/CHARACTERS_AND_BOSS_NEMESIS.md) | Character-slice blocker |
| Sibling `yeetcraft-companion/docs/PHASE_2_FILE_MAP.md` | Companion Phase 2 map |

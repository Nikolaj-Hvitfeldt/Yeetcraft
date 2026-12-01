# Testing

Yeetcraft uses four layers: **Vitest** (frontend units), **Go unit/handler tests**, **Go repository integration tests** (PostgreSQL), and **Playwright** (Chromium E2E).

Tests never mutate dev or production databases — all DB tooling refuses non-`_test` database names and requires `YEETCRAFT_TEST_MODE=1`.

```text
        Playwright E2E (Chromium read/write)
      Go repository integration (Postgres _test)
    Vitest + Go unit/handler/middleware
```

## 1. Frontend unit tests

```powershell
cd frontend
npm test
```

## 2. Go unit, middleware, and handler tests

Runs handler, middleware, companion wire, repository unit (season resolution, transition matrix), slug, and testdb package tests. Does **not** run integration-tagged PostgreSQL tests.

Companion ingest handler tests (`internal/handler/companion_ingest_test.go`) and wire tests (`internal/companion`) load the canonical synthetic fixtures from [`contracts/companion/v1/examples/`](../contracts/companion/v1/examples/) and compare responses and error codes against them. Do not fork those fixtures.

```powershell
cd backend
go test ./...
```

## 3. Test database setup

Use **local Docker Postgres**, not the hosted Yeetcraft / Supabase database. The database name must contain `_test` (the compose file uses `yeetcraft_test` on **127.0.0.1:55432**).

### Docker (recommended)

Requires Docker Desktop. From the repository root:

```powershell
# Windows (no Make required)
.\scripts\testdb.ps1 up
.\scripts\testdb.ps1 prepare

# Git Bash / WSL / macOS / Linux
make up
make prepare
```

Equivalent Compose commands: `docker compose up -d --wait` and `docker compose down`. `make destroy` / `.\scripts\testdb.ps1 destroy` stops the container **and** deletes the local volume.

`prepare` is for an **empty** database only. After the first successful prepare, use `reset` / `verify` (or `.\scripts\testdb.ps1 reset`). Do not run `prepare` against hosted Supabase.

`.\scripts\testdb.ps1` sets env vars only for **that process**. For Playwright in your current shell:

```powershell
. .\scripts\testdb-env.ps1
```

### Environment

Set these in your shell before running testdb, integration, or E2E commands **if you are not using** `make` / `scripts/testdb.ps1` (those set `YEETCRAFT_TEST_MODE` and `TEST_DATABASE_URL` for you). Use non-production test secrets only.

| Variable | Purpose |
| -------- | ------- |
| `YEETCRAFT_TEST_MODE` | Must be `1` for testdb and integration tests |
| `TEST_DATABASE_URL` | PostgreSQL URI for the `_test` database |
| `API_KEY` | Write token for E2E, at least 32 characters (shorter keys return 503); must match `E2E_WRITE_TOKEN` |
| `E2E_WRITE_TOKEN` | Same value as `API_KEY` for Playwright write tests |

```powershell
$env:YEETCRAFT_TEST_MODE = '1'
$env:TEST_DATABASE_URL = 'postgres://postgres@127.0.0.1:55432/yeetcraft_test?sslmode=disable'
$env:API_KEY = 'e2e-test-token-not-a-secret-00000000'
$env:E2E_WRITE_TOKEN = 'e2e-test-token-not-a-secret-00000000'
```

### testdb commands

Run from `backend/`:

```powershell
cd backend
go run ./cmd/testdb prepare   # empty DB only: apply schema.sql once, then seed
go run ./cmd/testdb seed      # upsert deterministic fixtures
go run ./cmd/testdb reset     # restore mutable stats to seeded baseline
go run ./cmd/testdb verify    # assert baseline matches seed data
```

- **`prepare`** — for an empty test database only. Applies non-idempotent `schema.sql` once, then seeds. Fails if tables already exist.
- **`reset`** — idempotent; deletes test-created companion ingest rows (batches, runs, events, causes, review items, corrections) and `manual` adjustments, restores the seeded `legacy_import` baseline, and deletes all `player_dungeon_stats` revision rows (every cell back to revision 0).
- **`verify`** — checks seeded entities (season bounds `[2025-01-01, 2026-01-01)`, synthetic character GUIDs `Player-9999-0000000N`, dungeon map IDs 9001/9002), the legacy baseline rows, displayed totals from `player_dungeon_totals`, no manual adjustments or events in the seeded season, and revision 0.
- All commands refuse databases whose name does not contain `_test`.

## 4. Repository integration tests

PostgreSQL integration tests for the repository package. They **fail fast** when misconfigured — they never silently skip.

| File | Covers |
| ---- | ------ |
| `stats_integration_test.go` | PATCH, season isolation, ordering, rollback |
| `ledger_integration_test.go` | Old-vs-new read parity (pre-Phase-3 read SQL over a temp table of absolute values vs the new view-based reads, at baseline and after mixed ingest/correction/PATCH), manual adjustment replace, `expectedRevision` / stale batch, last-writer-wins without revision |
| `ingest_integration_test.go` | Atomic batch, replay, duplicates, `batch_conflict`, `event_id_conflict` (stored and quarantined), unknown GUID quarantine then resolution, unmapped map ID, season `needs_review` (gap, stale hint, out-of-pool dungeon), mixed ordering, database-failure rollback, concurrent installations |
| `migration_integration_test.go` | Applies the frozen `db/testdata/pre_005_schema.sql` plus the real migration 005 in a rolled-back scratch schema: totals preserved, columns dropped, and the parity guard aborting (columns kept) on a corrupted baseline |
| `corrections_integration_test.go` | Transition math incl. death→yeet preserving totals, idempotent replay, idempotency conflict, stale event revision, no-op, negative-total rollback, duplicate ingest not resetting a correction |
| `review_integration_test.go` | Event feed filters, keyset paging, no GUIDs; death→yeet→death and ignored totals using feed revisions; stale revision rejected without changes; assign character / dungeon accepting every held death, refusals (different GUID, GUID on another character, map conflict), ingest precedence, re-check never dropping a held item, season fix then re-check, original batch replay unchanged |
| `season_bounds_integration_test.go`, `players_integration_test.go` | Season bounds constraints, roster |

### testdb applies `schema.sql` only

`prepare` applies [`backend/db/schema.sql`](../backend/db/schema.sql) once; it does **not** run `backend/db/migrations/`. The SQL splitter keeps `$$`-quoted bodies (functions, `DO` blocks) together. Phase 3 kept this decision: every table, column, and view the tests need is dual-written to `schema.sql` and to the numbered migration (`005_companion_ingest_and_adjustment_ledger.sql`). A test database is therefore not proof that a hosted database is migrated. When changing DDL, apply the previous `schema.sql` plus the new migration to a scratch `_test` database and diff `pg_dump --schema-only` against a fresh `schema.sql` database. For 005 this was done with sample data (totals preserved through `player_dungeon_totals`, columns dropped, schema identical) and with a deliberately broken baseline (the parity guard aborts and keeps the columns).

After pulling Phase 3, an existing local testdb has the old schema. Recreate it (`.\scripts\testdb.ps1 destroy` then `prepare`), or create a second `_test` database in the same container and point `TEST_DATABASE_URL` at it.

```powershell
cd backend
go test ./internal/repository -tags=integration
```

Requires `YEETCRAFT_TEST_MODE=1`, `TEST_DATABASE_URL` pointing at a `_test` database, and a prepared test DB.

```powershell
.\scripts\testdb.ps1 integration
# or: make test-integration
```

## 5. Playwright E2E

Chromium smoke tests (desktop and a Pixel 7 phone viewport). The E2E API also gets a synthetic, non-secret `COMPANION_API_KEY` (`e2e/helpers/constants.ts`) so review specs can upload deaths. Playwright starts its own Go API on port **18080** and Vite preview on **14173** (not dev ports 8080/4173). Service workers are blocked. The E2E frontend build targets `http://127.0.0.1:18080` directly.

```powershell
# From repository root (Docker testdb already prepared)
. .\scripts\testdb-env.ps1
$env:API_KEY = 'e2e-test-token-not-a-secret-00000000'
$env:E2E_WRITE_TOKEN = 'e2e-test-token-not-a-secret-00000000'
cd frontend
npm run test:e2e
npm run test:e2e:ui
```

| Project | Purpose |
| ------- | ------- |
| `setup` | Validates env, resets/verifies test DB via `cmd/testdb` |
| `chromium-read` | Public-read smoke (no writes) |
| `mobile-read` | Same read smoke on a phone viewport (Pixel 7), plus phone layout checks (`tests/mobile/`: no horizontal scroll on home, profile and Review) |
| `chromium-write` | Write-access tests and the Review page (`tests/write/review.spec.ts`: uploads synthetic deaths through the real companion route, reclassifies death→yeet→death→ignored while checking totals, a held upload stays after re-check), an offline save that syncs on reconnect (`offline-outbox.spec.ts`), and a forced `stale_revision` conflict resolved with Re-apply and with Discard (`stats-conflict.spec.ts`); serial (`workers: 1`) with per-test `reset`/`verify` |
| `mobile-write` | The Review page specs on a phone viewport; runs after `chromium-write` |

**The write projects own the database.** Write specs `reset` and mutate the
shared `_test` database, and read specs `verify` its seeded baseline. So
`chromium-write` depends on both read projects (it starts only after they
finish), `mobile-write` depends on `chromium-write`, and each write project
uses one worker. Read projects may run in parallel with each other, never with
a write project. Keep new mutating specs under `tests/write/`.

```powershell
npm run test:e2e -- --project=chromium-read
npm run test:e2e -- --project=chromium-write
```

Running one write project with `--project` also runs the projects it depends
on; add `--no-deps` to skip them.

Install Chromium once if needed:

```powershell
cd frontend
npx playwright install chromium
```

## Full local validation

From the repository root. First-time testdb: `.\scripts\testdb.ps1 prepare` instead of `up` (empty database only).

```powershell
# Frontend
cd frontend
npm run format:check
npm run lint
npm test
npm run build
cd ..

# Backend
.\scripts\testdb.ps1 up
cd backend
go test ./...
cd ..
.\scripts\testdb.ps1 integration

# E2E
. .\scripts\testdb-env.ps1
$env:API_KEY = 'e2e-test-token-not-a-secret-00000000'
$env:E2E_WRITE_TOKEN = 'e2e-test-token-not-a-secret-00000000'
cd frontend
npm run test:e2e
cd ../backend
go run ./cmd/testdb verify
```

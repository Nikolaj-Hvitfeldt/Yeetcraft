# Testing

Yeetcraft uses four layers: **Vitest** (frontend units), **Go unit/handler tests**, **Go repository integration tests** (PostgreSQL), and **Playwright** (Chromium E2E).

Tests never mutate dev or production databases — all DB tooling requires `YEETCRAFT_TEST_MODE=1` and `TEST_DATABASE_URL` (never `DATABASE_URL`), refuses non-loopback hosts unless `YEETCRAFT_TEST_ALLOW_REMOTE=1`, and refuses database names that do not end in `_test`.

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

Use **local Docker Postgres**, not the hosted Yeetcraft / Supabase database. The database name must end in `_test` (the compose file uses `yeetcraft_test` on **127.0.0.1:55432**).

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
| `TEST_DATABASE_URL` | PostgreSQL URI for the `_test` database. Required: the testdb CLI and integration tests never fall back to `DATABASE_URL` |
| `YEETCRAFT_TEST_ALLOW_REMOTE` | Set to `1` only for a deliberate remote test database (for example a CI service container). Without it, hosts other than `localhost`, `*.localhost`, `127.0.0.0/8`, `::1`, or a Unix socket are refused before connecting |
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

- **`prepare`** — for an empty test database only. Applies non-idempotent `schema.sql` and the seed in one transaction (a failure leaves the database empty, so `prepare` can be retried). Fails if tables already exist.
- **`reset`** — idempotent; deletes test-created companion ingest rows (batches, runs, events, causes, review items, corrections) and `manual` adjustments, restores the seeded `legacy_import` baseline, and deletes all `player_dungeon_stats` revision rows (every cell back to revision 0).
- **`verify`** — checks seeded entities (season bounds `[2025-01-01, 2026-01-01)`, synthetic character GUIDs `Player-9999-0000000N`, dungeon map IDs 9001/9002), the legacy baseline rows, displayed totals from `player_dungeon_totals`, no manual adjustments or events in the seeded season, and revision 0.
- Each SQL file runs in one transaction, so a failure part-way leaves no partial state.
- All commands need `TEST_DATABASE_URL` (never `DATABASE_URL`, even from `backend/.env`), refuse non-loopback hosts unless `YEETCRAFT_TEST_ALLOW_REMOTE=1`, and refuse databases whose name does not end in `_test`.
- Seed characters use synthetic names (`Testchar A1` … `Testchar D2`) and synthetic GUIDs.

## 4. Repository integration tests

PostgreSQL integration tests for the repository package. They **fail fast** when misconfigured — they never silently skip.

| File | Covers |
| ---- | ------ |
| `stats_integration_test.go` | PATCH, season isolation, ordering, rollback |
| `ledger_integration_test.go` | Old-vs-new read parity (pre-Phase-3 read SQL over a temp table of absolute values vs the new view-based reads, at baseline and after mixed ingest/correction/PATCH), manual adjustment replace, `expectedRevision` / stale batch, last-writer-wins without revision |
| `ingest_integration_test.go` | Atomic batch, replay, duplicates, `batch_conflict`, `event_id_conflict` (stored and quarantined), unknown GUID quarantine then resolution, unmapped map ID, season `needs_review` (gap, stale hint, out-of-pool dungeon), mixed ordering, database-failure rollback, concurrent installations |
| `migration_integration_test.go` | Applies the frozen `db/testdata/pre_005_schema.sql` plus the real migrations 005–007 in rolled-back scratch schemas: each file is self-transactional with a lock timeout; 005 is additive (totals preserved, old columns still readable) and its parity guard aborts on a corrupted baseline; the 005 bridge turns old-backend PATCH writes into `manual` adjustments and ignores new-backend writes; 006 is idempotent; 007 drops the old columns and refuses to run before 005; `schema.sql` equals pre-005 + 002 + 005 + 006 + 007 + 008, with 008 applied twice (`TestSchemaSQLMatchesMigrationChain`) |
| `db_hardening_integration_test.go` | A resolved review item refusing a changed fingerprint; ingest waiting for a concurrent GUID assignment (and a parallel assign/ingest run leaving no stale item); reprocess across batches keeping each delivering batch; unique `players.slug` matching `slug.ToSlug`; near-duplicate deaths from a second installation logged without GUIDs |
| `corrections_integration_test.go` | Transition math incl. death→yeet preserving totals, idempotent replay, idempotency conflict, stale event revision, no-op, negative-total rollback, duplicate ingest not resetting a correction |
| `review_integration_test.go` | Event feed filters, keyset paging, no GUIDs; death→yeet→death and ignored totals using feed revisions; stale revision rejected without changes; assign character / dungeon accepting every held death, refusals (different GUID, GUID on another character, map conflict), ingest precedence, re-check never dropping a held item, season fix then re-check, original batch replay unchanged |
| `public_events_integration_test.go` | Phase 7 public reads: ignored and held deaths hidden, no GUIDs or client ids in the JSON, catalog names and id fallbacks, player/dungeon/run/season filters, keyset paging of deaths and runs, per-player run counts, Nemesis Boss across alts (yeets count, ignored does not, tie to the most recent death, an uncatalogued top boss hides the card until catalogued), 404 for unknown seasons |
| `season_bounds_integration_test.go`, `players_integration_test.go` | Season bounds constraints, roster |

One integration test also lives in the handler package:
`internal/handler/public_events_integration_test.go` uploads deaths through
the real companion ingest handler, ignores one through the corrections
handler, and reads the public routes as raw JSON over HTTP to prove that no
GUID, client id, ignored event, or held upload reaches them. The
`-tags=integration ./...` runs below include it.

### testdb applies `schema.sql` only

`prepare` applies [`backend/db/schema.sql`](../backend/db/schema.sql) once; it does **not** run `backend/db/migrations/`. The SQL splitter keeps `$$`-quoted bodies (functions, `DO` blocks) together. Phase 3 kept this decision: every table, column, view, and function is dual-written to `schema.sql` and to a numbered migration (see [`backend/db/migrations/README.md`](../backend/db/migrations/README.md) for the files and the hosted deploy order). A test database is therefore not proof that a hosted database is migrated. `TestSchemaSQLMatchesMigrationChain` fails when `schema.sql` and the migrations drift apart; extend its chain when adding a migration. 005 was also checked by hand on 6,000 synthetic populated cells with `psql -1 -v ON_ERROR_STOP=1 -f` (about 1 s, displayed totals equal to the old columns), and with a forced parity failure under plain `psql -f` (everything rolled back).

After pulling a schema change, an existing local testdb has the old schema. Recreate it (`.\scripts\testdb.ps1 destroy` then `prepare`), or create a second `_test` database in the same container and point `TEST_DATABASE_URL` at it.

```powershell
cd backend
go test ./internal/repository -tags=integration
```

Requires `YEETCRAFT_TEST_MODE=1`, `TEST_DATABASE_URL` pointing at a `_test` database, and a prepared test DB.

```powershell
.\scripts\testdb.ps1 integration
# or: make test-integration
```

Both run the same scope as the CI `Integration` job: `go test -tags=integration -p 1 ./...`.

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
| `chromium-write` | Write-access tests and the Review page (`tests/write/review.spec.ts`: uploads synthetic deaths through the real companion route, reclassifies death→yeet→death→ignored while checking totals, a held upload stays after re-check), an offline save that shows "Saved locally", syncs on reconnect, and survives a reload while offline (`offline-outbox.spec.ts`; service workers are blocked, so that reload serves the app shell through a route), and a forced `stale_revision` conflict resolved with Re-apply and with Discard (`stats-conflict.spec.ts`); serial (`workers: 1`) with per-test `reset`/`verify` |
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

## CI

[`.github/workflows/ci.yml`](../.github/workflows/ci.yml) runs on every push and pull request to `dev` and `main`:

| Job | Runs |
| --- | ---- |
| `Backend` | `gofmt`, `go test ./...`, `go vet ./...` |
| `Integration` | Postgres 16 service container on the runner's loopback (`127.0.0.1:5432/yeetcraft_test`, no password), `go run ./cmd/testdb prepare`, then `go test -tags=integration -p 1 ./...` |
| `Contract` | Windows runner: `sha256sum --check` on `contracts/companion/v1/CHECKSUMS.sha256`, then `validate-contract.ps1` (schemas, examples, ID recipes, links, checksum list) |
| `Frontend` | `npm run lint`, `format:check`, `npm test`, `npm run build` |
| `E2E` | Same Postgres service, `testdb prepare`, Chromium, `npm run test:e2e` with the synthetic `e2e-test-token-not-a-secret-00000000` key; uploads `frontend/test-results/` on failure |

The CI database is a throwaway container with synthetic seed data. No job uses secrets or a hosted database.

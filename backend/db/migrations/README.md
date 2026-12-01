# Database migrations

Numbered migrations change a hosted database that already exists, in order.
[`../schema.sql`](../schema.sql) is the fresh-database source of truth and must
equal the result of all migrations. `TestSchemaSQLMatchesMigrationChain`
(`internal/repository/migration_integration_test.go`) checks that: it applies
the frozen pre-005 schema plus 002, 005, 006, 007 and 008 (twice, to prove it
is idempotent) in one scratch schema,
applies `schema.sql` in another, and compares tables, columns, constraints,
indexes, triggers, functions, views and RLS flags.

| File | Kind | What it does |
| ---- | ---- | ------------ |
| `002_functions_and_security.sql` | additive | `set_updated_at` trigger, `set_current_season`, `increment_player_dungeon_stats`, revokes |
| `003_characters.sql` | additive | `characters` table and the hosted roster backfill |
| `004_season_bounds_and_challenge_map_id.sql` | additive | season `[starts_at, ends_at)` bounds, `dungeons.challenge_map_id` |
| `005_companion_ingest_and_adjustment_ledger.sql` | additive | cell `revision`, the adjustment ledger, companion ingest tables, `player_dungeon_totals`, the `legacy_import` baseline with a parity check, and a temporary bridge trigger for the older backend's writes |
| `006_core_rls_player_slug_and_event_feed_index.sql` | additive, idempotent | RLS on `seasons`, `players`, `dungeons`, `season_dungeons`, `player_dungeon_stats`; stored unique `players.slug`; `death_events (died_at desc, id desc)` index |
| `007_drop_legacy_stat_columns.sql` | **destructive** | drops `player_dungeon_stats.deaths/yeets`, `increment_player_dungeon_stats`, and the 005 bridge |
| `008_encounter_and_cause_name_catalogs.sql` | additive, idempotent | `encounters` (dungeon + journal encounter id, name, order), `spell_names`, `creature_names` catalogs with RLS; Phase 7 public event views and Nemesis Boss |

## How to apply

Every file from 005 on is its own transaction (`begin; … commit;`) and starts
with `set local lock_timeout = '5s'`, so a run that waits on a lock fails fast
and leaves nothing behind. Retry it when the blocking session is gone.

```bash
psql "$DATABASE_URL" -1 -v ON_ERROR_STOP=1 -f backend/db/migrations/<file>.sql
```

- `ON_ERROR_STOP=1` stops at the first error. `-1` wraps the run in one more
  transaction; with the file's own `begin`/`commit` psql then prints two harmless
  warnings ("there is already a transaction in progress" and "there is no
  transaction in progress"). Even plain `psql -f` is safe: after an error the
  rest of the file is ignored and its `commit` becomes a rollback.
- The Supabase SQL editor also works: paste the whole file and run it once.
- Prefer a direct or session-pooler connection (port 5432) for migrations; it
  is the connection Supabase recommends for schema changes.

## Deploy order for 005–007 (no downtime)

The backend on `main` before Phase 3 reads and writes
`player_dungeon_stats.deaths/yeets`. The backend from `dev` (Phase 3 on) reads
`player_dungeon_totals`, the ledger, `players.slug`, and the companion tables, and
never reads or writes `deaths/yeets`. The order below keeps a working backend at
every step.

1. **Back up** the database (Supabase dashboard backup, or `pg_dump`).
2. **Before 006**, check that no two players share a slug; the query is in the
   header of 006. Rename a player if it returns rows.
3. **Apply 005.** The old backend keeps working: its columns are still there,
   and the bridge trigger turns each of its PATCH writes into the `manual`
   adjustment the new backend would write (target − events − `legacy_import`)
   and bumps the cell revision. Displayed totals stay equal to the old columns.
4. **Apply 006.** The old backend is not affected (it connects as the table
   owner, which bypasses RLS, and never reads `players.slug`).
5. **Deploy the new backend.** Companion ingest stays off until
   `COMPANION_API_KEY` is set.
6. **Check** the site and a PATCH. Rolling back to the old backend is still
   possible here (see below).
7. **Apply 007** once no instance of the old backend serves traffic. After 007 a
   rollback to the old backend is no longer possible.

The new backend must not be deployed before 005 and 006: it reads
`player_dungeon_totals` and `players.slug`, which do not exist yet.

### Rolling back to the old backend between steps 5 and 7

The new backend never updates the old columns, so after it has written they are
stale. Before switching back, copy the current totals into them. The bridge sees
the same totals and leaves the ledger unchanged:

```sql
update player_dungeon_stats pds
set deaths = totals.deaths, yeets = totals.yeets
from player_dungeon_totals totals
where totals.player_id = pds.player_id
  and totals.season_id = pds.season_id
  and totals.dungeon_id = pds.dungeon_id
  and totals.deaths >= 0 and totals.yeets >= 0;
```

The new backend creates a `player_dungeon_stats` row for every cell it writes, so
every changed cell is covered.

## 008 rollout (Phase 7: public event views, Nemesis Boss)

008 only creates three new tables (`create table if not exists`) and enables
RLS on them. It touches no existing table, so it takes no lock on
`death_events` or the leaderboard tables and is safe to apply while any
backend version is serving.

1. Apply 005, 006 and 007 first if they are not applied yet (above).
2. **Apply 008** (`psql -1 -v ON_ERROR_STOP=1 -f backend/db/migrations/008_encounter_and_cause_name_catalogs.sql`
   or the Supabase SQL editor). Re-running it is a no-op.
3. **Deploy the Phase 7 backend.** It must not be deployed before 008:
   `/api/deaths` and `/api/players/{playerId}/nemesis-boss` join the new
   tables and would return 500 without them. Every pre-existing route keeps
   working either way.
4. **Fill the catalogs** with real data by hand (no route writes them; see
   [CHARACTERS_AND_BOSS_NEMESIS.md](../../../docs/CHARACTERS_AND_BOSS_NEMESIS.md#encounter-catalog)).
   Until then the deaths view shows ids ("Spell 1234", "Unnamed boss") and no
   Nemesis Boss card appears. Committed seed data stays synthetic.

Rollback: deploying the previous backend needs nothing (it never reads the new
tables). Dropping them is only needed to undo 008 itself:
`drop table if exists encounters, spell_names, creature_names;`.

## Local checks

`go test -tags=integration ./internal/repository/...` (see
[`docs/TESTING.md`](../../../docs/TESTING.md)) applies these files to scratch
schemas inside the guarded `_test` database and rolls them back. Never run them
against hosted databases from a test.

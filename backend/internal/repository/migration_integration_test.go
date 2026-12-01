//go:build integration

package repository

import (
	"context"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"yeetcraft/backend/internal/testdb"
)

// testdb only applies schema.sql, so these tests apply the frozen pre-005 schema
// plus the real numbered migrations inside scratch schemas of the guarded _test
// database, in a transaction that is always rolled back. Each migration file is
// its own transaction (begin ... commit); the tests strip those two lines so the
// statements run inside the test transaction instead of committing it.

const (
	migrationScratchSchema  = "migration_005_scratch"
	schemaSQLScratchSchema  = "migration_schema_sql_scratch"
	migration002File        = "002_functions_and_security.sql"
	migration005File        = "005_companion_ingest_and_adjustment_ledger.sql"
	migration006File        = "006_core_rls_player_slug_and_event_feed_index.sql"
	migration007File        = "007_drop_legacy_stat_columns.sql"
	migration008File        = "008_encounter_and_cause_name_catalogs.sql"
	parityGuardMarker       = "-- Parity guard"
	migrationLockTimeoutSQL = "set local lock_timeout = '5s';"
)

const preMigrationData = `
insert into seasons (id, name, is_current) values ('11111111-1111-4111-8111-111111111111', 'Pre 005 Season', true);
insert into players (id, display_name) values
  ('22222222-2222-4222-8222-222222222221', 'Pre A'),
  ('22222222-2222-4222-8222-222222222222', 'Pre B');
insert into dungeons (id, name) values
  ('33333333-3333-4333-8333-333333333331', 'Pre D1'),
  ('33333333-3333-4333-8333-333333333332', 'Pre D2');
insert into season_dungeons values
  ('11111111-1111-4111-8111-111111111111', '33333333-3333-4333-8333-333333333331', 1),
  ('11111111-1111-4111-8111-111111111111', '33333333-3333-4333-8333-333333333332', 2);
insert into player_dungeon_stats (player_id, season_id, dungeon_id, deaths, yeets) values
  ('22222222-2222-4222-8222-222222222221', '11111111-1111-4111-8111-111111111111', '33333333-3333-4333-8333-333333333331', 4, 2),
  ('22222222-2222-4222-8222-222222222222', '11111111-1111-4111-8111-111111111111', '33333333-3333-4333-8333-333333333332', 0, 7),
  ('22222222-2222-4222-8222-222222222222', '11111111-1111-4111-8111-111111111111', '33333333-3333-4333-8333-333333333331', 0, 0);
`

const (
	prePlayerA = "22222222-2222-4222-8222-222222222221"
	prePlayerB = "22222222-2222-4222-8222-222222222222"
	preSeason  = "11111111-1111-4111-8111-111111111111"
	preD1      = "33333333-3333-4333-8333-333333333331"
	preD2      = "33333333-3333-4333-8333-333333333332"
)

// legacyBackendUpsert is the PATCH write of the backend released before 005
// (origin/main stats.go upsertStatsQuery), verbatim.
const legacyBackendUpsert = `
	insert into player_dungeon_stats (player_id, season_id, dungeon_id, deaths, yeets)
	values ($1::uuid, $2::uuid, $3::uuid, $4, $5)
	on conflict (player_id, season_id, dungeon_id)
	do update set
		deaths = excluded.deaths,
		yeets = excluded.yeets
	returning player_id::text, season_id::text, dungeon_id::text, deaths, yeets, deaths + yeets as total_mistakes
`

func readBackendFile(t *testing.T, path func(string) string) string {
	t.Helper()
	backendRoot, err := testdb.ResolveBackendRoot()
	if err != nil {
		t.Fatalf("resolve backend root: %v", err)
	}
	contents, err := os.ReadFile(path(backendRoot))
	if err != nil {
		t.Fatalf("read sql file: %v", err)
	}
	return strings.ReplaceAll(string(contents), "\r\n", "\n")
}

// execScript runs a multi-statement script with the simple query protocol.
func execScript(t *testing.T, ctx context.Context, transaction pgx.Tx, script string) error {
	t.Helper()
	_, err := transaction.Conn().PgConn().Exec(ctx, script).ReadAll()
	return err
}

func openScratchTransaction(t *testing.T, ctx context.Context) pgx.Tx {
	t.Helper()
	connection, err := integrationClient.Pool().Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire connection: %v", err)
	}
	t.Cleanup(connection.Release)

	transaction, err := connection.Begin(ctx)
	if err != nil {
		t.Fatalf("begin migration transaction: %v", err)
	}
	t.Cleanup(func() { _ = transaction.Rollback(context.Background()) })
	return transaction
}

func useScratchSchema(t *testing.T, ctx context.Context, transaction pgx.Tx, schema string, create bool) {
	t.Helper()
	setup := "set local search_path to " + schema + ", public;\n"
	if create {
		setup = "create schema " + schema + ";\n" + setup
	}
	if err := execScript(t, ctx, transaction, setup); err != nil {
		t.Fatalf("use scratch schema %s: %v", schema, err)
	}
}

// openPre005Database returns a transaction whose search_path points at a scratch
// schema containing the pre-005 schema and sample data.
func openPre005Database(t *testing.T, ctx context.Context) pgx.Tx {
	t.Helper()
	transaction := openScratchTransaction(t, ctx)
	useScratchSchema(t, ctx, transaction, migrationScratchSchema, true)
	if err := execScript(t, ctx, transaction, readBackendFile(t, testdb.Pre005SchemaSQLPath)); err != nil {
		t.Fatalf("apply pre-005 schema: %v", err)
	}
	if err := execScript(t, ctx, transaction, preMigrationData); err != nil {
		t.Fatalf("insert pre-005 data: %v", err)
	}
	return transaction
}

// migrationBody returns a numbered migration without its own begin/commit lines,
// after checking that the file is self-transactional with a lock timeout.
func migrationBody(t *testing.T, fileName string) string {
	t.Helper()
	script := readBackendFile(t, func(root string) string { return testdb.MigrationSQLPath(root, fileName) })

	var statementLines []string
	for _, line := range strings.Split(script, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "--") {
			continue
		}
		statementLines = append(statementLines, trimmed)
	}
	if len(statementLines) < 3 || statementLines[0] != "begin;" || statementLines[1] != migrationLockTimeoutSQL ||
		statementLines[len(statementLines)-1] != "commit;" {
		t.Fatalf("%s must start with begin; and %s and end with commit;", fileName, migrationLockTimeoutSQL)
	}

	var body []string
	for _, line := range strings.Split(script, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "begin;" || trimmed == "commit;" {
			continue
		}
		body = append(body, line)
	}
	return strings.Join(body, "\n")
}

func applyMigration(t *testing.T, ctx context.Context, transaction pgx.Tx, fileName string) {
	t.Helper()
	if err := execScript(t, ctx, transaction, migrationBody(t, fileName)); err != nil {
		t.Fatalf("apply %s: %v", fileName, err)
	}
}

// migration002Local is 002 for a plain PostgreSQL test cluster: the Supabase anon
// and authenticated roles do not exist there, so only public is revoked.
func migration002Local(t *testing.T) string {
	t.Helper()
	script := readBackendFile(t, func(root string) string { return testdb.MigrationSQLPath(root, migration002File) })
	replaced := strings.ReplaceAll(script, "from public, anon, authenticated;", "from public;")
	if strings.Count(replaced, "from public;") != 2 {
		t.Fatalf("002 revoke statements changed; update migration002Local")
	}
	return replaced
}

func scratchColumnExists(t *testing.T, ctx context.Context, transaction pgx.Tx, table string, column string) bool {
	t.Helper()
	var exists bool
	if err := transaction.QueryRow(ctx, `
		select exists (
			select 1 from information_schema.columns
			where table_schema = $1 and table_name = $2 and column_name = $3
		)
	`, migrationScratchSchema, table, column).Scan(&exists); err != nil {
		t.Fatalf("check column: %v", err)
	}
	return exists
}

func scratchFunctionExists(t *testing.T, ctx context.Context, transaction pgx.Tx, name string) bool {
	t.Helper()
	var exists bool
	if err := transaction.QueryRow(ctx, `
		select exists (
			select 1 from pg_proc
			join pg_namespace on pg_namespace.oid = pg_proc.pronamespace
			where pg_namespace.nspname = $1 and pg_proc.proname = $2
		)
	`, migrationScratchSchema, name).Scan(&exists); err != nil {
		t.Fatalf("check function: %v", err)
	}
	return exists
}

type scratchCell struct {
	Deaths, Yeets, Revision, ManualDeaths, ManualYeets int
}

func readScratchCell(t *testing.T, ctx context.Context, transaction pgx.Tx, playerID string, dungeonID string) scratchCell {
	t.Helper()
	var cell scratchCell
	if err := transaction.QueryRow(ctx, `
		select
			coalesce((select deaths from player_dungeon_totals where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid), 0),
			coalesce((select yeets from player_dungeon_totals where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid), 0),
			coalesce((select revision from player_dungeon_stats where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid), 0),
			coalesce((select amount from stat_adjustments where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid
				and category = 'death' and reason = 'manual'), 0),
			coalesce((select amount from stat_adjustments where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid
				and category = 'yeet' and reason = 'manual'), 0)
	`, playerID, preSeason, dungeonID).Scan(&cell.Deaths, &cell.Yeets, &cell.Revision, &cell.ManualDeaths, &cell.ManualYeets); err != nil {
		t.Fatalf("read scratch cell: %v", err)
	}
	return cell
}

func TestMigration005IsAdditiveAndPreservesTotals(t *testing.T) {
	ctx := context.Background()
	transaction := openPre005Database(t, ctx)
	applyMigration(t, ctx, transaction, migration005File)

	rows, err := transaction.Query(ctx, `
		select player_id::text, dungeon_id::text, deaths, yeets
		from player_dungeon_totals
		order by player_id, dungeon_id
	`)
	if err != nil {
		t.Fatalf("read totals: %v", err)
	}
	var totals []string
	for rows.Next() {
		var playerID, dungeonID string
		var deaths, yeets int
		if err := rows.Scan(&playerID, &dungeonID, &deaths, &yeets); err != nil {
			t.Fatalf("scan totals: %v", err)
		}
		totals = append(totals, playerID[len(playerID)-1:]+"/"+dungeonID[len(dungeonID)-1:]+"="+
			strconv.Itoa(deaths)+","+strconv.Itoa(yeets))
	}
	rows.Close()
	expected := []string{"1/1=4,2", "2/1=0,0", "2/2=0,7"}
	if strings.Join(totals, " ") != strings.Join(expected, " ") {
		t.Fatalf("totals after 005: expected %v, got %v", expected, totals)
	}

	var legacyRows, revisionRows, nonZeroRevisions int
	if err := transaction.QueryRow(ctx, `
		select
			(select count(*) from stat_adjustments where reason = 'legacy_import')::int,
			(select count(*) from player_dungeon_stats)::int,
			(select count(*) from player_dungeon_stats where revision <> 0)::int
	`).Scan(&legacyRows, &revisionRows, &nonZeroRevisions); err != nil {
		t.Fatalf("read ledger: %v", err)
	}
	if legacyRows != 6 || revisionRows != 3 || nonZeroRevisions != 0 {
		t.Fatalf("expected 6 legacy rows and 3 cells at revision 0, got %d legacy, %d cells, %d non-zero", legacyRows, revisionRows, nonZeroRevisions)
	}

	// Additive: the backend released before 005 still reads these.
	for _, column := range []string{"deaths", "yeets", "revision"} {
		if !scratchColumnExists(t, ctx, transaction, "player_dungeon_stats", column) {
			t.Fatalf("005 must keep or add player_dungeon_stats.%s", column)
		}
	}
	var oldDeaths, oldYeets int
	if err := transaction.QueryRow(ctx, `
		select deaths, yeets from player_dungeon_stats
		where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid
	`, prePlayerA, preSeason, preD1).Scan(&oldDeaths, &oldYeets); err != nil || oldDeaths != 4 || oldYeets != 2 {
		t.Fatalf("old columns must still read 4/2 after 005, got %d/%d (%v)", oldDeaths, oldYeets, err)
	}
}

func TestMigration005ParityGuardAbortsOnMismatch(t *testing.T) {
	ctx := context.Background()
	transaction := openPre005Database(t, ctx)

	script := migrationBody(t, migration005File)
	guardIndex := strings.Index(script, parityGuardMarker)
	if guardIndex < 0 {
		t.Fatalf("migration 005 must contain %q", parityGuardMarker)
	}

	if err := execScript(t, ctx, transaction, script[:guardIndex]); err != nil {
		t.Fatalf("apply 005 up to the parity guard: %v", err)
	}
	// Corrupt the imported baseline for one cell.
	if err := execScript(t, ctx, transaction, `
		update stat_adjustments set amount = amount + 1
		where category = 'death' and player_id = '22222222-2222-4222-8222-222222222221';
	`); err != nil {
		t.Fatalf("corrupt baseline: %v", err)
	}

	err := execScript(t, ctx, transaction, script[guardIndex:])
	if err == nil || !strings.Contains(err.Error(), "legacy baseline parity failed") {
		t.Fatalf("expected the parity guard to abort, got %v", err)
	}
}

// The backend released before 005 keeps writing absolute values into the old
// columns until the new backend is live; the bridge must turn each such write into
// the same ledger state the new backend's PATCH would produce.
func TestMigration005BridgesLegacyBackendWrites(t *testing.T) {
	ctx := context.Background()
	transaction := openPre005Database(t, ctx)
	applyMigration(t, ctx, transaction, migration005File)

	// Existing cell (legacy 4/2): an old-backend PATCH to 6/1.
	var returnedDeaths, returnedYeets, returnedTotal int
	var ignoredPlayer, ignoredSeason, ignoredDungeon string
	if err := transaction.QueryRow(ctx, legacyBackendUpsert, prePlayerA, preSeason, preD1, 6, 1).Scan(
		&ignoredPlayer, &ignoredSeason, &ignoredDungeon, &returnedDeaths, &returnedYeets, &returnedTotal,
	); err != nil {
		t.Fatalf("legacy upsert on existing cell: %v", err)
	}
	if returnedDeaths != 6 || returnedYeets != 1 || returnedTotal != 7 {
		t.Fatalf("legacy upsert must still return what it wrote, got %d/%d/%d", returnedDeaths, returnedYeets, returnedTotal)
	}
	if cell := readScratchCell(t, ctx, transaction, prePlayerA, preD1); cell != (scratchCell{Deaths: 6, Yeets: 1, Revision: 1, ManualDeaths: 2, ManualYeets: -1}) {
		t.Fatalf("bridged PATCH on existing cell: got %#v", cell)
	}

	// Same values again: no ledger change and no revision bump.
	if _, err := transaction.Exec(ctx, legacyBackendUpsert, prePlayerA, preSeason, preD1, 6, 1); err != nil {
		t.Fatalf("repeat legacy upsert: %v", err)
	}
	if cell := readScratchCell(t, ctx, transaction, prePlayerA, preD1); cell.Revision != 1 || cell.Deaths != 6 || cell.Yeets != 1 {
		t.Fatalf("unchanged legacy write must not bump the revision, got %#v", cell)
	}

	// New cell (no row, no ledger): an old-backend PATCH to 3/5.
	if _, err := transaction.Exec(ctx, legacyBackendUpsert, prePlayerA, preSeason, preD2, 3, 5); err != nil {
		t.Fatalf("legacy upsert on new cell: %v", err)
	}
	if cell := readScratchCell(t, ctx, transaction, prePlayerA, preD2); cell != (scratchCell{Deaths: 3, Yeets: 5, Revision: 1, ManualDeaths: 3, ManualYeets: 5}) {
		t.Fatalf("bridged PATCH on new cell: got %#v", cell)
	}

	// Down to zero on an existing cell (legacy 0/7).
	if _, err := transaction.Exec(ctx, legacyBackendUpsert, prePlayerB, preSeason, preD2, 0, 0); err != nil {
		t.Fatalf("legacy upsert to zero: %v", err)
	}
	if cell := readScratchCell(t, ctx, transaction, prePlayerB, preD2); cell.Deaths != 0 || cell.Yeets != 0 || cell.Revision != 1 {
		t.Fatalf("bridged PATCH to zero: got %#v", cell)
	}

	// The new backend changed a cell (manual 5, revision bumped) without touching
	// the old columns (still 0/0). An old-backend PATCH to its stale 0/0 is still an
	// absolute target: the total goes back to 0 and the revision moves on.
	if _, err := transaction.Exec(ctx, `
		insert into stat_adjustments (player_id, season_id, dungeon_id, category, reason, amount)
		values ($1::uuid, $2::uuid, $3::uuid, 'death', 'manual', 5);
	`, prePlayerB, preSeason, preD1); err != nil {
		t.Fatalf("new-backend manual adjustment: %v", err)
	}
	if _, err := transaction.Exec(ctx, `
		update player_dungeon_stats set revision = revision + 1
		where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid
	`, prePlayerB, preSeason, preD1); err != nil {
		t.Fatalf("new-backend revision bump: %v", err)
	}
	if _, err := transaction.Exec(ctx, legacyBackendUpsert, prePlayerB, preSeason, preD1, 0, 0); err != nil {
		t.Fatalf("legacy upsert over stale columns: %v", err)
	}
	if cell := readScratchCell(t, ctx, transaction, prePlayerB, preD1); cell.Deaths != 0 || cell.Yeets != 0 || cell.Revision != 2 {
		t.Fatalf("a legacy PATCH over stale columns must apply and bump the revision, got %#v", cell)
	}

	// increment_player_dungeon_stats (002 RPC, never called by the API) also bridges.
	if _, err := transaction.Exec(ctx, `
		create or replace function increment_player_dungeon_stats(
		  target_player_id uuid, target_season_id uuid, target_dungeon_id uuid,
		  deaths_delta int default 0, yeets_delta int default 0
		) returns void language plpgsql as $$
		begin
		  insert into player_dungeon_stats (player_id, season_id, dungeon_id, deaths, yeets)
		  values (target_player_id, target_season_id, target_dungeon_id, deaths_delta, yeets_delta)
		  on conflict (player_id, season_id, dungeon_id)
		  do update set
		    deaths = player_dungeon_stats.deaths + excluded.deaths,
		    yeets = player_dungeon_stats.yeets + excluded.yeets;
		end;
		$$;
	`); err != nil {
		t.Fatalf("create 002 increment function: %v", err)
	}
	if _, err := transaction.Exec(ctx, `select increment_player_dungeon_stats($1::uuid, $2::uuid, $3::uuid, 1, 0)`, prePlayerA, preSeason, preD1); err != nil {
		t.Fatalf("increment: %v", err)
	}
	if cell := readScratchCell(t, ctx, transaction, prePlayerA, preD1); cell.Deaths != 7 || cell.Yeets != 1 || cell.Revision != 2 {
		t.Fatalf("bridged increment: got %#v", cell)
	}
}

// The new backend's writes never name deaths/yeets, so the bridge must not fire
// for them (a bridged default 0 would wipe the cell).
func TestMigration005BridgeIgnoresNewBackendWrites(t *testing.T) {
	ctx := context.Background()
	transaction := openPre005Database(t, ctx)
	applyMigration(t, ctx, transaction, migration005File)

	// lockAggregateCell and refreshAggregateCell write player_dungeon_stats this way.
	if _, err := transaction.Exec(ctx, `
		insert into player_dungeon_stats (player_id, season_id, dungeon_id)
		values ($1::uuid, $2::uuid, $3::uuid)
		on conflict (player_id, season_id, dungeon_id) do nothing
	`, prePlayerA, preSeason, preD1); err != nil {
		t.Fatalf("lock-style insert: %v", err)
	}
	for _, dungeonID := range []string{preD1, preD2} {
		if _, err := transaction.Exec(ctx, `
			insert into player_dungeon_stats (player_id, season_id, dungeon_id, revision)
			values ($1::uuid, $2::uuid, $3::uuid, 1)
			on conflict (player_id, season_id, dungeon_id)
			do update set revision = player_dungeon_stats.revision + 1, updated_at = now()
		`, prePlayerA, preSeason, dungeonID); err != nil {
			t.Fatalf("refresh-style upsert: %v", err)
		}
	}

	if cell := readScratchCell(t, ctx, transaction, prePlayerA, preD1); cell != (scratchCell{Deaths: 4, Yeets: 2, Revision: 1}) {
		t.Fatalf("new-backend writes must leave the ledger alone, got %#v", cell)
	}
	if cell := readScratchCell(t, ctx, transaction, prePlayerA, preD2); cell != (scratchCell{Revision: 1}) {
		t.Fatalf("new-backend insert of a new cell must leave the ledger alone, got %#v", cell)
	}
	if manualRows := countScratchRows(t, ctx, transaction, `select count(*)::int from stat_adjustments where reason = 'manual'`); manualRows != 0 {
		t.Fatalf("expected no manual rows, got %d", manualRows)
	}
}

func countScratchRows(t *testing.T, ctx context.Context, transaction pgx.Tx, query string) int {
	t.Helper()
	var count int
	if err := transaction.QueryRow(ctx, query).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return count
}

func TestMigrations006And007CompleteTheCutover(t *testing.T) {
	ctx := context.Background()
	transaction := openPre005Database(t, ctx)
	applyMigration(t, ctx, transaction, migration005File)
	applyMigration(t, ctx, transaction, migration006File)
	// 006 is idempotent.
	applyMigration(t, ctx, transaction, migration006File)

	var slugA string
	if err := transaction.QueryRow(ctx, `select slug from players where id = $1::uuid`, prePlayerA).Scan(&slugA); err != nil || slugA != "pre-a" {
		t.Fatalf("006 must backfill players.slug, got %q (%v)", slugA, err)
	}

	applyMigration(t, ctx, transaction, migration007File)

	for _, column := range []string{"deaths", "yeets"} {
		if scratchColumnExists(t, ctx, transaction, "player_dungeon_stats", column) {
			t.Fatalf("007 must drop player_dungeon_stats.%s", column)
		}
	}
	for _, function := range []string{"bridge_legacy_stat_write", "increment_player_dungeon_stats"} {
		if scratchFunctionExists(t, ctx, transaction, function) {
			t.Fatalf("007 must drop %s", function)
		}
	}
	if cell := readScratchCell(t, ctx, transaction, prePlayerA, preD1); cell.Deaths != 4 || cell.Yeets != 2 {
		t.Fatalf("totals must survive 007, got %#v", cell)
	}

	var withoutRLS []string
	rows, err := transaction.Query(ctx, `
		select pg_class.relname
		from pg_class
		join pg_namespace on pg_namespace.oid = pg_class.relnamespace
		where pg_namespace.nspname = $1 and pg_class.relkind = 'r' and not pg_class.relrowsecurity
		order by pg_class.relname
	`, migrationScratchSchema)
	if err != nil {
		t.Fatalf("read rls: %v", err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan rls: %v", err)
		}
		withoutRLS = append(withoutRLS, name)
	}
	rows.Close()
	if len(withoutRLS) != 0 {
		t.Fatalf("every table must have RLS after 006, missing: %v", withoutRLS)
	}
}

func TestMigration007RefusesWithout005(t *testing.T) {
	ctx := context.Background()
	transaction := openPre005Database(t, ctx)

	err := execScript(t, ctx, transaction, migrationBody(t, migration007File))
	if err == nil || !strings.Contains(err.Error(), "migration 005 has not been applied") {
		t.Fatalf("expected 007 to refuse before 005, got %v", err)
	}
}

// schema.sql (the fresh-database source of truth) must describe exactly the
// database that pre-005 + 002 + 005 + 006 + 007 + 008 produce.
func TestSchemaSQLMatchesMigrationChain(t *testing.T) {
	ctx := context.Background()
	transaction := openPre005Database(t, ctx)
	if err := execScript(t, ctx, transaction, migration002Local(t)); err != nil {
		t.Fatalf("apply 002: %v", err)
	}
	applyMigration(t, ctx, transaction, migration005File)
	applyMigration(t, ctx, transaction, migration006File)
	applyMigration(t, ctx, transaction, migration007File)
	applyMigration(t, ctx, transaction, migration008File)
	// 008 is idempotent: a second run (for example a retried rollout) changes nothing.
	applyMigration(t, ctx, transaction, migration008File)
	migrated := schemaSnapshot(t, ctx, transaction, migrationScratchSchema)

	useScratchSchema(t, ctx, transaction, schemaSQLScratchSchema, true)
	if err := execScript(t, ctx, transaction, readBackendFile(t, testdb.SchemaSQLPath)); err != nil {
		t.Fatalf("apply schema.sql: %v", err)
	}
	fresh := schemaSnapshot(t, ctx, transaction, schemaSQLScratchSchema)

	missing, extra := diffLines(migrated, fresh)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("schema.sql drifted from the migrations\nonly after migrations:\n  %s\nonly in schema.sql:\n  %s",
			strings.Join(missing, "\n  "), strings.Join(extra, "\n  "))
	}
}

// schemaSnapshot describes one schema's tables, columns, constraints, indexes,
// triggers, functions, views, and RLS flags as comparable lines, with the schema
// name removed.
func schemaSnapshot(t *testing.T, ctx context.Context, transaction pgx.Tx, schema string) []string {
	t.Helper()
	useScratchSchema(t, ctx, transaction, schema, false)

	queries := []string{
		`select 'column ' || table_name || '.' || column_name || ' #' ||
			row_number() over (partition by table_name order by ordinal_position) || ' ' ||
			data_type || ' null=' || is_nullable || ' default=' || coalesce(column_default, '') ||
			' generated=' || coalesce(generation_expression, '')
		from information_schema.columns where table_schema = $1`,
		`select 'constraint ' || conrelid::regclass::text || ' ' || conname || ' ' || pg_get_constraintdef(pg_constraint.oid)
		from pg_constraint join pg_namespace on pg_namespace.oid = pg_constraint.connamespace
		where pg_namespace.nspname = $1`,
		`select 'index ' || indexdef from pg_indexes where schemaname = $1`,
		`select 'trigger ' || pg_get_triggerdef(pg_trigger.oid)
		from pg_trigger join pg_class on pg_class.oid = pg_trigger.tgrelid
		join pg_namespace on pg_namespace.oid = pg_class.relnamespace
		where pg_namespace.nspname = $1 and not pg_trigger.tgisinternal`,
		`select 'function ' || proname || '(' || pg_get_function_identity_arguments(pg_proc.oid) || ') definer=' || prosecdef ||
			' config=' || coalesce(array_to_string(proconfig, ','), '') || ' acl=' || coalesce(proacl::text, '') ||
			' body=' || md5(regexp_replace(prosrc, '\s+', ' ', 'g'))
		from pg_proc join pg_namespace on pg_namespace.oid = pg_proc.pronamespace where pg_namespace.nspname = $1`,
		`select 'view ' || viewname || ' ' || md5(regexp_replace(definition, '\s+', ' ', 'g'))
		from pg_views where schemaname = $1`,
		`select 'relation ' || relname || ' kind=' || relkind::text || ' rls=' || relrowsecurity || ' options=' || coalesce(array_to_string(reloptions, ','), '')
		from pg_class join pg_namespace on pg_namespace.oid = pg_class.relnamespace
		where pg_namespace.nspname = $1 and relkind in ('r', 'v')`,
	}

	var lines []string
	for _, query := range queries {
		rows, err := transaction.Query(ctx, query, schema)
		if err != nil {
			t.Fatalf("snapshot %s: %v", schema, err)
		}
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatalf("scan snapshot: %v", err)
			}
			lines = append(lines, strings.ReplaceAll(line, schema+".", ""))
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("iterate snapshot: %v", err)
		}
		rows.Close()
	}
	sort.Strings(lines)
	if len(lines) == 0 {
		t.Fatalf("empty snapshot for %s", schema)
	}
	return lines
}

func diffLines(left []string, right []string) ([]string, []string) {
	rightSet := make(map[string]int, len(right))
	for _, line := range right {
		rightSet[line]++
	}
	var onlyLeft []string
	for _, line := range left {
		if rightSet[line] > 0 {
			rightSet[line]--
			continue
		}
		onlyLeft = append(onlyLeft, line)
	}
	var onlyRight []string
	for line, count := range rightSet {
		for index := 0; index < count; index++ {
			onlyRight = append(onlyRight, line)
		}
	}
	sort.Strings(onlyRight)
	return onlyLeft, onlyRight
}

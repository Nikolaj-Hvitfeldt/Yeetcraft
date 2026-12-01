//go:build integration

package repository

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"yeetcraft/backend/internal/testdb"
)

// Migration 005 is destructive (it drops player_dungeon_stats.deaths/yeets after
// importing the legacy baseline). testdb only applies schema.sql, so these tests
// apply the frozen pre-005 schema plus the real 005 file inside a scratch schema
// of the guarded _test database, in a transaction that is always rolled back.

const (
	migrationScratchSchema = "migration_005_scratch"
	migration005File       = "005_companion_ingest_and_adjustment_ledger.sql"
	parityGuardMarker      = "-- Parity guard"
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
	return string(contents)
}

// execScript runs a multi-statement script with the simple query protocol.
func execScript(t *testing.T, ctx context.Context, transaction pgx.Tx, script string) error {
	t.Helper()
	_, err := transaction.Conn().PgConn().Exec(ctx, script).ReadAll()
	return err
}

// openPre005Database returns a transaction whose search_path points at a scratch
// schema containing the pre-005 schema and sample data.
func openPre005Database(t *testing.T, ctx context.Context) pgx.Tx {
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

	setup := "create schema " + migrationScratchSchema + ";\n" +
		"set local search_path to " + migrationScratchSchema + ", public;\n"
	if err := execScript(t, ctx, transaction, setup); err != nil {
		t.Fatalf("create scratch schema: %v", err)
	}
	if err := execScript(t, ctx, transaction, readBackendFile(t, testdb.Pre005SchemaSQLPath)); err != nil {
		t.Fatalf("apply pre-005 schema: %v", err)
	}
	if err := execScript(t, ctx, transaction, preMigrationData); err != nil {
		t.Fatalf("insert pre-005 data: %v", err)
	}
	return transaction
}

func migration005(t *testing.T) string {
	t.Helper()
	return readBackendFile(t, func(root string) string { return testdb.MigrationSQLPath(root, migration005File) })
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

func TestMigration005PreservesTotalsAndDropsSnapshot(t *testing.T) {
	ctx := context.Background()
	transaction := openPre005Database(t, ctx)

	if err := execScript(t, ctx, transaction, migration005(t)); err != nil {
		t.Fatalf("apply migration 005: %v", err)
	}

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

	for _, column := range []string{"deaths", "yeets"} {
		if scratchColumnExists(t, ctx, transaction, "player_dungeon_stats", column) {
			t.Fatalf("005 must drop player_dungeon_stats.%s", column)
		}
	}
	if !scratchColumnExists(t, ctx, transaction, "player_dungeon_stats", "revision") {
		t.Fatal("005 must add player_dungeon_stats.revision")
	}
}

func TestMigration005ParityGuardKeepsColumnsOnMismatch(t *testing.T) {
	ctx := context.Background()
	transaction := openPre005Database(t, ctx)

	script := migration005(t)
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

	savepoint, err := transaction.Begin(ctx)
	if err != nil {
		t.Fatalf("savepoint: %v", err)
	}
	err = execScript(t, ctx, savepoint, script[guardIndex:])
	if err == nil || !strings.Contains(err.Error(), "legacy baseline parity failed") {
		t.Fatalf("expected the parity guard to abort, got %v", err)
	}
	if err := savepoint.Rollback(ctx); err != nil {
		t.Fatalf("rollback savepoint: %v", err)
	}

	for _, column := range []string{"deaths", "yeets"} {
		if !scratchColumnExists(t, ctx, transaction, "player_dungeon_stats", column) {
			t.Fatalf("a failed parity guard must keep player_dungeon_stats.%s", column)
		}
	}
}

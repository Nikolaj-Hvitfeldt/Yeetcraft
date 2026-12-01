//go:build integration

package repository

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"yeetcraft/backend/internal/testdb"
)

// Pre-Phase-3 read SQL, verbatim except for being parameterized here. These read
// absolute values straight from player_dungeon_stats. The parity tests assert the
// new reads (player_dungeon_totals = events + legacy baseline + manual) return
// identical JSON-level results.
const (
	legacyLeaderboardQuery = `
		select
			players.id::text,
			players.display_name,
			players.avatar_url,
			coalesce(sum(player_dungeon_stats.deaths), 0)::int as total_deaths,
			coalesce(sum(player_dungeon_stats.yeets), 0)::int as total_yeets,
			(coalesce(sum(player_dungeon_stats.deaths), 0) + coalesce(sum(player_dungeon_stats.yeets), 0))::int as total_mistakes
		from players
		left join player_dungeon_stats
			on player_dungeon_stats.player_id = players.id
			and player_dungeon_stats.season_id = $1::uuid
		group by players.id, players.display_name, players.avatar_url
		order by total_mistakes desc, total_yeets desc, players.display_name asc
	`

	legacySeasonDungeonsQuery = `
		select
			dungeons.id::text,
			dungeons.name,
			dungeons.short_name,
			season_dungeons.display_order,
			coalesce(sum(player_dungeon_stats.deaths), 0)::int as total_deaths,
			coalesce(sum(player_dungeon_stats.yeets), 0)::int as total_yeets,
			(coalesce(sum(player_dungeon_stats.deaths), 0) + coalesce(sum(player_dungeon_stats.yeets), 0))::int as total_mistakes
		from season_dungeons
		join dungeons on dungeons.id = season_dungeons.dungeon_id
		left join player_dungeon_stats
			on player_dungeon_stats.season_id = season_dungeons.season_id
			and player_dungeon_stats.dungeon_id = season_dungeons.dungeon_id
		where season_dungeons.season_id = $1::uuid
		group by dungeons.id, dungeons.name, dungeons.short_name, season_dungeons.display_order
		order by season_dungeons.display_order asc, dungeons.name asc
	`

	legacyDungeonLeaderboardQuery = `
		select
			players.id::text,
			players.display_name,
			players.avatar_url,
			coalesce(pds.deaths, 0)::int as deaths,
			coalesce(pds.yeets, 0)::int as yeets,
			(coalesce(pds.deaths, 0) + coalesce(pds.yeets, 0))::int as total_mistakes
		from players
		left join player_dungeon_stats pds
			on pds.player_id = players.id
			and pds.season_id = $1::uuid
			and pds.dungeon_id = $2::uuid
		order by total_mistakes desc, yeets desc, players.display_name asc
	`

	legacyMistakeLeadersQuery = `
		with ranked as (
			select
				pds.dungeon_id::text as dungeon_id,
				pds.player_id::text as player_id,
				pds.deaths + pds.yeets as total_mistakes,
				row_number() over (
					partition by pds.dungeon_id
					order by (pds.deaths + pds.yeets) desc, pds.yeets desc, pds.player_id
				) as rank
			from player_dungeon_stats pds
			where pds.season_id = $1::uuid
				and (pds.deaths + pds.yeets) > 0
		)
		select dungeon_id, player_id, total_mistakes
		from ranked
		where rank = 1
		order by dungeon_id
	`
)

// preLedgerRow is one pre-Phase-3 absolute player_dungeon_stats row.
type preLedgerRow struct {
	PlayerID  string
	SeasonID  string
	DungeonID string
	Deaths    int
	Yeets     int
}

// openPreLedgerTable returns a transaction holding a temporary pre_ledger_stats table
// with the old player_dungeon_stats shape, so the legacy read SQL can run unchanged
// against absolute values.
func openPreLedgerTable(t *testing.T, ctx context.Context, rows []preLedgerRow) pgx.Tx {
	t.Helper()
	transaction, err := integrationClient.Pool().Begin(ctx)
	if err != nil {
		t.Fatalf("begin pre-ledger transaction: %v", err)
	}
	t.Cleanup(func() { _ = transaction.Rollback(context.Background()) })

	if _, err := transaction.Exec(ctx, `
		create temp table pre_ledger_stats (
			player_id uuid not null,
			season_id uuid not null,
			dungeon_id uuid not null,
			deaths int not null,
			yeets int not null
		) on commit drop
	`); err != nil {
		t.Fatalf("create pre_ledger_stats: %v", err)
	}
	for _, row := range rows {
		if _, err := transaction.Exec(ctx, `
			insert into pre_ledger_stats values ($1::uuid, $2::uuid, $3::uuid, $4, $5)
		`, row.PlayerID, row.SeasonID, row.DungeonID, row.Deaths, row.Yeets); err != nil {
			t.Fatalf("insert pre_ledger_stats: %v", err)
		}
	}
	return transaction
}

func legacySQL(query string) string {
	return strings.ReplaceAll(query, "player_dungeon_stats", "pre_ledger_stats")
}

func legacyLeaderboard(t *testing.T, ctx context.Context, transaction pgx.Tx, seasonID string) []LeaderboardEntry {
	t.Helper()
	rows, err := transaction.Query(ctx, legacySQL(legacyLeaderboardQuery), seasonID)
	if err != nil {
		t.Fatalf("legacy leaderboard: %v", err)
	}
	defer rows.Close()
	entries := make([]LeaderboardEntry, 0)
	for rows.Next() {
		var entry LeaderboardEntry
		if err := rows.Scan(&entry.PlayerID, &entry.DisplayName, &entry.AvatarURL, &entry.TotalDeaths, &entry.TotalYeets, &entry.TotalMistakes); err != nil {
			t.Fatalf("scan legacy leaderboard: %v", err)
		}
		entries = append(entries, entry)
	}
	return entries
}

func legacySeasonDungeons(t *testing.T, ctx context.Context, transaction pgx.Tx, seasonID string) []DungeonSummary {
	t.Helper()
	rows, err := transaction.Query(ctx, legacySQL(legacySeasonDungeonsQuery), seasonID)
	if err != nil {
		t.Fatalf("legacy season dungeons: %v", err)
	}
	defer rows.Close()
	dungeons := make([]DungeonSummary, 0)
	for rows.Next() {
		var dungeon DungeonSummary
		if err := rows.Scan(&dungeon.ID, &dungeon.Name, &dungeon.ShortName, &dungeon.DisplayOrder, &dungeon.TotalDeaths, &dungeon.TotalYeets, &dungeon.TotalMistakes); err != nil {
			t.Fatalf("scan legacy season dungeon: %v", err)
		}
		dungeons = append(dungeons, dungeon)
	}
	return dungeons
}

func legacyDungeonLeaderboard(t *testing.T, ctx context.Context, transaction pgx.Tx, seasonID string, dungeonID string) []DungeonLeaderboardEntry {
	t.Helper()
	rows, err := transaction.Query(ctx, legacySQL(legacyDungeonLeaderboardQuery), seasonID, dungeonID)
	if err != nil {
		t.Fatalf("legacy dungeon leaderboard: %v", err)
	}
	defer rows.Close()
	entries := make([]DungeonLeaderboardEntry, 0)
	for rows.Next() {
		var entry DungeonLeaderboardEntry
		if err := rows.Scan(&entry.PlayerID, &entry.DisplayName, &entry.AvatarURL, &entry.Deaths, &entry.Yeets, &entry.TotalMistakes); err != nil {
			t.Fatalf("scan legacy dungeon leaderboard: %v", err)
		}
		entries = append(entries, entry)
	}
	return entries
}

func legacyMistakeLeaders(t *testing.T, ctx context.Context, transaction pgx.Tx, seasonID string) []DungeonMistakeLeader {
	t.Helper()
	rows, err := transaction.Query(ctx, legacySQL(legacyMistakeLeadersQuery), seasonID)
	if err != nil {
		t.Fatalf("legacy mistake leaders: %v", err)
	}
	defer rows.Close()
	leaders := make([]DungeonMistakeLeader, 0)
	for rows.Next() {
		var leader DungeonMistakeLeader
		if err := rows.Scan(&leader.DungeonID, &leader.PlayerID, &leader.TotalMistakes); err != nil {
			t.Fatalf("scan legacy mistake leader: %v", err)
		}
		leaders = append(leaders, leader)
	}
	return leaders
}

// requireReadParity compares every public aggregate read (derived from events and
// the ledger) with the pre-Phase-3 read SQL run over the expected absolute values.
func requireReadParity(t *testing.T, ctx context.Context, expected []preLedgerRow, seasonID string) {
	t.Helper()
	transaction := openPreLedgerTable(t, ctx, expected)

	leaderboard, err := integrationRepo.ListLeaderboard(ctx, seasonID)
	if err != nil {
		t.Fatalf("ListLeaderboard: %v", err)
	}
	if legacy := legacyLeaderboard(t, ctx, transaction, seasonID); !reflect.DeepEqual(leaderboard, legacy) {
		t.Fatalf("leaderboard parity:\nnew %#v\nold %#v", leaderboard, legacy)
	}

	_, dungeons, err := integrationRepo.ListSeasonDungeons(ctx, seasonID)
	if err != nil {
		t.Fatalf("ListSeasonDungeons: %v", err)
	}
	if legacy := legacySeasonDungeons(t, ctx, transaction, seasonID); !reflect.DeepEqual(dungeons, legacy) {
		t.Fatalf("season dungeons parity:\nnew %#v\nold %#v", dungeons, legacy)
	}

	leaders, err := integrationRepo.ListDungeonMistakeLeaders(ctx, seasonID)
	if err != nil {
		t.Fatalf("ListDungeonMistakeLeaders: %v", err)
	}
	if legacy := legacyMistakeLeaders(t, ctx, transaction, seasonID); !reflect.DeepEqual(leaders, legacy) {
		t.Fatalf("mistake leaders parity:\nnew %#v\nold %#v", leaders, legacy)
	}

	for _, dungeon := range dungeons {
		dungeonLeaderboard, err := integrationRepo.ListDungeonLeaderboard(ctx, seasonID, dungeon.ID)
		if err != nil {
			t.Fatalf("ListDungeonLeaderboard: %v", err)
		}
		if legacy := legacyDungeonLeaderboard(t, ctx, transaction, seasonID, dungeon.ID); !reflect.DeepEqual(dungeonLeaderboard.Leaderboard, legacy) {
			t.Fatalf("dungeon leaderboard parity for %s:\nnew %#v\nold %#v", dungeon.Name, dungeonLeaderboard.Leaderboard, legacy)
		}
	}

	expectedCells := make(map[string]preLedgerRow, len(expected))
	for _, row := range expected {
		expectedCells[row.PlayerID+"/"+row.SeasonID+"/"+row.DungeonID] = row
	}
	for _, entry := range leaderboard {
		playerStats, err := integrationRepo.GetPlayerStats(ctx, entry.PlayerID, seasonID)
		if err != nil {
			t.Fatalf("GetPlayerStats: %v", err)
		}
		if playerStats.TotalDeaths != entry.TotalDeaths || playerStats.TotalYeets != entry.TotalYeets {
			t.Fatalf("player stats totals disagree with leaderboard for %s", entry.DisplayName)
		}
		for _, dungeonStats := range playerStats.Dungeons {
			want := expectedCells[entry.PlayerID+"/"+seasonID+"/"+dungeonStats.Dungeon.ID]
			if dungeonStats.Deaths != want.Deaths || dungeonStats.Yeets != want.Yeets {
				t.Fatalf("player stats parity %s/%s: new %d/%d old %d/%d",
					entry.DisplayName, dungeonStats.Dungeon.Name, dungeonStats.Deaths, dungeonStats.Yeets, want.Deaths, want.Yeets)
			}
		}
	}
}

// seededAbsolutes is the pre-ledger absolute state that the seeded legacy baseline
// (plus the isolation fixture) represents.
func seededAbsolutes() []preLedgerRow {
	rows := make([]preLedgerRow, 0, len(testdb.BaselineStats)+1)
	for _, baseline := range testdb.BaselineStats {
		rows = append(rows, preLedgerRow{
			PlayerID: baseline.PlayerID, SeasonID: testdb.SeasonID, DungeonID: baseline.DungeonID,
			Deaths: baseline.Deaths, Yeets: baseline.Yeets,
		})
	}
	return append(rows, preLedgerRow{
		PlayerID: testdb.PlayerMartinID, SeasonID: testdb.IsolationSeasonID, DungeonID: testdb.DungeonAlphaID,
		Deaths: 7, Yeets: 4,
	})
}

func withAbsolute(rows []preLedgerRow, playerID string, dungeonID string, deaths int, yeets int) []preLedgerRow {
	updated := append([]preLedgerRow(nil), rows...)
	for index := range updated {
		if updated[index].PlayerID == playerID && updated[index].SeasonID == testdb.SeasonID && updated[index].DungeonID == dungeonID {
			updated[index].Deaths = deaths
			updated[index].Yeets = yeets
			return updated
		}
	}
	return append(updated, preLedgerRow{PlayerID: playerID, SeasonID: testdb.SeasonID, DungeonID: dungeonID, Deaths: deaths, Yeets: yeets})
}

func TestReadParityWithPreLedgerAbsolutes(t *testing.T) {
	ctx := setupIntegrationTest(t)
	requireReadParity(t, ctx, seededAbsolutes(), testdb.SeasonID)
	requireReadParity(t, ctx, seededAbsolutes(), testdb.IsolationSeasonID)
}

func TestReadParityAfterMixedWrites(t *testing.T) {
	ctx := setupIntegrationTest(t)

	// Ingest, a correction, and a PATCH across several cells.
	accepted := ingest(t, ctx, buildBatch(t, batchID(300),
		makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T22:00:00.000000000Z"}),
		makeEvent(eventSpec{guid: nikoGUID, death: "2025-03-01T22:01:00.000000000Z"}),
		makeEvent(eventSpec{guid: nikoGUID, mapID: testdb.DungeonBetaChallengeMapID, death: "2025-03-01T22:02:00.000000000Z"}),
	))
	if _, err := correctionsRepo().ApplyCorrection(ctx, CorrectionRequest{
		DeathEventID: *accepted.Results[1].ServerEventID, IdempotencyKey: correctionKeyA,
		Actor: "website-operator", ExpectedEventRevision: 1, ToCategory: CategoryYeet,
	}); err != nil {
		t.Fatalf("correction: %v", err)
	}
	if _, err := integrationRepo.SetStatsBatch(ctx, testdb.PlayerMartinID, testdb.SeasonID, []StatUpdate{
		{DungeonID: testdb.DungeonAlphaID, Deaths: 6, Yeets: 2},
	}); err != nil {
		t.Fatalf("patch: %v", err)
	}

	expected := seededAbsolutes()
	expected = withAbsolute(expected, testdb.PlayerSebID, testdb.DungeonAlphaID, 4, 1)
	expected = withAbsolute(expected, testdb.PlayerNikoID, testdb.DungeonAlphaID, 0, 1)
	expected = withAbsolute(expected, testdb.PlayerNikoID, testdb.DungeonBetaID, 2, 1)
	expected = withAbsolute(expected, testdb.PlayerMartinID, testdb.DungeonAlphaID, 6, 2)
	requireReadParity(t, ctx, expected, testdb.SeasonID)
}

func TestPatchReplacesSingleManualAdjustment(t *testing.T) {
	ctx := setupIntegrationTest(t)

	ingest(t, ctx, buildBatch(t, batchID(301),
		makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T22:10:00.000000000Z"}),
		makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T22:11:00.000000000Z"}),
	))
	cell := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID)
	if cell.Deaths != 5 || cell.Yeets != 1 || cell.Revision != 1 {
		t.Fatalf("expected 5/1 rev 1 after ingest, got %#v", cell)
	}

	rows, err := integrationRepo.SetStatsBatch(ctx, testdb.PlayerSebID, testdb.SeasonID, []StatUpdate{
		{DungeonID: testdb.DungeonAlphaID, Deaths: 4, Yeets: 1, ExpectedRevision: &cell.Revision},
	})
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if rows[0].Deaths != 4 || rows[0].Yeets != 1 || rows[0].TotalMistakes != 5 || rows[0].Revision != 2 {
		t.Fatalf("unexpected PATCH row: %#v", rows[0])
	}
	requireAdjustments(t, ctx, testdb.PlayerSebID, testdb.DungeonAlphaID, map[string]int{
		"death/legacy_import": 3, "yeet/legacy_import": 1, "death/manual": -1, "yeet/manual": 0,
	})

	revision := 2
	if _, err := integrationRepo.SetStatsBatch(ctx, testdb.PlayerSebID, testdb.SeasonID, []StatUpdate{
		{DungeonID: testdb.DungeonAlphaID, Deaths: 6, Yeets: 2, ExpectedRevision: &revision},
	}); err != nil {
		t.Fatalf("second patch: %v", err)
	}
	requireAdjustments(t, ctx, testdb.PlayerSebID, testdb.DungeonAlphaID, map[string]int{
		"death/legacy_import": 3, "yeet/legacy_import": 1, "death/manual": 1, "yeet/manual": 1,
	})

	if after := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID); after != (cellState{Deaths: 6, Yeets: 2, Revision: 3}) {
		t.Fatalf("expected 6/2 rev 3, got %#v", after)
	}
	if events := countRows(t, ctx, `select count(*)::int from death_events`); events != 2 {
		t.Fatalf("PATCH must never create or delete events, got %d", events)
	}
}

func requireAdjustments(t *testing.T, ctx context.Context, playerID string, dungeonID string, expected map[string]int) {
	t.Helper()
	rows, err := integrationClient.Pool().Query(ctx, `
		select category || '/' || reason, amount
		from stat_adjustments
		where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid
	`, playerID, testdb.SeasonID, dungeonID)
	if err != nil {
		t.Fatalf("read adjustments: %v", err)
	}
	defer rows.Close()
	actual := make(map[string]int)
	for rows.Next() {
		var key string
		var amount int
		if err := rows.Scan(&key, &amount); err != nil {
			t.Fatalf("scan adjustment: %v", err)
		}
		actual[key] = amount
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("adjustments: expected %v, got %v", expected, actual)
	}
}

func TestPatchStaleRevisionRejectsWholeBatch(t *testing.T) {
	ctx := setupIntegrationTest(t)

	alphaBefore := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID)
	betaBefore := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonBetaID)

	// A queued offline PATCH loaded revision 0; ingest then bumps alpha to 1.
	ingest(t, ctx, buildBatch(t, batchID(302), makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T22:20:00.000000000Z"})))

	zero := 0
	_, err := integrationRepo.SetStatsBatch(ctx, testdb.PlayerSebID, testdb.SeasonID, []StatUpdate{
		{DungeonID: testdb.DungeonBetaID, Deaths: 9, Yeets: 9, ExpectedRevision: &zero},
		{DungeonID: testdb.DungeonAlphaID, Deaths: 9, Yeets: 9, ExpectedRevision: &zero},
	})
	var staleError *StaleRevisionError
	if !errors.As(err, &staleError) || !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("expected StaleRevisionError, got %v", err)
	}
	if len(staleError.Conflicts) != 1 || staleError.Conflicts[0].DungeonID != testdb.DungeonAlphaID ||
		staleError.Conflicts[0].ExpectedRevision != 0 || staleError.Conflicts[0].CurrentRevision != 1 {
		t.Fatalf("unexpected conflicts: %#v", staleError.Conflicts)
	}

	if beta := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonBetaID); beta != betaBefore {
		t.Fatalf("non-stale row in a stale batch must not be written: %#v -> %#v", betaBefore, beta)
	}
	if alpha := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID); alpha.Deaths != alphaBefore.Deaths+1 || alpha.Revision != 1 {
		t.Fatalf("stale PATCH must leave ingest result intact, got %#v", alpha)
	}
	if manual := countRows(t, ctx, `select count(*)::int from stat_adjustments where reason = 'manual'`); manual != 0 {
		t.Fatalf("stale PATCH must not write adjustments, got %d", manual)
	}
}

func TestPatchWithoutExpectedRevisionIsLastWriterWins(t *testing.T) {
	ctx := setupIntegrationTest(t)
	ingest(t, ctx, buildBatch(t, batchID(303), makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T22:30:00.000000000Z"})))

	rows, err := integrationRepo.SetStatsBatch(ctx, testdb.PlayerSebID, testdb.SeasonID, []StatUpdate{
		{DungeonID: testdb.DungeonAlphaID, Deaths: 2, Yeets: 0},
	})
	if err != nil {
		t.Fatalf("legacy PATCH without expectedRevision: %v", err)
	}
	if rows[0].Deaths != 2 || rows[0].Yeets != 0 || rows[0].Revision != 2 {
		t.Fatalf("unexpected row: %#v", rows[0])
	}
}

func TestPatchCreatesNewCellAtRevisionOne(t *testing.T) {
	ctx := setupIntegrationTest(t)

	zero := 0
	rows, err := integrationRepo.SetStatsBatch(ctx, testdb.PlayerSebID, testdb.IsolationSeasonID, []StatUpdate{
		{DungeonID: testdb.DungeonAlphaID, Deaths: 2, Yeets: 1, ExpectedRevision: &zero},
	})
	if err != nil {
		t.Fatalf("patch new cell: %v", err)
	}
	if rows[0].Revision != 1 || rows[0].Deaths != 2 || rows[0].Yeets != 1 {
		t.Fatalf("unexpected new cell row: %#v", rows[0])
	}

	stats, err := integrationRepo.GetPlayerStats(ctx, testdb.PlayerSebID, testdb.IsolationSeasonID)
	if err != nil {
		t.Fatalf("GetPlayerStats: %v", err)
	}
	if stats.Dungeons[0].Revision != 1 || stats.Dungeons[0].Deaths != 2 {
		t.Fatalf("editor read must expose the new revision, got %#v", stats.Dungeons[0])
	}
}

func TestNonNegativeTotalsTriggerRejectsOutOfBandWrites(t *testing.T) {
	ctx := setupIntegrationTest(t)
	before := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID)

	// A direct ledger write (e.g. from the SQL editor) that drives deaths below zero.
	_, err := integrationClient.Pool().Exec(ctx, `
		insert into stat_adjustments (player_id, season_id, dungeon_id, category, reason, amount)
		values ($1::uuid, $2::uuid, $3::uuid, 'death', 'manual', -10)
	`, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID)
	if !isPostgresCode(err, "23514") {
		t.Fatalf("expected the deferred trigger to reject negative totals with 23514, got %v", err)
	}
	if after := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID); after != before {
		t.Fatalf("rejected write changed the cell: %#v -> %#v", before, after)
	}

	// Deleting an event that a negative manual adjustment offsets is rejected too.
	accepted := ingest(t, ctx, buildBatch(t, batchID(500), makeEvent(eventSpec{guid: nikoGUID, death: "2025-03-01T23:30:00.000000000Z"})))
	currentRevision := 1
	if _, err := integrationRepo.SetStatsBatch(ctx, testdb.PlayerNikoID, testdb.SeasonID, []StatUpdate{
		{DungeonID: testdb.DungeonAlphaID, Deaths: 0, Yeets: 0, ExpectedRevision: &currentRevision},
	}); err != nil {
		t.Fatalf("patch: %v", err)
	}
	_, err = integrationClient.Pool().Exec(ctx, `delete from death_events where id = $1::uuid`, *accepted.Results[0].ServerEventID)
	if !isPostgresCode(err, "23514") {
		t.Fatalf("expected deleting the offset event to fail with 23514, got %v", err)
	}
	if count := countRows(t, ctx, `select count(*)::int from death_events`); count != 1 {
		t.Fatalf("expected the event to survive, got %d", count)
	}
}

package testdb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"yeetcraft/backend/internal/database"
)

// Client runs guarded test database operations against PostgreSQL.
type Client struct {
	backendRoot string
	pool        *pgxpool.Pool
}

// NewClient connects to the test database after environment guards pass.
func NewClient(ctx context.Context) (*Client, error) {
	if err := RequireTestMode(); err != nil {
		return nil, err
	}

	databaseConfig, err := LoadTestDatabaseConfig()
	if err != nil {
		return nil, err
	}

	if !databaseConfig.IsConfigured() {
		return nil, GuardError{Message: "database is not configured"}
	}

	pool, err := database.NewPool(ctx, databaseConfig)
	if err != nil {
		return nil, fmt.Errorf("connect test database: %w", err)
	}

	if pool == nil {
		return nil, GuardError{Message: "database is not configured"}
	}

	var databaseName string
	if err := pool.QueryRow(ctx, "select current_database()").Scan(&databaseName); err != nil {
		pool.Close()
		return nil, fmt.Errorf("read current database: %w", err)
	}

	if err := RequireTestDatabaseName(databaseName); err != nil {
		pool.Close()
		return nil, err
	}

	backendRoot, err := ResolveBackendRoot()
	if err != nil {
		pool.Close()
		return nil, err
	}

	return &Client{
		backendRoot: backendRoot,
		pool:        pool,
	}, nil
}

// Close releases the database pool.
func (client *Client) Close() {
	if client.pool != nil {
		client.pool.Close()
	}
}

// Prepare applies schema.sql on an empty database, then seeds test data.
func (client *Client) Prepare(ctx context.Context) error {
	initialized, err := client.hasApplicationSchema(ctx)
	if err != nil {
		return err
	}

	if initialized {
		return GuardError{
			Message: "test database is already initialized; use seed, reset, or verify instead of prepare",
		}
	}

	// Schema and seed commit together: a failure leaves an empty database that
	// prepare can retry, never a half-initialized one it refuses.
	if err := client.executeSQLFiles(ctx, SchemaSQLPath(client.backendRoot), SeedSQLPath(client.backendRoot)); err != nil {
		return fmt.Errorf("apply schema and seed: %w", err)
	}

	return nil
}

// Seed loads deterministic fixtures.
func (client *Client) Seed(ctx context.Context) error {
	return client.executeSQLFile(ctx, SeedSQLPath(client.backendRoot))
}

// Reset restores seeded mutable stats to the baseline.
func (client *Client) Reset(ctx context.Context) error {
	return client.executeSQLFile(ctx, ResetStatsSQLPath(client.backendRoot))
}

// Verify checks seeded entities and baseline stats.
func (client *Client) Verify(ctx context.Context) error {
	var seasonName string
	var isCurrent bool
	var startsAt *time.Time
	var endsAt *time.Time
	err := client.pool.QueryRow(ctx, `
		select name, is_current, starts_at, ends_at
		from seasons
		where id = $1::uuid
	`, SeasonID).Scan(&seasonName, &isCurrent, &startsAt, &endsAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("verify season: seeded season %s is missing", SeasonID)
		}
		return fmt.Errorf("verify season: %w", err)
	}

	if seasonName != SeasonName {
		return fmt.Errorf("verify season: expected name %q, got %q", SeasonName, seasonName)
	}

	if !isCurrent {
		return fmt.Errorf("verify season: expected seeded season to be current")
	}

	expectedStartsAt, _ := time.Parse(time.RFC3339, SeasonStartsAt)
	expectedEndsAt, _ := time.Parse(time.RFC3339, SeasonEndsAt)
	if startsAt == nil || endsAt == nil || !startsAt.Equal(expectedStartsAt) || !endsAt.Equal(expectedEndsAt) {
		return fmt.Errorf(
			"verify season: expected bounds [%s, %s), got starts_at=%v ends_at=%v",
			SeasonStartsAt,
			SeasonEndsAt,
			startsAt,
			endsAt,
		)
	}

	for _, player := range seededPlayers {
		var displayName string
		err := client.pool.QueryRow(ctx, `
			select display_name
			from players
			where id = $1::uuid
		`, player.ID).Scan(&displayName)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("verify players: seeded player %s (%s) is missing", player.ID, player.DisplayName)
			}
			return fmt.Errorf("verify players: %w", err)
		}

		if displayName != player.DisplayName {
			return fmt.Errorf(
				"verify players: expected %q for %s, got %q",
				player.DisplayName,
				player.ID,
				displayName,
			)
		}
	}

	if err := client.verifyCharacters(ctx); err != nil {
		return err
	}

	if err := client.verifyEncounters(ctx); err != nil {
		return err
	}

	for _, dungeon := range seededDungeons {
		var dungeonName string
		var challengeMapID int
		err := client.pool.QueryRow(ctx, `
			select name, challenge_map_id
			from dungeons
			where id = $1::uuid
		`, dungeon.ID).Scan(&dungeonName, &challengeMapID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("verify dungeons: seeded dungeon %s (%s) is missing", dungeon.ID, dungeon.Name)
			}
			return fmt.Errorf("verify dungeons: %w", err)
		}

		if dungeonName != dungeon.Name {
			return fmt.Errorf(
				"verify dungeons: expected %q for %s, got %q",
				dungeon.Name,
				dungeon.ID,
				dungeonName,
			)
		}

		if challengeMapID != dungeon.ChallengeMapID {
			return fmt.Errorf(
				"verify dungeons: expected challenge_map_id %d for %s, got %d",
				dungeon.ChallengeMapID,
				dungeon.ID,
				challengeMapID,
			)
		}
	}

	for _, dungeonID := range []string{DungeonAlphaID, DungeonBetaID} {
		var linkCount int
		err := client.pool.QueryRow(ctx, `
			select count(*)
			from season_dungeons
			where season_id = $1::uuid and dungeon_id = $2::uuid
		`, SeasonID, dungeonID).Scan(&linkCount)
		if err != nil {
			return fmt.Errorf("verify season dungeons: %w", err)
		}

		if linkCount != 1 {
			return fmt.Errorf("verify season dungeons: expected link for season %s and dungeon %s", SeasonID, dungeonID)
		}
	}

	if err := client.verifyLedger(ctx); err != nil {
		return err
	}

	for _, baseline := range BaselineStats {
		var deaths int
		var yeets int
		var revision int
		// Displayed totals come from the derived view; a cell without a revision row
		// has revision 0.
		err := client.pool.QueryRow(ctx, `
			select
				coalesce((select deaths from player_dungeon_totals
					where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid), 0),
				coalesce((select yeets from player_dungeon_totals
					where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid), 0),
				coalesce((select revision from player_dungeon_stats
					where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid), 0)
		`, baseline.PlayerID, SeasonID, baseline.DungeonID).Scan(&deaths, &yeets, &revision)
		if err != nil {
			return fmt.Errorf("verify stats: %w", err)
		}

		if deaths != baseline.Deaths || yeets != baseline.Yeets {
			return fmt.Errorf(
				"verify stats: player=%s dungeon=%s expected deaths=%d yeets=%d, got deaths=%d yeets=%d",
				baseline.PlayerID,
				baseline.DungeonID,
				baseline.Deaths,
				baseline.Yeets,
				deaths,
				yeets,
			)
		}

		if revision != 0 {
			return fmt.Errorf(
				"verify stats: player=%s dungeon=%s expected revision 0, got %d",
				baseline.PlayerID,
				baseline.DungeonID,
				revision,
			)
		}
	}

	return nil
}

// verifyLedger checks the ADR 002 ledger: seeded legacy baseline rows, no manual
// adjustments or events in the seeded season.
func (client *Client) verifyLedger(ctx context.Context) error {
	for _, baseline := range BaselineStats {
		for category, expected := range map[string]int{"death": baseline.Deaths, "yeet": baseline.Yeets} {
			var amount int
			err := client.pool.QueryRow(ctx, `
				select amount
				from stat_adjustments
				where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid
					and category = $4 and reason = 'legacy_import'
			`, baseline.PlayerID, SeasonID, baseline.DungeonID, category).Scan(&amount)
			if err != nil {
				return fmt.Errorf(
					"verify ledger: legacy %s row player=%s dungeon=%s: %w",
					category,
					baseline.PlayerID,
					baseline.DungeonID,
					err,
				)
			}
			if amount != expected {
				return fmt.Errorf(
					"verify ledger: legacy %s player=%s dungeon=%s expected %d, got %d",
					category,
					baseline.PlayerID,
					baseline.DungeonID,
					expected,
					amount,
				)
			}
		}
	}

	var manualRows int
	var seasonEvents int
	err := client.pool.QueryRow(ctx, `
		select
			(select count(*) from stat_adjustments where season_id = $1::uuid and reason = 'manual')::int,
			(select count(*) from death_events where season_id = $1::uuid)::int
	`, SeasonID).Scan(&manualRows, &seasonEvents)
	if err != nil {
		return fmt.Errorf("verify ledger: %w", err)
	}

	if manualRows != 0 || seasonEvents != 0 {
		return fmt.Errorf("verify ledger: expected no manual adjustments or events, got %d manual and %d events", manualRows, seasonEvents)
	}

	return nil
}

func (client *Client) verifyCharacters(ctx context.Context) error {
	var totalCount int
	err := client.pool.QueryRow(ctx, `select count(*) from characters`).Scan(&totalCount)
	if err != nil {
		return fmt.Errorf("verify characters: %w", err)
	}

	if totalCount != len(SeededCharacters) {
		return fmt.Errorf(
			"verify characters: expected %d rows, got %d",
			len(SeededCharacters),
			totalCount,
		)
	}

	for _, character := range SeededCharacters {
		var playerID string
		var name string
		var classKey *string
		var displayOrder int
		var active bool
		var guid *string
		err := client.pool.QueryRow(ctx, `
			select player_id, name, class_key, display_order, active, guid
			from characters
			where id = $1::uuid
		`, character.ID).Scan(&playerID, &name, &classKey, &displayOrder, &active, &guid)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf(
					"verify characters: seeded character %s (%s) is missing",
					character.ID,
					character.Name,
				)
			}
			return fmt.Errorf("verify characters: %w", err)
		}

		if playerID != character.PlayerID {
			return fmt.Errorf(
				"verify characters: expected player %s for %s, got %s",
				character.PlayerID,
				character.Name,
				playerID,
			)
		}

		if name != character.Name {
			return fmt.Errorf(
				"verify characters: expected name %q for %s, got %q",
				character.Name,
				character.ID,
				name,
			)
		}

		if classKey == nil || *classKey != character.ClassKey {
			actualClassKey := ""
			if classKey != nil {
				actualClassKey = *classKey
			}
			return fmt.Errorf(
				"verify characters: expected class_key %q for %s, got %q",
				character.ClassKey,
				character.Name,
				actualClassKey,
			)
		}

		if displayOrder != character.DisplayOrder {
			return fmt.Errorf(
				"verify characters: expected display_order %d for %s, got %d",
				character.DisplayOrder,
				character.Name,
				displayOrder,
			)
		}

		if !active {
			return fmt.Errorf("verify characters: expected %s to be active", character.Name)
		}

		if guid == nil || *guid != character.GUID {
			return fmt.Errorf("verify characters: expected guid %q for %s, got %v", character.GUID, character.Name, guid)
		}
	}

	for _, player := range seededPlayers {
		rows, err := client.pool.Query(ctx, `
			select name
			from characters
			where player_id = $1::uuid
			order by display_order, name
		`, player.ID)
		if err != nil {
			return fmt.Errorf("verify character order: %w", err)
		}

		var actualNames []string
		for rows.Next() {
			var characterName string
			if err := rows.Scan(&characterName); err != nil {
				rows.Close()
				return fmt.Errorf("verify character order: %w", err)
			}
			actualNames = append(actualNames, characterName)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("verify character order: %w", err)
		}
		rows.Close()

		var expectedNames []string
		for _, character := range SeededCharacters {
			if character.PlayerID == player.ID {
				expectedNames = append(expectedNames, character.Name)
			}
		}

		if len(actualNames) != len(expectedNames) {
			return fmt.Errorf(
				"verify character order: player %s expected %d characters, got %d",
				player.DisplayName,
				len(expectedNames),
				len(actualNames),
			)
		}

		for index, expectedName := range expectedNames {
			if actualNames[index] != expectedName {
				return fmt.Errorf(
					"verify character order: player %s position %d expected %q, got %q",
					player.DisplayName,
					index,
					expectedName,
					actualNames[index],
				)
			}
		}
	}

	return nil
}

func (client *Client) hasApplicationSchema(ctx context.Context) (bool, error) {
	for _, tableName := range ApplicationTables() {
		var exists bool
		err := client.pool.QueryRow(ctx, `
			select exists (
				select 1
				from information_schema.tables
				where table_schema = 'public'
					and table_name = $1
			)
		`, tableName).Scan(&exists)
		if err != nil {
			return false, fmt.Errorf("check table %s: %w", tableName, err)
		}

		if exists {
			return true, nil
		}
	}

	return false, nil
}

func (client *Client) executeSQLFile(ctx context.Context, filePath string) error {
	return client.executeSQLFiles(ctx, filePath)
}

// executeSQLFiles runs every statement of the files, in order, in one transaction:
// a failure part-way rolls everything back instead of leaving a partial state.
func (client *Client) executeSQLFiles(ctx context.Context, filePaths ...string) error {
	transaction, err := client.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin sql transaction: %w", err)
	}
	defer transaction.Rollback(ctx)

	for _, filePath := range filePaths {
		sqlBytes, err := os.ReadFile(filePath)
		if err != nil {
			return fmt.Errorf("read sql file %s: %w", filePath, err)
		}

		for _, statement := range splitSQLStatements(string(sqlBytes)) {
			if _, err := transaction.Exec(ctx, statement); err != nil {
				return fmt.Errorf("execute sql from %s: %w", filePath, err)
			}
		}
	}

	if err := transaction.Commit(ctx); err != nil {
		return fmt.Errorf("commit sql from %v: %w", filePaths, err)
	}

	return nil
}

// splitSQLStatements splits on lines ending in ";" outside $$-quoted bodies, so
// plpgsql functions and DO blocks stay one statement. Comment-only lines outside
// bodies are dropped.
func splitSQLStatements(sqlText string) []string {
	var statements []string
	var current strings.Builder
	inDollarQuote := false

	for _, line := range strings.Split(sqlText, "\n") {
		trimmedLine := strings.TrimSpace(line)
		if !inDollarQuote && (trimmedLine == "" || strings.HasPrefix(trimmedLine, "--")) {
			continue
		}

		current.WriteString(line)
		current.WriteByte('\n')

		if strings.Count(line, "$$")%2 == 1 {
			inDollarQuote = !inDollarQuote
		}

		if !inDollarQuote && strings.HasSuffix(trimmedLine, ";") {
			statement := strings.TrimSpace(current.String())
			if statement != "" {
				statements = append(statements, statement)
			}
			current.Reset()
		}
	}

	remaining := strings.TrimSpace(current.String())
	if remaining != "" {
		statements = append(statements, remaining)
	}

	return statements
}

// verifyEncounters checks the seeded encounter catalog (Phase 7) so Nemesis Boss
// and event-view tests can rely on it.
func (client *Client) verifyEncounters(ctx context.Context) error {
	// A test database prepared before migration 008 has no catalog tables.
	// Say how to fix it instead of failing on a missing-relation SQL error.
	var hasCatalog bool
	if err := client.pool.QueryRow(ctx, `select to_regclass('public.encounters') is not null`).Scan(&hasCatalog); err != nil {
		return fmt.Errorf("verify encounters: %w", err)
	}
	if !hasCatalog {
		return GuardError{Message: "verify encounters: this test database is older than schema.sql (no encounters table, migration 008); recreate it (scripts/testdb.ps1 destroy, then prepare) or prepare a new _test database"}
	}
	for _, encounter := range SeededEncounters {
		var name string
		err := client.pool.QueryRow(ctx, `
			select name from encounters
			where dungeon_id = $1::uuid and journal_encounter_id = $2
		`, encounter.DungeonID, encounter.JournalEncounterID).Scan(&name)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("verify encounters: seeded encounter %d is missing", encounter.JournalEncounterID)
			}
			return fmt.Errorf("verify encounters: %w", err)
		}
		if name != encounter.Name {
			return fmt.Errorf("verify encounters: encounter %d expected name %q, got %q", encounter.JournalEncounterID, encounter.Name, name)
		}
	}
	return nil
}

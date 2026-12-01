package repository

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Aggregate ledger (ADR 002).
//
// displayed = event-derived + legacy_import baseline + manual adjustment, per
// player x season x dungeon cell. The live derivation is the player_dungeon_totals
// view; public reads use it directly. player_dungeon_stats stores only the cell
// revision, bumped by refreshAggregateCell inside every transaction that changes
// events or adjustments for that cell.

var (
	// ErrStaleRevision is matched by *StaleRevisionError via errors.Is.
	ErrStaleRevision = errors.New("stale aggregate revision")
	// ErrNegativeAggregate means a change would drive a displayed total below zero.
	ErrNegativeAggregate = errors.New("aggregate total would be below zero")
)

// RevisionConflict describes one PATCH row whose expectedRevision is stale.
type RevisionConflict struct {
	DungeonID        string `json:"dungeonId"`
	ExpectedRevision int    `json:"expectedRevision"`
	CurrentRevision  int    `json:"currentRevision"`
}

// StaleRevisionError rejects a whole PATCH batch without changes.
type StaleRevisionError struct {
	Conflicts []RevisionConflict
}

func (staleRevisionError *StaleRevisionError) Error() string {
	return fmt.Sprintf("stale aggregate revision for %d stat row(s)", len(staleRevisionError.Conflicts))
}

func (staleRevisionError *StaleRevisionError) Is(target error) bool {
	return target == ErrStaleRevision
}

type aggregateCell struct {
	PlayerID  string
	SeasonID  string
	DungeonID string
}

func (cell aggregateCell) key() string {
	return cell.PlayerID + "/" + cell.SeasonID + "/" + cell.DungeonID
}

func sortCells(cells []aggregateCell) {
	sort.Slice(cells, func(left, right int) bool {
		return cells[left].key() < cells[right].key()
	})
}

type cellComponents struct {
	EventDeaths  int
	EventYeets   int
	LegacyDeaths int
	LegacyYeets  int
}

// lockAggregateCell makes sure the cell row exists and row-locks it, returning the
// current revision. Callers must have verified the (season, dungeon) pair exists.
func lockAggregateCell(ctx context.Context, transaction pgx.Tx, cell aggregateCell) (int, error) {
	if _, err := transaction.Exec(ctx, `
		insert into player_dungeon_stats (player_id, season_id, dungeon_id)
		values ($1::uuid, $2::uuid, $3::uuid)
		on conflict (player_id, season_id, dungeon_id) do nothing
	`, cell.PlayerID, cell.SeasonID, cell.DungeonID); err != nil {
		return 0, fmt.Errorf("ensure aggregate cell: %w", err)
	}

	var revision int
	if err := transaction.QueryRow(ctx, `
		select revision
		from player_dungeon_stats
		where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid
		for update
	`, cell.PlayerID, cell.SeasonID, cell.DungeonID).Scan(&revision); err != nil {
		return 0, fmt.Errorf("lock aggregate cell: %w", err)
	}

	return revision, nil
}

// lockAggregateCells is lockAggregateCell for many cells in two statements. Rows
// are locked in (player_id, season_id, dungeon_id) uuid order, which is the
// sortCells order (uuid text compares bytewise like the uuid itself), so it
// interleaves safely with per-cell lockers.
func lockAggregateCells(ctx context.Context, transaction pgx.Tx, cells []aggregateCell) error {
	if len(cells) == 0 {
		return nil
	}

	playerIDs := make([]string, 0, len(cells))
	seasonIDs := make([]string, 0, len(cells))
	dungeonIDs := make([]string, 0, len(cells))
	for _, cell := range cells {
		playerIDs = append(playerIDs, cell.PlayerID)
		seasonIDs = append(seasonIDs, cell.SeasonID)
		dungeonIDs = append(dungeonIDs, cell.DungeonID)
	}

	if _, err := transaction.Exec(ctx, `
		insert into player_dungeon_stats (player_id, season_id, dungeon_id)
		select cells.player_id, cells.season_id, cells.dungeon_id
		from unnest($1::uuid[], $2::uuid[], $3::uuid[]) as cells(player_id, season_id, dungeon_id)
		order by cells.player_id, cells.season_id, cells.dungeon_id
		on conflict (player_id, season_id, dungeon_id) do nothing
	`, playerIDs, seasonIDs, dungeonIDs); err != nil {
		return fmt.Errorf("ensure aggregate cells: %w", err)
	}

	if _, err := transaction.Exec(ctx, `
		select 1
		from player_dungeon_stats stats
		join unnest($1::uuid[], $2::uuid[], $3::uuid[]) as cells(player_id, season_id, dungeon_id)
			on stats.player_id = cells.player_id
			and stats.season_id = cells.season_id
			and stats.dungeon_id = cells.dungeon_id
		order by stats.player_id, stats.season_id, stats.dungeon_id
		for update of stats
	`, playerIDs, seasonIDs, dungeonIDs); err != nil {
		return fmt.Errorf("lock aggregate cells: %w", err)
	}

	return nil
}

func loadCellComponents(ctx context.Context, transaction pgx.Tx, cell aggregateCell) (cellComponents, error) {
	var components cellComponents
	err := transaction.QueryRow(ctx, `
		select
			(select count(*) from death_events
				where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid
					and category = 'death')::int,
			(select count(*) from death_events
				where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid
					and category = 'yeet')::int,
			coalesce((select amount from stat_adjustments
				where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid
					and category = 'death' and reason = 'legacy_import'), 0)::int,
			coalesce((select amount from stat_adjustments
				where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid
					and category = 'yeet' and reason = 'legacy_import'), 0)::int
	`, cell.PlayerID, cell.SeasonID, cell.DungeonID).Scan(
		&components.EventDeaths,
		&components.EventYeets,
		&components.LegacyDeaths,
		&components.LegacyYeets,
	)
	if err != nil {
		return cellComponents{}, fmt.Errorf("load aggregate components: %w", err)
	}

	return components, nil
}

// replaceManualAdjustments upserts the single replaceable manual row per category.
// It never touches legacy_import rows and never appends history.
func replaceManualAdjustments(ctx context.Context, transaction pgx.Tx, cell aggregateCell, deathsAdjustment int, yeetsAdjustment int) error {
	_, err := transaction.Exec(ctx, `
		insert into stat_adjustments (player_id, season_id, dungeon_id, category, reason, amount)
		values
			($1::uuid, $2::uuid, $3::uuid, 'death', 'manual', $4),
			($1::uuid, $2::uuid, $3::uuid, 'yeet', 'manual', $5)
		on conflict (player_id, season_id, dungeon_id, category, reason)
		do update set amount = excluded.amount, updated_at = now()
	`, cell.PlayerID, cell.SeasonID, cell.DungeonID, deathsAdjustment, yeetsAdjustment)
	if err != nil {
		return fmt.Errorf("replace manual adjustments: %w", err)
	}

	return nil
}

// refreshAggregateCell increments the cell revision by exactly one and returns the
// cell's displayed totals from player_dungeon_totals. If the derived totals would be
// negative nothing is written and ErrNegativeAggregate is returned.
func refreshAggregateCell(ctx context.Context, transaction pgx.Tx, cell aggregateCell) (StatRow, error) {
	var statRow StatRow
	err := transaction.QueryRow(ctx, `
		with totals as (
			select
				coalesce(derived.deaths, 0) as deaths,
				coalesce(derived.yeets, 0) as yeets
			from (select 1) as anchor
			left join player_dungeon_totals derived
				on derived.player_id = $1::uuid
				and derived.season_id = $2::uuid
				and derived.dungeon_id = $3::uuid
		),
		bumped as (
			insert into player_dungeon_stats (player_id, season_id, dungeon_id, revision)
			select $1::uuid, $2::uuid, $3::uuid, 1
			from totals
			where totals.deaths >= 0 and totals.yeets >= 0
			on conflict (player_id, season_id, dungeon_id)
			do update set
				revision = player_dungeon_stats.revision + 1,
				updated_at = now()
			returning revision
		)
		select
			$1::uuid::text,
			$2::uuid::text,
			$3::uuid::text,
			totals.deaths,
			totals.yeets,
			totals.deaths + totals.yeets,
			bumped.revision
		from totals
		cross join bumped
	`, cell.PlayerID, cell.SeasonID, cell.DungeonID).Scan(
		&statRow.PlayerID,
		&statRow.SeasonID,
		&statRow.DungeonID,
		&statRow.Deaths,
		&statRow.Yeets,
		&statRow.TotalMistakes,
		&statRow.Revision,
	)
	if err != nil {
		// No row: the derived totals are negative, so the revision was not bumped.
		if errors.Is(err, pgx.ErrNoRows) {
			return StatRow{}, ErrNegativeAggregate
		}
		return StatRow{}, fmt.Errorf("refresh aggregate cell: %w", err)
	}

	return statRow, nil
}

// commitError maps the deferred non-negative totals trigger (23514 at commit) to
// ErrNegativeAggregate; anything else is wrapped.
func commitError(operation string, err error) error {
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) && pgError.Code == "23514" {
		return ErrNegativeAggregate
	}
	return fmt.Errorf("commit %s transaction: %w", operation, err)
}

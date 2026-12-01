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
// view; public reads use it directly. player_dungeon_stats keeps a snapshot of the
// same totals plus the cell revision, rewritten by refreshAggregateCell inside every
// transaction that changes events or adjustments.

const (
	adjustmentReasonLegacyImport = "legacy_import"
	adjustmentReasonManual       = "manual"
)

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

// refreshAggregateCell recomputes the cell snapshot from player_dungeon_totals and
// increments its revision by exactly one. Negative derived totals are rejected from
// the view itself (ErrNegativeAggregate), not only by the snapshot CHECK.
func refreshAggregateCell(ctx context.Context, transaction pgx.Tx, cell aggregateCell) (StatRow, error) {
	var statRow StatRow
	err := transaction.QueryRow(ctx, `
		insert into player_dungeon_stats (player_id, season_id, dungeon_id, deaths, yeets, revision)
		select
			$1::uuid,
			$2::uuid,
			$3::uuid,
			coalesce(totals.deaths, 0),
			coalesce(totals.yeets, 0),
			1
		from (select 1) as anchor
		left join player_dungeon_totals totals
			on totals.player_id = $1::uuid
			and totals.season_id = $2::uuid
			and totals.dungeon_id = $3::uuid
		where coalesce(totals.deaths, 0) >= 0 and coalesce(totals.yeets, 0) >= 0
		on conflict (player_id, season_id, dungeon_id)
		do update set
			deaths = excluded.deaths,
			yeets = excluded.yeets,
			revision = player_dungeon_stats.revision + 1,
			updated_at = now()
		returning
			player_id::text,
			season_id::text,
			dungeon_id::text,
			deaths,
			yeets,
			deaths + yeets as total_mistakes,
			revision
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
		// No row: the derived totals (the view) are negative, so nothing was written.
		if errors.Is(err, pgx.ErrNoRows) {
			return StatRow{}, ErrNegativeAggregate
		}
		var pgError *pgconn.PgError
		if errors.As(err, &pgError) && pgError.Code == "23514" {
			return StatRow{}, ErrNegativeAggregate
		}
		return StatRow{}, fmt.Errorf("refresh aggregate cell: %w", err)
	}

	return statRow, nil
}

// legacyBaselineImportQuery converts pre-ledger player_dungeon_stats absolutes into
// immutable legacy_import rows. Only cells with no ledger rows and no events are
// imported, so it is idempotent and never double counts derived snapshots. The same
// statement shape runs in migration 005.
const legacyBaselineImportQuery = `
	insert into stat_adjustments (player_id, season_id, dungeon_id, category, reason, amount)
	select
		pds.player_id,
		pds.season_id,
		pds.dungeon_id,
		categories.category,
		'legacy_import',
		case when categories.category = 'death' then pds.deaths else pds.yeets end
	from player_dungeon_stats pds
	cross join (values ('death'), ('yeet')) as categories(category)
	where not exists (
		select 1 from stat_adjustments existing
		where existing.player_id = pds.player_id
			and existing.season_id = pds.season_id
			and existing.dungeon_id = pds.dungeon_id
	)
	and not exists (
		select 1 from death_events events
		where events.player_id = pds.player_id
			and events.season_id = pds.season_id
			and events.dungeon_id = pds.dungeon_id
	)
	on conflict (player_id, season_id, dungeon_id, category, reason) do nothing
`

// ImportLegacyBaseline runs the ADR 002 cutover import and returns inserted rows.
func (statsRepository StatsRepository) ImportLegacyBaseline(ctx context.Context) (int64, error) {
	if statsRepository.pool == nil {
		return 0, ErrDatabaseNotConfigured
	}

	commandTag, err := statsRepository.pool.Exec(ctx, legacyBaselineImportQuery)
	if err != nil {
		return 0, fmt.Errorf("import legacy baseline: %w", err)
	}

	return commandTag.RowsAffected(), nil
}

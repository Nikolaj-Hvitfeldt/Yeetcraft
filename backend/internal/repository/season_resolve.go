package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Season resolution for companion ingest (CONTRACT.md "Season and dungeon resolution").
//
// The server resolves a run's season from its canonical run-start instant against
// non-overlapping [starts_at, ends_at) bounds. seasons.is_current is never consulted.
// A companion seasonId hint must agree with the timestamp result, and the resolved
// (season, dungeon) pair must exist in season_dungeons. Dungeon membership only
// corroborates; it never establishes a season by itself. Anything missing,
// overlapping, or contradictory resolves to needs_review.

type seasonWindow struct {
	ID       string
	StartsAt time.Time
	EndsAt   time.Time
}

type seasonCatalog struct {
	windows    []seasonWindow
	membership map[string]struct{}
}

func membershipKey(seasonID string, dungeonID string) string {
	return seasonID + "|" + dungeonID
}

func newSeasonCatalog(windows []seasonWindow, seasonDungeons [][2]string) seasonCatalog {
	membership := make(map[string]struct{}, len(seasonDungeons))
	for _, pair := range seasonDungeons {
		membership[membershipKey(pair[0], pair[1])] = struct{}{}
	}
	return seasonCatalog{windows: windows, membership: membership}
}

// resolve returns the season for a run, or ok=false when the event needs review.
// startedAt must already be truncated to the database's microsecond precision.
func (catalog seasonCatalog) resolve(startedAt time.Time, dungeonID string, seasonHint *string) (string, bool) {
	matches := make([]string, 0, 1)
	for _, window := range catalog.windows {
		if !startedAt.Before(window.StartsAt) && startedAt.Before(window.EndsAt) {
			matches = append(matches, window.ID)
		}
	}

	// Zero matches: no bounded season covers the instant. More than one can only
	// happen if the exclusion constraint is missing; treat as contradictory.
	if len(matches) != 1 {
		return "", false
	}

	seasonID := matches[0]
	if seasonHint != nil && *seasonHint != seasonID {
		return "", false
	}

	if _, inPool := catalog.membership[membershipKey(seasonID, dungeonID)]; !inPool {
		return "", false
	}

	return seasonID, true
}

func loadSeasonCatalog(ctx context.Context, transaction pgx.Tx) (seasonCatalog, error) {
	rows, err := transaction.Query(ctx, `
		select id::text, starts_at, ends_at
		from seasons
		where starts_at is not null and ends_at is not null
		order by starts_at
	`)
	if err != nil {
		return seasonCatalog{}, fmt.Errorf("load season bounds: %w", err)
	}
	windows := make([]seasonWindow, 0)
	for rows.Next() {
		var window seasonWindow
		if err := rows.Scan(&window.ID, &window.StartsAt, &window.EndsAt); err != nil {
			rows.Close()
			return seasonCatalog{}, fmt.Errorf("scan season bounds: %w", err)
		}
		windows = append(windows, window)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return seasonCatalog{}, fmt.Errorf("iterate season bounds: %w", err)
	}

	rows, err = transaction.Query(ctx, `select season_id::text, dungeon_id::text from season_dungeons`)
	if err != nil {
		return seasonCatalog{}, fmt.Errorf("load season dungeons: %w", err)
	}
	pairs := make([][2]string, 0)
	for rows.Next() {
		var pair [2]string
		if err := rows.Scan(&pair[0], &pair[1]); err != nil {
			rows.Close()
			return seasonCatalog{}, fmt.Errorf("scan season dungeon: %w", err)
		}
		pairs = append(pairs, pair)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return seasonCatalog{}, fmt.Errorf("iterate season dungeons: %w", err)
	}

	return newSeasonCatalog(windows, pairs), nil
}

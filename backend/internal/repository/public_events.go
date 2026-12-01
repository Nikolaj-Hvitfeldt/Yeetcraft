package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Public event reads (Phase 7): recent deaths, run history, and Nemesis Boss.
// Unauthenticated, so every read follows the same rules:
//   - only canonical death_events (held companion uploads live in
//     companion_review_items and are never read here);
//   - category 'ignored' is never returned or counted;
//   - no character GUIDs, client event/run ids (they hash the GUID), realms,
//     regions, fingerprints, or correction audit. Only what the public roster
//     already shows (player and character names, class) plus random server
//     UUIDs and game ids (dungeon, journal encounter, spell, creature);
//   - an empty season id means the current season, like the other public reads;
//     an unknown season (or no current season) is ErrNotFound, also like them.
// Names for encounters, spells, and creatures come from the owner-maintained
// catalogs (migration 008); an id without a catalog row has a null name.

const (
	DefaultPublicEventLimit = 20
	MaxPublicEventLimit     = 50
)

// currentSeasonFilter resolves $1 (nullable season id) to the current season.
const currentSeasonFilter = `coalesce($1::uuid, (select id from seasons where is_current))`

type PublicEventsRepository struct {
	pool *pgxpool.Pool
}

func NewPublicEventsRepository(pool *pgxpool.Pool) PublicEventsRepository {
	return PublicEventsRepository{pool: pool}
}

// PublicEventFilter narrows the public feeds. Empty strings mean "any" (season:
// current). RunID only applies to ListPublicDeaths.
type PublicEventFilter struct {
	SeasonID  string
	PlayerID  string
	DungeonID string
	RunID     string
	Limit     int
	Before    *EventCursor
}

type PublicRunRef struct {
	ID            string `json:"id"`
	KeystoneLevel int    `json:"keystoneLevel"`
}

// PublicEncounter is a boss encounter: the journal encounter id and its catalog
// name (null when the catalog has no row for this dungeon and id).
type PublicEncounter struct {
	ID   int     `json:"id"`
	Name *string `json:"name"`
}

// PublicCause is the rank-1 cause without damage numbers or confidence.
type PublicCause struct {
	SourceType        string  `json:"sourceType"`
	SpellID           *int    `json:"spellId"`
	SpellName         *string `json:"spellName"`
	CreatureID        *int    `json:"creatureId"`
	CreatureName      *string `json:"creatureName"`
	EnvironmentalType *string `json:"environmentalType"`
}

// PublicDeath is one accepted death or yeet for the public feed.
type PublicDeath struct {
	ID        string           `json:"id"`
	Category  string           `json:"category"`
	DiedAt    time.Time        `json:"diedAt"`
	Player    EventPlayer      `json:"player"`
	Character EventCharacter   `json:"character"`
	Dungeon   EventDungeon     `json:"dungeon"`
	Run       PublicRunRef     `json:"run"`
	Encounter *PublicEncounter `json:"encounter"`
	Cause     *PublicCause     `json:"cause"`
}

type PublicDeathPage struct {
	Deaths     []PublicDeath `json:"deaths"`
	NextCursor *string       `json:"nextCursor"`
}

type PublicRunPlayer struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Deaths      int    `json:"deaths"`
	Yeets       int    `json:"yeets"`
}

// PublicRun is one Mythic+ run known from at least one visible death. Counts
// cover every player in the run, also when the list is filtered by player.
type PublicRun struct {
	ID            string            `json:"id"`
	StartedAt     time.Time         `json:"startedAt"`
	KeystoneLevel int               `json:"keystoneLevel"`
	Dungeon       EventDungeon      `json:"dungeon"`
	Deaths        int               `json:"deaths"`
	Yeets         int               `json:"yeets"`
	Players       []PublicRunPlayer `json:"players"`
}

type PublicRunPage struct {
	Runs       []PublicRun `json:"runs"`
	NextCursor *string     `json:"nextCursor"`
}

type NemesisBossEncounter struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// NemesisBoss is the catalogued boss encounter during which the player (all
// characters) has the most accepted mistakes in the season.
type NemesisBoss struct {
	Encounter     NemesisBossEncounter `json:"encounter"`
	Dungeon       EventDungeon         `json:"dungeon"`
	Deaths        int                  `json:"deaths"`
	Yeets         int                  `json:"yeets"`
	TotalMistakes int                  `json:"totalMistakes"`
	// BossMistakes is every accepted mistake of the player during any boss
	// encounter this season (catalogued or not); SharePercent =
	// TotalMistakes / BossMistakes, rounded.
	BossMistakes int       `json:"bossMistakes"`
	SharePercent int       `json:"sharePercent"`
	LastDiedAt   time.Time `json:"lastDiedAt"`
}

type NemesisBossResult struct {
	NemesisBoss *NemesisBoss `json:"nemesisBoss"`
}

func clampPublicLimit(limit int) int {
	if limit <= 0 {
		return DefaultPublicEventLimit
	}
	if limit > MaxPublicEventLimit {
		return MaxPublicEventLimit
	}
	return limit
}

// requireSeason returns ErrNotFound when the season (empty: the current one)
// does not exist. Only called for an empty page, so a normal read costs no
// extra round trip.
func (publicRepository PublicEventsRepository) requireSeason(ctx context.Context, seasonID string) error {
	var exists bool
	if err := publicRepository.pool.QueryRow(ctx,
		`select exists (select 1 from seasons where id = `+currentSeasonFilter+`)`,
		optionalText(seasonID),
	).Scan(&exists); err != nil {
		return fmt.Errorf("check season: %w", err)
	}
	if !exists {
		return ErrNotFound
	}
	return nil
}

func cursorArgs(cursor *EventCursor) (*time.Time, *string) {
	if cursor == nil {
		return nil, nil
	}
	at := cursor.DiedAt
	id := cursor.ID
	return &at, &id
}

// ListPublicDeaths returns visible deaths newest first with a keyset cursor.
func (publicRepository PublicEventsRepository) ListPublicDeaths(ctx context.Context, filter PublicEventFilter) (PublicDeathPage, error) {
	if publicRepository.pool == nil {
		return PublicDeathPage{}, ErrDatabaseNotConfigured
	}
	limit := clampPublicLimit(filter.Limit)
	beforeAt, beforeID := cursorArgs(filter.Before)

	rows, err := publicRepository.pool.Query(ctx, `
		select
			events.id::text, events.category, events.died_at,
			players.id::text, players.display_name,
			characters.id::text, characters.name, characters.class_key,
			dungeons.id::text, dungeons.name, dungeons.short_name,
			runs.id::text, runs.keystone_level,
			events.encounter_id, encounters.name,
			causes.source_type, causes.spell_id, spell_names.name,
			causes.creature_id, creature_names.name, causes.environmental_type
		from death_events events
		join players on players.id = events.player_id
		join characters on characters.id = events.character_id
		join dungeons on dungeons.id = events.dungeon_id
		join companion_runs runs on runs.id = events.run_id
		left join encounters
			on encounters.dungeon_id = events.dungeon_id
			and encounters.journal_encounter_id = events.encounter_id
		left join death_event_causes causes on causes.death_event_id = events.id and causes.rank = 1
		left join spell_names on spell_names.spell_id = causes.spell_id
		left join creature_names on creature_names.creature_id = causes.creature_id
		where events.season_id = `+currentSeasonFilter+`
			and events.category <> 'ignored'
			and ($2::uuid is null or events.player_id = $2::uuid)
			and ($3::uuid is null or events.dungeon_id = $3::uuid)
			and ($4::uuid is null or events.run_id = $4::uuid)
			and ($5::timestamptz is null or (events.died_at, events.id) < ($5::timestamptz, $6::uuid))
		order by events.died_at desc, events.id desc
		limit $7
	`,
		optionalText(filter.SeasonID),
		optionalText(filter.PlayerID),
		optionalText(filter.DungeonID),
		optionalText(filter.RunID),
		beforeAt,
		beforeID,
		limit+1,
	)
	if err != nil {
		return PublicDeathPage{}, fmt.Errorf("list public deaths: %w", err)
	}
	defer rows.Close()

	deaths := make([]PublicDeath, 0, limit)
	for rows.Next() {
		var death PublicDeath
		var encounterID *int
		var encounterName *string
		var causeSource *string
		var cause PublicCause
		if err := rows.Scan(
			&death.ID, &death.Category, &death.DiedAt,
			&death.Player.ID, &death.Player.DisplayName,
			&death.Character.ID, &death.Character.Name, &death.Character.ClassKey,
			&death.Dungeon.ID, &death.Dungeon.Name, &death.Dungeon.ShortName,
			&death.Run.ID, &death.Run.KeystoneLevel,
			&encounterID, &encounterName,
			&causeSource, &cause.SpellID, &cause.SpellName,
			&cause.CreatureID, &cause.CreatureName, &cause.EnvironmentalType,
		); err != nil {
			return PublicDeathPage{}, fmt.Errorf("scan public death: %w", err)
		}
		death.DiedAt = death.DiedAt.UTC()
		if encounterID != nil {
			death.Encounter = &PublicEncounter{ID: *encounterID, Name: encounterName}
		}
		if causeSource != nil {
			cause.SourceType = *causeSource
			death.Cause = &cause
		}
		deaths = append(deaths, death)
	}
	if err := rows.Err(); err != nil {
		return PublicDeathPage{}, fmt.Errorf("iterate public deaths: %w", err)
	}

	if len(deaths) == 0 {
		if err := publicRepository.requireSeason(ctx, filter.SeasonID); err != nil {
			return PublicDeathPage{}, err
		}
	}

	page := PublicDeathPage{Deaths: deaths}
	if len(deaths) > limit {
		page.Deaths = deaths[:limit]
		last := page.Deaths[limit-1]
		next := EncodeEventCursor(EventCursor{DiedAt: last.DiedAt, ID: last.ID})
		page.NextCursor = &next
	}
	return page, nil
}

// ListPublicRuns returns runs with at least one visible death (matching the
// player/dungeon filter), newest run start first, with per-player counts.
// Runs are only known from uploaded deaths: a run without deaths, or whose
// deaths are all ignored, is not listed.
func (publicRepository PublicEventsRepository) ListPublicRuns(ctx context.Context, filter PublicEventFilter) (PublicRunPage, error) {
	if publicRepository.pool == nil {
		return PublicRunPage{}, ErrDatabaseNotConfigured
	}
	limit := clampPublicLimit(filter.Limit)
	beforeAt, beforeID := cursorArgs(filter.Before)

	rows, err := publicRepository.pool.Query(ctx, `
		with visible as (
			select events.run_id, events.player_id, events.dungeon_id, events.category
			from death_events events
			where events.season_id = `+currentSeasonFilter+`
				and events.category <> 'ignored'
		),
		page as (
			select runs.id, runs.challenge_mode_started_at, runs.keystone_level
			from companion_runs runs
			where runs.id in (
				select visible.run_id from visible
				where ($2::uuid is null or visible.player_id = $2::uuid)
					and ($3::uuid is null or visible.dungeon_id = $3::uuid)
			)
				and ($4::timestamptz is null or (runs.challenge_mode_started_at, runs.id) < ($4::timestamptz, $5::uuid))
			order by runs.challenge_mode_started_at desc, runs.id desc
			limit $6
		),
		per_player as (
			select visible.run_id, visible.player_id,
				count(*) filter (where visible.category = 'death')::int as deaths,
				count(*) filter (where visible.category = 'yeet')::int as yeets
			from visible
			where visible.run_id in (select page.id from page)
			group by visible.run_id, visible.player_id
		)
		select
			page.id::text, page.challenge_mode_started_at, page.keystone_level,
			dungeons.id::text, dungeons.name, dungeons.short_name,
			json_agg(
				json_build_object(
					'id', players.id::text, 'displayName', players.display_name,
					'deaths', per_player.deaths, 'yeets', per_player.yeets
				)
				order by players.display_name
			)::text
		from page
		join per_player on per_player.run_id = page.id
		join players on players.id = per_player.player_id
		join lateral (
			select death_events.dungeon_id from death_events
			where death_events.run_id = page.id
			limit 1
		) run_dungeon on true
		join dungeons on dungeons.id = run_dungeon.dungeon_id
		group by page.id, page.challenge_mode_started_at, page.keystone_level,
			dungeons.id, dungeons.name, dungeons.short_name
		order by page.challenge_mode_started_at desc, page.id desc
	`,
		optionalText(filter.SeasonID),
		optionalText(filter.PlayerID),
		optionalText(filter.DungeonID),
		beforeAt,
		beforeID,
		limit+1,
	)
	if err != nil {
		return PublicRunPage{}, fmt.Errorf("list public runs: %w", err)
	}
	defer rows.Close()

	runs := make([]PublicRun, 0, limit)
	for rows.Next() {
		var run PublicRun
		var playersJSON string
		if err := rows.Scan(
			&run.ID, &run.StartedAt, &run.KeystoneLevel,
			&run.Dungeon.ID, &run.Dungeon.Name, &run.Dungeon.ShortName,
			&playersJSON,
		); err != nil {
			return PublicRunPage{}, fmt.Errorf("scan public run: %w", err)
		}
		if err := json.Unmarshal([]byte(playersJSON), &run.Players); err != nil {
			return PublicRunPage{}, fmt.Errorf("decode public run players: %w", err)
		}
		run.StartedAt = run.StartedAt.UTC()
		for _, player := range run.Players {
			run.Deaths += player.Deaths
			run.Yeets += player.Yeets
		}
		runs = append(runs, run)
	}
	if err := rows.Err(); err != nil {
		return PublicRunPage{}, fmt.Errorf("iterate public runs: %w", err)
	}

	if len(runs) == 0 {
		if err := publicRepository.requireSeason(ctx, filter.SeasonID); err != nil {
			return PublicRunPage{}, err
		}
	}

	page := PublicRunPage{Runs: runs}
	if len(runs) > limit {
		page.Runs = runs[:limit]
		last := page.Runs[limit-1]
		next := EncodeEventCursor(EventCursor{DiedAt: last.StartedAt, ID: last.ID})
		page.NextCursor = &next
	}
	return page, nil
}

// GetNemesisBoss returns the player's Nemesis Boss for the season, or a nil
// NemesisBoss when there is no encounter-backed answer. ErrNotFound when the
// player or the season (empty: the current one) does not exist.
//
// Rules (docs/CHARACTERS_AND_BOSS_NEMESIS.md): all of the player's characters;
// accepted events only (death and yeet, never ignored, never held uploads);
// trash (no encounter) never counts; the boss is the encounter active at death,
// not the killing source. Every boss encounter is ranked, catalogued or not:
// most mistakes, then the most recent death there, then dungeon name, encounter
// order, and journal encounter id. Only a catalogued winner (an encounters row
// for that dungeon and id) is returned: when an uncatalogued encounter ranks
// first, the result is nil, so a partly filled catalog never names the wrong
// boss. BossMistakes counts every boss encounter, catalogued or not.
func (publicRepository PublicEventsRepository) GetNemesisBoss(ctx context.Context, playerID string, seasonID string) (NemesisBossResult, error) {
	if publicRepository.pool == nil {
		return NemesisBossResult{}, ErrDatabaseNotConfigured
	}

	var playerFound string
	var seasonFound bool
	var encounterID *int
	var encounterName, dungeonID, dungeonName, dungeonShortName *string
	var deaths, yeets, total, bossTotal *int
	var lastDiedAt *time.Time
	err := publicRepository.pool.QueryRow(ctx, `
		select
			players.id::text,
			exists (select 1 from seasons where id = coalesce($2::uuid, (select id from seasons where is_current))),
			nemesis.encounter_id, nemesis.encounter_name,
			nemesis.dungeon_id, nemesis.dungeon_name, nemesis.dungeon_short_name,
			nemesis.deaths, nemesis.yeets, nemesis.total, nemesis.boss_total, nemesis.last_died_at
		from players
		left join lateral (
			select
				events.encounter_id,
				encounters.name as encounter_name,
				dungeons.id::text as dungeon_id,
				dungeons.name as dungeon_name,
				dungeons.short_name as dungeon_short_name,
				count(*) filter (where events.category = 'death')::int as deaths,
				count(*) filter (where events.category = 'yeet')::int as yeets,
				count(*)::int as total,
				(sum(count(*)) over ())::int as boss_total,
				max(events.died_at) as last_died_at
			from death_events events
			join dungeons on dungeons.id = events.dungeon_id
			left join encounters
				on encounters.dungeon_id = events.dungeon_id
				and encounters.journal_encounter_id = events.encounter_id
			where events.player_id = players.id
				and events.season_id = coalesce($2::uuid, (select id from seasons where is_current))
				and events.category <> 'ignored'
				and events.encounter_id is not null
			group by events.dungeon_id, events.encounter_id, encounters.name,
				encounters.display_order, dungeons.id, dungeons.name, dungeons.short_name
			order by total desc, last_died_at desc, dungeons.name,
				encounters.display_order nulls last, events.encounter_id
			limit 1
		) nemesis on true
		where players.id = $1::uuid
	`, playerID, optionalText(seasonID)).Scan(
		&playerFound, &seasonFound,
		&encounterID, &encounterName,
		&dungeonID, &dungeonName, &dungeonShortName,
		&deaths, &yeets, &total, &bossTotal, &lastDiedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return NemesisBossResult{}, ErrNotFound
		}
		return NemesisBossResult{}, fmt.Errorf("get nemesis boss: %w", err)
	}
	if !seasonFound {
		return NemesisBossResult{}, ErrNotFound
	}
	// encounterName is nil when the top-ranked encounter is not in the catalog.
	if encounterID == nil || encounterName == nil || dungeonID == nil || dungeonName == nil ||
		deaths == nil || yeets == nil || total == nil || bossTotal == nil || lastDiedAt == nil || *bossTotal == 0 {
		return NemesisBossResult{}, nil
	}

	return NemesisBossResult{NemesisBoss: &NemesisBoss{
		Encounter:     NemesisBossEncounter{ID: *encounterID, Name: *encounterName},
		Dungeon:       EventDungeon{ID: *dungeonID, Name: *dungeonName, ShortName: dungeonShortName},
		Deaths:        *deaths,
		Yeets:         *yeets,
		TotalMistakes: *total,
		BossMistakes:  *bossTotal,
		SharePercent:  roundedPercent(*total, *bossTotal),
		LastDiedAt:    lastDiedAt.UTC(),
	}}, nil
}

func roundedPercent(part int, whole int) int {
	if whole <= 0 {
		return 0
	}
	return (part*100 + whole/2) / whole
}

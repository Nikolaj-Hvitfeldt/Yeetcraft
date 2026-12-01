package repository

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"yeetcraft/backend/internal/companion"
)

// Website review reads (Phase 5): recent canonical death events with the event
// revision needed for corrections, and the companion quarantine
// (companion_review_items). Editor-only: the handlers sit behind API_KEY.

const (
	ReviewStatusOpen     = "open"
	ReviewStatusResolved = "resolved"
	ReviewStatusAll      = "all"

	DefaultDeathEventLimit = 50
	MaxDeathEventLimit     = 200
	DefaultReviewItemLimit = 100
	MaxReviewItemLimit     = 500
)

var ErrInvalidCursor = errors.New("invalid event cursor")

type ReviewRepository struct {
	pool *pgxpool.Pool
}

func NewReviewRepository(pool *pgxpool.Pool) ReviewRepository {
	return ReviewRepository{pool: pool}
}

// EventCursor is the keyset position (died_at desc, id desc) of the last event on
// a page.
type EventCursor struct {
	DiedAt time.Time
	ID     string
}

var cursorIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// EncodeEventCursor returns an opaque URL-safe cursor.
func EncodeEventCursor(cursor EventCursor) string {
	raw := cursor.DiedAt.UTC().Format(time.RFC3339Nano) + "|" + cursor.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeEventCursor parses a cursor produced by EncodeEventCursor.
func DecodeEventCursor(encoded string) (EventCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return EventCursor{}, ErrInvalidCursor
	}
	instant, id, found := strings.Cut(string(raw), "|")
	if !found || !cursorIDPattern.MatchString(id) {
		return EventCursor{}, ErrInvalidCursor
	}
	diedAt, err := time.Parse(time.RFC3339Nano, instant)
	if err != nil {
		return EventCursor{}, ErrInvalidCursor
	}
	return EventCursor{DiedAt: diedAt.UTC(), ID: id}, nil
}

// DeathEventFilter narrows ListDeathEvents. Empty strings mean "any".
type DeathEventFilter struct {
	SeasonID  string
	PlayerID  string
	DungeonID string
	Category  string
	Limit     int
	Before    *EventCursor
}

type EventPlayer struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

type EventCharacter struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	ClassKey *string `json:"classKey"`
}

type EventSeason struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type EventDungeon struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	ShortName *string `json:"shortName"`
}

type EventRun struct {
	ID             string    `json:"id"`
	KeystoneLevel  int       `json:"keystoneLevel"`
	StartedAt      time.Time `json:"startedAt"`
	ChallengeMapID int       `json:"challengeMapId"`
}

// EventCause is the rank-1 cause record. IDs only; the website resolves names.
type EventCause struct {
	SourceType        string  `json:"sourceType"`
	SpellID           *int    `json:"spellId"`
	CreatureID        *int    `json:"creatureId"`
	EnvironmentalType *string `json:"environmentalType"`
	Amount            int64   `json:"amount"`
	Overkill          int64   `json:"overkill"`
	Confidence        string  `json:"confidence"`
}

type EventCorrectionSummary struct {
	Actor        string    `json:"actor"`
	FromCategory string    `json:"fromCategory"`
	ToCategory   string    `json:"toCategory"`
	AppliedAt    time.Time `json:"appliedAt"`
}

// DeathEventView is one canonical event for the review UI. It never includes the
// character GUID.
type DeathEventView struct {
	ServerEventID  string                  `json:"serverEventId"`
	Category       string                  `json:"category"`
	Revision       int                     `json:"revision"`
	DeathInstant   string                  `json:"deathInstant"`
	DiedAt         time.Time               `json:"diedAt"`
	Ordinal        int64                   `json:"ordinal"`
	EncounterID    *int                    `json:"encounterId"`
	Player         EventPlayer             `json:"player"`
	Character      EventCharacter          `json:"character"`
	Season         EventSeason             `json:"season"`
	Dungeon        EventDungeon            `json:"dungeon"`
	Run            EventRun                `json:"run"`
	PrimaryCause   *EventCause             `json:"primaryCause"`
	LastCorrection *EventCorrectionSummary `json:"lastCorrection"`
}

type DeathEventPage struct {
	Events     []DeathEventView `json:"events"`
	NextCursor *string          `json:"nextCursor"`
}

const deathEventSelect = `
	select
		events.id::text, events.category, events.revision, events.death_instant, events.died_at,
		events.ordinal, events.encounter_id,
		players.id::text, players.display_name,
		characters.id::text, characters.name, characters.class_key,
		seasons.id::text, seasons.name,
		dungeons.id::text, dungeons.name, dungeons.short_name,
		runs.id::text, runs.keystone_level, runs.challenge_mode_started_at, runs.challenge_map_id,
		causes.source_type, causes.spell_id, causes.creature_id, causes.environmental_type,
		causes.amount, causes.overkill, causes.confidence,
		corrections.actor, corrections.from_category, corrections.to_category, corrections.applied_at
	from death_events events
	join players on players.id = events.player_id
	join characters on characters.id = events.character_id
	join seasons on seasons.id = events.season_id
	join dungeons on dungeons.id = events.dungeon_id
	join companion_runs runs on runs.id = events.run_id
	left join death_event_causes causes on causes.death_event_id = events.id and causes.rank = 1
	left join lateral (
		select actor, from_category, to_category, applied_at
		from death_event_corrections
		where death_event_corrections.death_event_id = events.id
		order by event_revision_after desc
		limit 1
	) corrections on true
`

func scanDeathEvent(row pgx.Row) (DeathEventView, error) {
	var view DeathEventView
	var causeSource, causeConfidence *string
	var causeAmount, causeOverkill *int64
	var cause EventCause
	var correctionActor, correctionFrom, correctionTo *string
	var correctionAppliedAt *time.Time
	if err := row.Scan(
		&view.ServerEventID, &view.Category, &view.Revision, &view.DeathInstant, &view.DiedAt,
		&view.Ordinal, &view.EncounterID,
		&view.Player.ID, &view.Player.DisplayName,
		&view.Character.ID, &view.Character.Name, &view.Character.ClassKey,
		&view.Season.ID, &view.Season.Name,
		&view.Dungeon.ID, &view.Dungeon.Name, &view.Dungeon.ShortName,
		&view.Run.ID, &view.Run.KeystoneLevel, &view.Run.StartedAt, &view.Run.ChallengeMapID,
		&causeSource, &cause.SpellID, &cause.CreatureID, &cause.EnvironmentalType,
		&causeAmount, &causeOverkill, &causeConfidence,
		&correctionActor, &correctionFrom, &correctionTo, &correctionAppliedAt,
	); err != nil {
		return DeathEventView{}, err
	}
	view.DiedAt = view.DiedAt.UTC()
	view.Run.StartedAt = view.Run.StartedAt.UTC()
	if causeSource != nil {
		cause.SourceType = *causeSource
		cause.Amount = derefInt64(causeAmount)
		cause.Overkill = derefInt64(causeOverkill)
		if causeConfidence != nil {
			cause.Confidence = *causeConfidence
		}
		view.PrimaryCause = &cause
	}
	if correctionActor != nil && correctionFrom != nil && correctionTo != nil && correctionAppliedAt != nil {
		view.LastCorrection = &EventCorrectionSummary{
			Actor:        *correctionActor,
			FromCategory: *correctionFrom,
			ToCategory:   *correctionTo,
			AppliedAt:    correctionAppliedAt.UTC(),
		}
	}
	return view, nil
}

func derefInt64(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func optionalText(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// ListDeathEvents returns canonical events newest first (died_at, then id), with a
// keyset cursor for the next page.
func (reviewRepository ReviewRepository) ListDeathEvents(ctx context.Context, filter DeathEventFilter) (DeathEventPage, error) {
	if reviewRepository.pool == nil {
		return DeathEventPage{}, ErrDatabaseNotConfigured
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultDeathEventLimit
	}
	if limit > MaxDeathEventLimit {
		limit = MaxDeathEventLimit
	}

	var beforeAt *time.Time
	var beforeID *string
	if filter.Before != nil {
		diedAt := filter.Before.DiedAt
		id := filter.Before.ID
		beforeAt = &diedAt
		beforeID = &id
	}

	rows, err := reviewRepository.pool.Query(ctx, deathEventSelect+`
		where ($1::uuid is null or events.season_id = $1::uuid)
			and ($2::uuid is null or events.player_id = $2::uuid)
			and ($3::uuid is null or events.dungeon_id = $3::uuid)
			and ($4::text is null or events.category = $4::text)
			and ($5::timestamptz is null or (events.died_at, events.id) < ($5::timestamptz, $6::uuid))
		order by events.died_at desc, events.id desc
		limit $7
	`,
		optionalText(filter.SeasonID),
		optionalText(filter.PlayerID),
		optionalText(filter.DungeonID),
		optionalText(filter.Category),
		beforeAt,
		beforeID,
		limit+1,
	)
	if err != nil {
		return DeathEventPage{}, fmt.Errorf("list death events: %w", err)
	}
	defer rows.Close()

	events := make([]DeathEventView, 0, limit)
	for rows.Next() {
		view, err := scanDeathEvent(rows)
		if err != nil {
			return DeathEventPage{}, fmt.Errorf("scan death event: %w", err)
		}
		events = append(events, view)
	}
	if err := rows.Err(); err != nil {
		return DeathEventPage{}, fmt.Errorf("iterate death events: %w", err)
	}

	page := DeathEventPage{Events: events}
	if len(events) > limit {
		page.Events = events[:limit]
		last := page.Events[limit-1]
		next := EncodeEventCursor(EventCursor{DiedAt: last.DiedAt, ID: last.ServerEventID})
		page.NextCursor = &next
	}

	return page, nil
}

// GetDeathEvent returns one canonical event with its current revision.
func (reviewRepository ReviewRepository) GetDeathEvent(ctx context.Context, eventID string) (DeathEventView, error) {
	if reviewRepository.pool == nil {
		return DeathEventView{}, ErrDatabaseNotConfigured
	}
	view, err := scanDeathEvent(reviewRepository.pool.QueryRow(ctx, deathEventSelect+`
		where events.id = $1::uuid
	`, eventID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return DeathEventView{}, ErrNotFound
		}
		return DeathEventView{}, fmt.Errorf("get death event: %w", err)
	}
	return view, nil
}

// ReviewItemFilter narrows ListReviewItems. Status is open (default), resolved,
// or all.
type ReviewItemFilter struct {
	Status string
	Limit  int
}

type ReviewCharacterMatch struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	PlayerID          string `json:"playerId"`
	PlayerDisplayName string `json:"playerDisplayName"`
}

type ReviewItemRun struct {
	ChallengeMapID int       `json:"challengeMapId"`
	KeystoneLevel  int       `json:"keystoneLevel"`
	StartedAt      time.Time `json:"startedAt"`
}

// ReviewItemView is one quarantined event. characterGuid is exposed here only
// because the route is editor-only: it is the evidence the editor attaches.
type ReviewItemView struct {
	ID              string                `json:"id"`
	ReasonCode      string                `json:"reasonCode"`
	Status          string                `json:"status"`
	CharacterGUID   string                `json:"characterGuid"`
	DeathInstant    string                `json:"deathInstant"`
	Ordinal         int64                 `json:"ordinal"`
	EncounterID     *int                  `json:"encounterId"`
	Run             ReviewItemRun         `json:"run"`
	SeasonHint      *EventSeason          `json:"seasonHint"`
	Dungeon         *EventDungeon         `json:"dungeon"`
	Character       *ReviewCharacterMatch `json:"character"`
	PrimaryCause    *EventCause           `json:"primaryCause"`
	FirstSeenAt     time.Time             `json:"firstSeenAt"`
	LastSeenAt      time.Time             `json:"lastSeenAt"`
	ResolvedEventID *string               `json:"resolvedEventId"`
}

type AssignableCharacter struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	ClassKey          *string `json:"classKey"`
	PlayerID          string  `json:"playerId"`
	PlayerDisplayName string  `json:"playerDisplayName"`
}

type AssignableDungeon struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	ShortName *string `json:"shortName"`
}

// ReviewQueue is the quarantine plus what an editor may attach to resolve it:
// characters without a GUID and dungeons without a challenge map id.
type ReviewQueue struct {
	Items []ReviewItemView `json:"items"`
	// Total is how many items match the status filter; Items holds at most
	// limit of them, so Total > len(Items) means some are not listed.
	Total                int                   `json:"total"`
	OpenCounts           map[string]int        `json:"openCounts"`
	AssignableCharacters []AssignableCharacter `json:"assignableCharacters"`
	AssignableDungeons   []AssignableDungeon   `json:"assignableDungeons"`
}

func IsValidReviewStatus(status string) bool {
	switch status {
	case ReviewStatusOpen, ReviewStatusResolved, ReviewStatusAll:
		return true
	default:
		return false
	}
}

// ListReviewItems returns quarantined items, most recently uploaded first.
// firstSeenAt / lastSeenAt are the receive times of the first and the last
// companion batch that delivered the event, so a website re-check (which never
// changes last_batch_id) does not look like a new upload. All four reads go to
// the database in one round trip.
func (reviewRepository ReviewRepository) ListReviewItems(ctx context.Context, filter ReviewItemFilter) (ReviewQueue, error) {
	if reviewRepository.pool == nil {
		return ReviewQueue{}, ErrDatabaseNotConfigured
	}
	status := filter.Status
	if status == "" {
		status = ReviewStatusOpen
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultReviewItemLimit
	}
	if limit > MaxReviewItemLimit {
		limit = MaxReviewItemLimit
	}

	batch := &pgx.Batch{}
	batch.Queue(`
		select
			items.id::text, items.reason_code, items.status, items.character_guid, items.event_payload::text,
			first_batch.received_at, last_batch.received_at, items.resolved_death_event_id::text,
			runs.challenge_map_id, runs.keystone_level, runs.challenge_mode_started_at,
			dungeons.id::text, dungeons.name, dungeons.short_name,
			characters.id::text, characters.name, players.id::text, players.display_name,
			hint.name
		from companion_review_items items
		join companion_runs runs on runs.id = items.run_id
		join companion_ingest_batches first_batch on first_batch.batch_id = items.first_batch_id
		join companion_ingest_batches last_batch on last_batch.batch_id = items.last_batch_id
		left join dungeons on dungeons.challenge_map_id = runs.challenge_map_id
		left join characters on characters.guid = items.character_guid
		left join players on players.id = characters.player_id
		left join seasons hint on hint.id::text = items.event_payload->'run'->>'seasonId'
		where ($1 = 'all' or items.status = $1)
		order by last_batch.received_at desc, items.id
		limit $2
	`, status, limit)
	batch.Queue(`
		select status, reason_code, count(*)::int
		from companion_review_items
		group by status, reason_code
	`)
	batch.Queue(`
		select characters.id::text, characters.name, characters.class_key, players.id::text, players.display_name
		from characters
		join players on players.id = characters.player_id
		where characters.guid is null
		order by players.display_name, characters.display_order, characters.name
	`)
	batch.Queue(`
		select id::text, name, short_name
		from dungeons
		where challenge_map_id is null
		order by name
	`)

	results := reviewRepository.pool.SendBatch(ctx, batch)
	defer results.Close()

	items, err := scanReviewItems(results)
	if err != nil {
		return ReviewQueue{}, err
	}
	openCounts, total, err := scanReviewCounts(results, status)
	if err != nil {
		return ReviewQueue{}, err
	}
	characters, err := scanAssignableCharacters(results)
	if err != nil {
		return ReviewQueue{}, err
	}
	dungeons, err := scanAssignableDungeons(results)
	if err != nil {
		return ReviewQueue{}, err
	}
	if err := results.Close(); err != nil {
		return ReviewQueue{}, fmt.Errorf("close review queue batch: %w", err)
	}

	return ReviewQueue{
		Items:                items,
		Total:                total,
		OpenCounts:           openCounts,
		AssignableCharacters: characters,
		AssignableDungeons:   dungeons,
	}, nil
}

func scanReviewItems(results pgx.BatchResults) ([]ReviewItemView, error) {
	rows, err := results.Query()
	if err != nil {
		return nil, fmt.Errorf("list review items: %w", err)
	}
	defer rows.Close()

	items := make([]ReviewItemView, 0)
	for rows.Next() {
		var item ReviewItemView
		var payload string
		var dungeonID, dungeonName, dungeonShortName *string
		var characterID, characterName, playerID, playerName, hintName *string
		if err := rows.Scan(
			&item.ID, &item.ReasonCode, &item.Status, &item.CharacterGUID, &payload,
			&item.FirstSeenAt, &item.LastSeenAt, &item.ResolvedEventID,
			&item.Run.ChallengeMapID, &item.Run.KeystoneLevel, &item.Run.StartedAt,
			&dungeonID, &dungeonName, &dungeonShortName,
			&characterID, &characterName, &playerID, &playerName,
			&hintName,
		); err != nil {
			return nil, fmt.Errorf("scan review item: %w", err)
		}
		var event companion.Event
		if err := json.Unmarshal([]byte(payload), &event); err != nil {
			return nil, fmt.Errorf("decode review payload %s: %w", item.ID, err)
		}
		item.DeathInstant = event.DeathInstant
		item.Ordinal = event.Ordinal
		if event.Encounter != nil {
			encounterID := event.Encounter.EncounterID
			item.EncounterID = &encounterID
		}
		item.PrimaryCause = primaryCauseFromWire(event.Causes)
		if event.Run.SeasonID != nil {
			// A hint naming no known season keeps its id and an empty name.
			item.SeasonHint = &EventSeason{ID: *event.Run.SeasonID}
			if hintName != nil {
				item.SeasonHint.Name = *hintName
			}
		}
		item.FirstSeenAt = item.FirstSeenAt.UTC()
		item.LastSeenAt = item.LastSeenAt.UTC()
		item.Run.StartedAt = item.Run.StartedAt.UTC()
		if dungeonID != nil && dungeonName != nil {
			item.Dungeon = &EventDungeon{ID: *dungeonID, Name: *dungeonName, ShortName: dungeonShortName}
		}
		if characterID != nil && characterName != nil && playerID != nil && playerName != nil {
			item.Character = &ReviewCharacterMatch{ID: *characterID, Name: *characterName, PlayerID: *playerID, PlayerDisplayName: *playerName}
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate review items: %w", err)
	}
	return items, nil
}

func primaryCauseFromWire(causes []companion.Cause) *EventCause {
	for _, cause := range causes {
		if cause.Rank == 1 {
			return &EventCause{
				SourceType:        cause.SourceType,
				SpellID:           cause.SpellID,
				CreatureID:        cause.CreatureID,
				EnvironmentalType: cause.EnvironmentalType,
				Amount:            cause.Amount,
				Overkill:          cause.Overkill,
				Confidence:        cause.Confidence,
			}
		}
	}
	return nil
}

// scanReviewCounts returns open counts per reason (every reason present, zero
// when none) and the number of items matching the status filter.
func scanReviewCounts(results pgx.BatchResults, status string) (map[string]int, int, error) {
	openCounts := map[string]int{
		ReviewUnknownCharacter:     0,
		ReviewUnmappedChallengeMap: 0,
		ReviewSeasonNeedsReview:    0,
	}
	rows, err := results.Query()
	if err != nil {
		return nil, 0, fmt.Errorf("count review items: %w", err)
	}
	defer rows.Close()

	total := 0
	for rows.Next() {
		var itemStatus, reason string
		var count int
		if err := rows.Scan(&itemStatus, &reason, &count); err != nil {
			return nil, 0, fmt.Errorf("scan review count: %w", err)
		}
		if itemStatus == ReviewStatusOpen {
			openCounts[reason] += count
		}
		if status == ReviewStatusAll || status == itemStatus {
			total += count
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate review counts: %w", err)
	}
	return openCounts, total, nil
}

func scanAssignableCharacters(results pgx.BatchResults) ([]AssignableCharacter, error) {
	rows, err := results.Query()
	if err != nil {
		return nil, fmt.Errorf("list assignable characters: %w", err)
	}
	defer rows.Close()
	characters := make([]AssignableCharacter, 0)
	for rows.Next() {
		var character AssignableCharacter
		if err := rows.Scan(&character.ID, &character.Name, &character.ClassKey, &character.PlayerID, &character.PlayerDisplayName); err != nil {
			return nil, fmt.Errorf("scan assignable character: %w", err)
		}
		characters = append(characters, character)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate assignable characters: %w", err)
	}
	return characters, nil
}

func scanAssignableDungeons(results pgx.BatchResults) ([]AssignableDungeon, error) {
	rows, err := results.Query()
	if err != nil {
		return nil, fmt.Errorf("list assignable dungeons: %w", err)
	}
	defer rows.Close()
	dungeons := make([]AssignableDungeon, 0)
	for rows.Next() {
		var dungeon AssignableDungeon
		if err := rows.Scan(&dungeon.ID, &dungeon.Name, &dungeon.ShortName); err != nil {
			return nil, fmt.Errorf("scan assignable dungeon: %w", err)
		}
		dungeons = append(dungeons, dungeon)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate assignable dungeons: %w", err)
	}
	return dungeons, nil
}

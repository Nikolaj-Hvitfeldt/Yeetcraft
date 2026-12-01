package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"yeetcraft/backend/internal/companion"
)

// Canonical death event rows (ADR 001). Accepted events start with
// category = death and revision = 1. Duplicate ingest never touches an existing
// row, so website corrections survive replays.

const (
	CategoryDeath   = "death"
	CategoryYeet    = "yeet"
	CategoryIgnored = "ignored"
)

type deathEventRef struct {
	ID          string
	Fingerprint string
}

type newDeathEvent struct {
	Event       companion.Event
	Fingerprint string
	RunID       string
	CharacterID string
	PlayerID    string
	SeasonID    string
	DungeonID   string
	DiedAt      time.Time
}

type deathEventState struct {
	ID        string
	Category  string
	Revision  int
	PlayerID  string
	SeasonID  string
	DungeonID string
}

func (state deathEventState) cell() aggregateCell {
	return aggregateCell{PlayerID: state.PlayerID, SeasonID: state.SeasonID, DungeonID: state.DungeonID}
}

func findDeathEventsByClientIDs(ctx context.Context, transaction pgx.Tx, clientEventIDs []string) (map[string]deathEventRef, error) {
	rows, err := transaction.Query(ctx, `
		select client_event_id, id::text, fingerprint
		from death_events
		where client_event_id = any($1::text[])
	`, clientEventIDs)
	if err != nil {
		return nil, fmt.Errorf("find death events: %w", err)
	}
	defer rows.Close()

	found := make(map[string]deathEventRef)
	for rows.Next() {
		var clientEventID string
		var ref deathEventRef
		if err := rows.Scan(&clientEventID, &ref.ID, &ref.Fingerprint); err != nil {
			return nil, fmt.Errorf("scan death event: %w", err)
		}
		found[clientEventID] = ref
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate death events: %w", err)
	}

	return found, nil
}

// insertDeathEvents inserts new canonical events and their causes with two bulk
// statements and returns client_event_id -> server event id.
func insertDeathEvents(ctx context.Context, transaction pgx.Tx, batchID string, events []newDeathEvent) (map[string]string, error) {
	count := len(events)
	clientEventIDs := make([]string, 0, count)
	fingerprints := make([]string, 0, count)
	runIDs := make([]string, 0, count)
	characterIDs := make([]string, 0, count)
	playerIDs := make([]string, 0, count)
	seasonIDs := make([]string, 0, count)
	dungeonIDs := make([]string, 0, count)
	guids := make([]string, 0, count)
	deathInstants := make([]string, 0, count)
	diedAts := make([]time.Time, 0, count)
	ordinals := make([]int64, 0, count)
	encounterIDs := make([]*int32, 0, count)
	seasonHints := make([]*string, 0, count)
	for _, event := range events {
		clientEventIDs = append(clientEventIDs, event.Event.ClientEventID)
		fingerprints = append(fingerprints, event.Fingerprint)
		runIDs = append(runIDs, event.RunID)
		characterIDs = append(characterIDs, event.CharacterID)
		playerIDs = append(playerIDs, event.PlayerID)
		seasonIDs = append(seasonIDs, event.SeasonID)
		dungeonIDs = append(dungeonIDs, event.DungeonID)
		guids = append(guids, event.Event.CharacterGUID)
		deathInstants = append(deathInstants, event.Event.DeathInstant)
		diedAts = append(diedAts, event.DiedAt)
		ordinals = append(ordinals, event.Event.Ordinal)
		var encounterID *int32
		if event.Event.Encounter != nil {
			value := int32(event.Event.Encounter.EncounterID)
			encounterID = &value
		}
		encounterIDs = append(encounterIDs, encounterID)
		seasonHints = append(seasonHints, event.Event.Run.SeasonID)
	}

	rows, err := transaction.Query(ctx, `
		insert into death_events (
			client_event_id, fingerprint, run_id, character_id, player_id, season_id, dungeon_id,
			character_guid, death_instant, died_at, ordinal, encounter_id, season_hint_id, first_batch_id
		)
		select
			events.client_event_id,
			events.fingerprint,
			events.run_id::uuid,
			events.character_id::uuid,
			events.player_id::uuid,
			events.season_id::uuid,
			events.dungeon_id::uuid,
			events.character_guid,
			events.death_instant,
			events.died_at,
			events.ordinal,
			events.encounter_id,
			events.season_hint_id::uuid,
			$14::uuid
		from unnest(
			$1::text[], $2::text[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[],
			$8::text[], $9::text[], $10::timestamptz[], $11::bigint[], $12::int[], $13::text[]
		) as events(
			client_event_id, fingerprint, run_id, character_id, player_id, season_id, dungeon_id,
			character_guid, death_instant, died_at, ordinal, encounter_id, season_hint_id
		)
		returning client_event_id, id::text
	`,
		clientEventIDs, fingerprints, runIDs, characterIDs, playerIDs, seasonIDs, dungeonIDs,
		guids, deathInstants, diedAts, ordinals, encounterIDs, seasonHints, batchID,
	)
	if err != nil {
		return nil, fmt.Errorf("insert death events: %w", err)
	}

	eventIDs := make(map[string]string, count)
	for rows.Next() {
		var clientEventID, eventID string
		if err := rows.Scan(&clientEventID, &eventID); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan inserted death event: %w", err)
		}
		eventIDs[clientEventID] = eventID
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("insert death events: %w", err)
	}

	causeEventIDs := make([]string, 0)
	ranks := make([]int32, 0)
	sourceTypes := make([]string, 0)
	spellIDs := make([]*int32, 0)
	creatureIDs := make([]*int32, 0)
	environmentalTypes := make([]*string, 0)
	amounts := make([]int64, 0)
	overkills := make([]int64, 0)
	confidences := make([]string, 0)
	for _, event := range events {
		for _, cause := range event.Event.Causes {
			causeEventIDs = append(causeEventIDs, eventIDs[event.Event.ClientEventID])
			ranks = append(ranks, int32(cause.Rank))
			sourceTypes = append(sourceTypes, cause.SourceType)
			spellIDs = append(spellIDs, optionalInt32(cause.SpellID))
			creatureIDs = append(creatureIDs, optionalInt32(cause.CreatureID))
			environmentalTypes = append(environmentalTypes, cause.EnvironmentalType)
			amounts = append(amounts, cause.Amount)
			overkills = append(overkills, cause.Overkill)
			confidences = append(confidences, cause.Confidence)
		}
	}
	if len(causeEventIDs) == 0 {
		return eventIDs, nil
	}

	if _, err := transaction.Exec(ctx, `
		insert into death_event_causes (
			death_event_id, rank, source_type, spell_id, creature_id, environmental_type, amount, overkill, confidence
		)
		select
			causes.death_event_id::uuid,
			causes.rank,
			causes.source_type,
			causes.spell_id,
			causes.creature_id,
			causes.environmental_type,
			causes.amount,
			causes.overkill,
			causes.confidence
		from unnest(
			$1::text[], $2::int[], $3::text[], $4::int[], $5::int[], $6::text[], $7::bigint[], $8::bigint[], $9::text[]
		) as causes(death_event_id, rank, source_type, spell_id, creature_id, environmental_type, amount, overkill, confidence)
	`, causeEventIDs, ranks, sourceTypes, spellIDs, creatureIDs, environmentalTypes, amounts, overkills, confidences); err != nil {
		return nil, fmt.Errorf("insert death event causes: %w", err)
	}

	return eventIDs, nil
}

func optionalInt32(value *int) *int32 {
	if value == nil {
		return nil
	}
	converted := int32(*value)
	return &converted
}

// lockDeathEvent row-locks a canonical event for a correction.
func lockDeathEvent(ctx context.Context, transaction pgx.Tx, eventID string) (deathEventState, error) {
	var state deathEventState
	err := transaction.QueryRow(ctx, `
		select id::text, category, revision, player_id::text, season_id::text, dungeon_id::text
		from death_events
		where id = $1::uuid
		for update
	`, eventID).Scan(&state.ID, &state.Category, &state.Revision, &state.PlayerID, &state.SeasonID, &state.DungeonID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return deathEventState{}, ErrNotFound
		}
		return deathEventState{}, fmt.Errorf("lock death event: %w", err)
	}

	return state, nil
}

// reclassifyDeathEvent sets a new category and increments the event revision by one.
func reclassifyDeathEvent(ctx context.Context, transaction pgx.Tx, eventID string, toCategory string) (int, error) {
	var revision int
	err := transaction.QueryRow(ctx, `
		update death_events
		set category = $2, revision = revision + 1, updated_at = now()
		where id = $1::uuid
		returning revision
	`, eventID, toCategory).Scan(&revision)
	if err != nil {
		return 0, fmt.Errorf("reclassify death event: %w", err)
	}

	return revision, nil
}

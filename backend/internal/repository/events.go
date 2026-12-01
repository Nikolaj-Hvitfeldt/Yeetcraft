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
	BatchID     string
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

func insertDeathEvent(ctx context.Context, transaction pgx.Tx, event newDeathEvent) (string, error) {
	var encounterID *int
	if event.Event.Encounter != nil {
		encounterID = &event.Event.Encounter.EncounterID
	}

	var eventID string
	err := transaction.QueryRow(ctx, `
		insert into death_events (
			client_event_id, fingerprint, run_id, character_id, player_id, season_id, dungeon_id,
			character_guid, death_instant, died_at, ordinal, encounter_id, season_hint_id, first_batch_id
		)
		values (
			$1, $2, $3::uuid, $4::uuid, $5::uuid, $6::uuid, $7::uuid,
			$8, $9, $10, $11, $12, $13::uuid, $14::uuid
		)
		returning id::text
	`,
		event.Event.ClientEventID,
		event.Fingerprint,
		event.RunID,
		event.CharacterID,
		event.PlayerID,
		event.SeasonID,
		event.DungeonID,
		event.Event.CharacterGUID,
		event.Event.DeathInstant,
		event.DiedAt,
		event.Event.Ordinal,
		encounterID,
		event.Event.Run.SeasonID,
		event.BatchID,
	).Scan(&eventID)
	if err != nil {
		return "", fmt.Errorf("insert death event: %w", err)
	}

	for _, cause := range event.Event.Causes {
		if _, err := transaction.Exec(ctx, `
			insert into death_event_causes (
				death_event_id, rank, source_type, spell_id, creature_id, environmental_type, amount, overkill, confidence
			)
			values ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9)
		`,
			eventID,
			cause.Rank,
			cause.SourceType,
			cause.SpellID,
			cause.CreatureID,
			cause.EnvironmentalType,
			cause.Amount,
			cause.Overkill,
			cause.Confidence,
		); err != nil {
			return "", fmt.Errorf("insert death event cause: %w", err)
		}
	}

	return eventID, nil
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

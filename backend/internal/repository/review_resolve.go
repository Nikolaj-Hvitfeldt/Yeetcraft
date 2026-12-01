package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"yeetcraft/backend/internal/companion"
)

// Quarantine resolution (Phase 5). An editor fixes server-side mapping, then the
// held events are re-evaluated with exactly the ingest rules (same planner, same
// precedence, same aggregate refresh). Nothing here creates players, characters,
// or dungeons, and nothing picks between players: the editor names the character
// or dungeon, and the GUID / challenge map id always comes from the held event.
//
// A held item leaves the queue only by becoming a canonical event
// (status = resolved, resolved_death_event_id set). Re-evaluation that still
// fails keeps the item open with its current reason code.

var (
	ErrReviewItemNotFound   = errors.New("review item not found")
	ErrCharacterNotFound    = errors.New("character not found")
	ErrDungeonNotFound      = errors.New("dungeon not found")
	ErrCharacterHasGUID     = errors.New("character already has a different GUID")
	ErrGUIDAlreadyAssigned  = errors.New("GUID is already assigned to another character")
	ErrDungeonHasMapID      = errors.New("dungeon already has a different challenge map id")
	ErrMapIDAlreadyAssigned = errors.New("challenge map id is already assigned to another dungeon")
)

// ReprocessResult is the outcome of re-evaluating one held item.
//   - accepted: a new canonical event was created (serverEventId set).
//   - duplicate: the event was already canonical; the item is now resolved.
//   - needs_review: still held; code is the current reason.
//   - rejected: the stored payload no longer passes semantic checks; still held.
type ReprocessResult struct {
	ReviewItemID  string  `json:"reviewItemId"`
	Outcome       string  `json:"outcome"`
	Code          string  `json:"code"`
	ServerEventID *string `json:"serverEventId,omitempty"`
}

type heldItem struct {
	id          string
	lastBatchID string
	event       companion.Event
}

// ReprocessReviewItems re-evaluates open items. Empty ids means every open item.
func (reviewRepository ReviewRepository) ReprocessReviewItems(ctx context.Context, itemIDs []string) ([]ReprocessResult, error) {
	if reviewRepository.pool == nil {
		return nil, ErrDatabaseNotConfigured
	}
	transaction, err := reviewRepository.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin reprocess transaction: %w", err)
	}
	defer transaction.Rollback(ctx)

	if err := lockReviewResolution(ctx, transaction, false); err != nil {
		return nil, err
	}

	var items []heldItem
	if len(itemIDs) == 0 {
		items, err = loadHeldItems(ctx, transaction, `items.status = 'open'`)
	} else {
		items, err = loadHeldItems(ctx, transaction, `items.status = 'open' and items.id::text = any($1::text[])`, itemIDs)
	}
	if err != nil {
		return nil, err
	}

	results, err := reprocessHeldItems(ctx, transaction, items)
	if err != nil {
		return nil, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return nil, commitError("reprocess", err)
	}
	return results, nil
}

// AssignReviewCharacter attaches the held item's GUID to an existing character the
// editor chose, then re-evaluates every open item carrying that GUID. Idempotent
// when the character already has exactly this GUID.
func (reviewRepository ReviewRepository) AssignReviewCharacter(ctx context.Context, itemID string, characterID string) ([]ReprocessResult, error) {
	if reviewRepository.pool == nil {
		return nil, ErrDatabaseNotConfigured
	}
	transaction, err := reviewRepository.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin assign character transaction: %w", err)
	}
	defer transaction.Rollback(ctx)

	// Exclusive: no ingest may read the characters map until this GUID is assigned
	// and its held items are re-evaluated (see lockReviewResolution).
	if err := lockReviewResolution(ctx, transaction, true); err != nil {
		return nil, err
	}

	var guid string
	if err := transaction.QueryRow(ctx, `
		select character_guid from companion_review_items where id = $1::uuid
	`, itemID).Scan(&guid); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrReviewItemNotFound
		}
		return nil, fmt.Errorf("load review item: %w", err)
	}

	var currentGUID *string
	if err := transaction.QueryRow(ctx, `
		select guid from characters where id = $1::uuid for update
	`, characterID).Scan(&currentGUID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCharacterNotFound
		}
		return nil, fmt.Errorf("lock character: %w", err)
	}

	if currentGUID == nil {
		var ownerID string
		err := transaction.QueryRow(ctx, `select id::text from characters where guid = $1`, guid).Scan(&ownerID)
		switch {
		case err == nil:
			return nil, ErrGUIDAlreadyAssigned
		case !errors.Is(err, pgx.ErrNoRows):
			return nil, fmt.Errorf("check guid owner: %w", err)
		}
		if _, err := transaction.Exec(ctx, `
			update characters set guid = $2 where id = $1::uuid
		`, characterID, guid); err != nil {
			if isUniqueViolation(err) {
				return nil, ErrGUIDAlreadyAssigned
			}
			return nil, fmt.Errorf("assign character guid: %w", err)
		}
	} else if *currentGUID != guid {
		return nil, ErrCharacterHasGUID
	}

	items, err := loadHeldItems(ctx, transaction, `items.status = 'open' and items.character_guid = $1`, guid)
	if err != nil {
		return nil, err
	}
	results, err := reprocessHeldItems(ctx, transaction, items)
	if err != nil {
		return nil, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return nil, assignCommitError("assign character", err, ErrGUIDAlreadyAssigned)
	}
	return results, nil
}

// AssignReviewDungeon sets an existing dungeon's challenge_map_id to the held
// item's map id, then re-evaluates every open item from runs on that map.
// Idempotent when the dungeon already has exactly this map id.
func (reviewRepository ReviewRepository) AssignReviewDungeon(ctx context.Context, itemID string, dungeonID string) ([]ReprocessResult, error) {
	if reviewRepository.pool == nil {
		return nil, ErrDatabaseNotConfigured
	}
	transaction, err := reviewRepository.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin assign dungeon transaction: %w", err)
	}
	defer transaction.Rollback(ctx)

	// Exclusive: no ingest may read the dungeons map until this map id is assigned
	// and its held items are re-evaluated (see lockReviewResolution).
	if err := lockReviewResolution(ctx, transaction, true); err != nil {
		return nil, err
	}

	var mapID int
	if err := transaction.QueryRow(ctx, `
		select runs.challenge_map_id
		from companion_review_items items
		join companion_runs runs on runs.id = items.run_id
		where items.id = $1::uuid
	`, itemID).Scan(&mapID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrReviewItemNotFound
		}
		return nil, fmt.Errorf("load review item: %w", err)
	}

	var currentMapID *int
	if err := transaction.QueryRow(ctx, `
		select challenge_map_id from dungeons where id = $1::uuid for update
	`, dungeonID).Scan(&currentMapID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrDungeonNotFound
		}
		return nil, fmt.Errorf("lock dungeon: %w", err)
	}

	if currentMapID == nil {
		var ownerID string
		err := transaction.QueryRow(ctx, `select id::text from dungeons where challenge_map_id = $1`, mapID).Scan(&ownerID)
		switch {
		case err == nil:
			return nil, ErrMapIDAlreadyAssigned
		case !errors.Is(err, pgx.ErrNoRows):
			return nil, fmt.Errorf("check map id owner: %w", err)
		}
		if _, err := transaction.Exec(ctx, `
			update dungeons set challenge_map_id = $2 where id = $1::uuid
		`, dungeonID, mapID); err != nil {
			if isUniqueViolation(err) {
				return nil, ErrMapIDAlreadyAssigned
			}
			return nil, fmt.Errorf("assign challenge map id: %w", err)
		}
	} else if *currentMapID != mapID {
		return nil, ErrDungeonHasMapID
	}

	items, err := loadHeldItems(ctx, transaction, `
		items.status = 'open'
		and exists (select 1 from companion_runs runs where runs.id = items.run_id and runs.challenge_map_id = $1)
	`, mapID)
	if err != nil {
		return nil, err
	}
	results, err := reprocessHeldItems(ctx, transaction, items)
	if err != nil {
		return nil, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return nil, assignCommitError("assign dungeon", err, ErrMapIDAlreadyAssigned)
	}
	return results, nil
}

func isUniqueViolation(err error) bool {
	var pgError *pgconn.PgError
	return errors.As(err, &pgError) && pgError.Code == "23505"
}

func assignCommitError(operation string, err error, uniqueErr error) error {
	if isUniqueViolation(err) {
		return uniqueErr
	}
	return commitError(operation, err)
}

func loadHeldItems(ctx context.Context, transaction pgx.Tx, where string, args ...any) ([]heldItem, error) {
	rows, err := transaction.Query(ctx, `
		select items.id::text, items.last_batch_id::text, items.event_payload::text
		from companion_review_items items
		where `+where+`
		order by items.created_at, items.id
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("load held items: %w", err)
	}
	defer rows.Close()

	items := make([]heldItem, 0)
	for rows.Next() {
		var item heldItem
		var payload string
		if err := rows.Scan(&item.id, &item.lastBatchID, &payload); err != nil {
			return nil, fmt.Errorf("scan held item: %w", err)
		}
		if err := json.Unmarshal([]byte(payload), &item.event); err != nil {
			return nil, fmt.Errorf("decode held item %s: %w", item.id, err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate held items: %w", err)
	}
	return items, nil
}

// reprocessHeldItems runs held events through the ingest planner. Items are grouped
// by the batch that last delivered them, which becomes the new event's
// first_batch_id (the event really arrived in that batch). Stored batch results are
// not rewritten, so a byte-identical batch replay still returns its original
// acknowledgement.
func reprocessHeldItems(ctx context.Context, transaction pgx.Tx, items []heldItem) ([]ReprocessResult, error) {
	if len(items) == 0 {
		return []ReprocessResult{}, nil
	}

	// Take every advisory lock up front in sorted order (the ingest order), so a
	// concurrent upload of the same events cannot deadlock with the groups below.
	allEvents := make([]companion.Event, 0, len(items))
	for _, item := range items {
		allEvents = append(allEvents, item.event)
	}
	if err := lockClientEvents(ctx, transaction, allEvents); err != nil {
		return nil, err
	}

	// Load stored events, review items, characters, dungeons, and the season
	// catalog once for every item. Each clientEventId has exactly one review item,
	// so it belongs to exactly one group, and a group's writes never change the
	// lookups another group plans with.
	shared, err := loadIngestState(ctx, transaction, companion.Batch{Events: allEvents})
	if err != nil {
		return nil, err
	}

	groupOrder := make([]string, 0)
	groups := make(map[string][]heldItem)
	for _, item := range items {
		if _, seen := groups[item.lastBatchID]; !seen {
			groupOrder = append(groupOrder, item.lastBatchID)
		}
		groups[item.lastBatchID] = append(groups[item.lastBatchID], item)
	}

	results := make([]ReprocessResult, 0, len(items))
	for _, batchID := range groupOrder {
		group := groups[batchID]
		events := make([]companion.Event, 0, len(group))
		for _, item := range group {
			events = append(events, item.event)
		}
		state := *shared
		state.batch = companion.Batch{BatchID: batchID, Events: events}
		plan, err := state.plan()
		if err != nil {
			return nil, err
		}
		// A rejected payload stays held untouched; drop nothing from the queue.
		if err := writeIngestPlan(ctx, transaction, batchID, plan); err != nil {
			return nil, err
		}

		duplicateClientIDs := make([]string, 0)
		duplicateEventIDs := make([]string, 0)
		for index, item := range group {
			planResult := plan.results[index]
			result := ReprocessResult{
				ReviewItemID:  item.id,
				Outcome:       planResult.Outcome,
				Code:          planResult.Code,
				ServerEventID: planResult.ServerEventID,
			}
			if planResult.Outcome == OutcomeDuplicate && planResult.ServerEventID != nil {
				duplicateClientIDs = append(duplicateClientIDs, item.event.ClientEventID)
				duplicateEventIDs = append(duplicateEventIDs, *planResult.ServerEventID)
			}
			results = append(results, result)
		}
		// Already canonical (for example accepted by a concurrent upload): close the
		// item against the existing event so it cannot linger as open.
		if err := resolveReviewItems(ctx, transaction, batchID, duplicateClientIDs, duplicateEventIDs); err != nil {
			return nil, err
		}
	}

	return results, nil
}

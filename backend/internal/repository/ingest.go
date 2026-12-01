package repository

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"yeetcraft/backend/internal/companion"
)

// Companion ingest (CONTRACT.md "Batch idempotency" / "Acknowledgement semantics").
//
// The envelope is already structurally valid. One database transaction:
//  1. claims batchId with the body fingerprint (replay -> stored results,
//     different fingerprint -> ErrBatchConflict);
//  2. takes transaction-scoped advisory locks on every clientEventId (sorted), so
//     concurrent uploads of the same death from several installations serialize;
//  3. evaluates events in input order: rejected / duplicate / needs_review /
//     accepted; a changed fingerprint for a known clientEventId aborts the whole
//     batch with ErrEventIDConflict;
//  4. refreshes every touched aggregate cell once (revision + 1);
//  5. stores ordered results on the batch row.
// Any error rolls everything back; nothing is acknowledged.

const (
	OutcomeAccepted    = "accepted"
	OutcomeDuplicate   = "duplicate"
	OutcomeNeedsReview = "needs_review"
	OutcomeRejected    = "rejected"

	ReviewUnknownCharacter     = "unknown_character"
	ReviewUnmappedChallengeMap = "unmapped_challenge_map"
	ReviewSeasonNeedsReview    = "season_needs_review"
)

var (
	ErrBatchConflict   = errors.New("batchId reused with a different request body fingerprint")
	ErrEventIDConflict = errors.New("clientEventId reused with a different immutable event fingerprint")
)

// IngestEventResult is one ordered per-event acknowledgement (wire shape).
type IngestEventResult struct {
	ClientEventID string  `json:"clientEventId"`
	Outcome       string  `json:"outcome"`
	Code          string  `json:"code"`
	ServerEventID *string `json:"serverEventId,omitempty"`
}

// IngestBatchResult is the outcome of IngestBatch.
type IngestBatchResult struct {
	BatchID  string
	Results  []IngestEventResult
	Replayed bool
}

// OutcomeCounts summarizes results for audit logging.
func (result IngestBatchResult) OutcomeCounts() map[string]int {
	counts := map[string]int{
		OutcomeAccepted:    0,
		OutcomeDuplicate:   0,
		OutcomeNeedsReview: 0,
		OutcomeRejected:    0,
	}
	for _, eventResult := range result.Results {
		counts[eventResult.Outcome]++
	}
	return counts
}

type IngestRepository struct {
	pool *pgxpool.Pool
}

func NewIngestRepository(pool *pgxpool.Pool) IngestRepository {
	return IngestRepository{pool: pool}
}

type characterRef struct {
	ID       string
	PlayerID string
}

type reviewItemRef struct {
	Fingerprint string
}

type ingestState struct {
	batch      companion.Batch
	events     map[string]deathEventRef
	reviews    map[string]reviewItemRef
	characters map[string]characterRef
	dungeons   map[int]string
	seasons    seasonCatalog
	runs       map[string]string
	touched    map[string]aggregateCell
}

func (ingestRepository IngestRepository) IngestBatch(ctx context.Context, batch companion.Batch) (IngestBatchResult, error) {
	if ingestRepository.pool == nil {
		return IngestBatchResult{}, ErrDatabaseNotConfigured
	}

	transaction, err := ingestRepository.pool.Begin(ctx)
	if err != nil {
		return IngestBatchResult{}, fmt.Errorf("begin ingest transaction: %w", err)
	}
	defer transaction.Rollback(ctx)

	claimed, err := claimBatch(ctx, transaction, batch)
	if err != nil {
		return IngestBatchResult{}, err
	}
	if !claimed {
		result, err := replayBatch(ctx, transaction, batch)
		if err != nil {
			return IngestBatchResult{}, err
		}
		if err := transaction.Commit(ctx); err != nil {
			return IngestBatchResult{}, fmt.Errorf("commit ingest replay: %w", err)
		}
		return result, nil
	}

	state, err := prepareIngestState(ctx, transaction, batch)
	if err != nil {
		return IngestBatchResult{}, err
	}

	results := make([]IngestEventResult, 0, len(batch.Events))
	for _, event := range batch.Events {
		eventResult, err := state.processEvent(ctx, transaction, event)
		if err != nil {
			return IngestBatchResult{}, err
		}
		results = append(results, eventResult)
	}

	cells := make([]aggregateCell, 0, len(state.touched))
	for _, cell := range state.touched {
		cells = append(cells, cell)
	}
	sortCells(cells)
	for _, cell := range cells {
		if _, err := refreshAggregateCell(ctx, transaction, cell); err != nil {
			return IngestBatchResult{}, err
		}
	}

	result := IngestBatchResult{BatchID: batch.BatchID, Results: results}
	if err := storeBatchResults(ctx, transaction, result); err != nil {
		return IngestBatchResult{}, err
	}

	if err := transaction.Commit(ctx); err != nil {
		return IngestBatchResult{}, fmt.Errorf("commit ingest transaction: %w", err)
	}

	return result, nil
}

func claimBatch(ctx context.Context, transaction pgx.Tx, batch companion.Batch) (bool, error) {
	rows, err := transaction.Query(ctx, `
		insert into companion_ingest_batches (batch_id, body_sha256, installation_id, event_count)
		values ($1::uuid, $2, $3::uuid, $4)
		on conflict (batch_id) do nothing
		returning batch_id
	`, batch.BatchID, batch.BodySHA256, batch.InstallationID, len(batch.Events))
	if err != nil {
		return false, fmt.Errorf("claim ingest batch: %w", err)
	}
	claimed := rows.Next()
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("claim ingest batch: %w", err)
	}

	return claimed, nil
}

func replayBatch(ctx context.Context, transaction pgx.Tx, batch companion.Batch) (IngestBatchResult, error) {
	var storedFingerprint string
	var storedResults []byte
	if err := transaction.QueryRow(ctx, `
		select body_sha256, results::text
		from companion_ingest_batches
		where batch_id = $1::uuid
	`, batch.BatchID).Scan(&storedFingerprint, &storedResults); err != nil {
		return IngestBatchResult{}, fmt.Errorf("load ingest batch for replay: %w", err)
	}

	if storedFingerprint != batch.BodySHA256 {
		return IngestBatchResult{}, ErrBatchConflict
	}

	var results []IngestEventResult
	if err := json.Unmarshal(storedResults, &results); err != nil {
		return IngestBatchResult{}, fmt.Errorf("decode stored ingest results: %w", err)
	}

	return IngestBatchResult{BatchID: batch.BatchID, Results: results, Replayed: true}, nil
}

func storeBatchResults(ctx context.Context, transaction pgx.Tx, result IngestBatchResult) error {
	encoded, err := json.Marshal(result.Results)
	if err != nil {
		return fmt.Errorf("encode ingest results: %w", err)
	}

	counts := result.OutcomeCounts()
	if _, err := transaction.Exec(ctx, `
		update companion_ingest_batches
		set results = $2::jsonb,
			accepted_count = $3,
			duplicate_count = $4,
			needs_review_count = $5,
			rejected_count = $6
		where batch_id = $1::uuid
	`,
		result.BatchID,
		string(encoded),
		counts[OutcomeAccepted],
		counts[OutcomeDuplicate],
		counts[OutcomeNeedsReview],
		counts[OutcomeRejected],
	); err != nil {
		return fmt.Errorf("store ingest results: %w", err)
	}

	return nil
}

// advisoryLockKey derives a lock key from the clientEventId digest itself.
func advisoryLockKey(clientEventID string) int64 {
	digest := strings.TrimPrefix(clientEventID, "sha256:")
	decoded, err := hex.DecodeString(digest[:16])
	if err != nil {
		return 0
	}
	return int64(binary.BigEndian.Uint64(decoded))
}

func prepareIngestState(ctx context.Context, transaction pgx.Tx, batch companion.Batch) (*ingestState, error) {
	clientEventIDs := make([]string, 0, len(batch.Events))
	guids := make([]string, 0, len(batch.Events))
	mapIDs := make([]int, 0, len(batch.Events))
	seenEventIDs := make(map[string]struct{}, len(batch.Events))
	for _, event := range batch.Events {
		if _, seen := seenEventIDs[event.ClientEventID]; !seen {
			seenEventIDs[event.ClientEventID] = struct{}{}
			clientEventIDs = append(clientEventIDs, event.ClientEventID)
		}
		guids = append(guids, event.CharacterGUID)
		mapIDs = append(mapIDs, event.Run.ChallengeMapID)
	}

	lockKeys := make([]int64, 0, len(clientEventIDs))
	for _, clientEventID := range clientEventIDs {
		lockKeys = append(lockKeys, advisoryLockKey(clientEventID))
	}
	sort.Slice(lockKeys, func(left, right int) bool { return lockKeys[left] < lockKeys[right] })
	if _, err := transaction.Exec(ctx, `
		select count(pg_advisory_xact_lock(lock_key))
		from unnest($1::bigint[]) as lock_key
	`, lockKeys); err != nil {
		return nil, fmt.Errorf("lock ingest events: %w", err)
	}

	events, err := findDeathEventsByClientIDs(ctx, transaction, clientEventIDs)
	if err != nil {
		return nil, err
	}

	reviews, err := findReviewItems(ctx, transaction, clientEventIDs)
	if err != nil {
		return nil, err
	}

	characters, err := findCharactersByGUID(ctx, transaction, guids)
	if err != nil {
		return nil, err
	}

	dungeons, err := findDungeonsByChallengeMapID(ctx, transaction, mapIDs)
	if err != nil {
		return nil, err
	}

	seasons, err := loadSeasonCatalog(ctx, transaction)
	if err != nil {
		return nil, err
	}

	return &ingestState{
		batch:      batch,
		events:     events,
		reviews:    reviews,
		characters: characters,
		dungeons:   dungeons,
		seasons:    seasons,
		runs:       make(map[string]string),
		touched:    make(map[string]aggregateCell),
	}, nil
}

func (state *ingestState) processEvent(ctx context.Context, transaction pgx.Tx, event companion.Event) (IngestEventResult, error) {
	result := IngestEventResult{ClientEventID: event.ClientEventID}

	if code := companion.ValidateEventSemantics(event); code != "" {
		result.Outcome = OutcomeRejected
		result.Code = code
		return result, nil
	}

	fingerprint := companion.EventFingerprint(event)

	if existing, found := state.events[event.ClientEventID]; found {
		if existing.Fingerprint != fingerprint {
			return IngestEventResult{}, ErrEventIDConflict
		}
		serverEventID := existing.ID
		result.Outcome = OutcomeDuplicate
		result.Code = OutcomeDuplicate
		result.ServerEventID = &serverEventID
		return result, nil
	}

	review, inReview := state.reviews[event.ClientEventID]
	if inReview && review.Fingerprint != fingerprint {
		return IngestEventResult{}, ErrEventIDConflict
	}

	runID, startedAt, err := state.ensureRun(ctx, transaction, event.Run)
	if err != nil {
		return IngestEventResult{}, err
	}

	character, dungeonID, seasonID, reviewCode := state.resolve(event, startedAt)
	if reviewCode != "" {
		if err := upsertReviewItem(ctx, transaction, event, fingerprint, runID, reviewCode, state.batch.BatchID); err != nil {
			return IngestEventResult{}, err
		}
		state.reviews[event.ClientEventID] = reviewItemRef{Fingerprint: fingerprint}
		result.Outcome = OutcomeNeedsReview
		result.Code = reviewCode
		return result, nil
	}

	diedAt, _ := companion.ParseCanonicalInstant(event.DeathInstant)
	eventID, err := insertDeathEvent(ctx, transaction, newDeathEvent{
		Event:       event,
		Fingerprint: fingerprint,
		RunID:       runID,
		CharacterID: character.ID,
		PlayerID:    character.PlayerID,
		SeasonID:    seasonID,
		DungeonID:   dungeonID,
		DiedAt:      toDatabasePrecision(diedAt),
		BatchID:     state.batch.BatchID,
	})
	if err != nil {
		return IngestEventResult{}, err
	}

	if inReview {
		if err := resolveReviewItem(ctx, transaction, event.ClientEventID, eventID, state.batch.BatchID); err != nil {
			return IngestEventResult{}, err
		}
		delete(state.reviews, event.ClientEventID)
	}

	state.events[event.ClientEventID] = deathEventRef{ID: eventID, Fingerprint: fingerprint}
	cell := aggregateCell{PlayerID: character.PlayerID, SeasonID: seasonID, DungeonID: dungeonID}
	state.touched[cell.key()] = cell

	result.Outcome = OutcomeAccepted
	result.Code = OutcomeAccepted
	result.ServerEventID = &eventID
	return result, nil
}

// resolve applies GUID, challenge map, and season resolution in that precedence.
func (state *ingestState) resolve(event companion.Event, startedAt time.Time) (characterRef, string, string, string) {
	character, known := state.characters[event.CharacterGUID]
	if !known {
		return characterRef{}, "", "", ReviewUnknownCharacter
	}

	dungeonID, mapped := state.dungeons[event.Run.ChallengeMapID]
	if !mapped {
		return characterRef{}, "", "", ReviewUnmappedChallengeMap
	}

	seasonID, resolved := state.seasons.resolve(startedAt, dungeonID, event.Run.SeasonID)
	if !resolved {
		return characterRef{}, "", "", ReviewSeasonNeedsReview
	}

	return character, dungeonID, seasonID, ""
}

func (state *ingestState) ensureRun(ctx context.Context, transaction pgx.Tx, run companion.Run) (string, time.Time, error) {
	startedAt, _ := companion.ParseCanonicalInstant(run.ChallengeModeStartInstant)
	startedAt = toDatabasePrecision(startedAt)

	if runID, cached := state.runs[run.ClientRunID]; cached {
		return runID, startedAt, nil
	}

	if _, err := transaction.Exec(ctx, `
		insert into companion_runs (
			client_run_id, challenge_mode_start_instant, challenge_mode_started_at, challenge_map_id, keystone_level
		)
		values ($1, $2, $3, $4, $5)
		on conflict (client_run_id) do nothing
	`, run.ClientRunID, run.ChallengeModeStartInstant, startedAt, run.ChallengeMapID, run.KeystoneLevel); err != nil {
		return "", time.Time{}, fmt.Errorf("insert companion run: %w", err)
	}

	var runID string
	if err := transaction.QueryRow(ctx, `
		select id::text from companion_runs where client_run_id = $1
	`, run.ClientRunID).Scan(&runID); err != nil {
		return "", time.Time{}, fmt.Errorf("load companion run: %w", err)
	}

	state.runs[run.ClientRunID] = runID
	return runID, startedAt, nil
}

// toDatabasePrecision floors to microseconds (PostgreSQL timestamptz precision).
// Flooring preserves [starts_at, ends_at) membership for microsecond-precise bounds.
func toDatabasePrecision(instant time.Time) time.Time {
	return instant.UTC().Truncate(time.Microsecond)
}

func findReviewItems(ctx context.Context, transaction pgx.Tx, clientEventIDs []string) (map[string]reviewItemRef, error) {
	rows, err := transaction.Query(ctx, `
		select client_event_id, fingerprint
		from companion_review_items
		where client_event_id = any($1::text[])
			and status = 'open'
	`, clientEventIDs)
	if err != nil {
		return nil, fmt.Errorf("find review items: %w", err)
	}
	defer rows.Close()

	found := make(map[string]reviewItemRef)
	for rows.Next() {
		var clientEventID string
		var ref reviewItemRef
		if err := rows.Scan(&clientEventID, &ref.Fingerprint); err != nil {
			return nil, fmt.Errorf("scan review item: %w", err)
		}
		found[clientEventID] = ref
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate review items: %w", err)
	}

	return found, nil
}

func findCharactersByGUID(ctx context.Context, transaction pgx.Tx, guids []string) (map[string]characterRef, error) {
	rows, err := transaction.Query(ctx, `
		select guid, id::text, player_id::text
		from characters
		where guid = any($1::text[])
	`, guids)
	if err != nil {
		return nil, fmt.Errorf("find characters by guid: %w", err)
	}
	defer rows.Close()

	found := make(map[string]characterRef)
	for rows.Next() {
		var guid string
		var ref characterRef
		if err := rows.Scan(&guid, &ref.ID, &ref.PlayerID); err != nil {
			return nil, fmt.Errorf("scan character: %w", err)
		}
		found[guid] = ref
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate characters: %w", err)
	}

	return found, nil
}

func findDungeonsByChallengeMapID(ctx context.Context, transaction pgx.Tx, mapIDs []int) (map[int]string, error) {
	rows, err := transaction.Query(ctx, `
		select challenge_map_id, id::text
		from dungeons
		where challenge_map_id = any($1::int[])
	`, mapIDs)
	if err != nil {
		return nil, fmt.Errorf("find dungeons by challenge map id: %w", err)
	}
	defer rows.Close()

	found := make(map[int]string)
	for rows.Next() {
		var mapID int
		var dungeonID string
		if err := rows.Scan(&mapID, &dungeonID); err != nil {
			return nil, fmt.Errorf("scan dungeon: %w", err)
		}
		found[mapID] = dungeonID
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate dungeons: %w", err)
	}

	return found, nil
}

func upsertReviewItem(
	ctx context.Context,
	transaction pgx.Tx,
	event companion.Event,
	fingerprint string,
	runID string,
	reasonCode string,
	batchID string,
) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode review payload: %w", err)
	}

	if _, err := transaction.Exec(ctx, `
		insert into companion_review_items (
			client_event_id, fingerprint, run_id, character_guid, reason_code, event_payload, first_batch_id, last_batch_id
		)
		values ($1, $2, $3::uuid, $4, $5, $6::jsonb, $7::uuid, $7::uuid)
		on conflict (client_event_id) do update set
			reason_code = excluded.reason_code,
			last_batch_id = excluded.last_batch_id,
			status = 'open',
			resolved_death_event_id = null,
			updated_at = now()
	`, event.ClientEventID, fingerprint, runID, event.CharacterGUID, reasonCode, string(payload), batchID); err != nil {
		return fmt.Errorf("upsert review item: %w", err)
	}

	return nil
}

func resolveReviewItem(ctx context.Context, transaction pgx.Tx, clientEventID string, eventID string, batchID string) error {
	if _, err := transaction.Exec(ctx, `
		update companion_review_items
		set status = 'resolved',
			resolved_death_event_id = $2::uuid,
			last_batch_id = $3::uuid,
			updated_at = now()
		where client_event_id = $1
	`, clientEventID, eventID, batchID); err != nil {
		return fmt.Errorf("resolve review item: %w", err)
	}

	return nil
}

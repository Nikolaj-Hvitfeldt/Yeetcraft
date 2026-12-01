package repository

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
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
//  0. takes the review resolution lock shared (see lockReviewResolution);
//  1. claims batchId with the body fingerprint (replay -> stored results,
//     different fingerprint -> ErrBatchConflict);
//  2. takes transaction-scoped advisory locks on every clientEventId (sorted), so
//     concurrent uploads of the same death from several installations serialize;
//  3. prefetches events, review items (any status), characters, dungeons, and
//     season bounds, then decides every event in memory in input order: rejected /
//     duplicate / needs_review / accepted; a changed fingerprint for a known
//     clientEventId aborts the whole batch with ErrEventIDConflict;
//  4. locks every touched aggregate cell (sorted), writes runs, events, causes,
//     and review items with bulk statements (the round-trip count does not grow
//     with the event count), logs near-duplicate deaths from a second
//     installation, and refreshes every touched cell once (revision + 1);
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
}

// plannedAccept is one new canonical event. resultIndexes[0] is the accepted
// result; later indexes are in-batch duplicates of the same clientEventId.
type plannedAccept struct {
	resultIndexes  []int
	event          companion.Event
	fingerprint    string
	character      characterRef
	dungeonID      string
	seasonID       string
	diedAt         time.Time
	resolvesReview bool
}

type plannedReview struct {
	event       companion.Event
	fingerprint string
	reasonCode  string
}

// ingestPlan is decided in memory from prefetched state, then written in bulk.
type ingestPlan struct {
	results     []IngestEventResult
	accepts     []*plannedAccept
	acceptsByID map[string]*plannedAccept
	reviews     []*plannedReview
	reviewsByID map[string]*plannedReview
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

	if err := lockReviewResolution(ctx, transaction, false); err != nil {
		return IngestBatchResult{}, err
	}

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

	plan, err := state.plan()
	if err != nil {
		return IngestBatchResult{}, err
	}

	if err := writeIngestPlan(ctx, transaction, batch.BatchID, plan); err != nil {
		return IngestBatchResult{}, err
	}

	result := IngestBatchResult{BatchID: batch.BatchID, Results: plan.results}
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

// reviewResolutionLockClass / reviewResolutionLockID name one advisory lock (the
// two-int key space, separate from the bigint clientEventId locks) that orders
// ingest against review assignments. Ingest and reprocess take it shared, so they
// never wait on each other. AssignReviewCharacter / AssignReviewDungeon take it
// exclusive while they set a GUID or challenge map id and re-evaluate the held
// items, so an ingest that read the characters/dungeons maps before the assign
// committed cannot then quarantine a new unknown_character / unmapped_challenge_map
// item for that GUID or map. Every path takes it first, before any clientEventId
// lock or row lock, so the lock order stays acyclic.
const (
	reviewResolutionLockClass int32 = 0x59435246 // "YCRF"
	reviewResolutionLockID    int32 = 1
)

func lockReviewResolution(ctx context.Context, transaction pgx.Tx, exclusive bool) error {
	query := `select pg_advisory_xact_lock_shared($1::int, $2::int)`
	if exclusive {
		query = `select pg_advisory_xact_lock($1::int, $2::int)`
	}
	if _, err := transaction.Exec(ctx, query, reviewResolutionLockClass, reviewResolutionLockID); err != nil {
		return fmt.Errorf("lock review resolution: %w", err)
	}
	return nil
}

// lockClientEvents takes transaction-scoped advisory locks on every distinct
// clientEventId in sorted key order, so concurrent uploads of the same death from
// several installations serialize without deadlocking.
func lockClientEvents(ctx context.Context, transaction pgx.Tx, events []companion.Event) error {
	seen := make(map[string]struct{}, len(events))
	lockKeys := make([]int64, 0, len(events))
	for _, event := range events {
		if _, duplicate := seen[event.ClientEventID]; duplicate {
			continue
		}
		seen[event.ClientEventID] = struct{}{}
		lockKeys = append(lockKeys, advisoryLockKey(event.ClientEventID))
	}
	sort.Slice(lockKeys, func(left, right int) bool { return lockKeys[left] < lockKeys[right] })
	if _, err := transaction.Exec(ctx, `
		select count(pg_advisory_xact_lock(lock_key))
		from unnest($1::bigint[]) as lock_key
	`, lockKeys); err != nil {
		return fmt.Errorf("lock ingest events: %w", err)
	}
	return nil
}

// prepareIngestState locks the batch's clientEventIds, then prefetches everything
// the planner needs. The caller already holds the review resolution lock.
func prepareIngestState(ctx context.Context, transaction pgx.Tx, batch companion.Batch) (*ingestState, error) {
	if err := lockClientEvents(ctx, transaction, batch.Events); err != nil {
		return nil, err
	}
	return loadIngestState(ctx, transaction, batch)
}

// loadIngestState prefetches stored events and review items (by clientEventId),
// characters (by GUID), dungeons (by challenge map id), and the season catalog.
// The clientEventIds must already be locked.
func loadIngestState(ctx context.Context, transaction pgx.Tx, batch companion.Batch) (*ingestState, error) {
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
	}, nil
}

// plan evaluates every event in input order without touching the database.
func (state *ingestState) plan() (*ingestPlan, error) {
	plan := &ingestPlan{
		results:     make([]IngestEventResult, len(state.batch.Events)),
		acceptsByID: make(map[string]*plannedAccept),
		reviewsByID: make(map[string]*plannedReview),
	}

	for index, event := range state.batch.Events {
		result := IngestEventResult{ClientEventID: event.ClientEventID}

		if code := companion.ValidateEventSemantics(event); code != "" {
			result.Outcome = OutcomeRejected
			result.Code = code
			plan.results[index] = result
			continue
		}

		fingerprint := companion.EventFingerprint(event)

		if existing, found := state.events[event.ClientEventID]; found {
			if existing.Fingerprint != fingerprint {
				return nil, ErrEventIDConflict
			}
			serverEventID := existing.ID
			result.Outcome = OutcomeDuplicate
			result.Code = OutcomeDuplicate
			result.ServerEventID = &serverEventID
			plan.results[index] = result
			continue
		}

		if accept, planned := plan.acceptsByID[event.ClientEventID]; planned {
			if accept.fingerprint != fingerprint {
				return nil, ErrEventIDConflict
			}
			accept.resultIndexes = append(accept.resultIndexes, index)
			result.Outcome = OutcomeDuplicate
			result.Code = OutcomeDuplicate
			plan.results[index] = result
			continue
		}

		storedReview, inStoredReview := state.reviews[event.ClientEventID]
		if inStoredReview && storedReview.Fingerprint != fingerprint {
			return nil, ErrEventIDConflict
		}

		if review, planned := plan.reviewsByID[event.ClientEventID]; planned {
			if review.fingerprint != fingerprint {
				return nil, ErrEventIDConflict
			}
			result.Outcome = OutcomeNeedsReview
			result.Code = review.reasonCode
			plan.results[index] = result
			continue
		}

		startedAt, _ := companion.ParseCanonicalInstant(event.Run.ChallengeModeStartInstant)
		character, dungeonID, seasonID, reviewCode := state.resolve(event, toDatabasePrecision(startedAt))
		if reviewCode != "" {
			review := &plannedReview{event: event, fingerprint: fingerprint, reasonCode: reviewCode}
			plan.reviews = append(plan.reviews, review)
			plan.reviewsByID[event.ClientEventID] = review
			result.Outcome = OutcomeNeedsReview
			result.Code = reviewCode
			plan.results[index] = result
			continue
		}

		diedAt, _ := companion.ParseCanonicalInstant(event.DeathInstant)
		accept := &plannedAccept{
			resultIndexes:  []int{index},
			event:          event,
			fingerprint:    fingerprint,
			character:      character,
			dungeonID:      dungeonID,
			seasonID:       seasonID,
			diedAt:         toDatabasePrecision(diedAt),
			resolvesReview: inStoredReview,
		}
		plan.accepts = append(plan.accepts, accept)
		plan.acceptsByID[event.ClientEventID] = accept
		result.Outcome = OutcomeAccepted
		result.Code = OutcomeAccepted
		plan.results[index] = result
	}

	return plan, nil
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

// writeIngestPlan persists a plan with a constant number of bulk statements plus
// one refresh per touched aggregate cell, independent of the event count.
func writeIngestPlan(ctx context.Context, transaction pgx.Tx, batchID string, plan *ingestPlan) error {
	runs := make([]companion.Run, 0, len(plan.accepts)+len(plan.reviews))
	for _, accept := range plan.accepts {
		runs = append(runs, accept.event.Run)
	}
	for _, review := range plan.reviews {
		runs = append(runs, review.event.Run)
	}
	runIDs, err := ensureRuns(ctx, transaction, runs)
	if err != nil {
		return err
	}

	// Lock every touched cell (sorted, the PATCH and correction order) before any
	// event is inserted, so the refresh below reads totals that no concurrent PATCH
	// can still change, and its returned StatRow is current.
	touched := make(map[string]aggregateCell)
	for _, accept := range plan.accepts {
		cell := aggregateCell{PlayerID: accept.character.PlayerID, SeasonID: accept.seasonID, DungeonID: accept.dungeonID}
		touched[cell.key()] = cell
	}
	cells := make([]aggregateCell, 0, len(touched))
	for _, cell := range touched {
		cells = append(cells, cell)
	}
	sortCells(cells)
	if err := lockAggregateCells(ctx, transaction, cells); err != nil {
		return err
	}

	if len(plan.accepts) > 0 {
		newEvents := make([]newDeathEvent, 0, len(plan.accepts))
		for _, accept := range plan.accepts {
			newEvents = append(newEvents, newDeathEvent{
				Event:       accept.event,
				Fingerprint: accept.fingerprint,
				RunID:       runIDs[accept.event.Run.ClientRunID],
				CharacterID: accept.character.ID,
				PlayerID:    accept.character.PlayerID,
				SeasonID:    accept.seasonID,
				DungeonID:   accept.dungeonID,
				DiedAt:      accept.diedAt,
			})
		}
		eventIDs, err := insertDeathEvents(ctx, transaction, batchID, newEvents)
		if err != nil {
			return err
		}

		resolvedClientIDs := make([]string, 0)
		resolvedEventIDs := make([]string, 0)
		for _, accept := range plan.accepts {
			eventID, found := eventIDs[accept.event.ClientEventID]
			if !found {
				return fmt.Errorf("insert death events: missing id for %s", accept.event.ClientEventID)
			}
			for _, resultIndex := range accept.resultIndexes {
				serverEventID := eventID
				plan.results[resultIndex].ServerEventID = &serverEventID
			}
			if accept.resolvesReview {
				resolvedClientIDs = append(resolvedClientIDs, accept.event.ClientEventID)
				resolvedEventIDs = append(resolvedEventIDs, eventID)
			}
		}

		if err := resolveReviewItems(ctx, transaction, batchID, resolvedClientIDs, resolvedEventIDs); err != nil {
			return err
		}

		newEventIDs := make([]string, 0, len(eventIDs))
		for _, eventID := range eventIDs {
			newEventIDs = append(newEventIDs, eventID)
		}
		if err := reportNearDuplicateDeaths(ctx, transaction, newEventIDs); err != nil {
			return err
		}
	}

	if err := upsertReviewItems(ctx, transaction, batchID, plan.reviews, runIDs); err != nil {
		return err
	}

	for _, cell := range cells {
		if _, err := refreshAggregateCell(ctx, transaction, cell); err != nil {
			return err
		}
	}

	return nil
}

// ensureRuns inserts missing runs in client_run_id order (stable lock order across
// concurrent batches) and returns client_run_id -> id.
func ensureRuns(ctx context.Context, transaction pgx.Tx, runs []companion.Run) (map[string]string, error) {
	unique := make(map[string]companion.Run, len(runs))
	for _, run := range runs {
		unique[run.ClientRunID] = run
	}
	if len(unique) == 0 {
		return map[string]string{}, nil
	}

	clientRunIDs := make([]string, 0, len(unique))
	for clientRunID := range unique {
		clientRunIDs = append(clientRunIDs, clientRunID)
	}
	sort.Strings(clientRunIDs)

	startInstants := make([]string, 0, len(clientRunIDs))
	startedAts := make([]time.Time, 0, len(clientRunIDs))
	mapIDs := make([]int32, 0, len(clientRunIDs))
	keystoneLevels := make([]int32, 0, len(clientRunIDs))
	for _, clientRunID := range clientRunIDs {
		run := unique[clientRunID]
		startedAt, _ := companion.ParseCanonicalInstant(run.ChallengeModeStartInstant)
		startInstants = append(startInstants, run.ChallengeModeStartInstant)
		startedAts = append(startedAts, toDatabasePrecision(startedAt))
		mapIDs = append(mapIDs, int32(run.ChallengeMapID))
		keystoneLevels = append(keystoneLevels, int32(run.KeystoneLevel))
	}

	if _, err := transaction.Exec(ctx, `
		insert into companion_runs (
			client_run_id, challenge_mode_start_instant, challenge_mode_started_at, challenge_map_id, keystone_level
		)
		select runs.client_run_id, runs.start_instant, runs.started_at, runs.map_id, runs.keystone_level
		from unnest($1::text[], $2::text[], $3::timestamptz[], $4::int[], $5::int[])
			with ordinality as runs(client_run_id, start_instant, started_at, map_id, keystone_level, position)
		order by runs.position
		on conflict (client_run_id) do nothing
	`, clientRunIDs, startInstants, startedAts, mapIDs, keystoneLevels); err != nil {
		return nil, fmt.Errorf("insert companion runs: %w", err)
	}

	rows, err := transaction.Query(ctx, `
		select client_run_id, id::text from companion_runs where client_run_id = any($1::text[])
	`, clientRunIDs)
	if err != nil {
		return nil, fmt.Errorf("load companion runs: %w", err)
	}
	defer rows.Close()

	runIDs := make(map[string]string, len(clientRunIDs))
	for rows.Next() {
		var clientRunID, runID string
		if err := rows.Scan(&clientRunID, &runID); err != nil {
			return nil, fmt.Errorf("scan companion run: %w", err)
		}
		runIDs[clientRunID] = runID
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate companion runs: %w", err)
	}
	if len(runIDs) != len(clientRunIDs) {
		return nil, fmt.Errorf("load companion runs: expected %d, got %d", len(clientRunIDs), len(runIDs))
	}

	return runIDs, nil
}

func toDatabasePrecision(instant time.Time) time.Time {
	return instant.UTC().Truncate(time.Microsecond)
}

// nearDuplicateWindow bounds the near-duplicate report: run starts and deaths this
// close together on the same character and dungeon look like one death seen by two
// installations (two clocks give two clientRunIds, so the ids do not dedupe).
const nearDuplicateWindow = "5 seconds"

// logNearDuplicate is the sink for near-duplicate reports; tests replace it.
var logNearDuplicate = log.Printf

// reportNearDuplicateDeaths logs, without GUIDs or names, every newly accepted
// event that has an earlier canonical event for the same character and dungeon in
// a different run whose map, keystone level, and start instant match within
// nearDuplicateWindow, and whose death is within the same window. Detection only:
// both events stay accepted. Yeetcraft's rule is one installation per tracked
// character; this line is how an editor notices that rule being broken and fixes
// the copy on the Review page (reclassify it as ignored). Concurrent uploads that
// commit at the same time cannot see each other and are not reported.
func reportNearDuplicateDeaths(ctx context.Context, transaction pgx.Tx, newEventIDs []string) error {
	if len(newEventIDs) == 0 {
		return nil
	}

	rows, err := transaction.Query(ctx, `
		select
			new_events.id::text,
			existing.id::text,
			new_events.dungeon_id::text,
			round(extract(epoch from (new_events.died_at - existing.died_at)) * 1000)::bigint
		from death_events new_events
		join companion_runs new_runs on new_runs.id = new_events.run_id
		join death_events existing
			on existing.character_id = new_events.character_id
			and existing.dungeon_id = new_events.dungeon_id
			and existing.run_id <> new_events.run_id
			and existing.died_at between new_events.died_at - $2::interval and new_events.died_at + $2::interval
			and not (existing.id = any($1::uuid[]))
		join companion_runs existing_runs
			on existing_runs.id = existing.run_id
			and existing_runs.challenge_map_id = new_runs.challenge_map_id
			and existing_runs.keystone_level = new_runs.keystone_level
			and existing_runs.challenge_mode_started_at
				between new_runs.challenge_mode_started_at - $2::interval and new_runs.challenge_mode_started_at + $2::interval
		where new_events.id = any($1::uuid[])
		order by new_events.id, existing.id
	`, newEventIDs, nearDuplicateWindow)
	if err != nil {
		return fmt.Errorf("find near-duplicate deaths: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var newEventID, existingEventID, dungeonID string
		var deltaMilliseconds int64
		if err := rows.Scan(&newEventID, &existingEventID, &dungeonID, &deltaMilliseconds); err != nil {
			return fmt.Errorf("scan near-duplicate death: %w", err)
		}
		logNearDuplicate(
			"companion ingest: possible duplicate death from a second installation: event %s is %dms from event %s "+
				"(same character, dungeon %s, matching run started within %s); each character should be tracked by one installation",
			newEventID, deltaMilliseconds, existingEventID, dungeonID, nearDuplicateWindow,
		)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate near-duplicate deaths: %w", err)
	}

	return nil
}

// findReviewItems loads review items in any status: a resolved item still pins its
// clientEventId to the fingerprint it was first quarantined with, so a re-upload
// with a different fingerprint is ErrEventIDConflict, never a silent reopen.
func findReviewItems(ctx context.Context, transaction pgx.Tx, clientEventIDs []string) (map[string]reviewItemRef, error) {
	rows, err := transaction.Query(ctx, `
		select client_event_id, fingerprint
		from companion_review_items
		where client_event_id = any($1::text[])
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

// upsertReviewItems quarantines needs_review events in one statement. reviews are
// already unique per clientEventId (required by ON CONFLICT DO UPDATE).
func upsertReviewItems(
	ctx context.Context,
	transaction pgx.Tx,
	batchID string,
	reviews []*plannedReview,
	runIDs map[string]string,
) error {
	if len(reviews) == 0 {
		return nil
	}

	clientEventIDs := make([]string, 0, len(reviews))
	fingerprints := make([]string, 0, len(reviews))
	reviewRunIDs := make([]string, 0, len(reviews))
	guids := make([]string, 0, len(reviews))
	reasonCodes := make([]string, 0, len(reviews))
	payloads := make([]string, 0, len(reviews))
	for _, review := range reviews {
		payload, err := json.Marshal(review.event)
		if err != nil {
			return fmt.Errorf("encode review payload: %w", err)
		}
		clientEventIDs = append(clientEventIDs, review.event.ClientEventID)
		fingerprints = append(fingerprints, review.fingerprint)
		reviewRunIDs = append(reviewRunIDs, runIDs[review.event.Run.ClientRunID])
		guids = append(guids, review.event.CharacterGUID)
		reasonCodes = append(reasonCodes, review.reasonCode)
		payloads = append(payloads, string(payload))
	}

	tag, err := transaction.Exec(ctx, `
		insert into companion_review_items (
			client_event_id, fingerprint, run_id, character_guid, reason_code, event_payload, first_batch_id, last_batch_id
		)
		select
			items.client_event_id,
			items.fingerprint,
			items.run_id::uuid,
			items.character_guid,
			items.reason_code,
			items.event_payload::jsonb,
			$7::uuid,
			$7::uuid
		from unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::text[], $6::text[])
			as items(client_event_id, fingerprint, run_id, character_guid, reason_code, event_payload)
		on conflict (client_event_id) do update set
			reason_code = excluded.reason_code,
			last_batch_id = excluded.last_batch_id,
			status = 'open',
			resolved_death_event_id = null,
			updated_at = now()
		where companion_review_items.fingerprint = excluded.fingerprint
	`, clientEventIDs, fingerprints, reviewRunIDs, guids, reasonCodes, payloads, batchID)
	if err != nil {
		return fmt.Errorf("upsert review items: %w", err)
	}
	// Backstop for the planner's fingerprint check: a stored item with a different
	// fingerprint is skipped by the WHERE above, and must never be reopened.
	if tag.RowsAffected() != int64(len(reviews)) {
		return ErrEventIDConflict
	}

	return nil
}

func resolveReviewItems(ctx context.Context, transaction pgx.Tx, batchID string, clientEventIDs []string, eventIDs []string) error {
	if len(clientEventIDs) == 0 {
		return nil
	}

	if _, err := transaction.Exec(ctx, `
		update companion_review_items items
		set status = 'resolved',
			resolved_death_event_id = resolved.event_id::uuid,
			last_batch_id = $3::uuid,
			updated_at = now()
		from unnest($1::text[], $2::text[]) as resolved(client_event_id, event_id)
		where items.client_event_id = resolved.client_event_id
	`, clientEventIDs, eventIDs, batchID); err != nil {
		return fmt.Errorf("resolve review items: %w", err)
	}

	return nil
}

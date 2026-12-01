//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"yeetcraft/backend/internal/companion"
	"yeetcraft/backend/internal/testdb"
)

// Synthetic ingest fixtures. Seeded season is bounded [2025-01-01, 2026-01-01).
const (
	ingestRunStart     = "2025-03-01T20:00:00.000000000Z"
	ingestOtherStart   = "2025-03-02T20:00:00.000000000Z"
	unseasonedRunStart = "2024-06-01T20:00:00.000000000Z"
	sebGUID            = "Player-9999-00000001"
	martinGUID         = "Player-9999-00000003"
	nikoGUID           = "Player-9999-00000006"
	unknownGUID        = "Player-9999-0000FFFF"
	unmappedMapID      = 9999
	gammaDungeonID     = "eeee0003-0000-4000-8000-000000000003"
	gammaMapID         = 9003
)

var ingestIntegrationRepo IngestRepository

func ingestRepo() IngestRepository {
	if ingestIntegrationRepo.pool == nil {
		ingestIntegrationRepo = NewIngestRepository(integrationClient.Pool())
	}
	return ingestIntegrationRepo
}

func batchID(sequence int) string {
	return fmt.Sprintf("a1000001-0001-4000-8000-%012d", sequence)
}

type eventSpec struct {
	guid      string
	start     string
	mapID     int
	death     string
	ordinal   int64
	seasonID  *string
	encounter *int
	causes    []companion.Cause
}

func makeEvent(spec eventSpec) companion.Event {
	if spec.start == "" {
		spec.start = ingestRunStart
	}
	if spec.mapID == 0 {
		spec.mapID = testdb.DungeonAlphaChallengeMapID
	}
	runID := companion.ClientRunID(spec.start, spec.mapID, 12)
	event := companion.Event{
		ClientEventID: companion.ClientEventID(runID, spec.guid, spec.death, spec.ordinal),
		CharacterGUID: spec.guid,
		DeathInstant:  spec.death,
		Ordinal:       spec.ordinal,
		Run: companion.Run{
			ClientRunID:               runID,
			ChallengeModeStartInstant: spec.start,
			ChallengeMapID:            spec.mapID,
			KeystoneLevel:             12,
			SeasonID:                  spec.seasonID,
		},
		Causes: spec.causes,
	}
	if spec.encounter != nil {
		event.Encounter = &companion.Encounter{EncounterID: *spec.encounter}
	}
	return event
}

func meleeCause(amount int64) []companion.Cause {
	creatureID := 165251
	return []companion.Cause{{Rank: 1, SourceType: "melee", CreatureID: &creatureID, Amount: amount, Overkill: 10, Confidence: "high"}}
}

// buildBatch round-trips through the wire parser so tests exercise real bodies.
func buildBatch(t *testing.T, id string, events ...companion.Event) companion.Batch {
	t.Helper()
	body, err := json.Marshal(map[string]any{"schemaVersion": 1, "batchId": id, "events": events})
	if err != nil {
		t.Fatalf("marshal batch: %v", err)
	}
	batch, err := companion.ParseBatch(body)
	if err != nil {
		t.Fatalf("parse batch: %v", err)
	}
	return batch
}

func ingest(t *testing.T, ctx context.Context, batch companion.Batch) IngestBatchResult {
	t.Helper()
	result, err := ingestRepo().IngestBatch(ctx, batch)
	if err != nil {
		t.Fatalf("IngestBatch %s: %v", batch.BatchID, err)
	}
	if len(result.Results) != len(batch.Events) {
		t.Fatalf("expected %d results, got %d", len(batch.Events), len(result.Results))
	}
	for index, eventResult := range result.Results {
		if eventResult.ClientEventID != batch.Events[index].ClientEventID {
			t.Fatalf("result %d out of order", index)
		}
	}
	return result
}

func requireOutcome(t *testing.T, result IngestEventResult, outcome string, code string) {
	t.Helper()
	if result.Outcome != outcome || result.Code != code {
		t.Fatalf("expected %s/%s, got %s/%s", outcome, code, result.Outcome, result.Code)
	}
	hasServerID := result.ServerEventID != nil && *result.ServerEventID != ""
	if (outcome == OutcomeAccepted || outcome == OutcomeDuplicate) != hasServerID {
		t.Fatalf("serverEventId presence wrong for %s: %v", outcome, result.ServerEventID)
	}
}

type cellState struct {
	Deaths   int
	Yeets    int
	Revision int
}

func readCell(t *testing.T, ctx context.Context, playerID string, seasonID string, dungeonID string) cellState {
	t.Helper()
	var state cellState
	err := integrationClient.Pool().QueryRow(ctx, `
		select
			coalesce((select deaths from player_dungeon_totals where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid), 0),
			coalesce((select yeets from player_dungeon_totals where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid), 0),
			coalesce((select revision from player_dungeon_stats where player_id = $1::uuid and season_id = $2::uuid and dungeon_id = $3::uuid), 0)
	`, playerID, seasonID, dungeonID).Scan(&state.Deaths, &state.Yeets, &state.Revision)
	if err != nil {
		t.Fatalf("read cell: %v", err)
	}
	return state
}

func countRows(t *testing.T, ctx context.Context, query string, args ...any) int {
	t.Helper()
	var count int
	if err := integrationClient.Pool().QueryRow(ctx, query, args...).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return count
}

func requireNoDrift(t *testing.T, ctx context.Context) {
	t.Helper()
	drift := countRows(t, ctx, `
		select count(*)::int from player_dungeon_stats pds
		left join player_dungeon_totals totals
			on totals.player_id = pds.player_id and totals.season_id = pds.season_id and totals.dungeon_id = pds.dungeon_id
		where pds.deaths <> coalesce(totals.deaths, 0) or pds.yeets <> coalesce(totals.yeets, 0)
	`)
	if drift != 0 {
		t.Fatalf("%d player_dungeon_stats snapshot(s) drifted from player_dungeon_totals", drift)
	}
}

func TestIngestAcceptsEventsAndDerivesTotals(t *testing.T) {
	ctx := setupIntegrationTest(t)
	encounterID := 2901

	first := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:05:00.123456789Z", causes: meleeCause(1000)})
	second := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:05:00.123456789Z", ordinal: 1, encounter: &encounterID})
	result := ingest(t, ctx, buildBatch(t, batchID(1), first, second))

	requireOutcome(t, result.Results[0], OutcomeAccepted, OutcomeAccepted)
	requireOutcome(t, result.Results[1], OutcomeAccepted, OutcomeAccepted)
	if result.Replayed {
		t.Fatal("first ingest must not be a replay")
	}

	cell := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID)
	if cell.Deaths != 5 || cell.Yeets != 1 || cell.Revision != 1 {
		t.Fatalf("expected baseline 3/1 + 2 deaths at revision 1 (one bump per batch), got %#v", cell)
	}

	var category string
	var revision int
	var encounter *int
	var diedAt string
	err := integrationClient.Pool().QueryRow(ctx, `
		select category, revision, encounter_id, death_instant
		from death_events where id = $1::uuid
	`, *result.Results[1].ServerEventID).Scan(&category, &revision, &encounter, &diedAt)
	if err != nil {
		t.Fatalf("read event: %v", err)
	}
	if category != CategoryDeath || revision != 1 || encounter == nil || *encounter != 2901 || diedAt != second.DeathInstant {
		t.Fatalf("unexpected canonical event: %s rev=%d encounter=%v instant=%s", category, revision, encounter, diedAt)
	}

	if causes := countRows(t, ctx, `select count(*)::int from death_event_causes where death_event_id = $1::uuid`, *result.Results[0].ServerEventID); causes != 1 {
		t.Fatalf("expected 1 cause row, got %d", causes)
	}
	if runs := countRows(t, ctx, `select count(*)::int from companion_runs`); runs != 1 {
		t.Fatalf("expected one shared run row, got %d", runs)
	}

	var accepted int
	var bodyFingerprint string
	if err := integrationClient.Pool().QueryRow(ctx, `
		select accepted_count, body_sha256 from companion_ingest_batches where batch_id = $1::uuid
	`, batchID(1)).Scan(&accepted, &bodyFingerprint); err != nil {
		t.Fatalf("read batch: %v", err)
	}
	if accepted != 2 || len(bodyFingerprint) != 64 {
		t.Fatalf("unexpected batch metadata accepted=%d fingerprint=%q", accepted, bodyFingerprint)
	}

	playerStats, err := integrationRepo.GetPlayerStats(ctx, testdb.PlayerSebID, testdb.SeasonID)
	if err != nil {
		t.Fatalf("GetPlayerStats: %v", err)
	}
	if playerStats.Dungeons[0].Deaths != 5 || playerStats.Dungeons[0].Revision != 1 || playerStats.TotalMistakes != 8 {
		t.Fatalf("unexpected public read after ingest: %#v", playerStats.Dungeons[0])
	}

	requireNoDrift(t, ctx)
}

func TestIngestReplayAndDuplicatesNeverChangeTotals(t *testing.T) {
	ctx := setupIntegrationTest(t)

	event := makeEvent(eventSpec{guid: martinGUID, mapID: testdb.DungeonBetaChallengeMapID, death: "2025-03-01T20:10:00.000000000Z"})
	batch := buildBatch(t, batchID(2), event)
	first := ingest(t, ctx, batch)
	requireOutcome(t, first.Results[0], OutcomeAccepted, OutcomeAccepted)
	afterFirst := readCell(t, ctx, testdb.PlayerMartinID, testdb.SeasonID, testdb.DungeonBetaID)

	replay := ingest(t, ctx, batch)
	if !replay.Replayed {
		t.Fatal("same batchId and body must replay")
	}
	requireOutcome(t, replay.Results[0], OutcomeAccepted, OutcomeAccepted)
	if *replay.Results[0].ServerEventID != *first.Results[0].ServerEventID {
		t.Fatal("replay must return the stored serverEventId")
	}

	// New batchId with the same event: per-event duplicate.
	duplicate := ingest(t, ctx, buildBatch(t, batchID(3), event))
	requireOutcome(t, duplicate.Results[0], OutcomeDuplicate, OutcomeDuplicate)
	if *duplicate.Results[0].ServerEventID != *first.Results[0].ServerEventID {
		t.Fatal("duplicate must reference the existing event")
	}

	// Same event twice inside one new batch: both duplicates of the stored row.
	twice := ingest(t, ctx, buildBatch(t, batchID(4), event, event))
	requireOutcome(t, twice.Results[0], OutcomeDuplicate, OutcomeDuplicate)
	requireOutcome(t, twice.Results[1], OutcomeDuplicate, OutcomeDuplicate)

	if after := readCell(t, ctx, testdb.PlayerMartinID, testdb.SeasonID, testdb.DungeonBetaID); after != afterFirst {
		t.Fatalf("replays/duplicates changed totals or revision: before %#v after %#v", afterFirst, after)
	}
	if afterFirst.Deaths != 3 || afterFirst.Revision != 1 {
		t.Fatalf("expected martin beta 2+1 deaths at revision 1, got %#v", afterFirst)
	}
	if events := countRows(t, ctx, `select count(*)::int from death_events`); events != 1 {
		t.Fatalf("expected one canonical event, got %d", events)
	}
}

func TestIngestNewEventTwiceInOneBatchAcceptsOnce(t *testing.T) {
	ctx := setupIntegrationTest(t)

	event := makeEvent(eventSpec{guid: nikoGUID, death: "2025-03-01T20:11:00.000000000Z"})
	result := ingest(t, ctx, buildBatch(t, batchID(5), event, event))
	requireOutcome(t, result.Results[0], OutcomeAccepted, OutcomeAccepted)
	requireOutcome(t, result.Results[1], OutcomeDuplicate, OutcomeDuplicate)

	if cell := readCell(t, ctx, testdb.PlayerNikoID, testdb.SeasonID, testdb.DungeonAlphaID); cell.Deaths != 1 || cell.Revision != 1 {
		t.Fatalf("expected exactly one counted death, got %#v", cell)
	}
}

func TestIngestBatchConflict(t *testing.T) {
	ctx := setupIntegrationTest(t)

	original := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:12:00.000000000Z"})
	ingest(t, ctx, buildBatch(t, batchID(6), original))
	before := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID)

	changed := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:13:00.000000000Z"})
	_, err := ingestRepo().IngestBatch(ctx, buildBatch(t, batchID(6), changed))
	if !errors.Is(err, ErrBatchConflict) {
		t.Fatalf("expected ErrBatchConflict, got %v", err)
	}

	if after := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID); after != before {
		t.Fatalf("batch conflict changed state: %#v -> %#v", before, after)
	}
	if events := countRows(t, ctx, `select count(*)::int from death_events`); events != 1 {
		t.Fatalf("expected the conflicting batch to insert nothing, got %d events", events)
	}
}

func TestIngestEventIDConflictRollsBackWholeBatch(t *testing.T) {
	ctx := setupIntegrationTest(t)

	original := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:14:00.000000000Z", causes: meleeCause(1000)})
	ingest(t, ctx, buildBatch(t, batchID(7), original))
	before := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID)

	// Same clientEventId (hash inputs unchanged) but different cause evidence.
	tampered := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:14:00.000000000Z", causes: meleeCause(2000)})
	if tampered.ClientEventID != original.ClientEventID {
		t.Fatal("test setup: clientEventId must match")
	}
	fresh := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:15:00.000000000Z"})

	_, err := ingestRepo().IngestBatch(ctx, buildBatch(t, batchID(8), fresh, tampered))
	if !errors.Is(err, ErrEventIDConflict) {
		t.Fatalf("expected ErrEventIDConflict, got %v", err)
	}

	if after := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID); after != before {
		t.Fatalf("event conflict leaked changes: %#v -> %#v", before, after)
	}
	if count := countRows(t, ctx, `select count(*)::int from death_events where client_event_id = $1`, fresh.ClientEventID); count != 0 {
		t.Fatal("earlier event in the conflicting batch must be rolled back")
	}
	if count := countRows(t, ctx, `select count(*)::int from companion_ingest_batches where batch_id = $1::uuid`, batchID(8)); count != 0 {
		t.Fatal("conflicting batch must not be stored")
	}

	// The same clientEventId held in quarantine with a different fingerprint conflicts too.
	quarantined := makeEvent(eventSpec{guid: unknownGUID, death: "2025-03-01T20:16:00.000000000Z", causes: meleeCause(1)})
	ingest(t, ctx, buildBatch(t, batchID(9), quarantined))
	quarantinedTampered := makeEvent(eventSpec{guid: unknownGUID, death: "2025-03-01T20:16:00.000000000Z", causes: meleeCause(2)})
	if _, err := ingestRepo().IngestBatch(ctx, buildBatch(t, batchID(10), quarantinedTampered)); !errors.Is(err, ErrEventIDConflict) {
		t.Fatalf("expected quarantine fingerprint conflict, got %v", err)
	}
}

func TestIngestUnknownGUIDIsQuarantinedThenResolvable(t *testing.T) {
	ctx := setupIntegrationTest(t)
	playersBefore := countRows(t, ctx, `select count(*)::int from players`)
	charactersBefore := countRows(t, ctx, `select count(*)::int from characters`)
	before := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID)

	event := makeEvent(eventSpec{guid: unknownGUID, death: "2025-03-01T20:20:00.000000000Z"})
	result := ingest(t, ctx, buildBatch(t, batchID(11), event))
	requireOutcome(t, result.Results[0], OutcomeNeedsReview, ReviewUnknownCharacter)

	var status, reason, payload string
	if err := integrationClient.Pool().QueryRow(ctx, `
		select status, reason_code, event_payload::text from companion_review_items where client_event_id = $1
	`, event.ClientEventID).Scan(&status, &reason, &payload); err != nil {
		t.Fatalf("read review item: %v", err)
	}
	if status != "open" || reason != ReviewUnknownCharacter || !strings.Contains(payload, unknownGUID) {
		t.Fatalf("unexpected review item %s/%s", status, reason)
	}
	if countRows(t, ctx, `select count(*)::int from death_events`) != 0 ||
		countRows(t, ctx, `select count(*)::int from players`) != playersBefore ||
		countRows(t, ctx, `select count(*)::int from characters`) != charactersBefore {
		t.Fatal("unknown GUID must not create events, players, or characters")
	}

	// Re-upload while still unknown: still needs_review, never duplicate.
	again := ingest(t, ctx, buildBatch(t, batchID(12), event))
	requireOutcome(t, again.Results[0], OutcomeNeedsReview, ReviewUnknownCharacter)

	// Operator maps the GUID; the next upload resolves the quarantined event.
	characterID := testdb.SeededCharacters[1].ID
	if _, err := integrationClient.Pool().Exec(ctx, `update characters set guid = $1 where id = $2::uuid`, unknownGUID, characterID); err != nil {
		t.Fatalf("map guid: %v", err)
	}
	t.Cleanup(func() {
		_, _ = integrationClient.Pool().Exec(context.Background(), `update characters set guid = $1 where id = $2::uuid`,
			testdb.SeededCharacters[1].GUID, characterID)
	})

	resolved := ingest(t, ctx, buildBatch(t, batchID(13), event))
	requireOutcome(t, resolved.Results[0], OutcomeAccepted, OutcomeAccepted)
	if err := integrationClient.Pool().QueryRow(ctx, `
		select status from companion_review_items where client_event_id = $1
	`, event.ClientEventID).Scan(&status); err != nil || status != "resolved" {
		t.Fatalf("expected review item resolved, got %q err=%v", status, err)
	}
	if after := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID); after.Deaths != before.Deaths+1 || after.Revision != before.Revision+1 {
		t.Fatalf("expected one accepted death after mapping: %#v -> %#v", before, after)
	}
}

func TestIngestUnmappedChallengeMapNeverCreatesDungeon(t *testing.T) {
	ctx := setupIntegrationTest(t)
	dungeonsBefore := countRows(t, ctx, `select count(*)::int from dungeons`)

	event := makeEvent(eventSpec{guid: sebGUID, mapID: unmappedMapID, death: "2025-03-01T20:21:00.000000000Z"})
	result := ingest(t, ctx, buildBatch(t, batchID(14), event))
	requireOutcome(t, result.Results[0], OutcomeNeedsReview, ReviewUnmappedChallengeMap)

	if countRows(t, ctx, `select count(*)::int from dungeons`) != dungeonsBefore {
		t.Fatal("unmapped map id must never create a dungeon")
	}
	if countRows(t, ctx, `select count(*)::int from companion_review_items where reason_code = 'unmapped_challenge_map'`) != 1 {
		t.Fatal("expected a persisted unmapped_challenge_map review item")
	}
}

func TestIngestSeasonNeedsReviewAndMixedOrdering(t *testing.T) {
	ctx := setupIntegrationTest(t)

	if _, err := integrationClient.Pool().Exec(ctx, `
		insert into dungeons (id, name, short_name, challenge_map_id) values ($1::uuid, 'Test Dungeon Gamma', 'Gamma', $2)
	`, gammaDungeonID, gammaMapID); err != nil {
		t.Fatalf("insert out-of-pool dungeon: %v", err)
	}
	cleanupDungeon(t, gammaDungeonID)

	isolationHint := testdb.IsolationSeasonID
	seededHint := testdb.SeasonID
	noSeason := makeEvent(eventSpec{guid: sebGUID, start: unseasonedRunStart, death: "2024-06-01T20:01:00.000000000Z"})
	staleHint := makeEvent(eventSpec{guid: sebGUID, start: ingestOtherStart, death: "2025-03-02T20:01:00.000000000Z", seasonID: &isolationHint})
	outOfPool := makeEvent(eventSpec{guid: sebGUID, mapID: gammaMapID, death: "2025-03-01T20:22:00.000000000Z"})
	matchingHint := makeEvent(eventSpec{guid: sebGUID, start: ingestOtherStart, death: "2025-03-02T20:02:00.000000000Z", seasonID: &seededHint})
	badHash := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:23:00.000000000Z"})
	badHash.ClientEventID = "sha256:" + strings.Repeat("ab", 32)
	beforeStart := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T19:00:00.000000000Z"})

	result := ingest(t, ctx, buildBatch(t, batchID(15), noSeason, staleHint, outOfPool, matchingHint, badHash, beforeStart))
	requireOutcome(t, result.Results[0], OutcomeNeedsReview, ReviewSeasonNeedsReview)
	requireOutcome(t, result.Results[1], OutcomeNeedsReview, ReviewSeasonNeedsReview)
	requireOutcome(t, result.Results[2], OutcomeNeedsReview, ReviewSeasonNeedsReview)
	requireOutcome(t, result.Results[3], OutcomeAccepted, OutcomeAccepted)
	requireOutcome(t, result.Results[4], OutcomeRejected, companion.RejectInvalidClientEventID)
	requireOutcome(t, result.Results[5], OutcomeRejected, companion.RejectDeathBeforeRunStart)

	if count := countRows(t, ctx, `select count(*)::int from companion_review_items where reason_code = 'season_needs_review'`); count != 3 {
		t.Fatalf("expected 3 season review items, got %d", count)
	}
	if count := countRows(t, ctx, `select count(*)::int from death_events`); count != 1 {
		t.Fatalf("rejected and needs_review events must not be canonical, got %d events", count)
	}

	var counts [4]int
	if err := integrationClient.Pool().QueryRow(ctx, `
		select accepted_count, duplicate_count, needs_review_count, rejected_count
		from companion_ingest_batches where batch_id = $1::uuid
	`, batchID(15)).Scan(&counts[0], &counts[1], &counts[2], &counts[3]); err != nil {
		t.Fatalf("read batch counts: %v", err)
	}
	if counts != [4]int{1, 0, 3, 2} {
		t.Fatalf("unexpected stored outcome counts: %v", counts)
	}
}

func TestIngestDatabaseFailureRollsBackEverything(t *testing.T) {
	ctx := setupIntegrationTest(t)
	before := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID)

	valid := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:30:00.000000000Z"})
	broken := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:31:00.000000000Z"})
	// Bypass the wire parser so the database CHECK (<= 64 bytes) fails mid-batch.
	tooLong := strings.Repeat("x", 65)
	broken.Causes = []companion.Cause{{Rank: 1, SourceType: "environmental", EnvironmentalType: &tooLong, Confidence: "low"}}
	batch := buildBatch(t, batchID(16), valid, valid)
	batch.Events[1] = broken

	if _, err := ingestRepo().IngestBatch(ctx, batch); err == nil {
		t.Fatal("expected a database failure")
	} else if errors.Is(err, ErrBatchConflict) || errors.Is(err, ErrEventIDConflict) {
		t.Fatalf("expected a transient database error, got %v", err)
	}

	if after := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID); after != before {
		t.Fatalf("failed batch changed aggregates: %#v -> %#v", before, after)
	}
	for _, table := range []string{"death_events", "death_event_causes", "companion_runs", "companion_ingest_batches", "companion_review_items"} {
		if count := countRows(t, ctx, `select count(*)::int from `+table); count != 0 {
			t.Fatalf("expected %s to be rolled back, got %d rows", table, count)
		}
	}

	// A retry of the valid part with the same batchId is not blocked by the failed attempt.
	retry := ingest(t, ctx, buildBatch(t, batchID(16), valid))
	requireOutcome(t, retry.Results[0], OutcomeAccepted, OutcomeAccepted)
}

func TestIngestConcurrentInstallationsCountEachDeathOnce(t *testing.T) {
	ctx := setupIntegrationTest(t)

	events := []companion.Event{
		makeEvent(eventSpec{guid: martinGUID, death: "2025-03-01T20:40:00.000000000Z"}),
		makeEvent(eventSpec{guid: martinGUID, death: "2025-03-01T20:41:00.000000000Z"}),
		makeEvent(eventSpec{guid: nikoGUID, death: "2025-03-01T20:42:00.000000000Z"}),
	}
	reversed := []companion.Event{events[2], events[1], events[0]}

	const installations = 4
	var waitGroup sync.WaitGroup
	errs := make(chan error, installations)
	for installation := 0; installation < installations; installation++ {
		ordered := events
		if installation%2 == 1 {
			ordered = reversed
		}
		batch := buildBatch(t, batchID(100+installation), ordered...)
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			_, err := ingestRepo().IngestBatch(context.Background(), batch)
			errs <- err
		}()
	}
	waitGroup.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ingest failed: %v", err)
		}
	}

	if count := countRows(t, ctx, `select count(*)::int from death_events`); count != 3 {
		t.Fatalf("expected 3 canonical events, got %d", count)
	}
	if count := countRows(t, ctx, `select coalesce(sum(accepted_count), 0)::int from companion_ingest_batches`); count != 3 {
		t.Fatalf("expected exactly 3 accepted results across installations, got %d", count)
	}
	martin := readCell(t, ctx, testdb.PlayerMartinID, testdb.SeasonID, testdb.DungeonAlphaID)
	if martin.Deaths != 3 {
		t.Fatalf("expected martin alpha 1 + 2 deaths, got %#v", martin)
	}
	requireNoDrift(t, ctx)
}

func TestIngestFullBatchUsesBulkWrites(t *testing.T) {
	ctx := setupIntegrationTest(t)

	events := make([]companion.Event, 0, companion.MaxEvents)
	for index := 0; index < companion.MaxEvents; index++ {
		guid := sebGUID
		if index%2 == 1 {
			guid = martinGUID
		}
		events = append(events, makeEvent(eventSpec{
			guid:    guid,
			start:   ingestOtherStart,
			death:   fmt.Sprintf("2025-03-02T21:%02d:%02d.000000000Z", index/60, index%60),
			ordinal: int64(index % 3),
			causes:  meleeCause(int64(index)),
		}))
	}
	result := ingest(t, ctx, buildBatch(t, batchID(400), events...))
	for index, eventResult := range result.Results {
		if eventResult.Outcome != OutcomeAccepted || eventResult.ServerEventID == nil {
			t.Fatalf("event %d: expected accepted with id, got %#v", index, eventResult)
		}
	}

	if count := countRows(t, ctx, `select count(*)::int from death_events`); count != companion.MaxEvents {
		t.Fatalf("expected %d events, got %d", companion.MaxEvents, count)
	}
	if count := countRows(t, ctx, `select count(*)::int from death_event_causes`); count != companion.MaxEvents {
		t.Fatalf("expected %d causes, got %d", companion.MaxEvents, count)
	}
	if seb := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID); seb.Deaths != 3+250 || seb.Revision != 1 {
		t.Fatalf("expected seb alpha 3+250 deaths at revision 1, got %#v", seb)
	}
	requireNoDrift(t, ctx)
}

func TestCanonicalEventsBlockCascadingDeletes(t *testing.T) {
	ctx := setupIntegrationTest(t)

	accepted := ingest(t, ctx, buildBatch(t, batchID(401), makeEvent(eventSpec{guid: nikoGUID, death: "2025-03-01T23:00:00.000000000Z"})))
	if _, err := NewCorrectionsRepository(integrationClient.Pool()).ApplyCorrection(ctx, CorrectionRequest{
		DeathEventID: *accepted.Results[0].ServerEventID, IdempotencyKey: "00000000-0000-4000-8000-00000000d001",
		Actor: "website-operator", ExpectedEventRevision: 1, ToCategory: CategoryYeet,
	}); err != nil {
		t.Fatalf("correction: %v", err)
	}

	for name, statement := range map[string]string{
		"season dungeon link": `delete from season_dungeons where season_id = '` + testdb.SeasonID + `'::uuid and dungeon_id = '` + testdb.DungeonAlphaID + `'::uuid`,
		"season":              `delete from seasons where id = '` + testdb.SeasonID + `'::uuid`,
		"player":              `delete from players where id = '` + testdb.PlayerNikoID + `'::uuid`,
		"death event":         `delete from death_events where id = '` + *accepted.Results[0].ServerEventID + `'::uuid`,
	} {
		_, err := integrationClient.Pool().Exec(ctx, statement)
		if !isPostgresCode(err, "23503") {
			t.Fatalf("deleting a %s with ingested history must fail with 23503, got %v", name, err)
		}
	}

	if events := countRows(t, ctx, `select count(*)::int from death_events`); events != 1 {
		t.Fatalf("expected the event to survive, got %d", events)
	}
	if audits := countRows(t, ctx, `select count(*)::int from death_event_corrections`); audits != 1 {
		t.Fatalf("expected the audit row to survive, got %d", audits)
	}
}

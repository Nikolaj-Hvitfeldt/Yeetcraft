//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"yeetcraft/backend/internal/companion"
	"yeetcraft/backend/internal/testdb"
)

// Phase 5 website review: event feed, review queue, and quarantine resolution.

func reviewRepo() ReviewRepository {
	return NewReviewRepository(integrationClient.Pool())
}

func spellCause(spellID int) []companion.Cause {
	return []companion.Cause{{Rank: 1, SourceType: "spell", SpellID: &spellID, Amount: 120000, Overkill: 5000, Confidence: "medium"}}
}

func clearCharacterGUID(t *testing.T, ctx context.Context, character testdb.SeededCharacter) {
	t.Helper()
	if _, err := integrationClient.Pool().Exec(ctx, `update characters set guid = null where id = $1::uuid`, character.ID); err != nil {
		t.Fatalf("clear guid: %v", err)
	}
	t.Cleanup(func() {
		_, _ = integrationClient.Pool().Exec(context.Background(), `update characters set guid = $2 where id = $1::uuid`, character.ID, character.GUID)
	})
}

func clearDungeonMapID(t *testing.T, ctx context.Context, dungeonID string, mapID int) {
	t.Helper()
	if _, err := integrationClient.Pool().Exec(ctx, `update dungeons set challenge_map_id = null where id = $1::uuid`, dungeonID); err != nil {
		t.Fatalf("clear map id: %v", err)
	}
	t.Cleanup(func() {
		_, _ = integrationClient.Pool().Exec(context.Background(), `update dungeons set challenge_map_id = $2 where id = $1::uuid`, dungeonID, mapID)
	})
}

func listOpenItems(t *testing.T, ctx context.Context) ReviewQueue {
	t.Helper()
	queue, err := reviewRepo().ListReviewItems(ctx, ReviewItemFilter{})
	if err != nil {
		t.Fatalf("ListReviewItems: %v", err)
	}
	return queue
}

func requireItemStatus(t *testing.T, ctx context.Context, clientEventID string, status string, reason string) {
	t.Helper()
	var gotStatus, gotReason string
	if err := integrationClient.Pool().QueryRow(ctx, `
		select status, reason_code from companion_review_items where client_event_id = $1
	`, clientEventID).Scan(&gotStatus, &gotReason); err != nil {
		t.Fatalf("read review item: %v", err)
	}
	if gotStatus != status || gotReason != reason {
		t.Fatalf("expected review item %s/%s, got %s/%s", status, reason, gotStatus, gotReason)
	}
}

func TestDeathEventFeedFiltersPagesAndHidesGUIDs(t *testing.T) {
	ctx := setupIntegrationTest(t)
	encounterID := 2093
	sebFirst := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:10:00.000000000Z", causes: spellCause(1234), encounter: &encounterID})
	sebSecond := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:20:00.000000000Z", causes: meleeCause(9000)})
	martin := makeEvent(eventSpec{guid: martinGUID, mapID: testdb.DungeonBetaChallengeMapID, death: "2025-03-01T20:30:00.000000000Z"})
	result := ingest(t, ctx, buildBatch(t, batchID(300), sebFirst, sebSecond, martin))
	for _, eventResult := range result.Results {
		requireOutcome(t, eventResult, OutcomeAccepted, OutcomeAccepted)
	}
	sebFirstID := *result.Results[0].ServerEventID

	if _, err := correctionsRepo().ApplyCorrection(ctx, CorrectionRequest{
		DeathEventID: sebFirstID, IdempotencyKey: correctionKeyA, Actor: "website-operator",
		ExpectedEventRevision: 1, ToCategory: CategoryYeet,
	}); err != nil {
		t.Fatalf("correction: %v", err)
	}

	all, err := reviewRepo().ListDeathEvents(ctx, DeathEventFilter{SeasonID: testdb.SeasonID})
	if err != nil {
		t.Fatalf("ListDeathEvents: %v", err)
	}
	if len(all.Events) != 3 || all.NextCursor != nil {
		t.Fatalf("expected 3 events and no cursor, got %d", len(all.Events))
	}
	if all.Events[0].DeathInstant != martin.DeathInstant || all.Events[2].ServerEventID != sebFirstID {
		t.Fatal("events must be newest first")
	}

	first := all.Events[2]
	if first.Category != CategoryYeet || first.Revision != 2 || first.LastCorrection == nil ||
		first.LastCorrection.FromCategory != CategoryDeath || first.LastCorrection.ToCategory != CategoryYeet {
		t.Fatalf("expected corrected event with revision 2, got %#v", first)
	}
	if first.PrimaryCause == nil || first.PrimaryCause.SourceType != "spell" || first.PrimaryCause.SpellID == nil || *first.PrimaryCause.SpellID != 1234 {
		t.Fatalf("expected rank-1 spell cause, got %#v", first.PrimaryCause)
	}
	if first.EncounterID == nil || *first.EncounterID != encounterID || first.Run.KeystoneLevel != 12 ||
		first.Player.ID != testdb.PlayerSebID || first.Dungeon.ID != testdb.DungeonAlphaID || first.Character.Name != "Testchar A1" {
		t.Fatalf("unexpected event context %#v", first)
	}

	encoded, err := json.Marshal(all)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(encoded), "Player-9999") || strings.Contains(strings.ToLower(string(encoded)), "guid") {
		t.Fatal("event feed must never expose character GUIDs")
	}

	byPlayer, err := reviewRepo().ListDeathEvents(ctx, DeathEventFilter{PlayerID: testdb.PlayerMartinID})
	if err != nil || len(byPlayer.Events) != 1 || byPlayer.Events[0].Player.ID != testdb.PlayerMartinID {
		t.Fatalf("player filter: %v %#v", err, byPlayer)
	}
	byDungeon, err := reviewRepo().ListDeathEvents(ctx, DeathEventFilter{DungeonID: testdb.DungeonAlphaID})
	if err != nil || len(byDungeon.Events) != 2 {
		t.Fatalf("dungeon filter: %v %d", err, len(byDungeon.Events))
	}
	yeets, err := reviewRepo().ListDeathEvents(ctx, DeathEventFilter{Category: CategoryYeet})
	if err != nil || len(yeets.Events) != 1 || yeets.Events[0].ServerEventID != sebFirstID {
		t.Fatalf("category filter: %v %#v", err, yeets)
	}
	otherSeason, err := reviewRepo().ListDeathEvents(ctx, DeathEventFilter{SeasonID: testdb.IsolationSeasonID})
	if err != nil || len(otherSeason.Events) != 0 {
		t.Fatalf("season filter: %v %d", err, len(otherSeason.Events))
	}

	// Keyset paging visits every event exactly once.
	seen := map[string]bool{}
	var before *EventCursor
	for page := 0; page < 5; page++ {
		result, err := reviewRepo().ListDeathEvents(ctx, DeathEventFilter{Limit: 1, Before: before})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		for _, event := range result.Events {
			if seen[event.ServerEventID] {
				t.Fatalf("event %s returned twice", event.ServerEventID)
			}
			seen[event.ServerEventID] = true
		}
		if result.NextCursor == nil {
			break
		}
		cursor, err := DecodeEventCursor(*result.NextCursor)
		if err != nil {
			t.Fatalf("decode cursor: %v", err)
		}
		before = &cursor
	}
	if len(seen) != 3 {
		t.Fatalf("paging returned %d events, want 3", len(seen))
	}

	single, err := reviewRepo().GetDeathEvent(ctx, sebFirstID)
	if err != nil || single.Revision != 2 || single.Category != CategoryYeet {
		t.Fatalf("GetDeathEvent: %v %#v", err, single)
	}
	if _, err := reviewRepo().GetDeathEvent(ctx, "eeee0009-0000-4000-8000-000000000001"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// The website flow: read the event revision from the feed, correct with it.
func TestReviewCorrectionsKeepTotalsConsistent(t *testing.T) {
	ctx := setupIntegrationTest(t)
	eventID := ingestOneSebAlphaDeath(t, ctx, 310, "2025-03-01T21:00:00.000000000Z")
	start := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID)

	correct := func(key string, toCategory string) CorrectionResult {
		t.Helper()
		event, err := reviewRepo().GetDeathEvent(ctx, eventID)
		if err != nil {
			t.Fatalf("GetDeathEvent: %v", err)
		}
		result, err := correctionsRepo().ApplyCorrection(ctx, CorrectionRequest{
			DeathEventID: eventID, IdempotencyKey: key, Actor: "website-operator",
			ExpectedEventRevision: event.Revision, ToCategory: toCategory,
		})
		if err != nil {
			t.Fatalf("%s: %v", toCategory, err)
		}
		return result
	}

	toYeet := correct(correctionKeyA, CategoryYeet)
	if toYeet.Aggregate.Deaths != start.Deaths-1 || toYeet.Aggregate.Yeets != start.Yeets+1 ||
		toYeet.Aggregate.TotalMistakes != start.Deaths+start.Yeets {
		t.Fatalf("death -> yeet must move one count and keep the total: %#v", toYeet.Aggregate)
	}
	toDeath := correct(correctionKeyB, CategoryDeath)
	if toDeath.Aggregate.Deaths != start.Deaths || toDeath.Aggregate.Yeets != start.Yeets {
		t.Fatalf("death -> yeet -> death must restore totals: %#v", toDeath.Aggregate)
	}
	toIgnored := correct(correctionKeyC, CategoryIgnored)
	if toIgnored.Aggregate.Deaths != start.Deaths-1 || toIgnored.Aggregate.Yeets != start.Yeets ||
		toIgnored.Aggregate.TotalMistakes != start.Deaths+start.Yeets-1 {
		t.Fatalf("ignored event must leave the totals: %#v", toIgnored.Aggregate)
	}

	// Leaderboard reads agree with the cell.
	leaderboard, err := NewStatsRepository(integrationClient.Pool()).ListDungeonLeaderboard(ctx, testdb.SeasonID, testdb.DungeonAlphaID)
	if err != nil {
		t.Fatalf("ListDungeonLeaderboard: %v", err)
	}
	for _, entry := range leaderboard.Leaderboard {
		if entry.PlayerID == testdb.PlayerSebID && (entry.Deaths != start.Deaths-1 || entry.Yeets != start.Yeets) {
			t.Fatalf("leaderboard out of sync with corrections: %#v", entry)
		}
	}

	// A correction built from an outdated read is rejected and changes nothing.
	before := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID)
	_, err = correctionsRepo().ApplyCorrection(ctx, CorrectionRequest{
		DeathEventID: eventID, IdempotencyKey: correctionKeyD, Actor: "website-operator",
		ExpectedEventRevision: 2, ToCategory: CategoryYeet,
	})
	var stale *StaleEventRevisionError
	if !errors.As(err, &stale) || stale.CurrentRevision != 4 {
		t.Fatalf("expected stale_event_revision (current 4), got %v", err)
	}
	if after := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID); after != before {
		t.Fatalf("stale correction must not change the cell: %#v -> %#v", before, after)
	}
	if event, _ := reviewRepo().GetDeathEvent(ctx, eventID); event.Category != CategoryIgnored || event.Revision != 4 {
		t.Fatalf("stale correction must not change the event: %#v", event)
	}
}

func TestReviewAssignCharacterAcceptsEveryHeldDeathForTheGUID(t *testing.T) {
	ctx := setupIntegrationTest(t)
	target := testdb.SeededCharacters[1] // Seb's second character
	clearCharacterGUID(t, ctx, target)
	playersBefore := countRows(t, ctx, `select count(*)::int from players`)
	charactersBefore := countRows(t, ctx, `select count(*)::int from characters`)
	before := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID)

	first := makeEvent(eventSpec{guid: unknownGUID, death: "2025-03-01T20:40:00.000000000Z", causes: spellCause(4321)})
	second := makeEvent(eventSpec{guid: unknownGUID, death: "2025-03-01T20:41:00.000000000Z"})
	result := ingest(t, ctx, buildBatch(t, batchID(320), first, second))
	requireOutcome(t, result.Results[0], OutcomeNeedsReview, ReviewUnknownCharacter)
	requireOutcome(t, result.Results[1], OutcomeNeedsReview, ReviewUnknownCharacter)

	queue := listOpenItems(t, ctx)
	if len(queue.Items) != 2 || queue.OpenCounts[ReviewUnknownCharacter] != 2 {
		t.Fatalf("expected 2 open unknown_character items, got %d / %v", len(queue.Items), queue.OpenCounts)
	}
	item := queue.Items[0]
	if item.CharacterGUID != unknownGUID || item.Character != nil || item.Dungeon == nil || item.Dungeon.ID != testdb.DungeonAlphaID ||
		item.Run.ChallengeMapID != testdb.DungeonAlphaChallengeMapID || item.Status != ReviewStatusOpen {
		t.Fatalf("unexpected review item view %#v", item)
	}
	assignable := false
	for _, character := range queue.AssignableCharacters {
		if character.ID == target.ID && character.PlayerID == testdb.PlayerSebID {
			assignable = true
		}
	}
	if !assignable {
		t.Fatalf("character without GUID must be assignable: %#v", queue.AssignableCharacters)
	}

	// A character that already has a different GUID is refused; nothing changes.
	if _, err := reviewRepo().AssignReviewCharacter(ctx, item.ID, testdb.SeededCharacters[0].ID); !errors.Is(err, ErrCharacterHasGUID) {
		t.Fatalf("expected ErrCharacterHasGUID, got %v", err)
	}
	if _, err := reviewRepo().AssignReviewCharacter(ctx, item.ID, "eeee0004-0000-4000-8000-0000000000ff"); !errors.Is(err, ErrCharacterNotFound) {
		t.Fatalf("expected ErrCharacterNotFound, got %v", err)
	}
	if _, err := reviewRepo().AssignReviewCharacter(ctx, "eeee0009-0000-4000-8000-000000000001", target.ID); !errors.Is(err, ErrReviewItemNotFound) {
		t.Fatalf("expected ErrReviewItemNotFound, got %v", err)
	}
	if got := listOpenItems(t, ctx); len(got.Items) != 2 {
		t.Fatalf("refused assignment must leave both items open, got %d", len(got.Items))
	}

	results, err := reviewRepo().AssignReviewCharacter(ctx, item.ID, target.ID)
	if err != nil {
		t.Fatalf("AssignReviewCharacter: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected both held deaths re-evaluated, got %#v", results)
	}
	for _, reprocessed := range results {
		if reprocessed.Outcome != OutcomeAccepted || reprocessed.ServerEventID == nil {
			t.Fatalf("expected accepted, got %#v", reprocessed)
		}
	}
	requireItemStatus(t, ctx, first.ClientEventID, ReviewStatusResolved, ReviewUnknownCharacter)
	requireItemStatus(t, ctx, second.ClientEventID, ReviewStatusResolved, ReviewUnknownCharacter)
	if after := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID); after.Deaths != before.Deaths+2 || after.Revision != before.Revision+1 {
		t.Fatalf("expected two accepted deaths and one revision bump: %#v -> %#v", before, after)
	}
	if countRows(t, ctx, `select count(*)::int from players`) != playersBefore ||
		countRows(t, ctx, `select count(*)::int from characters`) != charactersBefore {
		t.Fatal("resolution must never create players or characters")
	}
	if countRows(t, ctx, `select count(*)::int from death_events where character_id = $1::uuid`, target.ID) != 2 {
		t.Fatal("accepted events must belong to the chosen character")
	}

	// Idempotent: repeating the assignment changes nothing; the companion's resend is a duplicate.
	again, err := reviewRepo().AssignReviewCharacter(ctx, item.ID, target.ID)
	if err != nil || len(again) != 0 {
		t.Fatalf("repeat assignment: %v %#v", err, again)
	}
	resend := ingest(t, ctx, buildBatch(t, batchID(321), first))
	requireOutcome(t, resend.Results[0], OutcomeDuplicate, OutcomeDuplicate)
	var firstEventID string
	if err := integrationClient.Pool().QueryRow(ctx, `select id::text from death_events where client_event_id = $1`, first.ClientEventID).Scan(&firstEventID); err != nil {
		t.Fatalf("read accepted event: %v", err)
	}
	if *resend.Results[0].ServerEventID != firstEventID {
		t.Fatal("resend must resolve to the same canonical event")
	}

	resolved, err := reviewRepo().ListReviewItems(ctx, ReviewItemFilter{Status: ReviewStatusResolved})
	if err != nil || len(resolved.Items) != 2 || resolved.Items[0].ResolvedEventID == nil || resolved.Items[0].Character == nil ||
		resolved.Items[0].Character.ID != target.ID {
		t.Fatalf("resolved items must stay visible with their event: %v %#v", err, resolved.Items)
	}
}

func TestReviewAssignCharacterRefusesAGUIDAlreadyOnAnotherCharacter(t *testing.T) {
	ctx := setupIntegrationTest(t)
	target := testdb.SeededCharacters[1]
	clearCharacterGUID(t, ctx, target)

	event := makeEvent(eventSpec{guid: unknownGUID, death: "2025-03-01T20:42:00.000000000Z"})
	ingest(t, ctx, buildBatch(t, batchID(330), event))
	item := listOpenItems(t, ctx).Items[0]

	// Someone linked the GUID to another character out of band.
	other := testdb.SeededCharacters[3]
	if _, err := integrationClient.Pool().Exec(ctx, `update characters set guid = $2 where id = $1::uuid`, other.ID, unknownGUID); err != nil {
		t.Fatalf("link guid: %v", err)
	}
	t.Cleanup(func() {
		_, _ = integrationClient.Pool().Exec(context.Background(), `update characters set guid = $2 where id = $1::uuid`, other.ID, other.GUID)
	})

	if _, err := reviewRepo().AssignReviewCharacter(ctx, item.ID, target.ID); !errors.Is(err, ErrGUIDAlreadyAssigned) {
		t.Fatalf("expected ErrGUIDAlreadyAssigned, got %v", err)
	}
	requireItemStatus(t, ctx, event.ClientEventID, ReviewStatusOpen, ReviewUnknownCharacter)

	// Re-checking accepts it for the character that actually owns the GUID.
	results, err := reviewRepo().ReprocessReviewItems(ctx, []string{item.ID})
	if err != nil || len(results) != 1 || results[0].Outcome != OutcomeAccepted {
		t.Fatalf("reprocess: %v %#v", err, results)
	}
	if countRows(t, ctx, `select count(*)::int from death_events where character_id = $1::uuid`, other.ID) != 1 {
		t.Fatal("event must belong to the GUID owner")
	}
}

func TestReviewAssignDungeonFollowsIngestPrecedence(t *testing.T) {
	ctx := setupIntegrationTest(t)
	clearDungeonMapID(t, ctx, testdb.DungeonAlphaID, testdb.DungeonAlphaChallengeMapID)
	target := testdb.SeededCharacters[1]
	clearCharacterGUID(t, ctx, target)
	dungeonsBefore := countRows(t, ctx, `select count(*)::int from dungeons`)

	known := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:50:00.000000000Z"})
	unknown := makeEvent(eventSpec{guid: unknownGUID, death: "2025-03-01T20:51:00.000000000Z"})
	result := ingest(t, ctx, buildBatch(t, batchID(340), known, unknown))
	requireOutcome(t, result.Results[0], OutcomeNeedsReview, ReviewUnmappedChallengeMap)
	requireOutcome(t, result.Results[1], OutcomeNeedsReview, ReviewUnknownCharacter)

	queue := listOpenItems(t, ctx)
	var unmappedItem, unknownItem ReviewItemView
	for _, item := range queue.Items {
		switch item.ReasonCode {
		case ReviewUnmappedChallengeMap:
			unmappedItem = item
		case ReviewUnknownCharacter:
			unknownItem = item
		}
	}
	if unmappedItem.Dungeon != nil || unmappedItem.Character == nil || unmappedItem.Character.PlayerID != testdb.PlayerSebID {
		t.Fatalf("unmapped item must show no dungeon and its known character: %#v", unmappedItem)
	}
	assignable := false
	for _, dungeon := range queue.AssignableDungeons {
		assignable = assignable || dungeon.ID == testdb.DungeonAlphaID
	}
	if !assignable {
		t.Fatal("dungeon without challenge map id must be assignable")
	}

	if _, err := reviewRepo().AssignReviewDungeon(ctx, unmappedItem.ID, testdb.DungeonBetaID); !errors.Is(err, ErrDungeonHasMapID) {
		t.Fatalf("expected ErrDungeonHasMapID, got %v", err)
	}

	results, err := reviewRepo().AssignReviewDungeon(ctx, unmappedItem.ID, testdb.DungeonAlphaID)
	if err != nil {
		t.Fatalf("AssignReviewDungeon: %v", err)
	}
	outcomes := map[string]ReprocessResult{}
	for _, reprocessed := range results {
		outcomes[reprocessed.ReviewItemID] = reprocessed
	}
	if outcomes[unmappedItem.ID].Outcome != OutcomeAccepted {
		t.Fatalf("mapped dungeon must accept the known character's death: %#v", results)
	}
	if outcomes[unknownItem.ID].Outcome != OutcomeNeedsReview || outcomes[unknownItem.ID].Code != ReviewUnknownCharacter {
		t.Fatalf("unknown GUID must stay held: %#v", results)
	}
	requireItemStatus(t, ctx, unknown.ClientEventID, ReviewStatusOpen, ReviewUnknownCharacter)
	if countRows(t, ctx, `select count(*)::int from dungeons`) != dungeonsBefore {
		t.Fatal("resolution must never create dungeons")
	}

	if _, err := reviewRepo().AssignReviewCharacter(ctx, unknownItem.ID, target.ID); err != nil {
		t.Fatalf("AssignReviewCharacter: %v", err)
	}
	if got := listOpenItems(t, ctx); len(got.Items) != 0 {
		t.Fatalf("expected empty queue, got %#v", got.Items)
	}
}

func TestReviewReprocessNeverDropsAHeldItem(t *testing.T) {
	ctx := setupIntegrationTest(t)
	event := makeEvent(eventSpec{guid: sebGUID, start: unseasonedRunStart, death: "2024-06-01T20:05:00.000000000Z"})
	result := ingest(t, ctx, buildBatch(t, batchID(350), event))
	requireOutcome(t, result.Results[0], OutcomeNeedsReview, ReviewSeasonNeedsReview)
	beforeRecheck := listOpenItems(t, ctx).Items[0]

	// Nothing fixed: re-check keeps the item open with the same reason.
	results, err := reviewRepo().ReprocessReviewItems(ctx, nil)
	if err != nil || len(results) != 1 || results[0].Outcome != OutcomeNeedsReview || results[0].Code != ReviewSeasonNeedsReview {
		t.Fatalf("reprocess without a fix: %v %#v", err, results)
	}
	requireItemStatus(t, ctx, event.ClientEventID, ReviewStatusOpen, ReviewSeasonNeedsReview)
	if countRows(t, ctx, `select count(*)::int from death_events`) != 0 {
		t.Fatal("held item must not become an event without a fix")
	}
	queue := listOpenItems(t, ctx)
	if len(queue.Items) != 1 || queue.Total != 1 || queue.OpenCounts[ReviewSeasonNeedsReview] != 1 {
		t.Fatalf("held item must stay in the queue: %#v", queue)
	}
	// A website re-check is not an upload: the upload times do not move.
	if !queue.Items[0].LastSeenAt.Equal(beforeRecheck.LastSeenAt) || !queue.Items[0].FirstSeenAt.Equal(beforeRecheck.FirstSeenAt) {
		t.Fatalf("re-check changed upload times: %v -> %v", beforeRecheck.LastSeenAt, queue.Items[0].LastSeenAt)
	}

	// Owner sets season bounds (ops SQL); re-check accepts into that season.
	if _, err := integrationClient.Pool().Exec(ctx, `
		update seasons set starts_at = '2024-01-01T00:00:00Z', ends_at = '2025-01-01T00:00:00Z' where id = $1::uuid
	`, testdb.IsolationSeasonID); err != nil {
		t.Fatalf("set season bounds: %v", err)
	}
	t.Cleanup(func() {
		_, _ = integrationClient.Pool().Exec(context.Background(), `
			update seasons set starts_at = null, ends_at = null where id = $1::uuid
		`, testdb.IsolationSeasonID)
	})

	results, err = reviewRepo().ReprocessReviewItems(ctx, []string{queue.Items[0].ID})
	if err != nil || len(results) != 1 || results[0].Outcome != OutcomeAccepted {
		t.Fatalf("reprocess after fix: %v %#v", err, results)
	}
	requireItemStatus(t, ctx, event.ClientEventID, ReviewStatusResolved, ReviewSeasonNeedsReview)
	var seasonID, firstBatch string
	if err := integrationClient.Pool().QueryRow(ctx, `
		select season_id::text, first_batch_id::text from death_events where client_event_id = $1
	`, event.ClientEventID).Scan(&seasonID, &firstBatch); err != nil {
		t.Fatalf("read accepted event: %v", err)
	}
	if seasonID != testdb.IsolationSeasonID || firstBatch != batchID(350) {
		t.Fatalf("accepted event must keep its delivering batch and resolved season, got %s / %s", seasonID, firstBatch)
	}

	// The original batch still replays its stored acknowledgement byte for byte.
	replay := ingest(t, ctx, buildBatch(t, batchID(350), event))
	if !replay.Replayed {
		t.Fatal("expected replay")
	}
	requireOutcome(t, replay.Results[0], OutcomeNeedsReview, ReviewSeasonNeedsReview)

	// Resolved items are not re-evaluated again.
	if again, err := reviewRepo().ReprocessReviewItems(ctx, nil); err != nil || len(again) != 0 {
		t.Fatalf("reprocess with empty queue: %v %#v", err, again)
	}
}

func TestReviewQueueTotalCountsItemsBeyondTheLimit(t *testing.T) {
	ctx := setupIntegrationTest(t)
	isolationHint := testdb.IsolationSeasonID
	first := makeEvent(eventSpec{guid: unknownGUID, death: "2025-03-01T20:43:00.000000000Z"})
	second := makeEvent(eventSpec{guid: unknownGUID, death: "2025-03-01T20:44:00.000000000Z"})
	ingest(t, ctx, buildBatch(t, batchID(360), first, second))
	// Delivered later, so it is listed first; its stale hint names a known season.
	third := makeEvent(eventSpec{guid: sebGUID, start: ingestOtherStart, death: "2025-03-02T20:05:00.000000000Z", seasonID: &isolationHint})
	ingest(t, ctx, buildBatch(t, batchID(361), third))

	queue, err := reviewRepo().ListReviewItems(ctx, ReviewItemFilter{Limit: 2})
	if err != nil {
		t.Fatalf("ListReviewItems: %v", err)
	}
	if len(queue.Items) != 2 || queue.Total != 3 {
		t.Fatalf("expected 2 listed of 3, got %d of %d", len(queue.Items), queue.Total)
	}
	newest := queue.Items[0]
	if newest.ReasonCode != ReviewSeasonNeedsReview || newest.SeasonHint == nil || newest.SeasonHint.Name != "E2E Isolation Season" {
		t.Fatalf("expected the latest upload first with its season hint name, got %#v", newest)
	}
	if newest.LastSeenAt.Before(queue.Items[1].LastSeenAt) {
		t.Fatal("items must be ordered by last upload, newest first")
	}

	resolved, err := reviewRepo().ListReviewItems(ctx, ReviewItemFilter{Status: ReviewStatusResolved})
	if err != nil || len(resolved.Items) != 0 || resolved.Total != 0 || resolved.OpenCounts[ReviewUnknownCharacter] != 2 {
		t.Fatalf("resolved filter: %v %#v", err, resolved)
	}
}

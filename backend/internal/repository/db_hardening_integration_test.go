//go:build integration

package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"yeetcraft/backend/internal/slug"
	"yeetcraft/backend/internal/testdb"
)

// Y2-04: a resolved review item keeps pinning its clientEventId to the fingerprint
// it was quarantined with, even after its canonical event is gone.
func TestResolvedReviewItemRejectsAChangedFingerprint(t *testing.T) {
	ctx := setupIntegrationTest(t)
	target := testdb.SeededCharacters[1]
	clearCharacterGUID(t, ctx, target)

	held := makeEvent(eventSpec{guid: unknownGUID, death: "2025-03-01T21:10:00.000000000Z", causes: meleeCause(1000)})
	result := ingest(t, ctx, buildBatch(t, batchID(900), held))
	requireOutcome(t, result.Results[0], OutcomeNeedsReview, ReviewUnknownCharacter)

	queue := listOpenItems(t, ctx)
	if len(queue.Items) != 1 {
		t.Fatalf("expected one held item, got %d", len(queue.Items))
	}
	if _, err := reviewRepo().AssignReviewCharacter(ctx, queue.Items[0].ID, target.ID); err != nil {
		t.Fatalf("AssignReviewCharacter: %v", err)
	}
	requireItemStatus(t, ctx, held.ClientEventID, ReviewStatusResolved, ReviewUnknownCharacter)

	// An operator deletes the canonical event (resolved_death_event_id is set null)
	// and the GUID is unassigned again, so a re-upload would be quarantined.
	if _, err := integrationClient.Pool().Exec(ctx, `delete from death_events where client_event_id = $1`, held.ClientEventID); err != nil {
		t.Fatalf("delete canonical event: %v", err)
	}
	if _, err := integrationClient.Pool().Exec(ctx, `update characters set guid = null where id = $1::uuid`, target.ID); err != nil {
		t.Fatalf("clear guid again: %v", err)
	}
	var payloadBefore string
	if err := integrationClient.Pool().QueryRow(ctx, `
		select event_payload::text from companion_review_items where client_event_id = $1
	`, held.ClientEventID).Scan(&payloadBefore); err != nil {
		t.Fatalf("read payload: %v", err)
	}

	changed := held
	changed.Causes = meleeCause(2000)
	if _, err := ingestRepo().IngestBatch(ctx, buildBatch(t, batchID(901), changed)); !errors.Is(err, ErrEventIDConflict) {
		t.Fatalf("expected ErrEventIDConflict for a changed fingerprint on a resolved item, got %v", err)
	}
	requireItemStatus(t, ctx, held.ClientEventID, ReviewStatusResolved, ReviewUnknownCharacter)
	var payloadAfter string
	if err := integrationClient.Pool().QueryRow(ctx, `
		select event_payload::text from companion_review_items where client_event_id = $1
	`, held.ClientEventID).Scan(&payloadAfter); err != nil {
		t.Fatalf("read payload: %v", err)
	}
	if payloadAfter != payloadBefore {
		t.Fatal("a conflicting upload must not change the stored payload")
	}

	// The byte-identical event is still welcome: it is quarantined again.
	again := ingest(t, ctx, buildBatch(t, batchID(902), held))
	requireOutcome(t, again.Results[0], OutcomeNeedsReview, ReviewUnknownCharacter)
	requireItemStatus(t, ctx, held.ClientEventID, ReviewStatusOpen, ReviewUnknownCharacter)
}

// Y2-05: while an assignment holds the review resolution lock, an ingest waits and
// then sees the newly assigned GUID instead of quarantining the death.
func TestIngestWaitsForAConcurrentGUIDAssignment(t *testing.T) {
	ctx := setupIntegrationTest(t)
	target := testdb.SeededCharacters[1]
	clearCharacterGUID(t, ctx, target)

	assign, err := integrationClient.Pool().Begin(ctx)
	if err != nil {
		t.Fatalf("begin assign: %v", err)
	}
	defer assign.Rollback(context.Background())
	if err := lockReviewResolution(ctx, assign, true); err != nil {
		t.Fatalf("lock: %v", err)
	}
	if _, err := assign.Exec(ctx, `update characters set guid = $2 where id = $1::uuid`, target.ID, unknownGUID); err != nil {
		t.Fatalf("assign guid: %v", err)
	}

	event := makeEvent(eventSpec{guid: unknownGUID, death: "2025-03-01T21:20:00.000000000Z"})
	type outcome struct {
		result IngestBatchResult
		err    error
	}
	batch := buildBatch(t, batchID(910), event)
	done := make(chan outcome, 1)
	go func() {
		result, err := ingestRepo().IngestBatch(ctx, batch)
		done <- outcome{result, err}
	}()

	select {
	case early := <-done:
		t.Fatalf("ingest must wait for the assignment, finished with %#v %v", early.result, early.err)
	case <-time.After(300 * time.Millisecond):
	}

	if err := assign.Commit(ctx); err != nil {
		t.Fatalf("commit assign: %v", err)
	}
	finished := <-done
	if finished.err != nil {
		t.Fatalf("IngestBatch: %v", finished.err)
	}
	requireOutcome(t, finished.result.Results[0], OutcomeAccepted, OutcomeAccepted)
	if open := listOpenItems(t, ctx); len(open.Items) != 0 {
		t.Fatalf("no item may be left open for the assigned GUID, got %d", len(open.Items))
	}
}

// Y2-05: assignment and ingest running for real in parallel never leave an item
// open for the GUID that was assigned, and never deadlock.
func TestConcurrentIngestAndAssignLeaveNoStaleItem(t *testing.T) {
	ctx := setupIntegrationTest(t)
	target := testdb.SeededCharacters[1]
	clearCharacterGUID(t, ctx, target)

	seed := makeEvent(eventSpec{guid: unknownGUID, death: "2025-03-01T21:30:00.000000000Z"})
	requireOutcome(t, ingest(t, ctx, buildBatch(t, batchID(920), seed)).Results[0], OutcomeNeedsReview, ReviewUnknownCharacter)
	itemID := listOpenItems(t, ctx).Items[0].ID

	var group sync.WaitGroup
	errs := make(chan error, 9)
	group.Add(1)
	go func() {
		defer group.Done()
		if _, err := reviewRepo().AssignReviewCharacter(ctx, itemID, target.ID); err != nil {
			errs <- fmt.Errorf("assign: %w", err)
		}
	}()
	for index := 0; index < 8; index++ {
		event := makeEvent(eventSpec{guid: unknownGUID, death: fmt.Sprintf("2025-03-01T21:31:%02d.000000000Z", index)})
		batch := buildBatch(t, batchID(921+index), event)
		group.Add(1)
		go func(index int) {
			defer group.Done()
			if _, err := ingestRepo().IngestBatch(ctx, batch); err != nil {
				errs <- fmt.Errorf("ingest %d: %w", index, err)
			}
		}(index)
	}
	group.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	if open := listOpenItems(t, ctx); len(open.Items) != 0 {
		t.Fatalf("every death for the assigned GUID must be canonical, %d left open", len(open.Items))
	}
	if events := countRows(t, ctx, `select count(*)::int from death_events where character_id = $1::uuid`, target.ID); events != 9 {
		t.Fatalf("expected 9 canonical deaths, got %d", events)
	}
}

// Y2-12: reprocess plans each delivering batch separately, with lookups loaded
// once; every held death keeps the batch that really delivered it.
func TestReprocessAcrossBatchesKeepsEachDeliveringBatch(t *testing.T) {
	ctx := setupIntegrationTest(t)
	target := testdb.SeededCharacters[1]
	clearCharacterGUID(t, ctx, target)

	first := makeEvent(eventSpec{guid: unknownGUID, death: "2025-03-01T21:40:00.000000000Z"})
	second := makeEvent(eventSpec{guid: unknownGUID, start: ingestOtherStart, death: "2025-03-02T20:10:00.000000000Z"})
	third := makeEvent(eventSpec{guid: unknownGUID, mapID: unmappedMapID, death: "2025-03-01T21:45:00.000000000Z"})
	ingest(t, ctx, buildBatch(t, batchID(940), first))
	ingest(t, ctx, buildBatch(t, batchID(941), second, third))

	itemID := ""
	for _, item := range listOpenItems(t, ctx).Items {
		if item.Run.ChallengeMapID == testdb.DungeonAlphaChallengeMapID {
			itemID = item.ID
		}
	}
	results, err := reviewRepo().AssignReviewCharacter(ctx, itemID, target.ID)
	if err != nil {
		t.Fatalf("AssignReviewCharacter: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("expected 3 re-evaluated items, got %#v", results)
	}

	for clientEventID, batch := range map[string]string{first.ClientEventID: batchID(940), second.ClientEventID: batchID(941)} {
		var firstBatch string
		if err := integrationClient.Pool().QueryRow(ctx, `
			select first_batch_id::text from death_events where client_event_id = $1
		`, clientEventID).Scan(&firstBatch); err != nil {
			t.Fatalf("read accepted event: %v", err)
		}
		if firstBatch != batch {
			t.Fatalf("event must keep its delivering batch %s, got %s", batch, firstBatch)
		}
	}
	// The unmapped event now has a known GUID but still no dungeon: held, with the
	// next reason in ingest precedence.
	requireItemStatus(t, ctx, third.ClientEventID, ReviewStatusOpen, ReviewUnmappedChallengeMap)
}

// Y2-06: players.slug is stored, unique, and computed exactly like slug.ToSlug.
func TestPlayerSlugIsUniqueAndMatchesToSlug(t *testing.T) {
	ctx := setupIntegrationTest(t)

	playerID, err := integrationRepo.resolvePlayerIDByDisplaySlug(ctx, "seb")
	if err != nil || playerID != testdb.PlayerSebID {
		t.Fatalf("expected seb -> %s, got %q (%v)", testdb.PlayerSebID, playerID, err)
	}
	if _, err := integrationRepo.resolvePlayerIDByDisplaySlug(ctx, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	names := []string{"Slug Probe", "  Ni ko  ", "Magisters' Terrace", "Zoë 42", "ÆØÅ Test", "--x--", "MiXeD_Case.Name"}
	for _, name := range names {
		transaction, err := integrationClient.Pool().Begin(ctx)
		if err != nil {
			t.Fatalf("begin: %v", err)
		}
		var stored string
		err = transaction.QueryRow(ctx, `insert into players (display_name) values ($1) returning slug`, name).Scan(&stored)
		_ = transaction.Rollback(ctx)
		if err != nil {
			t.Fatalf("insert %q: %v", name, err)
		}
		if stored != slug.ToSlug(name) {
			t.Fatalf("slug for %q: database %q, slug.ToSlug %q", name, stored, slug.ToSlug(name))
		}
	}

	transaction, err := integrationClient.Pool().Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer transaction.Rollback(context.Background())
	if _, err := transaction.Exec(ctx, `insert into players (display_name) values ('Ni-ko')`); err != nil {
		t.Fatalf("insert first: %v", err)
	}
	_, err = transaction.Exec(ctx, `insert into players (display_name) values ('ni ko')`)
	if !isUniqueViolation(err) || !strings.Contains(err.Error(), "players_slug_key") {
		t.Fatalf("two display names with one slug must be refused, got %v", err)
	}
}

// X-02 (backend side): a second installation's copy of the same death is still
// accepted (no contract change), and reported in a log line without GUIDs.
func TestIngestReportsNearDuplicateDeathsFromASecondInstallation(t *testing.T) {
	ctx := setupIntegrationTest(t)

	var mutex sync.Mutex
	var lines []string
	previous := logNearDuplicate
	logNearDuplicate = func(format string, values ...any) {
		mutex.Lock()
		defer mutex.Unlock()
		lines = append(lines, fmt.Sprintf(format, values...))
	}
	t.Cleanup(func() { logNearDuplicate = previous })

	// Installation 1: one run, two deaths 2s apart (a real double death: no report).
	pcOne := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:05:00.000000000Z"})
	pcOneAgain := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:05:02.000000000Z"})
	first := ingest(t, ctx, buildBatch(t, batchID(950), pcOne, pcOneAgain))
	if len(lines) != 0 {
		t.Fatalf("deaths in one run must not be reported, got %v", lines)
	}

	// Installation 2: its clock is 40ms ahead, so the run and event ids differ.
	pcTwo := makeEvent(eventSpec{guid: sebGUID, start: "2025-03-01T20:00:00.040000000Z", death: "2025-03-01T20:05:00.040000000Z"})
	// Another character in the same key at the same moment is not a duplicate.
	otherCharacter := makeEvent(eventSpec{guid: martinGUID, start: "2025-03-01T20:00:00.040000000Z", death: "2025-03-01T20:05:00.040000000Z"})
	second := ingest(t, ctx, buildBatch(t, batchID(951), pcTwo, otherCharacter))
	requireOutcome(t, second.Results[0], OutcomeAccepted, OutcomeAccepted)
	requireOutcome(t, second.Results[1], OutcomeAccepted, OutcomeAccepted)

	if len(lines) != 2 {
		t.Fatalf("expected the copy to be reported against both nearby deaths, got %d: %v", len(lines), lines)
	}
	if !strings.Contains(lines[0], *second.Results[0].ServerEventID) ||
		!(strings.Contains(lines[0], *first.Results[0].ServerEventID) || strings.Contains(lines[0], *first.Results[1].ServerEventID)) ||
		!strings.Contains(strings.Join(lines, "\n"), " 40ms ") {
		t.Fatalf("report must name both events and the 40ms gap: %v", lines)
	}
	for _, line := range lines {
		if strings.Contains(line, "Player-") || strings.Contains(line, testdb.PlayerSebName) {
			t.Fatalf("report must not contain GUIDs or names: %s", line)
		}
	}
}

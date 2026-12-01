//go:build integration

package repository

import (
	"context"
	"errors"
	"testing"

	"yeetcraft/backend/internal/testdb"
)

const (
	correctionKeyA = "00000000-0000-4000-8000-00000000c001"
	correctionKeyB = "00000000-0000-4000-8000-00000000c002"
	correctionKeyC = "00000000-0000-4000-8000-00000000c003"
	correctionKeyD = "00000000-0000-4000-8000-00000000c004"
)

func correctionsRepo() CorrectionsRepository {
	return NewCorrectionsRepository(integrationClient.Pool())
}

func ingestOneSebAlphaDeath(t *testing.T, ctx context.Context, sequence int, death string) string {
	t.Helper()
	event := makeEvent(eventSpec{guid: sebGUID, death: death})
	result := ingest(t, ctx, buildBatch(t, batchID(sequence), event))
	requireOutcome(t, result.Results[0], OutcomeAccepted, OutcomeAccepted)
	return *result.Results[0].ServerEventID
}

func TestCorrectionTransitionsApplyStructuralMath(t *testing.T) {
	ctx := setupIntegrationTest(t)
	eventID := ingestOneSebAlphaDeath(t, ctx, 200, "2025-03-01T21:00:00.000000000Z")

	start := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID)
	if start.Deaths != 4 || start.Yeets != 1 {
		t.Fatalf("expected 4/1 after ingest, got %#v", start)
	}

	toYeet, err := correctionsRepo().ApplyCorrection(ctx, CorrectionRequest{
		DeathEventID: eventID, IdempotencyKey: correctionKeyA, Actor: "website-operator",
		ExpectedEventRevision: 1, ToCategory: CategoryYeet,
	})
	if err != nil {
		t.Fatalf("death -> yeet: %v", err)
	}
	if toYeet.Correction.FromCategory != CategoryDeath || toYeet.Correction.EventRevisionBefore != 1 || toYeet.Correction.EventRevisionAfter != 2 {
		t.Fatalf("unexpected correction record: %#v", toYeet.Correction)
	}
	if toYeet.Aggregate.Deaths != 3 || toYeet.Aggregate.Yeets != 2 || toYeet.Aggregate.TotalMistakes != start.Deaths+start.Yeets {
		t.Fatalf("death -> yeet must preserve total mistakes, got %#v", toYeet.Aggregate)
	}
	if toYeet.Aggregate.Revision != start.Revision+1 {
		t.Fatalf("correction must bump aggregate revision once, got %d from %d", toYeet.Aggregate.Revision, start.Revision)
	}

	toIgnored, err := correctionsRepo().ApplyCorrection(ctx, CorrectionRequest{
		DeathEventID: eventID, IdempotencyKey: correctionKeyB, Actor: "website-operator",
		ExpectedEventRevision: 2, ToCategory: CategoryIgnored,
	})
	if err != nil {
		t.Fatalf("yeet -> ignored: %v", err)
	}
	if toIgnored.Aggregate.Deaths != 3 || toIgnored.Aggregate.Yeets != 1 || toIgnored.Aggregate.TotalMistakes != 4 {
		t.Fatalf("yeet -> ignored must remove exactly one mistake, got %#v", toIgnored.Aggregate)
	}

	toDeath, err := correctionsRepo().ApplyCorrection(ctx, CorrectionRequest{
		DeathEventID: eventID, IdempotencyKey: correctionKeyC, Actor: "website-operator",
		ExpectedEventRevision: 3, ToCategory: CategoryDeath,
	})
	if err != nil {
		t.Fatalf("ignored -> death: %v", err)
	}
	if toDeath.Aggregate.Deaths != 4 || toDeath.Aggregate.Yeets != 1 || toDeath.Correction.EventRevisionAfter != 4 {
		t.Fatalf("ignored -> death must add one death back, got %#v", toDeath)
	}

	if audits := countRows(t, ctx, `select count(*)::int from death_event_corrections where death_event_id = $1::uuid`, eventID); audits != 3 {
		t.Fatalf("expected 3 append-only audit rows, got %d", audits)
	}
	if count := countRows(t, ctx, `select count(*)::int from death_events`); count != 1 {
		t.Fatalf("corrections must never insert a second event, got %d", count)
	}
	requireNoDrift(t, ctx)
}

func TestCorrectionIdempotencyStaleRevisionAndNoOp(t *testing.T) {
	ctx := setupIntegrationTest(t)
	eventID := ingestOneSebAlphaDeath(t, ctx, 201, "2025-03-01T21:05:00.000000000Z")

	request := CorrectionRequest{
		DeathEventID: eventID, IdempotencyKey: correctionKeyA, Actor: "website-operator",
		ExpectedEventRevision: 1, ToCategory: CategoryYeet,
	}
	first, err := correctionsRepo().ApplyCorrection(ctx, request)
	if err != nil {
		t.Fatalf("first correction: %v", err)
	}
	afterFirst := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID)

	replay, err := correctionsRepo().ApplyCorrection(ctx, request)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !replay.Replayed || replay.Correction.EventRevisionAfter != first.Correction.EventRevisionAfter ||
		!replay.Correction.AppliedAt.Equal(first.Correction.AppliedAt) {
		t.Fatalf("replay must return the stored outcome, got %#v", replay)
	}
	if after := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID); after != afterFirst {
		t.Fatalf("replay must not re-apply deltas: %#v -> %#v", afterFirst, after)
	}

	changedBody := request
	changedBody.ToCategory = CategoryIgnored
	if _, err := correctionsRepo().ApplyCorrection(ctx, changedBody); !errors.Is(err, ErrCorrectionIdempotencyConflict) {
		t.Fatalf("expected idempotency conflict, got %v", err)
	}

	_, err = correctionsRepo().ApplyCorrection(ctx, CorrectionRequest{
		DeathEventID: eventID, IdempotencyKey: correctionKeyB, Actor: "website-operator",
		ExpectedEventRevision: 1, ToCategory: CategoryIgnored,
	})
	var staleError *StaleEventRevisionError
	if !errors.As(err, &staleError) || staleError.CurrentRevision != 2 || !errors.Is(err, ErrStaleEventRevision) {
		t.Fatalf("expected stale_event_revision with current 2, got %v", err)
	}

	if _, err := correctionsRepo().ApplyCorrection(ctx, CorrectionRequest{
		DeathEventID: eventID, IdempotencyKey: correctionKeyC, Actor: "website-operator",
		ExpectedEventRevision: 2, ToCategory: CategoryYeet,
	}); !errors.Is(err, ErrTransitionNotAllowed) {
		t.Fatalf("expected no-op transition rejection, got %v", err)
	}

	if _, err := correctionsRepo().ApplyCorrection(ctx, CorrectionRequest{
		DeathEventID: "eeee0009-0000-4000-8000-000000000001", IdempotencyKey: correctionKeyD, Actor: "website-operator",
		ExpectedEventRevision: 1, ToCategory: CategoryYeet,
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for unknown event, got %v", err)
	}

	if after := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID); after != afterFirst {
		t.Fatalf("rejected corrections must not change state: %#v -> %#v", afterFirst, after)
	}
	if audits := countRows(t, ctx, `select count(*)::int from death_event_corrections`); audits != 1 {
		t.Fatalf("expected exactly one audit row, got %d", audits)
	}
}

func TestDuplicateIngestDoesNotResetCorrection(t *testing.T) {
	ctx := setupIntegrationTest(t)
	event := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T21:10:00.000000000Z"})
	accepted := ingest(t, ctx, buildBatch(t, batchID(202), event))
	eventID := *accepted.Results[0].ServerEventID

	if _, err := correctionsRepo().ApplyCorrection(ctx, CorrectionRequest{
		DeathEventID: eventID, IdempotencyKey: correctionKeyA, Actor: "website-operator",
		ExpectedEventRevision: 1, ToCategory: CategoryYeet,
	}); err != nil {
		t.Fatalf("correction: %v", err)
	}
	corrected := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID)

	duplicate := ingest(t, ctx, buildBatch(t, batchID(203), event))
	requireOutcome(t, duplicate.Results[0], OutcomeDuplicate, OutcomeDuplicate)

	var category string
	var revision int
	if err := integrationClient.Pool().QueryRow(ctx, `select category, revision from death_events where id = $1::uuid`, eventID).Scan(&category, &revision); err != nil {
		t.Fatalf("read event: %v", err)
	}
	if category != CategoryYeet || revision != 2 {
		t.Fatalf("duplicate ingest reset the correction: %s rev %d", category, revision)
	}
	if after := readCell(t, ctx, testdb.PlayerSebID, testdb.SeasonID, testdb.DungeonAlphaID); after != corrected {
		t.Fatalf("duplicate ingest changed aggregates: %#v -> %#v", corrected, after)
	}
}

func TestCorrectionThatWouldGoNegativeRollsBack(t *testing.T) {
	ctx := setupIntegrationTest(t)

	event := makeEvent(eventSpec{guid: nikoGUID, death: "2025-03-01T21:20:00.000000000Z"})
	result := ingest(t, ctx, buildBatch(t, batchID(204), event))
	eventID := *result.Results[0].ServerEventID

	// Operator enters 0 deaths after ingest: manual adjustment becomes -1.
	cell := readCell(t, ctx, testdb.PlayerNikoID, testdb.SeasonID, testdb.DungeonAlphaID)
	if _, err := integrationRepo.SetStatsBatch(ctx, testdb.PlayerNikoID, testdb.SeasonID, []StatUpdate{
		{DungeonID: testdb.DungeonAlphaID, Deaths: 0, Yeets: 0, ExpectedRevision: &cell.Revision},
	}); err != nil {
		t.Fatalf("patch: %v", err)
	}
	before := readCell(t, ctx, testdb.PlayerNikoID, testdb.SeasonID, testdb.DungeonAlphaID)

	_, err := correctionsRepo().ApplyCorrection(ctx, CorrectionRequest{
		DeathEventID: eventID, IdempotencyKey: correctionKeyA, Actor: "website-operator",
		ExpectedEventRevision: 1, ToCategory: CategoryIgnored,
	})
	if !errors.Is(err, ErrNegativeAggregate) {
		t.Fatalf("expected ErrNegativeAggregate, got %v", err)
	}

	var category string
	var revision int
	if err := integrationClient.Pool().QueryRow(ctx, `select category, revision from death_events where id = $1::uuid`, eventID).Scan(&category, &revision); err != nil {
		t.Fatalf("read event: %v", err)
	}
	if category != CategoryDeath || revision != 1 {
		t.Fatalf("failed correction must roll back the event update, got %s rev %d", category, revision)
	}
	if after := readCell(t, ctx, testdb.PlayerNikoID, testdb.SeasonID, testdb.DungeonAlphaID); after != before {
		t.Fatalf("failed correction changed the aggregate: %#v -> %#v", before, after)
	}
	if audits := countRows(t, ctx, `select count(*)::int from death_event_corrections`); audits != 0 {
		t.Fatalf("failed correction must not write audit rows, got %d", audits)
	}

	// death -> yeet keeps the total at zero and is allowed.
	if _, err := correctionsRepo().ApplyCorrection(ctx, CorrectionRequest{
		DeathEventID: eventID, IdempotencyKey: correctionKeyB, Actor: "website-operator",
		ExpectedEventRevision: 1, ToCategory: CategoryYeet,
	}); !errors.Is(err, ErrNegativeAggregate) {
		// deaths would be -1 (manual -1, no death events) while yeets becomes 1.
		t.Fatalf("expected death -> yeet to be rejected while deaths would go negative, got %v", err)
	}
}

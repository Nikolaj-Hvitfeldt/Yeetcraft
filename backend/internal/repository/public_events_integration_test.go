//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"yeetcraft/backend/internal/companion"
	"yeetcraft/backend/internal/testdb"
)

// Phase 7 public event reads: recent deaths, run history, Nemesis Boss.

func publicRepo() PublicEventsRepository {
	return NewPublicEventsRepository(integrationClient.Pool())
}

func encounterPointer(id int) *int { return &id }

// requireNoPrivateData fails when a public payload carries a GUID, client ids,
// or other editor-only data.
func requireNoPrivateData(t *testing.T, payload any) {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	text := string(encoded)
	for _, forbidden := range []string{"Player-9999", "sha256:", "guid", "Guid", "realm", "revision", "correction", "fingerprint"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("public payload contains %q: %s", forbidden, text)
		}
	}
}

func ignoreEvent(t *testing.T, ctx context.Context, eventID string, key string) {
	t.Helper()
	if _, err := correctionsRepo().ApplyCorrection(ctx, CorrectionRequest{
		DeathEventID: eventID, IdempotencyKey: key, Actor: "website-operator",
		ExpectedEventRevision: 1, ToCategory: CategoryIgnored,
	}); err != nil {
		t.Fatalf("ignore correction: %v", err)
	}
}

func yeetEvent(t *testing.T, ctx context.Context, eventID string, key string) {
	t.Helper()
	if _, err := correctionsRepo().ApplyCorrection(ctx, CorrectionRequest{
		DeathEventID: eventID, IdempotencyKey: key, Actor: "website-operator",
		ExpectedEventRevision: 1, ToCategory: CategoryYeet,
	}); err != nil {
		t.Fatalf("yeet correction: %v", err)
	}
}

const (
	publicCorrectionKeyA = "c0000007-0000-4000-8000-000000000001"
	publicCorrectionKeyB = "c0000007-0000-4000-8000-000000000002"
	publicCorrectionKeyC = "c0000007-0000-4000-8000-000000000003"
)

func TestPublicDeathsHideIgnoredAndHeldAndNeverLeakGUIDs(t *testing.T) {
	ctx := setupIntegrationTest(t)
	boss := testdb.EncounterAlphaOneID
	uncatalogued := 2093
	sebBoss := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:10:00.000000000Z", encounter: &boss, causes: spellCause(testdb.SeededSpellID)})
	sebTrash := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:20:00.000000000Z", causes: meleeCause(9000)})
	sebIgnored := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:30:00.000000000Z"})
	sebUnknownBoss := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:40:00.000000000Z", encounter: &uncatalogued, causes: spellCause(4321)})
	held := makeEvent(eventSpec{guid: unknownGUID, death: "2025-03-01T20:50:00.000000000Z"})
	result := ingest(t, ctx, buildBatch(t, batchID(700), sebBoss, sebTrash, sebIgnored, sebUnknownBoss, held))
	for index := 0; index < 4; index++ {
		requireOutcome(t, result.Results[index], OutcomeAccepted, OutcomeAccepted)
	}
	requireOutcome(t, result.Results[4], OutcomeNeedsReview, ReviewUnknownCharacter)
	ignoredID := *result.Results[2].ServerEventID
	ignoreEvent(t, ctx, ignoredID, publicCorrectionKeyA)

	page, err := publicRepo().ListPublicDeaths(ctx, PublicEventFilter{})
	if err != nil {
		t.Fatalf("ListPublicDeaths: %v", err)
	}
	if len(page.Deaths) != 3 || page.NextCursor != nil {
		t.Fatalf("expected 3 visible deaths (ignored and held hidden), got %d", len(page.Deaths))
	}
	for _, death := range page.Deaths {
		if death.ID == ignoredID || death.Category == CategoryIgnored {
			t.Fatal("ignored events must never be public")
		}
	}
	requireNoPrivateData(t, page)

	unknownBoss, trash, bossDeath := page.Deaths[0], page.Deaths[1], page.Deaths[2]
	if unknownBoss.Encounter == nil || unknownBoss.Encounter.ID != uncatalogued || unknownBoss.Encounter.Name != nil {
		t.Fatalf("an uncatalogued encounter keeps its id without a name: %#v", unknownBoss.Encounter)
	}
	if unknownBoss.Cause == nil || unknownBoss.Cause.SpellID == nil || *unknownBoss.Cause.SpellID != 4321 || unknownBoss.Cause.SpellName != nil {
		t.Fatalf("an unnamed spell keeps its id without a name: %#v", unknownBoss.Cause)
	}
	if trash.Encounter != nil || trash.Cause == nil || trash.Cause.SourceType != "melee" ||
		trash.Cause.CreatureName == nil || *trash.Cause.CreatureName != testdb.SeededCreatureName {
		t.Fatalf("trash death with a named melee source expected: %#v", trash)
	}
	if bossDeath.Encounter == nil || bossDeath.Encounter.Name == nil || *bossDeath.Encounter.Name != "Test Boss Alpha One" ||
		bossDeath.Cause == nil || bossDeath.Cause.SpellName == nil || *bossDeath.Cause.SpellName != testdb.SeededSpellName {
		t.Fatalf("boss death with catalog names expected: %#v", bossDeath)
	}
	if bossDeath.Player.DisplayName != testdb.PlayerSebName || bossDeath.Character.Name != "Testchar A1" ||
		bossDeath.Dungeon.ID != testdb.DungeonAlphaID || bossDeath.Run.KeystoneLevel != 12 || bossDeath.Category != CategoryDeath {
		t.Fatalf("unexpected death context %#v", bossDeath)
	}

	// Filters and the run filter.
	byRun, err := publicRepo().ListPublicDeaths(ctx, PublicEventFilter{RunID: bossDeath.Run.ID})
	if err != nil || len(byRun.Deaths) != 3 {
		t.Fatalf("run filter: %v %d", err, len(byRun.Deaths))
	}
	martin, err := publicRepo().ListPublicDeaths(ctx, PublicEventFilter{PlayerID: testdb.PlayerMartinID})
	if err != nil || len(martin.Deaths) != 0 {
		t.Fatalf("player filter: %v %d", err, len(martin.Deaths))
	}
	beta, err := publicRepo().ListPublicDeaths(ctx, PublicEventFilter{DungeonID: testdb.DungeonBetaID})
	if err != nil || len(beta.Deaths) != 0 {
		t.Fatalf("dungeon filter: %v %d", err, len(beta.Deaths))
	}
	other, err := publicRepo().ListPublicDeaths(ctx, PublicEventFilter{SeasonID: testdb.IsolationSeasonID})
	if err != nil || len(other.Deaths) != 0 {
		t.Fatalf("season filter: %v %d", err, len(other.Deaths))
	}

	// Keyset paging visits each visible death once, newest first.
	seen := []string{}
	var before *EventCursor
	for pageIndex := 0; pageIndex < 5; pageIndex++ {
		next, err := publicRepo().ListPublicDeaths(ctx, PublicEventFilter{Limit: 1, Before: before})
		if err != nil {
			t.Fatalf("page %d: %v", pageIndex, err)
		}
		for _, death := range next.Deaths {
			seen = append(seen, death.ID)
		}
		if next.NextCursor == nil {
			break
		}
		cursor, err := DecodeEventCursor(*next.NextCursor)
		if err != nil {
			t.Fatalf("decode cursor: %v", err)
		}
		before = &cursor
	}
	if strings.Join(seen, ",") != strings.Join([]string{unknownBoss.ID, trash.ID, bossDeath.ID}, ",") {
		t.Fatalf("paging order wrong: %v", seen)
	}
}

func TestPublicRunsCountVisibleDeathsPerPlayer(t *testing.T) {
	ctx := setupIntegrationTest(t)
	sebOne := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:10:00.000000000Z"})
	sebTwo := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:20:00.000000000Z"})
	martinOne := makeEvent(eventSpec{guid: martinGUID, death: "2025-03-01T20:15:00.000000000Z"})
	// Second run (Beta, later start): only an ignored death, so it is not listed.
	betaIgnored := makeEvent(eventSpec{guid: sebGUID, start: ingestOtherStart, mapID: testdb.DungeonBetaChallengeMapID, death: "2025-03-02T20:10:00.000000000Z"})
	// Third run: held only (unknown GUID), never listed.
	heldOnly := makeEvent(eventSpec{guid: unknownGUID, start: "2025-03-03T20:00:00.000000000Z", death: "2025-03-03T20:10:00.000000000Z"})
	result := ingest(t, ctx, buildBatch(t, batchID(701), sebOne, sebTwo, martinOne, betaIgnored, heldOnly))
	yeetEvent(t, ctx, *result.Results[1].ServerEventID, publicCorrectionKeyA)
	ignoreEvent(t, ctx, *result.Results[3].ServerEventID, publicCorrectionKeyB)

	page, err := publicRepo().ListPublicRuns(ctx, PublicEventFilter{SeasonID: testdb.SeasonID})
	if err != nil {
		t.Fatalf("ListPublicRuns: %v", err)
	}
	if len(page.Runs) != 1 || page.NextCursor != nil {
		t.Fatalf("expected only the Alpha run, got %d", len(page.Runs))
	}
	requireNoPrivateData(t, page)
	run := page.Runs[0]
	if run.Dungeon.ID != testdb.DungeonAlphaID || run.KeystoneLevel != 12 || run.Deaths != 2 || run.Yeets != 1 {
		t.Fatalf("unexpected run totals %#v", run)
	}
	if len(run.Players) != 2 || run.Players[0].DisplayName != testdb.PlayerMartinName || run.Players[0].Deaths != 1 ||
		run.Players[1].DisplayName != testdb.PlayerSebName || run.Players[1].Deaths != 1 || run.Players[1].Yeets != 1 {
		t.Fatalf("per-player counts wrong: %#v", run.Players)
	}

	// A player filter selects runs the player was in; counts stay run-wide.
	forMartin, err := publicRepo().ListPublicRuns(ctx, PublicEventFilter{PlayerID: testdb.PlayerMartinID})
	if err != nil || len(forMartin.Runs) != 1 || forMartin.Runs[0].Deaths != 2 {
		t.Fatalf("player filter: %v %#v", err, forMartin)
	}
	forNiko, err := publicRepo().ListPublicRuns(ctx, PublicEventFilter{PlayerID: testdb.PlayerNikoID})
	if err != nil || len(forNiko.Runs) != 0 {
		t.Fatalf("player without runs: %v %d", err, len(forNiko.Runs))
	}
	forBeta, err := publicRepo().ListPublicRuns(ctx, PublicEventFilter{DungeonID: testdb.DungeonBetaID})
	if err != nil || len(forBeta.Runs) != 0 {
		t.Fatalf("a run with only ignored deaths must stay hidden: %v %d", err, len(forBeta.Runs))
	}
}

func TestPublicRunsPageNewestFirst(t *testing.T) {
	ctx := setupIntegrationTest(t)
	first := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:10:00.000000000Z"})
	second := makeEvent(eventSpec{guid: sebGUID, start: ingestOtherStart, death: "2025-03-02T20:10:00.000000000Z"})
	third := makeEvent(eventSpec{guid: sebGUID, start: "2025-03-03T20:00:00.000000000Z", mapID: testdb.DungeonBetaChallengeMapID, death: "2025-03-03T20:10:00.000000000Z"})
	ingest(t, ctx, buildBatch(t, batchID(702), first, second, third))

	starts := []string{}
	var before *EventCursor
	for pageIndex := 0; pageIndex < 5; pageIndex++ {
		page, err := publicRepo().ListPublicRuns(ctx, PublicEventFilter{Limit: 2, Before: before})
		if err != nil {
			t.Fatalf("page %d: %v", pageIndex, err)
		}
		for _, run := range page.Runs {
			starts = append(starts, run.StartedAt.Format("2006-01-02"))
		}
		if page.NextCursor == nil {
			break
		}
		cursor, err := DecodeEventCursor(*page.NextCursor)
		if err != nil {
			t.Fatalf("decode cursor: %v", err)
		}
		before = &cursor
	}
	if strings.Join(starts, ",") != "2025-03-03,2025-03-02,2025-03-01" {
		t.Fatalf("runs must page newest first, got %v", starts)
	}
}

func TestNemesisBossCountsAcrossAltsAndBreaksTies(t *testing.T) {
	ctx := setupIntegrationTest(t)
	alphaOne := testdb.EncounterAlphaOneID
	alphaTwo := testdb.EncounterAlphaTwoID
	betaOne := testdb.EncounterBetaOneID
	wrongDungeon := testdb.EncounterBetaOneID // a Beta boss id reported inside Alpha
	sebAltGUID := testdb.SeededCharacters[1].GUID

	// No encounter-backed data yet: trash and held deaths only.
	trashOnly := makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:05:00.000000000Z"})
	heldBoss := makeEvent(eventSpec{guid: unknownGUID, death: "2025-03-01T20:06:00.000000000Z", encounter: encounterPointer(alphaOne)})
	ingest(t, ctx, buildBatch(t, batchID(710), trashOnly, heldBoss))
	empty, err := publicRepo().GetNemesisBoss(ctx, testdb.PlayerSebID, "")
	if err != nil || empty.NemesisBoss != nil {
		t.Fatalf("trash and held deaths must not make a Nemesis Boss: %v %#v", err, empty.NemesisBoss)
	}

	// Alpha One: 1 main + 1 alt = 2. Alpha Two: 2 (one later). Beta One: 1 + 1 ignored.
	// Uncatalogued (Beta id reported in Alpha): 1, ranked but never named.
	events := []companion.Event{
		makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:10:00.000000000Z", encounter: encounterPointer(alphaOne)}),
		makeEvent(eventSpec{guid: sebAltGUID, death: "2025-03-01T20:11:00.000000000Z", encounter: encounterPointer(alphaOne)}),
		makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:20:00.000000000Z", encounter: encounterPointer(alphaTwo)}),
		makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:21:00.000000000Z", encounter: encounterPointer(alphaTwo)}),
		makeEvent(eventSpec{guid: sebGUID, start: ingestOtherStart, mapID: testdb.DungeonBetaChallengeMapID, death: "2025-03-02T20:10:00.000000000Z", encounter: encounterPointer(betaOne)}),
		makeEvent(eventSpec{guid: sebGUID, start: ingestOtherStart, mapID: testdb.DungeonBetaChallengeMapID, death: "2025-03-02T20:11:00.000000000Z", encounter: encounterPointer(betaOne)}),
		makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:30:00.000000000Z", encounter: encounterPointer(wrongDungeon)}),
		makeEvent(eventSpec{guid: martinGUID, death: "2025-03-01T20:40:00.000000000Z", encounter: encounterPointer(alphaOne)}),
	}
	result := ingest(t, ctx, buildBatch(t, batchID(711), events...))
	ignoreEvent(t, ctx, *result.Results[5].ServerEventID, publicCorrectionKeyA)

	// Tie 2-2 between Alpha One and Alpha Two: the most recent death wins (Alpha Two).
	// The share counts every boss death, the uncatalogued one included: 2 of 6.
	tied, err := publicRepo().GetNemesisBoss(ctx, testdb.PlayerSebID, testdb.SeasonID)
	if err != nil || tied.NemesisBoss == nil {
		t.Fatalf("expected a Nemesis Boss: %v", err)
	}
	requireNoPrivateData(t, tied)
	nemesis := tied.NemesisBoss
	if nemesis.Encounter.ID != alphaTwo || nemesis.Encounter.Name != "Test Boss Alpha Two" || nemesis.TotalMistakes != 2 ||
		nemesis.BossMistakes != 6 || nemesis.SharePercent != 33 || nemesis.Dungeon.ID != testdb.DungeonAlphaID {
		t.Fatalf("tie must go to the most recent death, got %#v", nemesis)
	}

	// A yeet still counts as an accepted mistake; the alt's death counts for the player.
	yeetEvent(t, ctx, *result.Results[1].ServerEventID, publicCorrectionKeyB)
	stillTied, err := publicRepo().GetNemesisBoss(ctx, testdb.PlayerSebID, "")
	if err != nil || stillTied.NemesisBoss == nil || stillTied.NemesisBoss.Encounter.ID != alphaTwo {
		t.Fatalf("yeet must keep counting: %v %#v", err, stillTied.NemesisBoss)
	}

	// Ignoring one Alpha Two death breaks the tie toward Alpha One (main + alt).
	ignoreEvent(t, ctx, *result.Results[3].ServerEventID, publicCorrectionKeyC)
	afterIgnore, err := publicRepo().GetNemesisBoss(ctx, testdb.PlayerSebID, "")
	if err != nil || afterIgnore.NemesisBoss == nil {
		t.Fatalf("expected a Nemesis Boss: %v", err)
	}
	if got := afterIgnore.NemesisBoss; got.Encounter.ID != alphaOne || got.Deaths != 1 || got.Yeets != 1 || got.TotalMistakes != 2 || got.BossMistakes != 5 {
		t.Fatalf("alts must count and ignored must not, got %#v", got)
	}

	// An uncatalogued encounter that ranks first hides the card instead of
	// naming the runner-up: the catalog cannot say which boss it is.
	ingest(t, ctx, buildBatch(t, batchID(712),
		makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:31:00.000000000Z", encounter: encounterPointer(wrongDungeon)}),
		makeEvent(eventSpec{guid: sebGUID, death: "2025-03-01T20:32:00.000000000Z", encounter: encounterPointer(wrongDungeon)}),
	))
	hidden, err := publicRepo().GetNemesisBoss(ctx, testdb.PlayerSebID, "")
	if err != nil || hidden.NemesisBoss != nil {
		t.Fatalf("an uncatalogued top encounter must hide the Nemesis Boss: %v %#v", err, hidden.NemesisBoss)
	}

	// Cataloguing it makes it the Nemesis Boss on the next read.
	if _, err := integrationClient.Pool().Exec(ctx, `
		insert into encounters (dungeon_id, journal_encounter_id, name, display_order)
		values ($1::uuid, $2, 'Test Boss Late Entry', 3)
	`, testdb.DungeonAlphaID, wrongDungeon); err != nil {
		t.Fatalf("catalog encounter: %v", err)
	}
	t.Cleanup(func() {
		_, _ = integrationClient.Pool().Exec(context.Background(),
			`delete from encounters where dungeon_id = $1::uuid and journal_encounter_id = $2`,
			testdb.DungeonAlphaID, wrongDungeon)
	})
	catalogued, err := publicRepo().GetNemesisBoss(ctx, testdb.PlayerSebID, "")
	if err != nil || catalogued.NemesisBoss == nil || catalogued.NemesisBoss.Encounter.Name != "Test Boss Late Entry" ||
		catalogued.NemesisBoss.TotalMistakes != 3 || catalogued.NemesisBoss.BossMistakes != 7 {
		t.Fatalf("a newly catalogued encounter must count: %v %#v", err, catalogued.NemesisBoss)
	}

	// Other players and seasons are separate; unknown players and seasons are not found.
	martin, err := publicRepo().GetNemesisBoss(ctx, testdb.PlayerMartinID, "")
	if err != nil || martin.NemesisBoss == nil || martin.NemesisBoss.TotalMistakes != 1 {
		t.Fatalf("martin: %v %#v", err, martin.NemesisBoss)
	}
	otherSeason, err := publicRepo().GetNemesisBoss(ctx, testdb.PlayerSebID, testdb.IsolationSeasonID)
	if err != nil || otherSeason.NemesisBoss != nil {
		t.Fatalf("other season: %v %#v", err, otherSeason.NemesisBoss)
	}
	if _, err := publicRepo().GetNemesisBoss(ctx, "eeee0002-0000-4000-8000-0000000000ff", ""); err != ErrNotFound {
		t.Fatalf("unknown player: expected ErrNotFound, got %v", err)
	}
	if _, err := publicRepo().GetNemesisBoss(ctx, testdb.PlayerSebID, unknownSeasonID); err != ErrNotFound {
		t.Fatalf("unknown season: expected ErrNotFound, got %v", err)
	}
}

const unknownSeasonID = "eeee0001-0000-4000-8000-0000000000ff"

func TestPublicReadsReturnNotFoundForUnknownSeason(t *testing.T) {
	ctx := setupIntegrationTest(t)
	if _, err := publicRepo().ListPublicDeaths(ctx, PublicEventFilter{SeasonID: unknownSeasonID}); err != ErrNotFound {
		t.Fatalf("deaths: expected ErrNotFound, got %v", err)
	}
	if _, err := publicRepo().ListPublicRuns(ctx, PublicEventFilter{SeasonID: unknownSeasonID}); err != ErrNotFound {
		t.Fatalf("runs: expected ErrNotFound, got %v", err)
	}
	// A known season without events, and an empty filter match, stay 200 empty.
	empty, err := publicRepo().ListPublicDeaths(ctx, PublicEventFilter{PlayerID: testdb.PlayerNikoID})
	if err != nil || len(empty.Deaths) != 0 {
		t.Fatalf("empty match: %v %d", err, len(empty.Deaths))
	}
	isolated, err := publicRepo().ListPublicRuns(ctx, PublicEventFilter{SeasonID: testdb.IsolationSeasonID})
	if err != nil || len(isolated.Runs) != 0 {
		t.Fatalf("known empty season: %v %d", err, len(isolated.Runs))
	}
}

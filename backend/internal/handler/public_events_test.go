package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"yeetcraft/backend/internal/repository"
)

const (
	testPublicPlayerID  = "eeee0002-0000-4000-8000-000000000001"
	testPublicSeasonID  = "eeee0001-0000-4000-8000-000000000001"
	testPublicDungeonID = "eeee0003-0000-4000-8000-000000000001"
	testPublicRunID     = "88888888-8888-4888-8888-888888888888"
)

type fakePublicEventsRepository struct {
	deaths       repository.PublicDeathPage
	runs         repository.PublicRunPage
	nemesis      repository.NemesisBossResult
	err          error
	calls        int
	lastFilter   repository.PublicEventFilter
	lastPlayerID string
	lastSeasonID string
}

func (fake *fakePublicEventsRepository) ListPublicDeaths(_ context.Context, filter repository.PublicEventFilter) (repository.PublicDeathPage, error) {
	fake.calls++
	fake.lastFilter = filter
	return fake.deaths, fake.err
}

func (fake *fakePublicEventsRepository) ListPublicRuns(_ context.Context, filter repository.PublicEventFilter) (repository.PublicRunPage, error) {
	fake.calls++
	fake.lastFilter = filter
	return fake.runs, fake.err
}

func (fake *fakePublicEventsRepository) GetNemesisBoss(_ context.Context, playerID string, seasonID string) (repository.NemesisBossResult, error) {
	fake.calls++
	fake.lastPlayerID = playerID
	fake.lastSeasonID = seasonID
	return fake.nemesis, fake.err
}

func servePublic(fake *fakePublicEventsRepository, target string) *httptest.ResponseRecorder {
	router := chi.NewRouter()
	RegisterPublicEventRoutes(router, NewPublicEventsHandler(fake))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
	return recorder
}

func stringPointer(value string) *string { return &value }

// fullPublicDeath sets every field, so the JSON key check below sees all of them.
func fullPublicDeath() repository.PublicDeath {
	return repository.PublicDeath{
		ID:        "99999999-9999-4999-8999-999999999999",
		Category:  "death",
		DiedAt:    time.Date(2025, 3, 1, 20, 10, 0, 0, time.UTC),
		Player:    repository.EventPlayer{ID: testPublicPlayerID, DisplayName: "Seb"},
		Character: repository.EventCharacter{ID: "eeee0004-0000-4000-8000-000000000001", Name: "Testchar A1", ClassKey: stringPointer("warlock")},
		Dungeon:   repository.EventDungeon{ID: testPublicDungeonID, Name: "Test Dungeon Alpha", ShortName: stringPointer("Alpha")},
		Run:       repository.PublicRunRef{ID: testPublicRunID, KeystoneLevel: 12},
		Encounter: &repository.PublicEncounter{ID: 90011, Name: stringPointer("Test Boss Alpha One")},
		Cause: &repository.PublicCause{
			SourceType: "spell", SpellID: intPointer(1234), SpellName: stringPointer("Test Searing Bolt"),
			CreatureID: intPointer(165251), CreatureName: stringPointer("Test Gargoyle"), EnvironmentalType: stringPointer("Falling"),
		},
	}
}

// collectKeys returns every object key in a decoded JSON document.
func collectKeys(value any, keys map[string]bool) {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			keys[key] = true
			collectKeys(child, keys)
		}
	case []any:
		for _, child := range typed {
			collectKeys(child, keys)
		}
	}
}

func keysOf(t *testing.T, body []byte) []string {
	t.Helper()
	var decoded any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	set := map[string]bool{}
	collectKeys(decoded, set)
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// The public JSON is an allowlist: a new field (for example a GUID, realm, or
// client id) must be added here on purpose.
func requireOnlyPublicKeys(t *testing.T, body []byte, allowed ...string) {
	t.Helper()
	allowedSet := map[string]bool{}
	for _, key := range allowed {
		allowedSet[key] = true
	}
	for _, key := range keysOf(t, body) {
		if !allowedSet[key] {
			t.Errorf("public response has unexpected key %q", key)
		}
		lower := strings.ToLower(key)
		for _, forbidden := range []string{"guid", "realm", "region", "client", "fingerprint", "revision", "correction", "batch"} {
			if strings.Contains(lower, forbidden) {
				t.Errorf("public response key %q looks like private data", key)
			}
		}
	}
}

func TestPublicDeathsReturnsOnlyPublicFields(t *testing.T) {
	cursor := "next"
	fake := &fakePublicEventsRepository{deaths: repository.PublicDeathPage{
		Deaths:     []repository.PublicDeath{fullPublicDeath()},
		NextCursor: &cursor,
	}}
	recorder := servePublic(fake, "/api/deaths")
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}
	requireOnlyPublicKeys(t, recorder.Body.Bytes(),
		"deaths", "nextCursor", "id", "category", "diedAt", "player", "displayName",
		"character", "name", "classKey", "dungeon", "shortName", "run", "keystoneLevel",
		"encounter", "cause", "sourceType", "spellId", "spellName", "creatureId",
		"creatureName", "environmentalType",
	)
	if fake.lastFilter != (repository.PublicEventFilter{}) {
		t.Fatalf("no query params must mean an empty filter (current season), got %#v", fake.lastFilter)
	}
}

func TestPublicRunsReturnsOnlyPublicFields(t *testing.T) {
	fake := &fakePublicEventsRepository{runs: repository.PublicRunPage{Runs: []repository.PublicRun{{
		ID: testPublicRunID, StartedAt: time.Date(2025, 3, 1, 20, 0, 0, 0, time.UTC), KeystoneLevel: 12,
		Dungeon: repository.EventDungeon{ID: testPublicDungeonID, Name: "Test Dungeon Alpha"},
		Deaths:  2, Yeets: 1,
		Players: []repository.PublicRunPlayer{{ID: testPublicPlayerID, DisplayName: "Seb", Deaths: 2, Yeets: 1}},
	}}}}
	recorder := servePublic(fake, "/api/runs?limit=5")
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recorder.Code)
	}
	requireOnlyPublicKeys(t, recorder.Body.Bytes(),
		"runs", "nextCursor", "id", "startedAt", "keystoneLevel", "dungeon", "name",
		"shortName", "deaths", "yeets", "players", "displayName",
	)
	if !strings.Contains(recorder.Body.String(), `"nextCursor":null`) {
		t.Fatalf("last page must have a null cursor: %s", recorder.Body.String())
	}
	if fake.lastFilter.Limit != 5 {
		t.Fatalf("limit not passed: %#v", fake.lastFilter)
	}
}

func TestNemesisBossReturnsOnlyPublicFields(t *testing.T) {
	fake := &fakePublicEventsRepository{nemesis: repository.NemesisBossResult{NemesisBoss: &repository.NemesisBoss{
		Encounter: repository.NemesisBossEncounter{ID: 90011, Name: "Test Boss Alpha One"},
		Dungeon:   repository.EventDungeon{ID: testPublicDungeonID, Name: "Test Dungeon Alpha"},
		Deaths:    2, Yeets: 1, TotalMistakes: 3, BossMistakes: 4, SharePercent: 75,
		LastDiedAt: time.Date(2025, 3, 1, 20, 10, 0, 0, time.UTC),
	}}}
	recorder := servePublic(fake, "/api/players/"+strings.ToUpper(testPublicPlayerID)+"/nemesis-boss?seasonId="+testPublicSeasonID)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recorder.Code)
	}
	requireOnlyPublicKeys(t, recorder.Body.Bytes(),
		"nemesisBoss", "encounter", "id", "name", "dungeon", "shortName", "deaths", "yeets",
		"totalMistakes", "bossMistakes", "sharePercent", "lastDiedAt",
	)
	if fake.lastPlayerID != testPublicPlayerID || fake.lastSeasonID != testPublicSeasonID {
		t.Fatalf("ids must be passed lowercased: %q %q", fake.lastPlayerID, fake.lastSeasonID)
	}
}

func TestNemesisBossWithoutEncounterDataIsNull(t *testing.T) {
	fake := &fakePublicEventsRepository{}
	recorder := servePublic(fake, "/api/players/"+testPublicPlayerID+"/nemesis-boss")
	if recorder.Code != http.StatusOK || strings.TrimSpace(recorder.Body.String()) != `{"nemesisBoss":null}` {
		t.Fatalf("expected null nemesis, got %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestPublicEventRoutesPassValidatedFilters(t *testing.T) {
	fake := &fakePublicEventsRepository{}
	cursor := repository.EncodeEventCursor(repository.EventCursor{DiedAt: time.Date(2025, 3, 1, 20, 0, 0, 0, time.UTC), ID: testPublicRunID})
	recorder := servePublic(fake, "/api/deaths?seasonId="+strings.ToUpper(testPublicSeasonID)+
		"&playerId="+testPublicPlayerID+"&dungeonId="+testPublicDungeonID+"&runId="+testPublicRunID+
		"&limit=50&before="+cursor)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}
	got := fake.lastFilter
	if got.SeasonID != testPublicSeasonID || got.PlayerID != testPublicPlayerID || got.DungeonID != testPublicDungeonID ||
		got.RunID != testPublicRunID || got.Limit != 50 || got.Before == nil || got.Before.ID != testPublicRunID {
		t.Fatalf("unexpected filter %#v", got)
	}
}

func TestPublicEventRoutesRejectInvalidInput(t *testing.T) {
	cases := map[string]string{
		"/api/deaths?seasonId=nope":            "seasonId",
		"/api/deaths?playerId=1":               "playerId",
		"/api/deaths?dungeonId=x":              "dungeonId",
		"/api/deaths?runId=x":                  "runId",
		"/api/deaths?limit=0":                  "limit",
		"/api/deaths?limit=51":                 "limit",
		"/api/deaths?limit=abc":                "limit",
		"/api/deaths?before=not-a-cursor":      "before",
		"/api/runs?playerId=x":                 "playerId",
		"/api/runs?limit=999":                  "limit",
		"/api/runs?before=!!!":                 "before",
		"/api/players/not-a-uuid/nemesis-boss": "playerId",
		"/api/players/" + testPublicPlayerID + "/nemesis-boss?seasonId=x": "seasonId",
	}
	for target, field := range cases {
		fake := &fakePublicEventsRepository{}
		recorder := servePublic(fake, target)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", target, recorder.Code)
			continue
		}
		if !strings.Contains(recorder.Body.String(), field) {
			t.Errorf("%s: message should name %s: %s", target, field, recorder.Body.String())
		}
		if fake.calls != 0 {
			t.Errorf("%s: repository must not be called on invalid input", target)
		}
	}
}

// runId is a deaths-only filter; /api/runs ignores it rather than rejecting.
func TestPublicRunsIgnoresRunFilter(t *testing.T) {
	fake := &fakePublicEventsRepository{}
	recorder := servePublic(fake, "/api/runs?runId=nope")
	if recorder.Code != http.StatusOK || fake.lastFilter.RunID != "" {
		t.Fatalf("expected runId to be ignored on /api/runs, got %d %#v", recorder.Code, fake.lastFilter)
	}
}

func TestPublicEventRoutesMapRepositoryErrors(t *testing.T) {
	cases := []struct {
		err    error
		status int
	}{
		{repository.ErrNotFound, http.StatusNotFound},
		{repository.ErrDatabaseNotConfigured, http.StatusInternalServerError},
		{context.Canceled, 499},
	}
	for _, testCase := range cases {
		for _, target := range []string{"/api/deaths", "/api/runs", "/api/players/" + testPublicPlayerID + "/nemesis-boss"} {
			recorder := servePublic(&fakePublicEventsRepository{err: testCase.err}, target)
			if recorder.Code != testCase.status {
				t.Errorf("%s with %v: expected %d, got %d", target, testCase.err, testCase.status, recorder.Code)
			}
			if strings.Contains(recorder.Body.String(), "database") {
				t.Errorf("%s: error body must not describe internals: %s", target, recorder.Body.String())
			}
		}
	}
}

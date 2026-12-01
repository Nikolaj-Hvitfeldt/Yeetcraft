//go:build integration

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"yeetcraft/backend/internal/companion"
	"yeetcraft/backend/internal/repository"
	"yeetcraft/backend/internal/testdb"
)

// End-to-end over HTTP against the guarded _test database: deaths go in through
// the real companion ingest handler and a correction, then the public routes
// are read as raw JSON. Proves at the wire that GUIDs, client ids, ignored
// events, and held uploads never reach the public responses.

var handlerIntegrationClient *testdb.Client

func TestMain(m *testing.M) {
	ctx := context.Background()
	client, err := testdb.NewIntegrationClient(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "handler integration tests: %v\n", err)
		os.Exit(1)
	}
	handlerIntegrationClient = client
	code := m.Run()
	_ = client.ResetAndVerify(ctx)
	client.Close()
	os.Exit(code)
}

const (
	integrationSebGUID     = "Player-9999-00000001"
	integrationUnknownGUID = "Player-9999-0000FFFF"
	integrationRunStart    = "2025-03-01T20:00:00.000000000Z"
)

func integrationEvent(guid string, death string, encounterID *int) map[string]any {
	runID := companion.ClientRunID(integrationRunStart, testdb.DungeonAlphaChallengeMapID, 12)
	spellID := testdb.SeededSpellID
	var encounter any
	if encounterID != nil {
		encounter = map[string]any{"encounterId": *encounterID}
	}
	return map[string]any{
		"clientEventId": companion.ClientEventID(runID, guid, death, 0),
		"characterGuid": guid,
		"deathInstant":  death,
		"ordinal":       0,
		"run": map[string]any{
			"clientRunId":               runID,
			"challengeModeStartInstant": integrationRunStart,
			"challengeMapId":            testdb.DungeonAlphaChallengeMapID,
			"keystoneLevel":             12,
		},
		"encounter": encounter,
		"causes": []map[string]any{{
			"rank": 1, "sourceType": "spell", "spellId": spellID,
			"amount": 120000, "overkill": 5000, "confidence": "medium",
		}},
	}
}

func integrationRouter() http.Handler {
	pool := handlerIntegrationClient.Pool()
	router := chi.NewRouter()
	RegisterPublicEventRoutes(router, NewPublicEventsHandler(repository.NewPublicEventsRepository(pool)))
	// Auth middleware is covered by the middleware tests; here only the handlers.
	router.Post("/api/companion/v1/deaths/batch", NewCompanionIngestHandler(repository.NewIngestRepository(pool)).IngestDeathsBatch)
	router.Post("/api/death-events/{eventId}/corrections", NewCorrectionsHandler(repository.NewCorrectionsRepository(pool)).Create)
	return router
}

func doJSON(t *testing.T, router http.Handler, method string, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(encoded)
	} else {
		reader = bytes.NewReader(nil)
	}
	request := httptest.NewRequest(method, target, reader)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func requirePublicBodyClean(t *testing.T, target string, body string, hiddenIDs ...string) {
	t.Helper()
	for _, forbidden := range append([]string{"Player-9999", "sha256:", "uid\"", "realm", "revision", "ignored"}, hiddenIDs...) {
		if strings.Contains(body, forbidden) {
			t.Fatalf("%s leaked %q: %s", target, forbidden, body)
		}
	}
}

func TestPublicRoutesOverHTTPHideGUIDsIgnoredAndHeld(t *testing.T) {
	ctx := context.Background()
	if err := handlerIntegrationClient.ResetAndVerify(ctx); err != nil {
		t.Fatalf("reset: %v", err)
	}
	t.Cleanup(func() { _ = handlerIntegrationClient.Reset(context.Background()) })
	router := integrationRouter()
	boss := testdb.EncounterAlphaOneID

	upload := doJSON(t, router, http.MethodPost, "/api/companion/v1/deaths/batch", map[string]any{
		"schemaVersion": 1,
		"batchId":       "a7000001-0001-4000-8000-000000000001",
		"events": []map[string]any{
			integrationEvent(integrationSebGUID, "2025-03-01T20:10:00.000000000Z", &boss),
			integrationEvent(integrationSebGUID, "2025-03-01T20:20:00.000000000Z", nil),
			integrationEvent(integrationUnknownGUID, "2025-03-01T20:30:00.000000000Z", &boss),
		},
	})
	if upload.Code != http.StatusOK {
		t.Fatalf("ingest: %d %s", upload.Code, upload.Body.String())
	}
	var ingested struct {
		Results []struct {
			Outcome       string  `json:"outcome"`
			ServerEventID *string `json:"serverEventId"`
		} `json:"results"`
	}
	if err := json.Unmarshal(upload.Body.Bytes(), &ingested); err != nil || len(ingested.Results) != 3 {
		t.Fatalf("decode ingest: %v %s", err, upload.Body.String())
	}
	if ingested.Results[0].Outcome != "accepted" || ingested.Results[1].Outcome != "accepted" || ingested.Results[2].Outcome != "needs_review" {
		t.Fatalf("unexpected outcomes %s", upload.Body.String())
	}
	bossEventID := *ingested.Results[0].ServerEventID
	trashEventID := *ingested.Results[1].ServerEventID

	correction := doJSON(t, router, http.MethodPost, "/api/death-events/"+trashEventID+"/corrections", map[string]any{
		"idempotencyKey": "c0000007-0000-4000-8000-0000000000aa", "actor": "website-operator",
		"expectedEventRevision": 1, "toCategory": "ignored",
	})
	if correction.Code != http.StatusOK {
		t.Fatalf("correction: %d %s", correction.Code, correction.Body.String())
	}

	deaths := doJSON(t, router, http.MethodGet, "/api/deaths", nil)
	if deaths.Code != http.StatusOK {
		t.Fatalf("deaths: %d", deaths.Code)
	}
	requirePublicBodyClean(t, "/api/deaths", deaths.Body.String(), trashEventID)
	var deathPage repository.PublicDeathPage
	if err := json.Unmarshal(deaths.Body.Bytes(), &deathPage); err != nil {
		t.Fatalf("decode deaths: %v", err)
	}
	if len(deathPage.Deaths) != 1 || deathPage.Deaths[0].ID != bossEventID {
		t.Fatalf("only the accepted, non-ignored death may be public: %s", deaths.Body.String())
	}

	runs := doJSON(t, router, http.MethodGet, "/api/runs?playerId="+testdb.PlayerSebID, nil)
	if runs.Code != http.StatusOK || !strings.Contains(runs.Body.String(), `"deaths":1`) {
		t.Fatalf("runs: %d %s", runs.Code, runs.Body.String())
	}
	requirePublicBodyClean(t, "/api/runs", runs.Body.String(), trashEventID)

	nemesis := doJSON(t, router, http.MethodGet, "/api/players/"+testdb.PlayerSebID+"/nemesis-boss", nil)
	if nemesis.Code != http.StatusOK || !strings.Contains(nemesis.Body.String(), `"Test Boss Alpha One"`) ||
		!strings.Contains(nemesis.Body.String(), `"totalMistakes":1`) {
		t.Fatalf("nemesis: %d %s", nemesis.Code, nemesis.Body.String())
	}
	requirePublicBodyClean(t, "nemesis-boss", nemesis.Body.String())

	unknown := doJSON(t, router, http.MethodGet, "/api/players/eeee0002-0000-4000-8000-0000000000ff/nemesis-boss", nil)
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown player: expected 404, got %d", unknown.Code)
	}
}

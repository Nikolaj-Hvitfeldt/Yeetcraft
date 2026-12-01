package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"yeetcraft/backend/internal/repository"
)

const (
	testReviewItemID  = "55555555-5555-4555-8555-555555555555"
	testCharacterID   = "66666666-6666-4666-8666-666666666666"
	testReviewDungeon = "77777777-7777-4777-8777-777777777777"
)

type fakeReviewRepository struct {
	eventPage  repository.DeathEventPage
	event      repository.DeathEventView
	queue      repository.ReviewQueue
	results    []repository.ReprocessResult
	err        error
	calls      int
	lastFilter repository.DeathEventFilter
	lastQueue  repository.ReviewItemFilter
	lastIDs    []string
	lastItemID string
	lastTarget string
}

func (fake *fakeReviewRepository) ListDeathEvents(_ context.Context, filter repository.DeathEventFilter) (repository.DeathEventPage, error) {
	fake.calls++
	fake.lastFilter = filter
	return fake.eventPage, fake.err
}

func (fake *fakeReviewRepository) GetDeathEvent(_ context.Context, eventID string) (repository.DeathEventView, error) {
	fake.calls++
	fake.lastItemID = eventID
	return fake.event, fake.err
}

func (fake *fakeReviewRepository) ListReviewItems(_ context.Context, filter repository.ReviewItemFilter) (repository.ReviewQueue, error) {
	fake.calls++
	fake.lastQueue = filter
	return fake.queue, fake.err
}

func (fake *fakeReviewRepository) ReprocessReviewItems(_ context.Context, itemIDs []string) ([]repository.ReprocessResult, error) {
	fake.calls++
	fake.lastIDs = itemIDs
	return fake.results, fake.err
}

func (fake *fakeReviewRepository) AssignReviewCharacter(_ context.Context, itemID string, characterID string) ([]repository.ReprocessResult, error) {
	fake.calls++
	fake.lastItemID = itemID
	fake.lastTarget = characterID
	return fake.results, fake.err
}

func (fake *fakeReviewRepository) AssignReviewDungeon(_ context.Context, itemID string, dungeonID string) ([]repository.ReprocessResult, error) {
	fake.calls++
	fake.lastItemID = itemID
	fake.lastTarget = dungeonID
	return fake.results, fake.err
}

func serveReview(fake *fakeReviewRepository, method string, target string, body string) *httptest.ResponseRecorder {
	router := chi.NewRouter()
	RegisterReviewRoutes(router, NewReviewHandler(fake))
	var reader *bytes.Reader
	if body != "" {
		reader = bytes.NewReader([]byte(body))
	} else {
		reader = bytes.NewReader(nil)
	}
	request := httptest.NewRequest(method, target, reader)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func decodeErrorCode(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var body ErrorResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body: %v (%s)", err, recorder.Body.String())
	}
	return body.Error
}

func TestListDeathEventsPassesFiltersAndReturnsPage(t *testing.T) {
	spellID := 1234
	next := "cursor"
	fake := &fakeReviewRepository{eventPage: repository.DeathEventPage{
		Events: []repository.DeathEventView{{
			ServerEventID: testEventID, Category: "death", Revision: 3,
			DiedAt:       time.Date(2025, 3, 1, 20, 0, 0, 0, time.UTC),
			PrimaryCause: &repository.EventCause{SourceType: "spell", SpellID: &spellID, Confidence: "high"},
		}},
		NextCursor: &next,
	}}
	cursor := repository.EncodeEventCursor(repository.EventCursor{DiedAt: time.Date(2025, 3, 1, 20, 0, 0, 0, time.UTC), ID: testEventID})
	recorder := serveReview(fake, http.MethodGet,
		"/api/death-events?seasonId=11111111-1111-4111-8111-111111111111&playerId=22222222-2222-4222-8222-222222222222&dungeonId=33333333-3333-4333-8333-333333333333&category=yeet&limit=25&before="+cursor, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}
	if fake.lastFilter.SeasonID != "11111111-1111-4111-8111-111111111111" || fake.lastFilter.Category != "yeet" ||
		fake.lastFilter.Limit != 25 || fake.lastFilter.Before == nil || fake.lastFilter.Before.ID != testEventID {
		t.Fatalf("filters not passed through: %#v", fake.lastFilter)
	}
	var page struct {
		Events []struct {
			ServerEventID string `json:"serverEventId"`
			Revision      int    `json:"revision"`
			PrimaryCause  struct {
				SpellID int `json:"spellId"`
			} `json:"primaryCause"`
		} `json:"events"`
		NextCursor string `json:"nextCursor"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(page.Events) != 1 || page.Events[0].Revision != 3 || page.Events[0].PrimaryCause.SpellID != 1234 || page.NextCursor != "cursor" {
		t.Fatalf("unexpected body %s", recorder.Body.String())
	}
}

func TestListDeathEventsEmptyPageIsAnArray(t *testing.T) {
	fake := &fakeReviewRepository{eventPage: repository.DeathEventPage{Events: []repository.DeathEventView{}}}
	recorder := serveReview(fake, http.MethodGet, "/api/death-events", "")
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"events":[]`) || !strings.Contains(recorder.Body.String(), `"nextCursor":null`) {
		t.Fatalf("expected empty array page, got %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestListDeathEventsValidation(t *testing.T) {
	cases := map[string]string{
		"bad season":   "/api/death-events?seasonId=nope",
		"bad player":   "/api/death-events?playerId=nope",
		"bad dungeon":  "/api/death-events?dungeonId=nope",
		"bad category": "/api/death-events?category=possible_yeet",
		"zero limit":   "/api/death-events?limit=0",
		"huge limit":   "/api/death-events?limit=201",
		"text limit":   "/api/death-events?limit=ten",
		"bad cursor":   "/api/death-events?before=!!!",
		"forged cursor": "/api/death-events?before=" +
			"MjAyNS0wMy0wMVQyMDowMDowMFp8bm90LWEtdXVpZA",
	}
	for name, target := range cases {
		t.Run(name, func(t *testing.T) {
			fake := &fakeReviewRepository{}
			recorder := serveReview(fake, http.MethodGet, target, "")
			if recorder.Code != http.StatusBadRequest || fake.calls != 0 {
				t.Fatalf("expected 400 without repository call, got %d (calls %d)", recorder.Code, fake.calls)
			}
		})
	}
}

func TestGetDeathEvent(t *testing.T) {
	fake := &fakeReviewRepository{event: repository.DeathEventView{ServerEventID: testEventID, Revision: 2}}
	recorder := serveReview(fake, http.MethodGet, "/api/death-events/"+strings.ToUpper(testEventID), "")
	if recorder.Code != http.StatusOK || fake.lastItemID != testEventID || !strings.Contains(recorder.Body.String(), `"revision":2`) {
		t.Fatalf("unexpected %d %s (id %s)", recorder.Code, recorder.Body.String(), fake.lastItemID)
	}

	if recorder := serveReview(&fakeReviewRepository{}, http.MethodGet, "/api/death-events/nope", ""); recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", recorder.Code)
	}
	if recorder := serveReview(&fakeReviewRepository{err: repository.ErrNotFound}, http.MethodGet, "/api/death-events/"+testEventID, ""); recorder.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", recorder.Code)
	}
	if recorder := serveReview(&fakeReviewRepository{err: errors.New("boom")}, http.MethodGet, "/api/death-events/"+testEventID, ""); recorder.Code != http.StatusInternalServerError ||
		strings.Contains(recorder.Body.String(), "boom") {
		t.Fatalf("expected opaque 500, got %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestListReviewItems(t *testing.T) {
	fake := &fakeReviewRepository{queue: repository.ReviewQueue{
		Items:                []repository.ReviewItemView{{ID: testReviewItemID, ReasonCode: repository.ReviewUnknownCharacter, Status: "open", CharacterGUID: "Player-9999-0000FFFF"}},
		OpenCounts:           map[string]int{repository.ReviewUnknownCharacter: 1},
		AssignableCharacters: []repository.AssignableCharacter{},
		AssignableDungeons:   []repository.AssignableDungeon{},
	}}
	recorder := serveReview(fake, http.MethodGet, "/api/review-items?status=all&limit=10", "")
	if recorder.Code != http.StatusOK || fake.lastQueue.Status != "all" || fake.lastQueue.Limit != 10 {
		t.Fatalf("unexpected %d %#v", recorder.Code, fake.lastQueue)
	}
	if !strings.Contains(recorder.Body.String(), `"characterGuid":"Player-9999-0000FFFF"`) || !strings.Contains(recorder.Body.String(), `"unknown_character":1`) {
		t.Fatalf("unexpected body %s", recorder.Body.String())
	}

	for _, target := range []string{"/api/review-items?status=closed", "/api/review-items?limit=501"} {
		fake := &fakeReviewRepository{}
		if recorder := serveReview(fake, http.MethodGet, target, ""); recorder.Code != http.StatusBadRequest || fake.calls != 0 {
			t.Fatalf("%s: expected 400, got %d", target, recorder.Code)
		}
	}
}

func TestReprocess(t *testing.T) {
	serverEventID := testEventID
	fake := &fakeReviewRepository{results: []repository.ReprocessResult{
		{ReviewItemID: testReviewItemID, Outcome: repository.OutcomeAccepted, Code: repository.OutcomeAccepted, ServerEventID: &serverEventID},
	}}
	recorder := serveReview(fake, http.MethodPost, "/api/review-items/reprocess", `{"reviewItemIds":["`+strings.ToUpper(testReviewItemID)+`"]}`)
	if recorder.Code != http.StatusOK || len(fake.lastIDs) != 1 || fake.lastIDs[0] != testReviewItemID {
		t.Fatalf("unexpected %d %#v", recorder.Code, fake.lastIDs)
	}
	if !strings.Contains(recorder.Body.String(), `"outcome":"accepted"`) {
		t.Fatalf("unexpected body %s", recorder.Body.String())
	}

	all := &fakeReviewRepository{results: []repository.ReprocessResult{}}
	if recorder := serveReview(all, http.MethodPost, "/api/review-items/reprocess", `{}`); recorder.Code != http.StatusOK ||
		len(all.lastIDs) != 0 || !strings.Contains(recorder.Body.String(), `"results":[]`) {
		t.Fatalf("empty body reprocesses every open item: %d %s", recorder.Code, recorder.Body.String())
	}

	for name, body := range map[string]string{
		"bad id":        `{"reviewItemIds":["nope"]}`,
		"unknown field": `{"reviewItemIds":[],"force":true}`,
		"invalid json":  `{"reviewItemIds":`,
	} {
		fake := &fakeReviewRepository{}
		if recorder := serveReview(fake, http.MethodPost, "/api/review-items/reprocess", body); recorder.Code != http.StatusBadRequest || fake.calls != 0 {
			t.Fatalf("%s: expected 400, got %d", name, recorder.Code)
		}
	}
}

func TestAssignCharacterAndDungeon(t *testing.T) {
	fake := &fakeReviewRepository{results: []repository.ReprocessResult{}}
	recorder := serveReview(fake, http.MethodPost, "/api/review-items/"+testReviewItemID+"/assign-character", `{"characterId":"`+testCharacterID+`"}`)
	if recorder.Code != http.StatusOK || fake.lastItemID != testReviewItemID || fake.lastTarget != testCharacterID {
		t.Fatalf("assign character: %d %#v", recorder.Code, fake)
	}

	fake = &fakeReviewRepository{results: []repository.ReprocessResult{}}
	recorder = serveReview(fake, http.MethodPost, "/api/review-items/"+testReviewItemID+"/assign-dungeon", `{"dungeonId":"`+testReviewDungeon+`"}`)
	if recorder.Code != http.StatusOK || fake.lastTarget != testReviewDungeon {
		t.Fatalf("assign dungeon: %d %#v", recorder.Code, fake)
	}

	invalid := map[string][2]string{
		"bad item":          {"/api/review-items/nope/assign-character", `{"characterId":"` + testCharacterID + `"}`},
		"bad character":     {"/api/review-items/" + testReviewItemID + "/assign-character", `{"characterId":"nope"}`},
		"missing character": {"/api/review-items/" + testReviewItemID + "/assign-character", `{}`},
		"guid in body":      {"/api/review-items/" + testReviewItemID + "/assign-character", `{"characterId":"` + testCharacterID + `","guid":"Player-1"}`},
		"bad dungeon":       {"/api/review-items/" + testReviewItemID + "/assign-dungeon", `{"dungeonId":"nope"}`},
		"map id in body":    {"/api/review-items/" + testReviewItemID + "/assign-dungeon", `{"dungeonId":"` + testReviewDungeon + `","challengeMapId":1}`},
	}
	for name, request := range invalid {
		fake := &fakeReviewRepository{}
		if recorder := serveReview(fake, http.MethodPost, request[0], request[1]); recorder.Code != http.StatusBadRequest || fake.calls != 0 {
			t.Fatalf("%s: expected 400, got %d", name, recorder.Code)
		}
	}
}

func TestReviewErrorMapping(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{repository.ErrReviewItemNotFound, http.StatusNotFound, "Not Found"},
		{repository.ErrCharacterNotFound, http.StatusNotFound, "Not Found"},
		{repository.ErrDungeonNotFound, http.StatusNotFound, "Not Found"},
		{repository.ErrCharacterHasGUID, http.StatusConflict, ReviewCodeCharacterHasGUID},
		{repository.ErrGUIDAlreadyAssigned, http.StatusConflict, ReviewCodeGUIDAlreadyAssigned},
		{repository.ErrDungeonHasMapID, http.StatusConflict, ReviewCodeDungeonHasMapID},
		{repository.ErrMapIDAlreadyAssigned, http.StatusConflict, ReviewCodeMapIDAlreadyAssigned},
		{repository.ErrNegativeAggregate, http.StatusConflict, CorrectionCodeNegativeAggregate},
		{repository.ErrEventIDConflict, http.StatusConflict, "event_id_conflict"},
		{errors.New("database down"), http.StatusInternalServerError, "Internal Server Error"},
	}
	for _, testCase := range cases {
		fake := &fakeReviewRepository{err: testCase.err}
		recorder := serveReview(fake, http.MethodPost, "/api/review-items/"+testReviewItemID+"/assign-character", `{"characterId":"`+testCharacterID+`"}`)
		if recorder.Code != testCase.status || decodeErrorCode(t, recorder) != testCase.code {
			t.Fatalf("%v: expected %d %s, got %d %s", testCase.err, testCase.status, testCase.code, recorder.Code, recorder.Body.String())
		}
		if strings.Contains(recorder.Body.String(), "database down") {
			t.Fatal("internal errors must not leak")
		}
	}
}

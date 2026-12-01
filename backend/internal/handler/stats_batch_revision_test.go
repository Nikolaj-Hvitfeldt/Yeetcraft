package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"yeetcraft/backend/internal/repository"
)

func intPointer(value int) *int {
	return &value
}

func TestSetStatsBatchExpectedRevision(t *testing.T) {
	t.Run("absent expectedRevision stays back-compatible", func(t *testing.T) {
		fake := &fakeStatsRepository{setStatsBatchResult: []repository.StatRow{{DungeonID: testDungeonID, Revision: 1}}}
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPatch, "/api/stats/batch", bytes.NewReader([]byte(
			`{"playerId":"`+testPlayerID+`","seasonId":"`+testSeasonID+`","stats":[{"dungeonId":"`+testDungeonID+`","deaths":1,"yeets":0}]}`,
		)))

		NewStatsHandler(fake).SetStatsBatch(recorder, request)

		if recorder.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d body=%s", recorder.Code, recorder.Body.String())
		}
		if fake.setStatsBatchUpdates[0].ExpectedRevision != nil {
			t.Fatalf("expected nil ExpectedRevision, got %v", *fake.setStatsBatchUpdates[0].ExpectedRevision)
		}

		var payload map[string][]map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if payload["stats"][0]["revision"] != float64(1) {
			t.Fatalf("expected revision in response row, got %#v", payload["stats"][0])
		}
	})

	t.Run("expectedRevision is passed to the repository", func(t *testing.T) {
		fake := &fakeStatsRepository{setStatsBatchResult: []repository.StatRow{}}
		recorder := httptest.NewRecorder()

		NewStatsHandler(fake).SetStatsBatch(recorder, newSetStatsBatchRequest(t, SetStatsBatchRequest{
			PlayerID: testPlayerID,
			SeasonID: testSeasonID,
			Stats: []SetStatsBatchDungeonUpdate{
				{DungeonID: testDungeonID, Deaths: 1, Yeets: 0, ExpectedRevision: intPointer(0)},
				{DungeonID: testDungeon2, Deaths: 2, Yeets: 1, ExpectedRevision: intPointer(4)},
			},
		}))

		if recorder.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", recorder.Code)
		}
		updates := fake.setStatsBatchUpdates
		if updates[0].ExpectedRevision == nil || *updates[0].ExpectedRevision != 0 ||
			updates[1].ExpectedRevision == nil || *updates[1].ExpectedRevision != 4 {
			t.Fatalf("unexpected expected revisions: %#v", updates)
		}
	})

	t.Run("negative expectedRevision is rejected before the repository", func(t *testing.T) {
		fake := &fakeStatsRepository{}
		recorder := httptest.NewRecorder()

		NewStatsHandler(fake).SetStatsBatch(recorder, newSetStatsBatchRequest(t, SetStatsBatchRequest{
			PlayerID: testPlayerID,
			SeasonID: testSeasonID,
			Stats:    []SetStatsBatchDungeonUpdate{{DungeonID: testDungeonID, ExpectedRevision: intPointer(-1)}},
		}))

		if recorder.Code != http.StatusBadRequest || fake.setStatsBatchCallCount != 0 {
			t.Fatalf("expected 400 without repository call, got %d calls=%d", recorder.Code, fake.setStatsBatchCallCount)
		}
	})

	t.Run("stale revision maps to 409 stale_revision with conflicts", func(t *testing.T) {
		fake := &fakeStatsRepository{setStatsBatchErr: &repository.StaleRevisionError{Conflicts: []repository.RevisionConflict{
			{DungeonID: testDungeonID, ExpectedRevision: 1, CurrentRevision: 3},
		}}}
		recorder := httptest.NewRecorder()

		NewStatsHandler(fake).SetStatsBatch(recorder, newSetStatsBatchRequest(t, SetStatsBatchRequest{
			PlayerID: testPlayerID,
			SeasonID: testSeasonID,
			Stats:    []SetStatsBatchDungeonUpdate{{DungeonID: testDungeonID, ExpectedRevision: intPointer(1)}},
		}))

		if recorder.Code != http.StatusConflict {
			t.Fatalf("expected 409, got %d", recorder.Code)
		}
		var payload StaleRevisionResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if payload.Error != "stale_revision" || payload.Message == "" || len(payload.Conflicts) != 1 ||
			payload.Conflicts[0].CurrentRevision != 3 || payload.Conflicts[0].DungeonID != testDungeonID {
			t.Fatalf("unexpected stale payload: %#v", payload)
		}
	})
}

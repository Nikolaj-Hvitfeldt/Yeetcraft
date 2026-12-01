package handler

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"yeetcraft/backend/internal/repository"
)

const privateGUIDSample = "Player-0000-0000ABCD"

func captureRepositoryErrorLogs(t *testing.T) *[]string {
	t.Helper()
	logs := []string{}
	previous := repositoryErrorLogf
	repositoryErrorLogf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	t.Cleanup(func() { repositoryErrorLogf = previous })
	return &logs
}

func requireErrorBody(t *testing.T, recorder *httptest.ResponseRecorder, status int, errorText string) {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("expected status %d, got %d body=%s", status, recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"error":"`+errorText+`"`) {
		t.Fatalf("expected error %q, got %s", errorText, recorder.Body.String())
	}
}

func statUpdates(count int) []SetStatsBatchDungeonUpdate {
	updates := make([]SetStatsBatchDungeonUpdate, 0, count)
	for index := 0; index < count; index++ {
		updates = append(updates, SetStatsBatchDungeonUpdate{
			DungeonID: fmt.Sprintf("22222222-2222-4222-8222-%012d", index),
			Deaths:    1,
		})
	}
	return updates
}

// Y1-02: oversized bodies are rejected with 413 before the repository is called.
func TestDecodeJSONRequestRejectsOversizedBody(t *testing.T) {
	oversized := strings.Repeat("a", maxJSONRequestBodyBytes+1)

	t.Run("stats batch", func(t *testing.T) {
		fake := &fakeStatsRepository{}
		body := `{"playerId":"` + oversized + `","seasonId":"` + testSeasonID + `","stats":[]}`
		request := httptest.NewRequest(http.MethodPatch, "/api/stats/batch", strings.NewReader(body))
		recorder := httptest.NewRecorder()

		NewStatsHandler(fake).SetStatsBatch(recorder, request)

		requireErrorBody(t, recorder, http.StatusRequestEntityTooLarge, "Payload Too Large")
		if fake.setStatsBatchCallCount != 0 {
			t.Fatal("expected repository not to be called")
		}
	})

	t.Run("corrections", func(t *testing.T) {
		fake := &fakeCorrectionsRepository{}
		body := `{"idempotencyKey":"` + testIdempotencyKey + `","actor":"` + oversized + `","expectedEventRevision":1,"toCategory":"yeet"}`

		recorder := serveCorrection(fake, testEventID, body)

		requireErrorBody(t, recorder, http.StatusRequestEntityTooLarge, "Payload Too Large")
		if fake.callCount != 0 {
			t.Fatal("expected repository not to be called")
		}
	})

	t.Run("malformed JSON under the limit is still 400", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodPatch, "/api/stats/batch", strings.NewReader("{invalid"))
		recorder := httptest.NewRecorder()

		NewStatsHandler(&fakeStatsRepository{}).SetStatsBatch(recorder, request)

		requireErrorBody(t, recorder, http.StatusBadRequest, "Bad Request")
	})
}

// Y1-02: the batch size is capped.
func TestSetStatsBatchCapsUpdateCount(t *testing.T) {
	t.Run("more than the cap is 400", func(t *testing.T) {
		fake := &fakeStatsRepository{}
		recorder := httptest.NewRecorder()

		NewStatsHandler(fake).SetStatsBatch(recorder, newSetStatsBatchRequest(t, SetStatsBatchRequest{
			PlayerID: testPlayerID,
			SeasonID: testSeasonID,
			Stats:    statUpdates(maxStatsBatchUpdates + 1),
		}))

		requireErrorBody(t, recorder, http.StatusBadRequest, "Bad Request")
		if !strings.Contains(recorder.Body.String(), fmt.Sprintf("at most %d", maxStatsBatchUpdates)) {
			t.Fatalf("expected cap message, got %s", recorder.Body.String())
		}
		if fake.setStatsBatchCallCount != 0 {
			t.Fatal("expected repository not to be called")
		}
	})

	t.Run("exactly the cap is accepted", func(t *testing.T) {
		fake := &fakeStatsRepository{}
		recorder := httptest.NewRecorder()

		NewStatsHandler(fake).SetStatsBatch(recorder, newSetStatsBatchRequest(t, SetStatsBatchRequest{
			PlayerID: testPlayerID,
			SeasonID: testSeasonID,
			Stats:    statUpdates(maxStatsBatchUpdates),
		}))

		if recorder.Code != http.StatusOK || fake.setStatsBatchCallCount != 1 {
			t.Fatalf("expected 200 and one repository call, got %d (%d calls)", recorder.Code, fake.setStatsBatchCallCount)
		}
		if len(fake.setStatsBatchUpdates) != maxStatsBatchUpdates {
			t.Fatalf("expected %d updates, got %d", maxStatsBatchUpdates, len(fake.setStatsBatchUpdates))
		}
	})
}

// Y1-04: IDs are lowercased, so case variants of one dungeon are duplicates and the
// repository only ever sees lowercase IDs.
func TestSetStatsBatchNormalizesIDCase(t *testing.T) {
	t.Run("case-variant duplicate dungeon IDs are 400", func(t *testing.T) {
		fake := &fakeStatsRepository{}
		recorder := httptest.NewRecorder()
		upperDungeon := "AAAAAAAA-2222-4222-8222-222222222222"

		NewStatsHandler(fake).SetStatsBatch(recorder, newSetStatsBatchRequest(t, SetStatsBatchRequest{
			PlayerID: testPlayerID,
			SeasonID: testSeasonID,
			Stats: []SetStatsBatchDungeonUpdate{
				{DungeonID: upperDungeon, Deaths: 1},
				{DungeonID: strings.ToLower(upperDungeon), Deaths: 2},
			},
		}))

		requireErrorBody(t, recorder, http.StatusBadRequest, "Bad Request")
		if !strings.Contains(recorder.Body.String(), "duplicate dungeonId") {
			t.Fatalf("expected duplicate message, got %s", recorder.Body.String())
		}
		if fake.setStatsBatchCallCount != 0 {
			t.Fatal("expected repository not to be called")
		}
	})

	t.Run("repository receives lowercase IDs", func(t *testing.T) {
		fake := &fakeStatsRepository{}
		recorder := httptest.NewRecorder()
		upperPlayer := "ABCDEF00-3333-4333-8333-333333333333"
		upperSeason := "ABCDEF00-1111-4111-8111-111111111111"
		upperDungeon := "ABCDEF00-2222-4222-8222-222222222222"

		NewStatsHandler(fake).SetStatsBatch(recorder, newSetStatsBatchRequest(t, SetStatsBatchRequest{
			PlayerID: upperPlayer,
			SeasonID: upperSeason,
			Stats:    []SetStatsBatchDungeonUpdate{{DungeonID: upperDungeon, Deaths: 1}},
		}))

		if recorder.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d body=%s", recorder.Code, recorder.Body.String())
		}
		if fake.setStatsBatchPlayerID != strings.ToLower(upperPlayer) ||
			fake.setStatsBatchSeasonID != strings.ToLower(upperSeason) ||
			fake.setStatsBatchUpdates[0].DungeonID != strings.ToLower(upperDungeon) {
			t.Fatalf("expected lowercase IDs, got player=%q season=%q dungeon=%q",
				fake.setStatsBatchPlayerID, fake.setStatsBatchSeasonID, fake.setStatsBatchUpdates[0].DungeonID)
		}
	})
}

// Y1-05: deaths/yeets have an upper bound.
func TestSetStatsBatchCapsStatValues(t *testing.T) {
	cases := []struct {
		name   string
		update SetStatsBatchDungeonUpdate
		status int
	}{
		{"deaths at the cap", SetStatsBatchDungeonUpdate{DungeonID: testDungeonID, Deaths: maxStatValue}, http.StatusOK},
		{"yeets at the cap", SetStatsBatchDungeonUpdate{DungeonID: testDungeonID, Yeets: maxStatValue}, http.StatusOK},
		{"deaths over the cap", SetStatsBatchDungeonUpdate{DungeonID: testDungeonID, Deaths: maxStatValue + 1}, http.StatusBadRequest},
		{"yeets over the cap", SetStatsBatchDungeonUpdate{DungeonID: testDungeonID, Yeets: maxStatValue + 1}, http.StatusBadRequest},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := &fakeStatsRepository{}
			recorder := httptest.NewRecorder()

			NewStatsHandler(fake).SetStatsBatch(recorder, newSetStatsBatchRequest(t, SetStatsBatchRequest{
				PlayerID: testPlayerID,
				SeasonID: testSeasonID,
				Stats:    []SetStatsBatchDungeonUpdate{testCase.update},
			}))

			if recorder.Code != testCase.status {
				t.Fatalf("expected %d, got %d body=%s", testCase.status, recorder.Code, recorder.Body.String())
			}
			if wantCalls := map[bool]int{true: 1, false: 0}[testCase.status == http.StatusOK]; fake.setStatsBatchCallCount != wantCalls {
				t.Fatalf("expected %d repository calls, got %d", wantCalls, fake.setStatsBatchCallCount)
			}
		})
	}
}

// Y1-05: a numeric overflow from PostgreSQL is a client error, not a 500.
func TestWriteRepositoryErrorMapsNumericOutOfRange(t *testing.T) {
	logs := captureRepositoryErrorLogs(t)
	recorder := httptest.NewRecorder()

	writeRepositoryError(recorder, fmt.Errorf("set stats: %w", &pgconn.PgError{Code: "22003", Message: "integer out of range"}))

	requireErrorBody(t, recorder, http.StatusBadRequest, "Bad Request")
	if len(*logs) != 0 {
		t.Fatalf("expected no error log for a client error, got %q", *logs)
	}
}

func TestWriteRepositoryErrorKeepsUUIDMapping(t *testing.T) {
	recorder := httptest.NewRecorder()

	writeRepositoryError(recorder, &pgconn.PgError{Code: "22P02"})

	requireErrorBody(t, recorder, http.StatusBadRequest, "Bad Request")
	if !strings.Contains(recorder.Body.String(), "valid UUID") {
		t.Fatalf("expected UUID message, got %s", recorder.Body.String())
	}
}

// Y1-09: PostgreSQL errors are logged by code/constraint/table only.
func TestWriteRepositoryErrorLogsOnlySafePgErrorFields(t *testing.T) {
	logs := captureRepositoryErrorLogs(t)
	recorder := httptest.NewRecorder()
	pgError := &pgconn.PgError{
		Code:           "23505",
		Message:        `duplicate key value violates unique constraint "characters_guid_key" for ` + privateGUIDSample,
		Detail:         "Key (guid)=(" + privateGUIDSample + ") already exists.",
		ConstraintName: "characters_guid_key",
		TableName:      "characters",
	}

	writeRepositoryError(recorder, fmt.Errorf("assign %s: %w", privateGUIDSample, pgError))

	requireErrorBody(t, recorder, http.StatusInternalServerError, "Internal Server Error")
	if len(*logs) != 1 {
		t.Fatalf("expected one log line, got %q", *logs)
	}
	logLine := (*logs)[0]
	if strings.Contains(logLine, privateGUIDSample) || strings.Contains(logLine, "Key (guid)") {
		t.Fatalf("log leaked private values: %q", logLine)
	}
	for _, want := range []string{"code=23505", "constraint=characters_guid_key", "table=characters"} {
		if !strings.Contains(logLine, want) {
			t.Fatalf("expected %q in log, got %q", want, logLine)
		}
	}
	if strings.Contains(recorder.Body.String(), privateGUIDSample) {
		t.Fatalf("response leaked private values: %s", recorder.Body.String())
	}
}

func TestWriteRepositoryErrorLogsNonPgErrors(t *testing.T) {
	logs := captureRepositoryErrorLogs(t)
	recorder := httptest.NewRecorder()

	writeRepositoryError(recorder, repository.ErrDatabaseNotConfigured)

	requireErrorBody(t, recorder, http.StatusInternalServerError, "Internal Server Error")
	if len(*logs) != 1 || !strings.Contains((*logs)[0], repository.ErrDatabaseNotConfigured.Error()) {
		t.Fatalf("expected the error in the log, got %q", *logs)
	}
}

// Y1-09: companion ingest failures use the same sanitized description.
func TestCompanionIngestLogsOnlySafePgErrorFields(t *testing.T) {
	validBody := readCompanionExample(t, "request/minimal-trash-death.json")
	pgError := &pgconn.PgError{
		Code:           "23505",
		Detail:         "Key (guid)=(" + privateGUIDSample + ") already exists.",
		ConstraintName: "characters_guid_key",
		TableName:      "characters",
	}

	recorder, logLines := serveIngest(t, &fakeIngestRepository{err: fmt.Errorf("ingest %s: %w", privateGUIDSample, pgError)}, newIngestRequest(validBody))

	requireCompanionError(t, recorder, http.StatusServiceUnavailable, CompanionCodeIngestTemporarilyUnavailable)
	found := false
	for _, line := range logLines {
		if strings.Contains(line, privateGUIDSample) || strings.Contains(line, "Key (guid)") {
			t.Fatalf("log leaked private values: %q", line)
		}
		if strings.Contains(line, "failed: postgres error code=23505 constraint=characters_guid_key table=characters") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected sanitized failure log, got %q", logLines)
	}
}

func TestDescribeErrorPassesThroughPlainErrors(t *testing.T) {
	if got := describeError(errors.New("plain failure")); got != "plain failure" {
		t.Fatalf("unexpected description %q", got)
	}
}

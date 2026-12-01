package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"yeetcraft/backend/internal/repository"
)

const (
	testEventID        = "44444444-4444-4444-8444-444444444444"
	testIdempotencyKey = "00000000-0000-4000-8000-000000000001"
)

type fakeCorrectionsRepository struct {
	result      repository.CorrectionResult
	err         error
	callCount   int
	lastRequest repository.CorrectionRequest
}

func (fake *fakeCorrectionsRepository) ApplyCorrection(_ context.Context, request repository.CorrectionRequest) (repository.CorrectionResult, error) {
	fake.callCount++
	fake.lastRequest = request
	return fake.result, fake.err
}

func serveCorrection(fake *fakeCorrectionsRepository, eventID string, body string) *httptest.ResponseRecorder {
	router := chi.NewRouter()
	router.Post("/api/death-events/{eventId}/corrections", NewCorrectionsHandler(fake).Create)

	request := httptest.NewRequest(http.MethodPost, "/api/death-events/"+eventID+"/corrections", bytes.NewReader([]byte(body)))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func validCorrectionBody(toCategory string) string {
	return `{"idempotencyKey":"` + testIdempotencyKey + `","actor":"website-operator","expectedEventRevision":2,"toCategory":"` + toCategory + `"}`
}

func TestCorrectionValidation(t *testing.T) {
	cases := map[string]struct {
		eventID string
		body    string
	}{
		"invalid event id":        {"not-a-uuid", validCorrectionBody("yeet")},
		"invalid json":            {testEventID, `{"idempotencyKey":`},
		"unknown field":           {testEventID, `{"idempotencyKey":"` + testIdempotencyKey + `","actor":"a","expectedEventRevision":1,"toCategory":"yeet","fromCategory":"death"}`},
		"invalid idempotency key": {testEventID, `{"idempotencyKey":"nope","actor":"a","expectedEventRevision":1,"toCategory":"yeet"}`},
		"missing actor":           {testEventID, `{"idempotencyKey":"` + testIdempotencyKey + `","actor":"  ","expectedEventRevision":1,"toCategory":"yeet"}`},
		"missing revision":        {testEventID, `{"idempotencyKey":"` + testIdempotencyKey + `","actor":"a","toCategory":"yeet"}`},
		"zero revision":           {testEventID, `{"idempotencyKey":"` + testIdempotencyKey + `","actor":"a","expectedEventRevision":0,"toCategory":"yeet"}`},
		"unknown category":        {testEventID, validCorrectionBody("possible_yeet")},
	}

	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			fake := &fakeCorrectionsRepository{}
			recorder := serveCorrection(fake, testCase.eventID, testCase.body)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d body=%s", recorder.Code, recorder.Body.String())
			}
			if fake.callCount != 0 {
				t.Fatal("validation failures must not reach the repository")
			}
		})
	}
}

func TestCorrectionSuccessAndReplay(t *testing.T) {
	appliedAt := time.Date(2026, 2, 11, 10, 0, 0, 0, time.UTC)
	for _, replayed := range []bool{false, true} {
		fake := &fakeCorrectionsRepository{result: repository.CorrectionResult{
			Correction: repository.CorrectionRecord{
				ServerEventID:       testEventID,
				IdempotencyKey:      testIdempotencyKey,
				Actor:               "website-operator",
				FromCategory:        "death",
				ToCategory:          "yeet",
				EventRevisionBefore: 2,
				EventRevisionAfter:  3,
				AppliedAt:           appliedAt,
			},
			Aggregate: repository.StatRow{Deaths: 2, Yeets: 2, TotalMistakes: 4, Revision: 5},
			Replayed:  replayed,
		}}

		recorder := serveCorrection(fake, testEventID, validCorrectionBody("yeet"))
		if recorder.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d body=%s", recorder.Code, recorder.Body.String())
		}
		if fake.lastRequest.DeathEventID != testEventID || fake.lastRequest.ExpectedEventRevision != 2 ||
			fake.lastRequest.ToCategory != "yeet" || fake.lastRequest.Actor != "website-operator" {
			t.Fatalf("unexpected repository request: %#v", fake.lastRequest)
		}

		var payload CorrectionResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if payload.Replayed != replayed || payload.Correction.EventRevisionAfter != 3 || payload.Aggregate.Revision != 5 {
			t.Fatalf("unexpected payload: %#v", payload)
		}
	}
}

func TestCorrectionErrorMapping(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"stale event revision", &repository.StaleEventRevisionError{CurrentRevision: 4}, http.StatusConflict, CorrectionCodeStaleEventRevision},
		{"idempotency conflict", repository.ErrCorrectionIdempotencyConflict, http.StatusConflict, CorrectionCodeIdempotencyConflict},
		{"no-op transition", repository.ErrTransitionNotAllowed, http.StatusUnprocessableEntity, CorrectionCodeTransitionNotAllowed},
		{"negative aggregate", repository.ErrNegativeAggregate, http.StatusConflict, CorrectionCodeNegativeAggregate},
		{"unknown event", repository.ErrNotFound, http.StatusNotFound, "Not Found"},
		{"opaque failure", errors.New("pq: boom"), http.StatusInternalServerError, "Internal Server Error"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := serveCorrection(&fakeCorrectionsRepository{err: testCase.err}, testEventID, validCorrectionBody("yeet"))
			if recorder.Code != testCase.status {
				t.Fatalf("expected %d, got %d body=%s", testCase.status, recorder.Code, recorder.Body.String())
			}

			var payload map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if payload["error"] != testCase.code || payload["message"] == "" {
				t.Fatalf("unexpected error payload: %#v", payload)
			}
			if testCase.code == CorrectionCodeStaleEventRevision && payload["currentRevision"] != float64(4) {
				t.Fatalf("expected currentRevision 4, got %#v", payload)
			}
		})
	}
}

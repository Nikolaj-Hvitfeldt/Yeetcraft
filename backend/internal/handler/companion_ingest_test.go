package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"yeetcraft/backend/internal/companion"
	"yeetcraft/backend/internal/repository"
)

const companionExamplesDir = "../../../contracts/companion/v1/examples"

type fakeIngestRepository struct {
	result    repository.IngestBatchResult
	err       error
	callCount int
	lastBatch companion.Batch
}

func (fake *fakeIngestRepository) IngestBatch(_ context.Context, batch companion.Batch) (repository.IngestBatchResult, error) {
	fake.callCount++
	fake.lastBatch = batch
	return fake.result, fake.err
}

func readCompanionExample(t *testing.T, relativePath string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(companionExamplesDir, filepath.FromSlash(relativePath)))
	if err != nil {
		t.Fatalf("read example %s: %v", relativePath, err)
	}
	return body
}

func newIngestRequest(body []byte) *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/api/companion/v1/deaths/batch", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	return request
}

func serveIngest(t *testing.T, fake *fakeIngestRepository, request *http.Request) (*httptest.ResponseRecorder, []string) {
	t.Helper()
	logLines := make([]string, 0)
	ingestHandler := NewCompanionIngestHandler(fake)
	ingestHandler.logf = func(format string, args ...any) {
		logLines = append(logLines, fmt.Sprintf(format, args...))
	}
	recorder := httptest.NewRecorder()
	ingestHandler.IngestDeathsBatch(recorder, request)
	return recorder, logLines
}

func decodeAny(t *testing.T, body []byte) any {
	t.Helper()
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatalf("decode json: %v (%s)", err, body)
	}
	return value
}

func requireCompanionError(t *testing.T, recorder *httptest.ResponseRecorder, expectedStatus int, expectedCode string) CompanionErrorResponse {
	t.Helper()
	if recorder.Code != expectedStatus {
		t.Fatalf("expected status %d, got %d body=%s", expectedStatus, recorder.Code, recorder.Body.String())
	}
	if contentType := recorder.Header().Get("Content-Type"); contentType != "application/json" {
		t.Fatalf("expected application/json error, got %q", contentType)
	}

	var envelope CompanionErrorResponse
	decoder := json.NewDecoder(bytes.NewReader(recorder.Body.Bytes()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&envelope); err != nil {
		t.Fatalf("decode error envelope: %v", err)
	}
	if envelope.Error.Code != expectedCode {
		t.Fatalf("expected code %s, got %s (%s)", expectedCode, envelope.Error.Code, envelope.Error.Message)
	}
	if envelope.Error.Message == "" || len(envelope.Error.Message) > 256 {
		t.Fatalf("message must be 1-256 chars, got %q", envelope.Error.Message)
	}
	return envelope
}

// requireMatchesErrorExample asserts code and retryable equal the canonical fixture.
func requireMatchesErrorExample(t *testing.T, envelope CompanionErrorResponse, examplePath string) {
	t.Helper()
	var example CompanionErrorResponse
	if err := json.Unmarshal(readCompanionExample(t, examplePath), &example); err != nil {
		t.Fatalf("decode example %s: %v", examplePath, err)
	}
	if envelope.Error.Code != example.Error.Code || envelope.Error.Retryable != example.Error.Retryable {
		t.Fatalf("expected %s code=%s retryable=%t, got code=%s retryable=%t",
			examplePath, example.Error.Code, example.Error.Retryable, envelope.Error.Code, envelope.Error.Retryable)
	}
}

func TestCompanionIngestCanonicalResponseExamples(t *testing.T) {
	cases := []struct {
		request  string
		response string
	}{
		{"request/repeated-death-after-resurrection.json", "response/all-accepted.json"},
		{"request/mixed-duplicate-needs-review.json", "response/mixed-duplicate-needs-review.json"},
		{"request/boss-context-death.json", "response/unknown-character.json"},
		{"request/boss-context-death.json", "response/season-needs-review.json"},
		{"request/minimal-trash-death.json", "response/unmapped-challenge-map.json"},
		{"request/invalid/death-before-run-start.json", "response/rejected-death-before-run-start.json"},
	}

	for _, testCase := range cases {
		t.Run(testCase.response, func(t *testing.T) {
			expectedBody := readCompanionExample(t, testCase.response)
			var expected CompanionBatchResponse
			if err := json.Unmarshal(expectedBody, &expected); err != nil {
				t.Fatalf("decode response example: %v", err)
			}

			fake := &fakeIngestRepository{result: repository.IngestBatchResult{
				BatchID: expected.BatchID,
				Results: expected.Results,
			}}
			recorder, logLines := serveIngest(t, fake, newIngestRequest(readCompanionExample(t, testCase.request)))

			if recorder.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d body=%s", recorder.Code, recorder.Body.String())
			}
			if fake.callCount != 1 || fake.lastBatch.BatchID != expected.BatchID {
				t.Fatalf("expected repository call for batch %s, got %d calls batch=%s", expected.BatchID, fake.callCount, fake.lastBatch.BatchID)
			}
			if len(fake.lastBatch.Events) != len(expected.Results) {
				t.Fatalf("results cardinality %d must equal events %d", len(expected.Results), len(fake.lastBatch.Events))
			}
			if !reflect.DeepEqual(decodeAny(t, recorder.Body.Bytes()), decodeAny(t, expectedBody)) {
				t.Fatalf("response does not match %s:\n got %s", testCase.response, recorder.Body.String())
			}

			for _, line := range logLines {
				if strings.Contains(line, "Player-") || strings.Contains(line, "sha256:") {
					t.Fatalf("audit log must not contain GUIDs or event ids: %s", line)
				}
			}
			if len(logLines) != 1 || !strings.Contains(logLines[0], "batchId="+expected.BatchID) {
				t.Fatalf("expected one batch metadata audit line, got %v", logLines)
			}
		})
	}
}

func TestCompanionIngestRejectsInvalidRequestExamples(t *testing.T) {
	cases := []struct {
		file          string
		code          string
		errorExample  string
		responseCheck string
	}{
		{"category-yeet.json", companion.CodeSchemaValidationFailed, "error/schema-validation-failed.json", ""},
		{"extra-envelope-field.json", companion.CodeSchemaValidationFailed, "error/schema-validation-failed.json", ""},
		{"spell-without-spell-id.json", companion.CodeSchemaValidationFailed, "error/schema-validation-failed.json", ""},
		{"invalid-instant-precision.json", companion.CodeSchemaValidationFailed, "error/schema-validation-failed.json", ""},
		{"empty-events.json", companion.CodeEmptyEvents, "error/empty-events.json", ""},
		{"invalid-batch-id.json", companion.CodeInvalidBatchID, "error/invalid-batch-id.json", ""},
		{"invalid-character-guid.json", companion.CodeSchemaValidationFailed, "error/schema-validation-failed.json", ""},
		{"invalid-ordinal.json", companion.CodeSchemaValidationFailed, "error/schema-validation-failed.json", ""},
		{"invalid-encounter.json", companion.CodeSchemaValidationFailed, "error/schema-validation-failed.json", ""},
		{"too-many-causes.json", companion.CodeSchemaValidationFailed, "error/schema-validation-failed.json", ""},
		{"extra-cause-field.json", companion.CodeSchemaValidationFailed, "error/schema-validation-failed.json", ""},
		{"schema-version-mismatch.json", companion.CodeSchemaVersionMismatch, "error/schema-version-mismatch.json", "response/unsupported-version.json"},
	}

	for _, testCase := range cases {
		t.Run(testCase.file, func(t *testing.T) {
			fake := &fakeIngestRepository{}
			recorder, _ := serveIngest(t, fake, newIngestRequest(readCompanionExample(t, "request/invalid/"+testCase.file)))

			envelope := requireCompanionError(t, recorder, http.StatusUnprocessableEntity, testCase.code)
			requireMatchesErrorExample(t, envelope, testCase.errorExample)
			if testCase.responseCheck != "" {
				requireMatchesErrorExample(t, envelope, testCase.responseCheck)
			}
			if fake.callCount != 0 {
				t.Fatal("envelope failures must not reach the repository")
			}
		})
	}
}

func TestCompanionIngestTransportAndEnvelopeErrors(t *testing.T) {
	validBody := readCompanionExample(t, "request/minimal-trash-death.json")

	t.Run("invalid json fixture is 400", func(t *testing.T) {
		recorder, _ := serveIngest(t, &fakeIngestRepository{}, newIngestRequest(readCompanionExample(t, "error/invalid-json.txt")))
		requireCompanionError(t, recorder, http.StatusBadRequest, CompanionCodeInvalidJSON)
	})

	t.Run("trailing json is 422", func(t *testing.T) {
		body := append(append([]byte(nil), validBody...), []byte(`{"extra":true}`)...)
		recorder, _ := serveIngest(t, &fakeIngestRepository{}, newIngestRequest(body))
		envelope := requireCompanionError(t, recorder, http.StatusUnprocessableEntity, companion.CodeTrailingJSON)
		requireMatchesErrorExample(t, envelope, "error/trailing-json-not-allowed.json")
	})

	t.Run("depth over 16 is 422", func(t *testing.T) {
		body := []byte(`{"schemaVersion":1,"deep":` + strings.Repeat("[", 20) + strings.Repeat("]", 20) + `}`)
		recorder, _ := serveIngest(t, &fakeIngestRepository{}, newIngestRequest(body))
		envelope := requireCompanionError(t, recorder, http.StatusUnprocessableEntity, companion.CodeJSONDepthExceeded)
		requireMatchesErrorExample(t, envelope, "error/json-depth-exceeded.json")
	})

	t.Run("501 events is batch_size_exceeded", func(t *testing.T) {
		var batch map[string]any
		if err := json.Unmarshal(validBody, &batch); err != nil {
			t.Fatalf("decode: %v", err)
		}
		event := batch["events"].([]any)[0]
		events := make([]any, companion.MaxEvents+1)
		for index := range events {
			events[index] = event
		}
		batch["events"] = events
		body, _ := json.Marshal(batch)

		recorder, _ := serveIngest(t, &fakeIngestRepository{}, newIngestRequest(body))
		envelope := requireCompanionError(t, recorder, http.StatusUnprocessableEntity, companion.CodeBatchSizeExceeded)
		requireMatchesErrorExample(t, envelope, "error/batch-size-exceeded.json")
	})

	t.Run("body over 1 MiB is 413", func(t *testing.T) {
		body := make([]byte, companion.MaxBodyBytes+1)
		for index := range body {
			body[index] = ' '
		}
		recorder, _ := serveIngest(t, &fakeIngestRepository{}, newIngestRequest(body))
		envelope := requireCompanionError(t, recorder, http.StatusRequestEntityTooLarge, CompanionCodePayloadTooLarge)
		requireMatchesErrorExample(t, envelope, "error/payload-too-large.json")
	})

	t.Run("wrong content type is 415", func(t *testing.T) {
		request := newIngestRequest(validBody)
		request.Header.Set("Content-Type", "text/plain")
		recorder, _ := serveIngest(t, &fakeIngestRepository{}, request)
		envelope := requireCompanionError(t, recorder, http.StatusUnsupportedMediaType, CompanionCodeUnsupportedMediaType)
		requireMatchesErrorExample(t, envelope, "error/unsupported-media-type.json")
	})

	t.Run("missing content type is 415", func(t *testing.T) {
		request := newIngestRequest(validBody)
		request.Header.Del("Content-Type")
		recorder, _ := serveIngest(t, &fakeIngestRepository{}, request)
		requireCompanionError(t, recorder, http.StatusUnsupportedMediaType, CompanionCodeUnsupportedMediaType)
	})

	t.Run("non-utf-8 charset is 415", func(t *testing.T) {
		for _, contentType := range []string{"application/json; charset=iso-8859-1", "application/json; charset=utf-16"} {
			request := newIngestRequest(validBody)
			request.Header.Set("Content-Type", contentType)
			fake := &fakeIngestRepository{}
			recorder, _ := serveIngest(t, fake, request)
			requireCompanionError(t, recorder, http.StatusUnsupportedMediaType, CompanionCodeUnsupportedMediaType)
			if fake.callCount != 0 {
				t.Fatalf("%s must not reach the repository", contentType)
			}
		}
	})

	t.Run("gzip content encoding is 415", func(t *testing.T) {
		request := newIngestRequest(validBody)
		request.Header.Set("Content-Encoding", "gzip")
		recorder, _ := serveIngest(t, &fakeIngestRepository{}, request)
		envelope := requireCompanionError(t, recorder, http.StatusUnsupportedMediaType, CompanionCodeUnsupportedContentEncoding)
		requireMatchesErrorExample(t, envelope, "error/unsupported-content-encoding.json")
	})

	t.Run("identity encoding and utf-8 charset are accepted", func(t *testing.T) {
		request := newIngestRequest(validBody)
		request.Header.Set("Content-Encoding", "identity")
		request.Header.Set("Content-Type", "application/json; charset=utf-8")
		fake := &fakeIngestRepository{result: repository.IngestBatchResult{Results: []repository.IngestEventResult{
			{ClientEventID: "sha256:" + strings.Repeat("0", 64), Outcome: repository.OutcomeRejected, Code: "invalid_instant"},
		}}}
		recorder, _ := serveIngest(t, fake, request)
		if recorder.Code != http.StatusOK || fake.callCount != 1 {
			t.Fatalf("expected 200 and one repository call, got %d calls=%d", recorder.Code, fake.callCount)
		}
	})

	t.Run("in-batch clientEventId conflict is 409 before the repository", func(t *testing.T) {
		var batch map[string]any
		if err := json.Unmarshal(validBody, &batch); err != nil {
			t.Fatalf("decode: %v", err)
		}
		first := batch["events"].([]any)[0].(map[string]any)
		secondJSON, _ := json.Marshal(first)
		var second map[string]any
		_ = json.Unmarshal(secondJSON, &second)
		second["ordinal"] = 1
		batch["events"] = []any{first, second}
		body, _ := json.Marshal(batch)

		fake := &fakeIngestRepository{}
		recorder, _ := serveIngest(t, fake, newIngestRequest(body))
		envelope := requireCompanionError(t, recorder, http.StatusConflict, CompanionCodeEventIDConflict)
		requireMatchesErrorExample(t, envelope, "error/event-id-conflict.json")
		if fake.callCount != 0 {
			t.Fatal("in-batch conflict must not reach the repository")
		}
	})
}

func TestCompanionIngestRepositoryErrorMapping(t *testing.T) {
	validBody := readCompanionExample(t, "request/minimal-trash-death.json")

	cases := []struct {
		name    string
		err     error
		status  int
		code    string
		example string
	}{
		{"batch conflict", repository.ErrBatchConflict, http.StatusConflict, CompanionCodeBatchConflict, "error/batch-conflict.json"},
		{"event id conflict", fmt.Errorf("wrapped: %w", repository.ErrEventIDConflict), http.StatusConflict, CompanionCodeEventIDConflict, "error/event-id-conflict.json"},
		{"database failure", errors.New("pq: relation death_events does not exist"), http.StatusServiceUnavailable, CompanionCodeIngestTemporarilyUnavailable, "error/ingest-temporarily-unavailable.json"},
		{"database not configured", repository.ErrDatabaseNotConfigured, http.StatusServiceUnavailable, CompanionCodeIngestTemporarilyUnavailable, "error/ingest-temporarily-unavailable.json"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder, _ := serveIngest(t, &fakeIngestRepository{err: testCase.err}, newIngestRequest(validBody))
			envelope := requireCompanionError(t, recorder, testCase.status, testCase.code)
			requireMatchesErrorExample(t, envelope, testCase.example)
			if strings.Contains(recorder.Body.String(), "pq:") || strings.Contains(recorder.Body.String(), "death_events") {
				t.Fatalf("error body leaked internals: %s", recorder.Body.String())
			}
		})
	}
}

func TestCompanionErrorStatusCoversContractCodes(t *testing.T) {
	var schema struct {
		Defs struct {
			ErrorCode struct {
				Enum []string `json:"enum"`
			} `json:"errorCode"`
		} `json:"$defs"`
	}
	body, err := os.ReadFile(filepath.Join(companionExamplesDir, "..", "schema", "error.schema.json"))
	if err != nil {
		t.Fatalf("read error schema: %v", err)
	}
	if err := json.Unmarshal(body, &schema); err != nil {
		t.Fatalf("decode error schema: %v", err)
	}

	for _, code := range schema.Defs.ErrorCode.Enum {
		if _, known := companionErrorStatus[code]; !known {
			t.Errorf("contract error code %s has no HTTP status mapping", code)
		}
	}
	if len(companionErrorStatus) != len(schema.Defs.ErrorCode.Enum) {
		t.Errorf("status map has %d codes, contract has %d", len(companionErrorStatus), len(schema.Defs.ErrorCode.Enum))
	}
}

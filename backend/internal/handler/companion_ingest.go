package handler

import (
	"context"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"strings"

	"yeetcraft/backend/internal/companion"
	"yeetcraft/backend/internal/repository"
)

// CompanionIngestRepository is the ingest transaction boundary.
type CompanionIngestRepository interface {
	IngestBatch(ctx context.Context, batch companion.Batch) (repository.IngestBatchResult, error)
}

// CompanionIngestHandler serves POST /api/companion/v1/deaths/batch. Auth and rate
// limiting are route middleware (internal/middleware/companion_*.go).
type CompanionIngestHandler struct {
	ingestRepository CompanionIngestRepository
	logf             func(format string, args ...any)
}

// CompanionBatchResponse is the HTTP 200 body (ingest-batch-response.schema.json).
type CompanionBatchResponse struct {
	SchemaVersion int                            `json:"schemaVersion"`
	BatchID       string                         `json:"batchId"`
	Results       []repository.IngestEventResult `json:"results"`
}

func NewCompanionIngestHandler(ingestRepository CompanionIngestRepository) CompanionIngestHandler {
	return CompanionIngestHandler{ingestRepository: ingestRepository, logf: log.Printf}
}

func (ingestHandler CompanionIngestHandler) IngestDeathsBatch(responseWriter http.ResponseWriter, request *http.Request) {
	if code, message := checkTransportHeaders(request); code != "" {
		WriteCompanionError(responseWriter, code, message)
		return
	}

	if request.ContentLength > companion.MaxBodyBytes {
		WriteCompanionError(responseWriter, CompanionCodePayloadTooLarge, "Decoded request body exceeds the 1 MiB companion ingest limit")
		return
	}

	body, err := io.ReadAll(io.LimitReader(request.Body, companion.MaxBodyBytes+1))
	if err != nil {
		WriteCompanionError(responseWriter, CompanionCodeInvalidJSON, "Request body could not be read")
		return
	}
	if len(body) > companion.MaxBodyBytes {
		WriteCompanionError(responseWriter, CompanionCodePayloadTooLarge, "Decoded request body exceeds the 1 MiB companion ingest limit")
		return
	}

	batch, err := companion.ParseBatch(body)
	if err != nil {
		var envelopeError *companion.EnvelopeError
		if errors.As(err, &envelopeError) {
			ingestHandler.audit("rejected", "", 0, envelopeError.Code, nil)
			WriteCompanionError(responseWriter, envelopeError.Code, envelopeError.Message)
			return
		}
		WriteCompanionError(responseWriter, CompanionCodeInvalidJSON, "Request body is not valid JSON")
		return
	}

	if _, conflict := companion.InBatchConflict(batch.Events); conflict {
		ingestHandler.audit("rejected", batch.BatchID, len(batch.Events), CompanionCodeEventIDConflict, nil)
		WriteCompanionError(responseWriter, CompanionCodeEventIDConflict, "clientEventId was reused with a different immutable event fingerprint")
		return
	}

	result, err := ingestHandler.ingestRepository.IngestBatch(request.Context(), batch)
	if err != nil {
		code, message := mapIngestError(err)
		ingestHandler.audit("rejected", batch.BatchID, len(batch.Events), code, nil)
		if code == CompanionCodeIngestTemporarilyUnavailable {
			ingestHandler.logf("companion ingest: batch %s failed: %s", batch.BatchID, describeError(err))
		}
		WriteCompanionError(responseWriter, code, message)
		return
	}

	outcome := "accepted"
	if result.Replayed {
		outcome = "replayed"
	}
	ingestHandler.audit(outcome, batch.BatchID, len(batch.Events), "", result.OutcomeCounts())

	WriteJSON(responseWriter, http.StatusOK, CompanionBatchResponse{
		SchemaVersion: companion.SchemaVersion,
		BatchID:       batch.BatchID,
		Results:       result.Results,
	})
}

// checkTransportHeaders enforces identity Content-Encoding and application/json.
func checkTransportHeaders(request *http.Request) (string, string) {
	for _, encodingHeader := range request.Header.Values("Content-Encoding") {
		for _, encoding := range strings.Split(encodingHeader, ",") {
			encoding = strings.ToLower(strings.TrimSpace(encoding))
			if encoding != "" && encoding != "identity" {
				return CompanionCodeUnsupportedContentEncoding, "Content-Encoding " + sanitizeToken(encoding) + " is not supported on companion ingest v1"
			}
		}
	}

	mediaType, parameters, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return CompanionCodeUnsupportedMediaType, "Content-Type must be application/json"
	}
	if charset, present := parameters["charset"]; present && !strings.EqualFold(charset, "utf-8") {
		return CompanionCodeUnsupportedMediaType, "Content-Type must be application/json"
	}

	return "", ""
}

func mapIngestError(err error) (string, string) {
	switch {
	case errors.Is(err, repository.ErrBatchConflict):
		return CompanionCodeBatchConflict, "batchId was reused with a different request body fingerprint"
	case errors.Is(err, repository.ErrEventIDConflict):
		return CompanionCodeEventIDConflict, "clientEventId was reused with a different immutable event fingerprint"
	default:
		return CompanionCodeIngestTemporarilyUnavailable, "Companion ingest failed before acknowledgement; retry the same batch"
	}
}

// audit logs batch metadata only: never bodies, GUIDs, causes, or credentials.
func (ingestHandler CompanionIngestHandler) audit(outcome string, batchID string, eventCount int, code string, counts map[string]int) {
	if ingestHandler.logf == nil {
		return
	}
	if counts == nil {
		ingestHandler.logf("companion ingest: outcome=%s batchId=%s events=%d code=%s", outcome, batchID, eventCount, code)
		return
	}
	ingestHandler.logf(
		"companion ingest: outcome=%s batchId=%s events=%d accepted=%d duplicate=%d needs_review=%d rejected=%d",
		outcome,
		batchID,
		eventCount,
		counts[repository.OutcomeAccepted],
		counts[repository.OutcomeDuplicate],
		counts[repository.OutcomeNeedsReview],
		counts[repository.OutcomeRejected],
	)
}

func sanitizeToken(value string) string {
	var builder strings.Builder
	for _, character := range value {
		if builder.Len() >= 32 {
			break
		}
		if (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') || character == '-' || character == '_' {
			builder.WriteRune(character)
		}
	}
	if builder.Len() == 0 {
		return "value"
	}
	return builder.String()
}

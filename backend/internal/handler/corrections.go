package handler

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"yeetcraft/backend/internal/repository"
)

// Website corrections (ADR 001): POST /api/death-events/{eventId}/corrections,
// protected by the existing browser API_KEY middleware. Not part of the companion
// wire contract. Errors use the existing {error, message} shape with stable codes.

const (
	CorrectionCodeStaleEventRevision   = "stale_event_revision"
	CorrectionCodeIdempotencyConflict  = "correction_idempotency_conflict"
	CorrectionCodeTransitionNotAllowed = "transition_not_allowed"
	CorrectionCodeNegativeAggregate    = "negative_aggregate"
	maxCorrectionActorLength           = 128
)

type CorrectionsRepository interface {
	ApplyCorrection(ctx context.Context, request repository.CorrectionRequest) (repository.CorrectionResult, error)
}

type CorrectionsHandler struct {
	correctionsRepository CorrectionsRepository
}

type CreateCorrectionRequest struct {
	IdempotencyKey        string `json:"idempotencyKey"`
	Actor                 string `json:"actor"`
	ExpectedEventRevision *int   `json:"expectedEventRevision"`
	ToCategory            string `json:"toCategory"`
}

type CorrectionResponse struct {
	Correction repository.CorrectionRecord `json:"correction"`
	Aggregate  repository.StatRow          `json:"aggregate"`
	Replayed   bool                        `json:"replayed"`
}

type StaleEventRevisionResponse struct {
	Error           string `json:"error"`
	Message         string `json:"message"`
	CurrentRevision int    `json:"currentRevision"`
}

func NewCorrectionsHandler(correctionsRepository CorrectionsRepository) CorrectionsHandler {
	return CorrectionsHandler{correctionsRepository: correctionsRepository}
}

func (correctionsHandler CorrectionsHandler) Create(responseWriter http.ResponseWriter, request *http.Request) {
	eventID := chi.URLParam(request, "eventId")
	if !isValidUUID(eventID) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "eventId must be a valid UUID.")
		return
	}

	var body CreateCorrectionRequest
	if !decodeJSONRequest(responseWriter, request, &body) {
		return
	}

	if !isValidUUID(body.IdempotencyKey) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "idempotencyKey must be a valid UUID.")
		return
	}

	actor := strings.TrimSpace(body.Actor)
	if actor == "" || utf8.RuneCountInString(actor) > maxCorrectionActorLength {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "actor must be 1-128 characters.")
		return
	}

	if body.ExpectedEventRevision == nil || *body.ExpectedEventRevision < 1 {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "expectedEventRevision must be an integer greater than or equal to 1.")
		return
	}

	if !repository.IsValidCategory(body.ToCategory) {
		WriteError(responseWriter, http.StatusBadRequest, "Bad Request", "toCategory must be death, yeet, or ignored.")
		return
	}

	result, err := correctionsHandler.correctionsRepository.ApplyCorrection(request.Context(), repository.CorrectionRequest{
		DeathEventID:          strings.ToLower(eventID),
		IdempotencyKey:        strings.ToLower(body.IdempotencyKey),
		Actor:                 actor,
		ExpectedEventRevision: *body.ExpectedEventRevision,
		ToCategory:            body.ToCategory,
	})
	if err != nil {
		writeCorrectionError(responseWriter, err)
		return
	}

	log.Printf(
		"death event correction: eventId=%s from=%s to=%s revision=%d replayed=%t",
		result.Correction.ServerEventID,
		result.Correction.FromCategory,
		result.Correction.ToCategory,
		result.Correction.EventRevisionAfter,
		result.Replayed,
	)

	WriteJSON(responseWriter, http.StatusOK, CorrectionResponse{
		Correction: result.Correction,
		Aggregate:  result.Aggregate,
		Replayed:   result.Replayed,
	})
}

func writeCorrectionError(responseWriter http.ResponseWriter, err error) {
	var staleError *repository.StaleEventRevisionError
	switch {
	case errors.As(err, &staleError):
		WriteJSON(responseWriter, http.StatusConflict, StaleEventRevisionResponse{
			Error:           CorrectionCodeStaleEventRevision,
			Message:         "The event was changed since it was loaded. Reload and try again.",
			CurrentRevision: staleError.CurrentRevision,
		})
	case errors.Is(err, repository.ErrCorrectionIdempotencyConflict):
		WriteError(responseWriter, http.StatusConflict, CorrectionCodeIdempotencyConflict, "idempotencyKey was already used for a different correction.")
	case errors.Is(err, repository.ErrTransitionNotAllowed):
		WriteError(responseWriter, http.StatusUnprocessableEntity, CorrectionCodeTransitionNotAllowed, "The event already has that category.")
	case errors.Is(err, repository.ErrNegativeAggregate):
		WriteError(responseWriter, http.StatusConflict, CorrectionCodeNegativeAggregate, "The correction would make a displayed total negative. Adjust the totals first.")
	default:
		writeRepositoryError(responseWriter, err)
	}
}

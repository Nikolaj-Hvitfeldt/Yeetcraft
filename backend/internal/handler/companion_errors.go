package handler

import (
	"net/http"

	"yeetcraft/backend/internal/companion"
)

// Companion ingest error envelope (contracts/companion/v1/schema/error.schema.json).
// Used only on /api/companion/v1/* routes; existing public routes keep ErrorResponse.

const (
	CompanionCodeInvalidJSON                  = companion.CodeInvalidJSON
	CompanionCodeMissingAPIKey                = "missing_api_key"
	CompanionCodeInvalidAPIKey                = "invalid_api_key"
	CompanionCodeBatchConflict                = "batch_conflict"
	CompanionCodeEventIDConflict              = "event_id_conflict"
	CompanionCodePayloadTooLarge              = "payload_too_large"
	CompanionCodeUnsupportedMediaType         = "unsupported_media_type"
	CompanionCodeUnsupportedContentEncoding   = "unsupported_content_encoding"
	CompanionCodeRateLimitExceeded            = "rate_limit_exceeded"
	CompanionCodeAPIUnconfigured              = "companion_api_unconfigured"
	CompanionCodeIngestTemporarilyUnavailable = "ingest_temporarily_unavailable"
)

type CompanionErrorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

type CompanionErrorResponse struct {
	Error CompanionErrorBody `json:"error"`
}

// companionErrorStatus maps every stable contract code to its HTTP status.
var companionErrorStatus = map[string]int{
	CompanionCodeInvalidJSON:                  http.StatusBadRequest,
	CompanionCodeMissingAPIKey:                http.StatusUnauthorized,
	CompanionCodeInvalidAPIKey:                http.StatusUnauthorized,
	CompanionCodeBatchConflict:                http.StatusConflict,
	CompanionCodeEventIDConflict:              http.StatusConflict,
	CompanionCodePayloadTooLarge:              http.StatusRequestEntityTooLarge,
	CompanionCodeUnsupportedMediaType:         http.StatusUnsupportedMediaType,
	CompanionCodeUnsupportedContentEncoding:   http.StatusUnsupportedMediaType,
	companion.CodeSchemaValidationFailed:      http.StatusUnprocessableEntity,
	companion.CodeSchemaVersionMismatch:       http.StatusUnprocessableEntity,
	companion.CodeEmptyEvents:                 http.StatusUnprocessableEntity,
	companion.CodeBatchSizeExceeded:           http.StatusUnprocessableEntity,
	companion.CodeJSONDepthExceeded:           http.StatusUnprocessableEntity,
	companion.CodeTrailingJSON:                http.StatusUnprocessableEntity,
	companion.CodeInvalidBatchID:              http.StatusUnprocessableEntity,
	CompanionCodeRateLimitExceeded:            http.StatusTooManyRequests,
	CompanionCodeAPIUnconfigured:              http.StatusServiceUnavailable,
	CompanionCodeIngestTemporarilyUnavailable: http.StatusServiceUnavailable,
}

var companionRetryable = map[string]bool{
	CompanionCodeRateLimitExceeded:            true,
	CompanionCodeAPIUnconfigured:              true,
	CompanionCodeIngestTemporarilyUnavailable: true,
}

// CompanionErrorStatus returns the HTTP status for a stable contract error code.
func CompanionErrorStatus(code string) int {
	if status, known := companionErrorStatus[code]; known {
		return status
	}
	return http.StatusServiceUnavailable
}

// WriteCompanionError writes the contract error envelope for a stable code.
func WriteCompanionError(responseWriter http.ResponseWriter, code string, message string) {
	if len(message) > 256 {
		message = message[:256]
	}
	if message == "" {
		message = "Companion ingest request failed"
	}

	WriteJSON(responseWriter, CompanionErrorStatus(code), CompanionErrorResponse{
		Error: CompanionErrorBody{
			Code:      code,
			Message:   message,
			Retryable: companionRetryable[code],
		},
	})
}

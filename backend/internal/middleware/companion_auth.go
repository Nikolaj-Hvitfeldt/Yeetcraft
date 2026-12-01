package middleware

import (
	"net/http"
	"strings"

	"yeetcraft/backend/internal/handler"
)

// CompanionAPIKey protects companion ingest with COMPANION_API_KEY. It is a second,
// independent middleware instance: it never falls back to the browser API_KEY,
// accepts only X-API-Key or Authorization: Bearer (no ?token=), and fails closed
// with 503 companion_api_unconfigured when the key is empty. Errors use the
// companion contract envelope.
func CompanionAPIKey(expectedKey string) func(http.Handler) http.Handler {
	expectedKey = strings.TrimSpace(expectedKey)

	return func(nextHandler http.Handler) http.Handler {
		return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
			if expectedKey == "" {
				handler.WriteCompanionError(
					responseWriter,
					handler.CompanionCodeAPIUnconfigured,
					"Companion ingest is unavailable because COMPANION_API_KEY is not configured",
				)
				return
			}

			providedKey := extractToken(request)
			if providedKey == "" {
				handler.WriteCompanionError(
					responseWriter,
					handler.CompanionCodeMissingAPIKey,
					"Companion ingest requires X-API-Key or Authorization Bearer credentials",
				)
				return
			}

			if !tokensEqual(providedKey, expectedKey) {
				handler.WriteCompanionError(
					responseWriter,
					handler.CompanionCodeInvalidAPIKey,
					"The supplied companion API credential was rejected",
				)
				return
			}

			nextHandler.ServeHTTP(responseWriter, request)
		})
	}
}

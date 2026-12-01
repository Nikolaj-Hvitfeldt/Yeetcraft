package middleware

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"yeetcraft/backend/internal/handler"
)

// CompanionAPIKey protects companion ingest with COMPANION_API_KEY. It is a second,
// independent middleware instance: it never falls back to the browser API_KEY,
// accepts only X-API-Key or Authorization: Bearer (no ?token=), and fails closed
// with 503 companion_api_unconfigured when the key is empty or shorter than
// MinCompanionAPIKeyLength. Failed attempts are not rate limited (the limiter runs
// after auth so unauthenticated traffic cannot drain the companions' bucket), so
// the key must be long enough that guessing is infeasible. Errors use the
// companion contract envelope.
func CompanionAPIKey(expectedKey string) func(http.Handler) http.Handler {
	expectedKey = strings.TrimSpace(expectedKey)
	configured := CompanionAPIKeyUsable(expectedKey)

	return func(nextHandler http.Handler) http.Handler {
		return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
			if !configured {
				handler.WriteCompanionError(
					responseWriter,
					handler.CompanionCodeAPIUnconfigured,
					"Companion ingest is unavailable because COMPANION_API_KEY is not configured or is shorter than 32 characters",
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

// MinCompanionAPIKeyLength is the shortest accepted COMPANION_API_KEY. Generate one
// with, for example, `openssl rand -hex 32`.
const MinCompanionAPIKeyLength = MinAPIKeyLength

// CompanionAPIKeyUsable reports whether a configured key is long enough to enable
// companion ingest.
func CompanionAPIKeyUsable(key string) bool {
	return len(strings.TrimSpace(key)) >= MinCompanionAPIKeyLength
}

// CompanionIngestPath is the companion v1 ingest route.
const CompanionIngestPath = "/api/companion/v1/deaths/batch"

// RegisterCompanionIngestRoute mounts the ingest route with companion auth before
// the rate limiter. Server wiring and tests both use it, so the order is tested.
func RegisterCompanionIngestRoute(router chi.Router, companionKey string, limiter *CompanionRateLimiter, ingest http.HandlerFunc) {
	router.With(CompanionAPIKey(companionKey), limiter.Middleware).Post(CompanionIngestPath, ingest)
}

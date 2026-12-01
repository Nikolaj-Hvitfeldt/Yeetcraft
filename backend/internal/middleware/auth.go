package middleware

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"

	"yeetcraft/backend/internal/handler"
)

const (
	headerAPIKey              = "X-API-Key"
	bearerScheme              = "Bearer"
	unauthorizedError         = "Unauthorized"
	unauthorizedMessage       = "Invalid or missing access token. Please use the shared link."
	writeNotConfiguredError   = "Service Unavailable"
	writeNotConfiguredMessage = "Write access is not configured on the server."
)

// MinAPIKeyLength is the shortest accepted API_KEY (after trimming whitespace). A
// shorter key is treated as unconfigured and every protected route returns 503, the
// same rule as COMPANION_API_KEY. Failed attempts are not rate limited, so the key
// must be long enough that guessing is infeasible. Generate one with, for example,
// `openssl rand -hex 32`.
const MinAPIKeyLength = 32

// APIKeyUsable reports whether a configured API_KEY is long enough to enable browser
// writes and editor review routes.
func APIKeyUsable(key string) bool {
	return len(strings.TrimSpace(key)) >= MinAPIKeyLength
}

// APIKey protects browser writes and editor review routes with API_KEY. It fails
// closed with 503 when the key is empty or shorter than MinAPIKeyLength.
func APIKey(expectedKey string) func(http.Handler) http.Handler {
	expectedKey = strings.TrimSpace(expectedKey)
	configured := APIKeyUsable(expectedKey)

	return func(nextHandler http.Handler) http.Handler {
		return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
			if !configured {
				handler.WriteError(
					responseWriter,
					http.StatusServiceUnavailable,
					writeNotConfiguredError,
					writeNotConfiguredMessage,
				)
				return
			}

			if !tokensEqual(extractToken(request), expectedKey) {
				handler.WriteError(responseWriter, http.StatusUnauthorized, unauthorizedError, unauthorizedMessage)
				return
			}

			nextHandler.ServeHTTP(responseWriter, request)
		})
	}
}

// tokensEqual compares SHA-256 digests in constant time, so neither the result nor
// the timing depends on the expected key's length.
func tokensEqual(providedToken string, expectedToken string) bool {
	providedDigest := sha256.Sum256([]byte(providedToken))
	expectedDigest := sha256.Sum256([]byte(expectedToken))

	return subtle.ConstantTimeCompare(providedDigest[:], expectedDigest[:]) == 1
}

// extractToken returns the credential from `Authorization: Bearer <token>` (scheme
// matched case-insensitively) or, when that header is absent, uses another scheme,
// or carries an empty token, from X-API-Key. A non-empty Bearer token takes
// precedence over X-API-Key.
func extractToken(request *http.Request) string {
	scheme, credentials, _ := strings.Cut(strings.TrimSpace(request.Header.Get("Authorization")), " ")
	if strings.EqualFold(scheme, bearerScheme) {
		if token := strings.TrimSpace(credentials); token != "" {
			return token
		}
	}

	return strings.TrimSpace(request.Header.Get(headerAPIKey))
}

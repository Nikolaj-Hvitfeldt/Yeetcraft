package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

const (
	testCompanionKey = "test-companion-key-0123456789abcdef"
	companionRoute   = CompanionIngestPath
)

type companionErrorEnvelope struct {
	Error struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		Retryable bool   `json:"retryable"`
	} `json:"error"`
}

// newCompanionTestRouter uses the same RegisterCompanionIngestRoute as the server,
// plus a browser API_KEY PATCH route for key-separation checks.
func newCompanionTestRouter(apiKey string, companionKey string, limiter *CompanionRateLimiter) (*chi.Mux, *int) {
	ingestCalls := 0
	router := chi.NewRouter()

	router.With(APIKey(apiKey)).Patch("/api/stats/batch", func(responseWriter http.ResponseWriter, _ *http.Request) {
		responseWriter.WriteHeader(http.StatusOK)
	})

	if limiter == nil {
		limiter = NewCompanionRateLimiter(6000, 1000)
	}
	RegisterCompanionIngestRoute(router, companionKey, limiter, func(responseWriter http.ResponseWriter, _ *http.Request) {
		ingestCalls++
		responseWriter.WriteHeader(http.StatusOK)
	})

	return router, &ingestCalls
}

func doRequest(router http.Handler, method string, path string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, nil)
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func requireEnvelope(t *testing.T, recorder *httptest.ResponseRecorder, status int, code string, retryable bool) {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("expected %d, got %d body=%s", status, recorder.Code, recorder.Body.String())
	}
	var envelope companionErrorEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if envelope.Error.Code != code || envelope.Error.Retryable != retryable || envelope.Error.Message == "" {
		t.Fatalf("unexpected envelope: %#v", envelope)
	}

	examplePath := filepath.Join("..", "..", "..", "contracts", "companion", "v1", "examples", "error", codeToExample[code])
	exampleBody, err := os.ReadFile(examplePath)
	if err != nil {
		t.Fatalf("read example %s: %v", examplePath, err)
	}
	var example companionErrorEnvelope
	if err := json.Unmarshal(exampleBody, &example); err != nil {
		t.Fatalf("decode example: %v", err)
	}
	if example.Error.Code != code || example.Error.Retryable != retryable {
		t.Fatalf("example %s disagrees: %#v", examplePath, example)
	}
}

var codeToExample = map[string]string{
	"companion_api_unconfigured": "companion-api-unconfigured.json",
	"missing_api_key":            "missing-api-key.json",
	"invalid_api_key":            "invalid-api-key.json",
	"rate_limit_exceeded":        "rate-limit-exceeded.json",
}

func TestCompanionAPIKeyFailsClosedOnIngestOnly(t *testing.T) {
	for _, configured := range []string{"", "   ", "too-short-companion-key", strings.Repeat("c", MinAPIKeyLength-1)} {
		router, ingestCalls := newCompanionTestRouter(testAPIKey, configured, nil)

		recorder := doRequest(router, http.MethodPost, companionRoute, map[string]string{"X-API-Key": testAPIKey})
		requireEnvelope(t, recorder, http.StatusServiceUnavailable, "companion_api_unconfigured", true)
		if *ingestCalls != 0 {
			t.Fatal("unconfigured companion key must not reach the handler")
		}

		patch := doRequest(router, http.MethodPatch, "/api/stats/batch", map[string]string{"X-API-Key": testAPIKey})
		if patch.Code != http.StatusOK {
			t.Fatalf("browser PATCH must keep working without a companion key, got %d", patch.Code)
		}
	}
}

// The companion key uses the same MinAPIKeyLength as API_KEY, after trimming.
func TestCompanionAPIKeyAcceptsMinimumLength(t *testing.T) {
	minimumKey := strings.Repeat("c", MinAPIKeyLength)
	router, ingestCalls := newCompanionTestRouter(testAPIKey, " "+minimumKey+" ", nil)
	if recorder := doRequest(router, http.MethodPost, companionRoute, map[string]string{"X-API-Key": minimumKey}); recorder.Code != http.StatusOK {
		t.Fatalf("expected a MinAPIKeyLength companion key to be accepted, got %d", recorder.Code)
	}
	if *ingestCalls != 1 {
		t.Fatalf("expected one ingest call, got %d", *ingestCalls)
	}
}

func TestCompanionAPIKeyIsSeparateFromBrowserAPIKey(t *testing.T) {
	router, ingestCalls := newCompanionTestRouter(testAPIKey, testCompanionKey, nil)

	requireEnvelope(t, doRequest(router, http.MethodPost, companionRoute, nil), http.StatusUnauthorized, "missing_api_key", false)
	requireEnvelope(t, doRequest(router, http.MethodPost, companionRoute, map[string]string{"X-API-Key": testAPIKey}),
		http.StatusUnauthorized, "invalid_api_key", false)
	requireEnvelope(t, doRequest(router, http.MethodPost, companionRoute, map[string]string{"Authorization": "Bearer " + testAPIKey}),
		http.StatusUnauthorized, "invalid_api_key", false)
	requireEnvelope(t, doRequest(router, http.MethodPost, companionRoute+"?token="+testCompanionKey, nil),
		http.StatusUnauthorized, "missing_api_key", false)

	if *ingestCalls != 0 {
		t.Fatal("rejected credentials must not reach the handler")
	}

	for _, headers := range []map[string]string{
		{"X-API-Key": testCompanionKey},
		{"Authorization": "Bearer " + testCompanionKey},
	} {
		if recorder := doRequest(router, http.MethodPost, companionRoute, headers); recorder.Code != http.StatusOK {
			t.Fatalf("expected companion key to be accepted via %v, got %d", headers, recorder.Code)
		}
	}

	patch := doRequest(router, http.MethodPatch, "/api/stats/batch", map[string]string{"X-API-Key": testCompanionKey})
	if patch.Code != http.StatusUnauthorized {
		t.Fatalf("companion key must not authorize browser PATCH, got %d", patch.Code)
	}
}

func TestCompanionRateLimit(t *testing.T) {
	limiter := NewCompanionRateLimiter(60, 2)
	current := time.Date(2026, 2, 10, 18, 0, 0, 0, time.UTC)
	limiter.now = func() time.Time { return current }
	router, ingestCalls := newCompanionTestRouter(testAPIKey, testCompanionKey, limiter)
	headers := map[string]string{"X-API-Key": testCompanionKey}

	// Unauthenticated traffic is rejected by auth and never drains the bucket.
	for attempt := 0; attempt < 20; attempt++ {
		if recorder := doRequest(router, http.MethodPost, companionRoute, nil); recorder.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated request %d: expected 401, got %d", attempt, recorder.Code)
		}
	}

	for attempt := 0; attempt < 2; attempt++ {
		if recorder := doRequest(router, http.MethodPost, companionRoute, headers); recorder.Code != http.StatusOK {
			t.Fatalf("burst request %d: expected 200, got %d", attempt, recorder.Code)
		}
	}

	limited := doRequest(router, http.MethodPost, companionRoute, headers)
	requireEnvelope(t, limited, http.StatusTooManyRequests, "rate_limit_exceeded", true)
	if limited.Header().Get("Retry-After") != "1" {
		t.Fatalf("expected Retry-After 1, got %q", limited.Header().Get("Retry-After"))
	}
	if *ingestCalls != 2 {
		t.Fatalf("expected 2 handled requests, got %d", *ingestCalls)
	}

	current = current.Add(time.Second)
	if recorder := doRequest(router, http.MethodPost, companionRoute, headers); recorder.Code != http.StatusOK {
		t.Fatalf("expected refill after one second, got %d", recorder.Code)
	}
}

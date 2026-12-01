package middleware

import (
	"net/http"
	"strings"
	"testing"
)

// Y1-03: API_KEY shorter than MinAPIKeyLength is treated as unconfigured.
func TestAPIKeyRejectsShortConfiguredKey(t *testing.T) {
	shortKey := strings.Repeat("k", MinAPIKeyLength-1)
	cases := map[string]string{
		"one character short":            shortKey,
		"short key padded by whitespace": "   " + shortKey + "   ",
		"whitespace only":                strings.Repeat(" ", MinAPIKeyLength+4),
	}
	for name, configured := range cases {
		t.Run(name, func(t *testing.T) {
			router, terminalCalled := newAuthTestRouter(configured)

			recorder := doRequest(router, http.MethodPatch, "/api/stats/batch", map[string]string{headerAPIKey: strings.TrimSpace(configured)})
			body := recorder.Body.String()

			if recorder.Code != http.StatusServiceUnavailable {
				t.Fatalf("expected status 503, got %d", recorder.Code)
			}
			if *terminalCalled {
				t.Fatal("expected terminal handler not to be called")
			}
			if !strings.Contains(body, writeNotConfiguredMessage) {
				t.Fatalf("expected not-configured message, got %s", body)
			}
			assertBodyDoesNotContain(t, body, shortKey)
		})
	}
}

func TestAPIKeyAcceptsMinimumLengthKey(t *testing.T) {
	minimumKey := strings.Repeat("k", MinAPIKeyLength)
	router, terminalCalled := newAuthTestRouter(minimumKey)

	recorder := doRequest(router, http.MethodPatch, "/api/stats/batch", map[string]string{headerAPIKey: minimumKey})

	if recorder.Code != http.StatusOK || !*terminalCalled {
		t.Fatalf("expected 200 with terminal called, got %d (called=%t)", recorder.Code, *terminalCalled)
	}
}

func TestAPIKeyTrimsConfiguredKey(t *testing.T) {
	router, terminalCalled := newAuthTestRouter("  " + testAPIKey + "\n")

	recorder := doRequest(router, http.MethodPatch, "/api/stats/batch", map[string]string{headerAPIKey: testAPIKey})

	if recorder.Code != http.StatusOK || !*terminalCalled {
		t.Fatalf("expected 200 with terminal called, got %d (called=%t)", recorder.Code, *terminalCalled)
	}
}

func TestAPIKeyUsable(t *testing.T) {
	if APIKeyUsable(strings.Repeat("a", MinAPIKeyLength-1)) {
		t.Fatal("expected key shorter than minimum to be unusable")
	}
	if !APIKeyUsable(strings.Repeat("a", MinAPIKeyLength)) {
		t.Fatal("expected minimum-length key to be usable")
	}
	if APIKeyUsable("") {
		t.Fatal("expected empty key to be unusable")
	}
}

// Y1-08: the Bearer scheme is case-insensitive and an empty Bearer token falls back
// to X-API-Key; a non-empty Bearer token still takes precedence.
func TestAPIKeyAuthorizationHeaderParsing(t *testing.T) {
	cases := []struct {
		name    string
		headers map[string]string
		status  int
	}{
		{"lowercase bearer scheme", map[string]string{"Authorization": "bearer " + testAPIKey}, http.StatusOK},
		{"uppercase bearer scheme", map[string]string{"Authorization": "BEARER " + testAPIKey}, http.StatusOK},
		{"extra spaces around token", map[string]string{"Authorization": "Bearer    " + testAPIKey + "  "}, http.StatusOK},
		{"empty Bearer falls back to X-API-Key", map[string]string{"Authorization": "Bearer ", headerAPIKey: testAPIKey}, http.StatusOK},
		{"bare Bearer falls back to X-API-Key", map[string]string{"Authorization": "Bearer", headerAPIKey: testAPIKey}, http.StatusOK},
		{"other scheme falls back to X-API-Key", map[string]string{"Authorization": "Basic dXNlcjpwYXNz", headerAPIKey: testAPIKey}, http.StatusOK},
		{"non-empty Bearer takes precedence over X-API-Key", map[string]string{"Authorization": "Bearer wrong-token", headerAPIKey: testAPIKey}, http.StatusUnauthorized},
		{"empty Bearer without X-API-Key", map[string]string{"Authorization": "Bearer "}, http.StatusUnauthorized},
		{"scheme prefix only matches whole word", map[string]string{"Authorization": "Bearerx " + testAPIKey}, http.StatusUnauthorized},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			router, terminalCalled := newAuthTestRouter(testAPIKey)

			recorder := doRequest(router, http.MethodPatch, "/api/stats/batch", testCase.headers)
			body := recorder.Body.String()

			if recorder.Code != testCase.status {
				t.Fatalf("expected status %d, got %d", testCase.status, recorder.Code)
			}
			if *terminalCalled != (testCase.status == http.StatusOK) {
				t.Fatalf("unexpected terminal call state %t", *terminalCalled)
			}
			assertBodyDoesNotContain(t, body, testAPIKey)
		})
	}
}

// Y1-08 applies to companion ingest too: it shares extractToken.
func TestCompanionAPIKeyEmptyBearerFallsBackToXAPIKey(t *testing.T) {
	router, ingestCalls := newCompanionTestRouter(testAPIKey, testCompanionKey, nil)

	recorder := doRequest(router, http.MethodPost, CompanionIngestPath, map[string]string{
		"Authorization": "Bearer ",
		headerAPIKey:    testCompanionKey,
	})

	if recorder.Code != http.StatusOK || *ingestCalls != 1 {
		t.Fatalf("expected ingest to run, got %d (calls=%d)", recorder.Code, *ingestCalls)
	}
}

// Y1-10: comparison works on fixed-size digests, so differing lengths are just a
// mismatch.
func TestTokensEqual(t *testing.T) {
	cases := []struct {
		provided string
		expected string
		equal    bool
	}{
		{testAPIKey, testAPIKey, true},
		{testAPIKey[:len(testAPIKey)-1], testAPIKey, false},
		{testAPIKey + "x", testAPIKey, false},
		{"", testAPIKey, false},
		{strings.ToUpper(testAPIKey), testAPIKey, false},
	}
	for _, testCase := range cases {
		if got := tokensEqual(testCase.provided, testCase.expected); got != testCase.equal {
			t.Fatalf("tokensEqual(%q, expected) = %t, want %t", testCase.provided, got, testCase.equal)
		}
	}
}

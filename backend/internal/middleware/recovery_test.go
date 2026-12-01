package middleware

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func captureRecoveryLogs(t *testing.T) *[]string {
	t.Helper()
	logs := []string{}
	previous := recoveryLogf
	recoveryLogf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	t.Cleanup(func() { recoveryLogf = previous })
	return &logs
}

// Y1-06: a panic before any write becomes a 500 JSON error and the log has a stack.
func TestRecoverJSONWritesErrorAndLogsStack(t *testing.T) {
	logs := captureRecoveryLogs(t)
	handler := RecoverJSON(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/seasons", nil))

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", recorder.Code)
	}
	var body struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("expected JSON body, got %q: %v", recorder.Body.String(), err)
	}
	if body.Error != "Internal Server Error" || strings.Contains(recorder.Body.String(), "boom") {
		t.Fatalf("unexpected body %q", recorder.Body.String())
	}
	if len(*logs) != 1 {
		t.Fatalf("expected one log line, got %d", len(*logs))
	}
	logLine := (*logs)[0]
	if !strings.Contains(logLine, "boom") || !strings.Contains(logLine, "GET /api/seasons") || !strings.Contains(logLine, "goroutine") {
		t.Fatalf("expected panic value, route, and stack in log, got %q", logLine)
	}
}

// serveExpectingAbort runs handler and requires it to re-panic with
// http.ErrAbortHandler, returning the recorder for body checks.
func serveExpectingAbort(t *testing.T, handler http.Handler) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	func() {
		defer func() {
			if recovered := recover(); recovered != http.ErrAbortHandler {
				t.Fatalf("expected http.ErrAbortHandler, got %v", recovered)
			}
		}()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/seasons", nil))
	}()
	return recorder
}

// Y1-06: a panic after the handler wrote headers is logged, appends no second body,
// and aborts the connection so a truncated response never looks complete.
func TestRecoverJSONAbortsAfterHeadersWritten(t *testing.T) {
	logs := captureRecoveryLogs(t)
	handler := RecoverJSON(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		responseWriter.Header().Set("Content-Type", "application/json")
		responseWriter.WriteHeader(http.StatusOK)
		_, _ = responseWriter.Write([]byte(`{"seasons":[`))
		panic("late boom")
	}))

	recorder := serveExpectingAbort(t, handler)

	if got := recorder.Body.String(); got != `{"seasons":[` {
		t.Fatalf("expected no error body appended, got %q", got)
	}
	if len(*logs) != 1 || !strings.Contains((*logs)[0], "late boom") || !strings.Contains((*logs)[0], "goroutine") {
		t.Fatalf("expected the panic and stack to be logged, got %q", *logs)
	}
}

// Y1-06: the same applies after an implicit 200 (Write without WriteHeader).
func TestRecoverJSONAbortsAfterImplicitWrite(t *testing.T) {
	captureRecoveryLogs(t)
	handler := RecoverJSON(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		_, _ = responseWriter.Write([]byte("partial"))
		panic("late boom")
	}))

	recorder := serveExpectingAbort(t, handler)

	if got := recorder.Body.String(); got != "partial" {
		t.Fatalf("expected no error body appended, got %q", got)
	}
}

// Y1-06: http.ErrAbortHandler is re-panicked so net/http aborts the connection.
func TestRecoverJSONRepanicsErrAbortHandler(t *testing.T) {
	logs := captureRecoveryLogs(t)
	handler := RecoverJSON(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))

	recorder := httptest.NewRecorder()
	defer func() {
		if recovered := recover(); recovered != http.ErrAbortHandler {
			t.Fatalf("expected http.ErrAbortHandler to propagate, got %v", recovered)
		}
		if recorder.Body.Len() != 0 {
			t.Fatalf("expected no body, got %q", recorder.Body.String())
		}
		if len(*logs) != 0 {
			t.Fatalf("expected no panic log for an intentional abort, got %q", *logs)
		}
	}()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/seasons", nil))
	t.Fatal("expected ServeHTTP to panic")
}

func TestRecoverJSONPassesThroughNormalResponses(t *testing.T) {
	handler := RecoverJSON(http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		responseWriter.WriteHeader(http.StatusCreated)
		_, _ = responseWriter.Write([]byte("ok"))
	}))

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/seasons", nil))

	if recorder.Code != http.StatusCreated || recorder.Body.String() != "ok" {
		t.Fatalf("expected 201 ok, got %d %q", recorder.Code, recorder.Body.String())
	}
}

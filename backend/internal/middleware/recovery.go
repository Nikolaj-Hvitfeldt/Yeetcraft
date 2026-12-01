package middleware

import (
	"log"
	"net/http"
	"runtime/debug"

	chimiddleware "github.com/go-chi/chi/v5/middleware"

	"yeetcraft/backend/internal/handler"
)

// recoveryLogf is swapped in tests to capture panic logs.
var recoveryLogf = log.Printf

// RecoverJSON turns a handler panic into a 500 JSON error and logs the panic with
// its stack. http.ErrAbortHandler is re-panicked so net/http aborts the connection
// as intended. When the handler already wrote headers, the panic is logged and the
// connection is aborted (http.ErrAbortHandler) instead of appending a second body.
func RecoverJSON(nextHandler http.Handler) http.Handler {
	return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		wrappedWriter := chimiddleware.NewWrapResponseWriter(responseWriter, request.ProtoMajor)

		defer func() {
			panicValue := recover()
			if panicValue == nil {
				return
			}
			if panicValue == http.ErrAbortHandler {
				panic(panicValue)
			}

			recoveryLogf("panic: %s %s: %v\n%s", request.Method, request.URL.Path, panicValue, debug.Stack())
			if wrappedWriter.Status() != 0 {
				// The response already started: appending an error body would corrupt
				// it, and returning normally would end a truncated body as if it were
				// complete. Abort the connection so the client sees a failure.
				panic(http.ErrAbortHandler)
			}
			handler.InternalServerError(wrappedWriter)
		}()

		nextHandler.ServeHTTP(wrappedWriter, request)
	})
}

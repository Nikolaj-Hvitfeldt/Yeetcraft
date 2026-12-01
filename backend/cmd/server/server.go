package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"
)

// HTTP server limits. They bound slow or idle clients (slowloris) so goroutines
// and file descriptors cannot pile up. ReadTimeout covers the companion ingest
// body (at most 1 MiB); WriteTimeout covers the slowest repository call.
const (
	serverReadHeaderTimeout = 5 * time.Second
	serverReadTimeout       = 15 * time.Second
	serverWriteTimeout      = 30 * time.Second
	serverIdleTimeout       = 60 * time.Second
	serverShutdownTimeout   = 20 * time.Second
)

func newHTTPServer(address string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              address,
		Handler:           handler,
		ReadHeaderTimeout: serverReadHeaderTimeout,
		ReadTimeout:       serverReadTimeout,
		WriteTimeout:      serverWriteTimeout,
		IdleTimeout:       serverIdleTimeout,
	}
}

// serve runs server on listener until ctx is cancelled, then shuts down
// gracefully: it stops accepting connections and waits up to shutdownTimeout for
// in-flight requests, force-closing any that remain. It returns nil after a clean
// shutdown.
func serve(ctx context.Context, server *http.Server, listener net.Listener, shutdownTimeout time.Duration) error {
	serveErrors := make(chan error, 1)
	go func() {
		serveErrors <- server.Serve(listener)
	}()

	select {
	case err := <-serveErrors:
		return err
	case <-ctx.Done():
	}

	shutdownContext, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	shutdownErr := server.Shutdown(shutdownContext)
	if shutdownErr != nil {
		// Requests outlived the grace period: close their connections so nothing
		// is still running when the caller releases shared resources (the DB pool).
		_ = server.Close()
	}
	if err := <-serveErrors; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return shutdownErr
}

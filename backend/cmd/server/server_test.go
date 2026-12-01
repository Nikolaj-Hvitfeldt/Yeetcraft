package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// Y1-01: the server sets every timeout, so slow clients cannot hold connections open.
func TestNewHTTPServerSetsTimeouts(t *testing.T) {
	handler := http.NewServeMux()
	server := newHTTPServer("127.0.0.1:0", handler)

	if server.Addr != "127.0.0.1:0" || server.Handler != handler {
		t.Fatalf("unexpected address or handler: %q", server.Addr)
	}
	timeouts := map[string]time.Duration{
		"ReadHeaderTimeout": server.ReadHeaderTimeout,
		"ReadTimeout":       server.ReadTimeout,
		"WriteTimeout":      server.WriteTimeout,
		"IdleTimeout":       server.IdleTimeout,
	}
	for name, timeout := range timeouts {
		if timeout <= 0 {
			t.Fatalf("%s must be set, got %s", name, timeout)
		}
	}
	if server.ReadHeaderTimeout > server.ReadTimeout {
		t.Fatalf("ReadHeaderTimeout %s must not exceed ReadTimeout %s", server.ReadHeaderTimeout, server.ReadTimeout)
	}
}

// Y1-01: a client that never finishes its headers is disconnected.
func TestServerClosesSlowHeaderConnections(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := newHTTPServer(listener.Addr().String(), http.NotFoundHandler())
	server.ReadHeaderTimeout = 100 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, server, listener, time.Second) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	connection, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer connection.Close()
	if _, err := connection.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\n")); err != nil {
		t.Fatalf("write partial headers: %v", err)
	}

	_ = connection.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, err = io.ReadAll(connection)
	if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		t.Fatal("expected the server to close the slow connection before the client deadline")
	}
}

// Y1-01: cancelling the context drains in-flight requests and returns nil.
func TestServeShutsDownGracefully(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	requestStarted := make(chan struct{})
	releaseRequest := make(chan struct{})
	handler := http.HandlerFunc(func(responseWriter http.ResponseWriter, _ *http.Request) {
		close(requestStarted)
		<-releaseRequest
		responseWriter.WriteHeader(http.StatusNoContent)
	})
	server := newHTTPServer(listener.Addr().String(), handler)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, server, listener, 5*time.Second) }()

	responses := make(chan int, 1)
	go func() {
		response, err := http.Get("http://" + listener.Addr().String() + "/")
		if err != nil {
			responses <- 0
			return
		}
		response.Body.Close()
		responses <- response.StatusCode
	}()

	<-requestStarted
	cancel()
	select {
	case err := <-done:
		t.Fatalf("serve returned before the in-flight request finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(releaseRequest)

	if status := <-responses; status != http.StatusNoContent {
		t.Fatalf("expected in-flight request to complete with 204, got %d", status)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("expected clean shutdown, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return after shutdown")
	}
}

func TestServeReturnsListenerErrors(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	listener.Close()

	err = serve(context.Background(), newHTTPServer("", http.NotFoundHandler()), listener, time.Second)
	if err == nil {
		t.Fatal("expected an error from a closed listener")
	}
}

// Y1-01: requests that outlive the grace period are force-closed, so nothing still
// runs when the caller closes the database pool.
func TestServeForceClosesAfterShutdownTimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	requestStarted := make(chan struct{})
	requestCancelled := make(chan struct{})
	handler := http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		close(requestStarted)
		<-request.Context().Done()
		close(requestCancelled)
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, newHTTPServer("", handler), listener, 100*time.Millisecond) }()

	go func() {
		response, err := http.Get("http://" + listener.Addr().String() + "/")
		if err == nil {
			response.Body.Close()
		}
	}()

	<-requestStarted
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected the shutdown deadline error, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return after the shutdown timeout")
	}
	select {
	case <-requestCancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("expected the stuck request's connection to be closed")
	}
}

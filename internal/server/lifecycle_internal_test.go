package server

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

func TestServeHTTPReturnsNilAfterContextCancellation(t *testing.T) {
	listener := testListener(t)
	server := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- serveHTTPListener(ctx, server, listener)
	}()

	cancel()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("serveHTTPListener() error = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("serveHTTPListener() did not stop after cancellation")
	}
}

func TestServeHTTPWaitsForActiveHandlersDuringGracePeriod(t *testing.T) {
	listener := testListener(t)
	started := make(chan struct{})
	release := make(chan struct{})
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			close(started)
			<-release
			w.WriteHeader(http.StatusNoContent)
		}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- serveHTTPListener(ctx, server, listener)
	}()

	requestErr := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + listener.Addr().String())
		if err == nil {
			defer resp.Body.Close()
		}
		requestErr <- err
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("handler did not start")
	}

	cancel()
	select {
	case err := <-errCh:
		t.Fatalf("serveHTTPListener() returned before handler completed: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(release)
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("serveHTTPListener() error = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("serveHTTPListener() did not wait for handler completion")
	}

	select {
	case err := <-requestErr:
		if err != nil {
			t.Fatalf("HTTP request failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("HTTP request did not complete")
	}
}

func TestServeHTTPEnforcesShutdownGracePeriod(t *testing.T) {
	originalGracePeriod := shutdownGracePeriod
	shutdownGracePeriod = 50 * time.Millisecond
	defer func() { shutdownGracePeriod = originalGracePeriod }()

	listener := testListener(t)
	started := make(chan struct{})
	release := make(chan struct{})
	server := &http.Server{
		Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			close(started)
			<-release
		}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- serveHTTPListener(ctx, server, listener)
	}()

	go func() {
		resp, err := http.Get("http://" + listener.Addr().String())
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("handler did not start")
	}

	cancel()
	start := time.Now()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("serveHTTPListener() error = %v, want deadline exceeded", err)
		}
		if elapsed := time.Since(start); elapsed < shutdownGracePeriod {
			t.Fatalf("shutdown completed after %s, before configured grace period %s", elapsed, shutdownGracePeriod)
		}
	case <-time.After(time.Second):
		t.Fatal("serveHTTPListener() exceeded test timeout")
	}
	close(release)
}

func TestRunCancellationClosesCachedDatabase(t *testing.T) {
	dbConn, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	defer dbConn.Close()

	listener := testListener(t)
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatalf("listener.Close() error = %v", err)
	}

	server := &Server{
		Host:      "127.0.0.1",
		Port:      port,
		NoBrowser: true,
	}
	server.dbCache.Store("test", dbConn)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- server.Run(ctx)
	}()

	waitForHTTPReady(t, "http://"+server.listenAddress())
	cancel()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run() error = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not stop after cancellation")
	}

	if err := dbConn.Ping(); err == nil {
		t.Fatal("cached database connection is still open after Run() returned")
	}
}

func testListener(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error = %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

func waitForHTTPReady(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(url + "/health")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("server at %s did not become ready", url)
}

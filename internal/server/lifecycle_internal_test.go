package server

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

var maintenanceTestDriverID atomic.Uint64

type maintenanceTestDriver struct {
	queryStarted          chan struct{}
	queryCanceled         chan struct{}
	releaseQuery          chan struct{}
	connClosed            chan struct{}
	connClosedWhileActive chan struct{}
}

func (d *maintenanceTestDriver) Open(string) (driver.Conn, error) {
	return &maintenanceTestConn{driver: d}, nil
}

type maintenanceTestConn struct {
	driver     *maintenanceTestDriver
	queryOnce  sync.Once
	cancelOnce sync.Once
	closeOnce  sync.Once
	active     atomic.Bool
}

func (c *maintenanceTestConn) Prepare(string) (driver.Stmt, error) {
	return &maintenanceTestStmt{conn: c}, nil
}

func (c *maintenanceTestConn) Close() error {
	c.closeOnce.Do(func() {
		if c.active.Load() {
			select {
			case c.driver.connClosedWhileActive <- struct{}{}:
			default:
			}
		}
		close(c.driver.connClosed)
	})
	return nil
}

func (c *maintenanceTestConn) Begin() (driver.Tx, error) {
	return nil, errors.New("maintenance test driver does not support transactions")
}

func (c *maintenanceTestConn) QueryContext(
	ctx context.Context,
	_ []driver.NamedValue,
) (driver.Rows, error) {
	return c.queryContextInternal(ctx)
}

func (c *maintenanceTestConn) queryContextInternal(ctx context.Context) (driver.Rows, error) {
	c.active.Store(true)
	defer c.active.Store(false)
	c.queryOnce.Do(func() { close(c.driver.queryStarted) })

	<-ctx.Done()
	c.cancelOnce.Do(func() { close(c.driver.queryCanceled) })
	<-c.driver.releaseQuery
	return nil, ctx.Err()
}

type maintenanceTestStmt struct {
	conn *maintenanceTestConn
}

func (s *maintenanceTestStmt) Close() error {
	return nil
}

func (s *maintenanceTestStmt) NumInput() int {
	return -1
}

func (s *maintenanceTestStmt) Exec([]driver.Value) (driver.Result, error) {
	return nil, errors.New("maintenance test driver does not support statement execution")
}

func (s *maintenanceTestStmt) Query([]driver.Value) (driver.Rows, error) {
	return nil, errors.New("maintenance test driver requires a query context")
}

func (s *maintenanceTestStmt) QueryContext(
	ctx context.Context,
	_ []driver.NamedValue,
) (driver.Rows, error) {
	return s.conn.queryContextInternal(ctx)
}

func newMaintenanceTestServer(t *testing.T) (*Server, *maintenanceTestDriver, func()) {
	t.Helper()
	maintenanceDriver := &maintenanceTestDriver{
		queryStarted:          make(chan struct{}),
		queryCanceled:         make(chan struct{}),
		releaseQuery:          make(chan struct{}),
		connClosed:            make(chan struct{}),
		connClosedWhileActive: make(chan struct{}, 1),
	}
	driverName := "server_maintenance_test_" +
		strconv.FormatUint(maintenanceTestDriverID.Add(1), 10)
	sql.Register(driverName, maintenanceDriver)

	dbConn, err := sql.Open(driverName, "")
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = dbConn.Close() })

	server := &Server{Databases: []string{"test"}}
	server.dbCache.Store("test", dbConn)
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() { close(maintenanceDriver.releaseQuery) })
	}
	t.Cleanup(release)
	return server, maintenanceDriver, release
}

func TestRunMaintenanceCancellationWaitsForWorker(t *testing.T) {
	server, maintenanceDriver, release := newMaintenanceTestServer(t)
	stopMaintenance, maintenanceDone := server.runMaintenance(context.Background())

	select {
	case <-maintenanceDriver.queryStarted:
	case <-time.After(time.Second):
		t.Fatal("maintenance did not start")
	}

	stopped := make(chan struct{})
	var stoppedNormally bool
	go func() {
		stoppedNormally = stopMaintenance()
		close(stopped)
	}()

	select {
	case <-maintenanceDriver.queryCanceled:
	case <-time.After(time.Second):
		t.Fatal("maintenance did not observe cancellation")
	}
	select {
	case <-stopped:
		t.Fatal("stopMaintenance returned before maintenance completed")
	case <-time.After(50 * time.Millisecond):
	}

	release()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("stopMaintenance did not wait for maintenance completion")
	}
	if !stoppedNormally {
		t.Fatal("stopMaintenance reported a forced shutdown after maintenance completed")
	}
	select {
	case <-maintenanceDone:
	default:
		t.Fatal("maintenance completion was not reported")
	}

	if err := server.Close(); err != nil {
		t.Fatalf("Server.Close() error = %v", err)
	}
	select {
	case <-maintenanceDriver.connClosedWhileActive:
		t.Fatal("database connection closed while maintenance was active")
	default:
	}
}

func TestRunMaintenanceUsesBoundedForcedShutdown(t *testing.T) {
	originalGracePeriod := shutdownGracePeriod
	shutdownGracePeriod = 50 * time.Millisecond
	defer func() { shutdownGracePeriod = originalGracePeriod }()

	server, maintenanceDriver, release := newMaintenanceTestServer(t)
	stopMaintenance, maintenanceDone := server.runMaintenance(context.Background())

	select {
	case <-maintenanceDriver.queryStarted:
	case <-time.After(time.Second):
		t.Fatal("maintenance did not start")
	}

	start := time.Now()
	server.closeAfterMaintenance(stopMaintenance, maintenanceDone)
	if elapsed := time.Since(start); elapsed < shutdownGracePeriod {
		t.Fatalf("forced shutdown completed after %s, before grace period %s", elapsed, shutdownGracePeriod)
	}

	select {
	case <-maintenanceDriver.connClosedWhileActive:
		t.Fatal("database connection closed while maintenance was active")
	default:
	}

	release()
	select {
	case <-maintenanceDriver.connClosed:
	case <-time.After(time.Second):
		t.Fatal("database connection was not closed after maintenance completed")
	}
}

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

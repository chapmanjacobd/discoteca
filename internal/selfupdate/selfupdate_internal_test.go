package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCheckUpdateUsesInjectedHTTPClient(t *testing.T) {
	const releaseURL = "/releases/latest"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != releaseURL {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprintf(
			w,
			`{"tag_name":"vnext","assets":[{"name":%q,"browser_download_url":"https://example.test/disco"}]}`,
			whichFilename(),
		)
	}))
	t.Cleanup(server.Close)

	originalURL, originalClient, originalVersion := githubAPIURL, httpClient, Version
	t.Cleanup(func() {
		githubAPIURL, httpClient, Version = originalURL, originalClient, originalVersion
	})
	githubAPIURL = server.URL + releaseURL
	httpClient = server.Client()
	Version = "current"

	if got := checkUpdate(context.Background()); got != "https://example.test/disco" {
		t.Fatalf("checkUpdate() = %q, want %q", got, "https://example.test/disco")
	}
}

func TestDoUpdateAtInstallsAndCleansUp(t *testing.T) {
	current := []byte("old binary")
	updated := []byte("new binary")
	server := updateServer(t, updated, true)

	curp := filepath.Join(t.TempDir(), "disco")
	if err := os.WriteFile(curp, current, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(curp+".old", []byte("stale backup"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := doUpdateAt(context.Background(), curp, server.URL+"/disco"); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(curp)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(updated) {
		t.Fatalf("updated binary = %q, want %q", got, updated)
	}
	assertNoFile(t, curp+".old")
	assertNoTemporaryUpdateFiles(t, curp)
}

func TestReplaceBinaryRollsBackWhenInstallingNewFileFails(t *testing.T) {
	curp := filepath.Join(t.TempDir(), "disco")
	current := []byte("current binary")
	if err := os.WriteFile(curp, current, 0o755); err != nil {
		t.Fatal(err)
	}

	err := replaceBinary(curp, curp+".missing")
	if err == nil {
		t.Fatal("replaceBinary() succeeded with a missing new file")
	}

	got, readErr := os.ReadFile(curp)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(got) != string(current) {
		t.Fatalf("rolled-back binary = %q, want %q", got, current)
	}
	assertNoFile(t, curp+".old")
}

func TestDoUpdateAtCleansTemporaryFileWhenChecksumFails(t *testing.T) {
	current := []byte("old binary")
	server := updateServer(t, []byte("new binary"), false)

	curp := filepath.Join(t.TempDir(), "disco")
	if err := os.WriteFile(curp, current, 0o755); err != nil {
		t.Fatal(err)
	}

	err := doUpdateAt(context.Background(), curp, server.URL+"/disco")
	if err == nil || !strings.Contains(err.Error(), "checksum verification failed") {
		t.Fatalf("doUpdateAt() error = %v, want checksum verification failure", err)
	}

	got, readErr := os.ReadFile(curp)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(got) != string(current) {
		t.Fatalf("current binary = %q, want %q", got, current)
	}
	assertNoFile(t, curp+".old")
	assertNoTemporaryUpdateFiles(t, curp)
}

func TestAutoUpdateLoopStopsWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	called := false
	autoUpdateLoop(ctx, time.Hour, time.Hour, func(context.Context) bool {
		called = true
		return false
	})

	if called {
		t.Fatal("autoUpdateLoop called update after its context was canceled")
	}
}

func updateServer(t *testing.T, data []byte, validChecksum bool) *httptest.Server {
	t.Helper()

	sum := sha256.Sum256(data)
	checksum := hex.EncodeToString(sum[:])
	if !validChecksum {
		checksum = "invalid"
	}

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/disco":
			_, _ = w.Write(data)
		case "/disco.sha256":
			_, _ = fmt.Fprintln(w, checksum)
		default:
			http.NotFound(w, r)
		}
	}))
}

func assertNoTemporaryUpdateFiles(t *testing.T, curp string) {
	t.Helper()

	matches, err := filepath.Glob(curp + ".new-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("temporary update files remain: %v", matches)
	}
}

func assertNoFile(t *testing.T, path string) {
	t.Helper()

	_, err := os.Stat(path)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("os.Stat(%q) error = %v, want not-exist", path, err)
	}
}

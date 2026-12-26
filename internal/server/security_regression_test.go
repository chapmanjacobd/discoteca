package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/chapmanjacobd/discoteca/internal/db"
	"github.com/chapmanjacobd/discoteca/internal/server"
	"github.com/chapmanjacobd/discoteca/internal/testutils"
)

func TestEpubPathNormalizationRegression(t *testing.T) {
	cmd := &server.Server{Databases: []string{"/tmp/unused.db"}}
	defer cmd.Close()

	targets := []string{
		"/api/epub/%252e%252e/%252e%252e/etc/passwd",
		"/api/epub/%EF%BC%8E%EF%BC%8E/%EF%BC%8E%EF%BC%8E/etc/passwd",
		"/api/epub/books/bad%E2%80%AE.epub",
		"/api/epub/%2e%2e%5c%2e%2e%5cetc%5cpasswd",
	}
	for _, target := range targets {
		t.Run(target, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			w := httptest.NewRecorder()
			cmd.HandleEpubConvert(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestRawServingRejectsSymlinkAndHardlinkEscape(t *testing.T) {
	fixture := testutils.Setup(t)
	t.Cleanup(fixture.Cleanup)
	sqlDB := fixture.GetDB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.InitDB(context.Background(), sqlDB); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(fixture.TempDir, "library")
	outside := filepath.Join(fixture.TempDir, "outside")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	mediaPath := filepath.Join(root, "movie.mp4")
	if err := os.WriteFile(mediaPath, []byte("movie"), 0o644); err != nil {
		t.Fatal(err)
	}
	outsidePath := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsidePath, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(root, "link.mp4")
	if err := os.Symlink(outsidePath, linkPath); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink unavailable: %v", err)
		}
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec(
		`INSERT INTO media (path, media_type, time_deleted) VALUES (?, 'video', 0), (?, 'video', 0)`,
		linkPath,
		mediaPath,
	); err != nil {
		t.Fatal(err)
	}

	cmd := &server.Server{Databases: []string{fixture.DBPath}, MediaRoots: []string{root}}
	defer cmd.Close()
	mux := cmd.Mux()

	t.Run("symlink escape returns 403", func(t *testing.T) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/raw?path="+url.QueryEscape(linkPath), nil))
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403: %s", w.Code, w.Body.String())
		}
	})

	t.Run("hardlink escape returns 403", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("link count inspection is not implemented on Windows")
		}
		if err := os.Link(mediaPath, filepath.Join(outside, "hardlink.mp4")); err != nil {
			t.Skipf("hard links unavailable: %v", err)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/raw?path="+url.QueryEscape(mediaPath), nil))
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403: %s", w.Code, w.Body.String())
		}
	})
}

func TestPublicErrorsDoNotLeakInternalDetails(t *testing.T) {
	fixture := testutils.Setup(t)
	t.Cleanup(fixture.Cleanup)
	sqlDB := fixture.GetDB()
	t.Cleanup(func() { _ = sqlDB.Close() })

	cmd := &server.Server{Databases: []string{fixture.DBPath}}
	defer cmd.Close()
	mux := cmd.Mux()

	t.Run("query error body is generic", func(t *testing.T) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/query", nil))
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500: %s", w.Code, w.Body.String())
		}
		body := w.Body.String()
		for _, leaked := range []string{"no such table", "sqlite", fixture.DBPath} {
			if strings.Contains(strings.ToLower(body), strings.ToLower(leaked)) {
				t.Errorf("response leaked %q: %s", leaked, body)
			}
		}
	})

	t.Run("invalid JSON body is generic", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/rate", strings.NewReader("{not valid json"))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400: %s", w.Code, w.Body.String())
		}
		if body := w.Body.String(); strings.Contains(body, "invalid character") ||
			strings.Contains(body, "looking for") {

			t.Errorf("response leaked JSON parser details: %s", body)
		}
	})
}

package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chapmanjacobd/discoteca/internal/db"
	"github.com/chapmanjacobd/discoteca/internal/server"
	"github.com/chapmanjacobd/discoteca/internal/testutils"
)

func setupSubtitleFixture(t *testing.T, subtitleContent string) (dbPath, subtitlePath string) {
	t.Helper()
	fixture := testutils.Setup(t)
	t.Cleanup(fixture.Cleanup)
	sqlDB := fixture.GetDB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.InitDB(context.Background(), sqlDB); err != nil {
		t.Fatal(err)
	}
	videoPath := filepath.Join(fixture.TempDir, "movie.mp4")
	if err := os.WriteFile(videoPath, []byte("dummy"), 0o644); err != nil {
		t.Fatal(err)
	}
	subtitlePath = filepath.Join(fixture.TempDir, "movie.vtt")
	if err := os.WriteFile(subtitlePath, []byte(subtitleContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec(
		`INSERT INTO media (path, title, media_type, subtitle_count, time_deleted) VALUES (?, 'Movie', 'video', 1, 0)`,
		videoPath,
	); err != nil {
		t.Fatal(err)
	}
	return fixture.DBPath, subtitlePath
}

func TestSubtitleResponseIsSanitized(t *testing.T) {
	dbPath, subtitlePath := setupSubtitleFixture(t,
		"WEBVTT\n\nSTYLE\n::cue { color: red }\n\n"+
			"00:00:01.000 --> 00:00:04.000\n"+
			"<b>Hello</b> %6a%61%76%61%73%63%72%69%70%74%3Aalert(1)\n",
	)
	cmd := &server.Server{Databases: []string{dbPath}}
	defer cmd.Close()

	req := httptest.NewRequest(http.MethodGet, "/api/subtitles?path="+subtitlePath, nil)
	w := httptest.NewRecorder()
	cmd.Mux().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); got != "text/vtt; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	body := w.Body.String()
	if !strings.Contains(body, "Hello") {
		t.Errorf("body missing subtitle text: %q", body)
	}
	for _, bad := range []string{"<b>", "STYLE", "::cue", "javascript", "j%61vascript"} {
		if strings.Contains(strings.ToLower(body), strings.ToLower(bad)) {
			t.Errorf("body still contains %q: %q", bad, body)
		}
	}
}

func TestOversizedSubtitleIsRejected(t *testing.T) {
	dbPath, subtitlePath := setupSubtitleFixture(t, "WEBVTT\n")
	if err := os.Truncate(subtitlePath, (10<<20)+1); err != nil {
		t.Fatal(err)
	}

	cmd := &server.Server{Databases: []string{dbPath}}
	defer cmd.Close()

	req := httptest.NewRequest(http.MethodGet, "/api/subtitles?path="+subtitlePath, nil)
	w := httptest.NewRecorder()
	cmd.Mux().ServeHTTP(w, req)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413: %s", w.Code, w.Body.String())
	}
}

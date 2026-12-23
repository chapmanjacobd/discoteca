package commands_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	_ "github.com/mattn/go-sqlite3"

	"github.com/chapmanjacobd/discoteca/internal/commands"
	"github.com/chapmanjacobd/discoteca/internal/models"
)

func createImportLibrary(t *testing.T, presentFormats, catalogFormats []string) string {
	t.Helper()
	return createImportLibraryAt(t, t.TempDir(), presentFormats, catalogFormats)
}

func createImportLibraryAt(t *testing.T, libraryDir string, presentFormats, catalogFormats []string) string {
	t.Helper()

	bookDir := filepath.Join(libraryDir, "Alice", "Test Book (1)")
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, format := range presentFormats {
		path := filepath.Join(bookDir, "Test Book - Alice."+format)
		if err := os.WriteFile(path, []byte("dummy "+format), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	sqlDB, err := sql.Open("sqlite3", filepath.Join(libraryDir, "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()

	schema := `
		CREATE TABLE books (
			id INTEGER PRIMARY KEY, title TEXT, path TEXT, series_index REAL,
			timestamp TEXT, pubdate TEXT, uuid TEXT
		);
		CREATE TABLE authors (id INTEGER PRIMARY KEY, name TEXT);
		CREATE TABLE books_authors_link (id INTEGER PRIMARY KEY, book INTEGER, author INTEGER);
		CREATE TABLE series (id INTEGER PRIMARY KEY, name TEXT);
		CREATE TABLE books_series_link (id INTEGER PRIMARY KEY, book INTEGER, series INTEGER);
		CREATE TABLE tags (id INTEGER PRIMARY KEY, name TEXT);
		CREATE TABLE books_tags_link (id INTEGER PRIMARY KEY, book INTEGER, tag INTEGER);
		CREATE TABLE comments (id INTEGER PRIMARY KEY, book INTEGER, text TEXT);
		CREATE TABLE data (id INTEGER PRIMARY KEY, book INTEGER, format TEXT, uncompressed_size INTEGER, name TEXT);
		CREATE TABLE languages (id INTEGER PRIMARY KEY, lang_code TEXT);
		CREATE TABLE books_languages_link (id INTEGER PRIMARY KEY, book INTEGER, lang_code INTEGER, item_order INTEGER);
		CREATE TABLE publishers (id INTEGER PRIMARY KEY, name TEXT);
		CREATE TABLE books_publishers_link (id INTEGER PRIMARY KEY, book INTEGER, publisher INTEGER);
		CREATE TABLE ratings (id INTEGER PRIMARY KEY, rating INTEGER);
		CREATE TABLE books_ratings_link (id INTEGER PRIMARY KEY, book INTEGER, rating INTEGER);
		CREATE TABLE identifiers (id INTEGER PRIMARY KEY, book INTEGER, type TEXT, val TEXT);
	`
	if _, err := sqlDB.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec(`
		INSERT INTO books (id, title, path, series_index, timestamp, pubdate, uuid) VALUES
			(1, 'Test Book', 'Alice/Test Book (1)', 2, '2021-02-03 04:05:06+00:00', '2020-01-02T03:04:05+00:00', 'test-uuid');
		INSERT INTO authors (id, name) VALUES (1, 'Alice');
		INSERT INTO books_authors_link (id, book, author) VALUES (1, 1, 1);
		INSERT INTO series (id, name) VALUES (1, 'The Series');
		INSERT INTO books_series_link (id, book, series) VALUES (1, 1, 1);
		INSERT INTO tags (id, name) VALUES (1, 'Fantasy'), (2, 'Adventure');
		INSERT INTO books_tags_link (id, book, tag) VALUES (1, 1, 1), (2, 1, 2);
		INSERT INTO comments (id, book, text) VALUES (1, 1, '<p>Hello <b>world</b></p>');
		INSERT INTO languages (id, lang_code) VALUES (1, 'eng');
		INSERT INTO books_languages_link (id, book, lang_code, item_order) VALUES (1, 1, 1, 1);
		INSERT INTO publishers (id, name) VALUES (1, 'Example Press');
		INSERT INTO books_publishers_link (id, book, publisher) VALUES (1, 1, 1);
		INSERT INTO ratings (id, rating) VALUES (1, 8);
		INSERT INTO books_ratings_link (id, book, rating) VALUES (1, 1, 1);
		INSERT INTO identifiers (id, book, type, val) VALUES
			(1, 1, 'isbn', '9780000000001'),
			(2, 1, 'doi', '10.1000/test');
	`); err != nil {
		t.Fatal(err)
	}

	for i, format := range catalogFormats {
		if _, err := sqlDB.Exec(
			`INSERT INTO data (id, book, format, uncompressed_size, name) VALUES (?, 1, ?, ?, 'Test Book - Alice')`,
			i+1, format, 100+i,
		); err != nil {
			t.Fatal(err)
		}
	}

	return libraryDir
}

func runImport(t *testing.T, cmd *commands.CalibreImportCmd) error {
	t.Helper()
	if err := cmd.AfterApply(); err != nil {
		return err
	}
	return cmd.Run(context.Background())
}

func openMediaDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	sqlDB, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	return sqlDB
}

func TestCalibreImportCmd(t *testing.T) {
	libraryDir := createImportLibrary(t, []string{"epub"}, []string{"EPUB", "PDF"})
	dbPath := filepath.Join(t.TempDir(), "books.db")

	cmd := &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}
	if err := runImport(t, cmd); err != nil {
		t.Fatalf("Run(): %v", err)
	}

	sqlDB := openMediaDB(t, dbPath)
	var (
		path, title, artist, mediaType, categories, description, language string
		score                                                             float64
		size                                                              int64
	)
	err := sqlDB.QueryRow(`
		SELECT path, title, artist, media_type, categories, description, language, score, size
		FROM media
	`).Scan(&path, &title, &artist, &mediaType, &categories, &description, &language, &score, &size)
	if err != nil {
		t.Fatal(err)
	}

	wantPath := filepath.Join(libraryDir, "Alice", "Test Book (1)", "Test Book - Alice.epub")
	if path != wantPath {
		t.Errorf("path = %q, want %q", path, wantPath)
	}
	if title != "Test Book" || artist != "Alice" || mediaType != "text" {
		t.Errorf("title=%q artist=%q media_type=%q", title, artist, mediaType)
	}
	if categories != ";Adventure;Fantasy;" {
		t.Errorf("categories = %q", categories)
	}
	if description != "Hello world\n\nSeries: The Series #2\n\nPublisher: Example Press" {
		t.Errorf("description = %q", description)
	}
	if language != "eng" || score != 4 || size != int64(len("dummy epub")) {
		t.Errorf("language=%q score=%v size=%d", language, score, size)
	}

	var playlistCount int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM playlists WHERE path = ? AND extractor_key = 'Calibre'`, libraryDir).
		Scan(&playlistCount); err != nil {
		t.Fatal(err)
	}
	if playlistCount != 1 {
		t.Errorf("expected the library to be recorded as a playlist root, got %d", playlistCount)
	}
}

func TestCalibreImportIncludeMissingAndOneFormat(t *testing.T) {
	libraryDir := createImportLibrary(t, []string{"epub"}, []string{"EPUB", "PDF"})

	t.Run("missing format skipped by default", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "books.db")
		cmd := &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}
		if err := runImport(t, cmd); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := openMediaDB(t, dbPath).QueryRow(`SELECT COUNT(*) FROM media`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Errorf("expected 1 imported format, got %d", count)
		}
	})

	t.Run("include missing", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "books.db")
		cmd := &commands.CalibreImportCmd{
			Database:       dbPath,
			Library:        libraryDir,
			IncludeMissing: true,
		}
		if err := runImport(t, cmd); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := openMediaDB(t, dbPath).QueryRow(`SELECT COUNT(*) FROM media`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 2 {
			t.Errorf("expected 2 imported formats, got %d", count)
		}
	})

	t.Run("one format", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "books.db")
		cmd := &commands.CalibreImportCmd{
			Database:       dbPath,
			Library:        libraryDir,
			IncludeMissing: true,
			OneFormat:      true,
		}
		if err := runImport(t, cmd); err != nil {
			t.Fatal(err)
		}
		var format string
		if err := openMediaDB(t, dbPath).QueryRow(`SELECT path FROM media`).Scan(&format); err != nil {
			t.Fatal(err)
		}
		if filepath.Ext(format) != ".epub" {
			t.Errorf("expected EPUB to win the default priority, got %q", format)
		}
	})

	t.Run("one format falls back when preferred is missing", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "books.db")
		cmd := &commands.CalibreImportCmd{
			Database:       dbPath,
			Library:        libraryDir,
			OneFormat:      true,
			FormatPriority: []string{"pdf"},
		}
		if err := runImport(t, cmd); err != nil {
			t.Fatal(err)
		}
		var format string
		if err := openMediaDB(t, dbPath).QueryRow(`SELECT path FROM media`).Scan(&format); err != nil {
			t.Fatal(err)
		}
		if filepath.Ext(format) != ".epub" {
			t.Errorf("expected EPUB fallback, got %q", format)
		}
	})

	t.Run("custom priority", func(t *testing.T) {
		bothFormats := createImportLibrary(t, []string{"epub", "pdf"}, []string{"EPUB", "PDF"})
		dbPath := filepath.Join(t.TempDir(), "books.db")
		cmd := &commands.CalibreImportCmd{
			Database:       dbPath,
			Library:        bothFormats,
			OneFormat:      true,
			FormatPriority: []string{"pdf", "epub"},
		}
		if err := runImport(t, cmd); err != nil {
			t.Fatal(err)
		}
		var format string
		if err := openMediaDB(t, dbPath).QueryRow(`SELECT path FROM media`).Scan(&format); err != nil {
			t.Fatal(err)
		}
		if filepath.Ext(format) != ".pdf" {
			t.Errorf("expected PDF to win the custom priority, got %q", format)
		}
	})
}

func TestCalibreImportProbesVideoMetadata(t *testing.T) {
	installMockFFProbe(t, `{
  "streams": [
    {"codec_type": "video", "codec_name": "h264", "width": 1920, "height": 1080, "avg_frame_rate": "30/1"},
    {"codec_type": "audio", "codec_name": "aac"}
  ],
  "format": {"duration": "123.45", "tags": {"title": "yt-dlp embedded title"}}
}`)

	libraryDir := createImportLibrary(t, []string{"mp4"}, []string{"MP4"})
	dbPath := filepath.Join(t.TempDir(), "books.db")

	cmd := &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir, ProbeMedia: true}
	if err := runImport(t, cmd); err != nil {
		t.Fatal(err)
	}

	sqlDB := openMediaDB(t, dbPath)
	var (
		title, mediaType, videoCodecs, audioCodecs string
		duration, width, height                    int64
	)
	if err := sqlDB.QueryRow(`
		SELECT title, media_type, video_codecs, audio_codecs, duration, width, height
		FROM media
	`).Scan(&title, &mediaType, &videoCodecs, &audioCodecs, &duration, &width, &height); err != nil {
		t.Fatal(err)
	}

	if title != "Test Book" {
		t.Errorf("Calibre title should win over embedded tags, got %q", title)
	}
	if mediaType != "video" {
		t.Errorf("media_type = %q, want video", mediaType)
	}
	if videoCodecs != "h264" || audioCodecs != "aac" {
		t.Errorf("codecs = %q / %q, want h264 / aac", videoCodecs, audioCodecs)
	}
	if duration != 123 || width != 1920 || height != 1080 {
		t.Errorf("duration=%d width=%d height=%d, want 123/1920/1080", duration, width, height)
	}
}

func TestCalibreImportProbesAudiobookDuration(t *testing.T) {
	installMockFFProbe(t, `{
  "streams": [
    {"codec_type": "audio", "codec_name": "aac"}
  ],
  "format": {"duration": "7200"}
}`)

	libraryDir := createImportLibrary(t, []string{"m4b"}, []string{"M4B"})
	dbPath := filepath.Join(t.TempDir(), "books.db")

	cmd := &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir, ProbeMedia: true}
	if err := runImport(t, cmd); err != nil {
		t.Fatal(err)
	}

	sqlDB := openMediaDB(t, dbPath)
	var (
		mediaType string
		duration  int64
	)
	if err := sqlDB.QueryRow(`SELECT media_type, duration FROM media`).Scan(&mediaType, &duration); err != nil {
		t.Fatal(err)
	}
	if mediaType != "audiobook" {
		t.Errorf("media_type = %q, want audiobook", mediaType)
	}
	if duration != 7200 {
		t.Errorf("duration = %d, want 7200", duration)
	}
}

func TestCalibreImportProbeDisabled(t *testing.T) {
	installMockFFProbe(t, `{
  "streams": [
    {"codec_type": "video", "codec_name": "h264", "width": 1920, "height": 1080, "avg_frame_rate": "30/1"}
  ],
  "format": {"duration": "123.45"}
}`)

	libraryDir := createImportLibrary(t, []string{"mp4"}, []string{"MP4"})
	dbPath := filepath.Join(t.TempDir(), "books.db")

	cmd := &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir, ProbeMedia: false}
	if err := runImport(t, cmd); err != nil {
		t.Fatal(err)
	}

	sqlDB := openMediaDB(t, dbPath)
	var (
		mediaType   string
		duration    sql.NullInt64
		videoCodecs sql.NullString
	)
	if err := sqlDB.QueryRow(`SELECT media_type, duration, video_codecs FROM media`).
		Scan(&mediaType, &duration, &videoCodecs); err != nil {
		t.Fatal(err)
	}
	if mediaType != "video" {
		t.Errorf("media_type = %q, want video", mediaType)
	}
	if duration.Valid || videoCodecs.Valid {
		t.Errorf("duration/codecs should stay unset, got %v / %v", duration, videoCodecs)
	}
}

func installMockFFProbe(t *testing.T, output string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("mock ffprobe needs a POSIX shell")
	}

	dir := t.TempDir()
	script := "#!/bin/sh\ncat <<'EOF'\n" + output + "\nEOF\n"
	if err := os.WriteFile(filepath.Join(dir, "ffprobe"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestCalibreImportPreservesPlaybackState(t *testing.T) {
	libraryDir := createImportLibrary(t, []string{"epub"}, []string{"EPUB"})
	dbPath := filepath.Join(t.TempDir(), "books.db")

	if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}); err != nil {
		t.Fatal(err)
	}

	sqlDB := openMediaDB(t, dbPath)
	mediaPath := filepath.Join(libraryDir, "Alice", "Test Book (1)", "Test Book - Alice.epub")
	if _, err := sqlDB.Exec(`
		UPDATE media SET play_count = 3, playhead = 42, time_last_played = 123, time_deleted = 9
		WHERE path = ?`, mediaPath); err != nil {
		t.Fatal(err)
	}

	metadataDB, err := sql.Open("sqlite3", filepath.Join(libraryDir, "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadataDB.Exec(`UPDATE books SET title = 'Updated Title' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	metadataDB.Close()

	if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}); err != nil {
		t.Fatal(err)
	}

	var (
		title                                string
		playCount, playhead, lastPlayed, del int64
	)
	if err := sqlDB.QueryRow(`
		SELECT title, play_count, playhead, time_last_played, time_deleted
		FROM media WHERE path = ?`, mediaPath).Scan(&title, &playCount, &playhead, &lastPlayed, &del); err != nil {
		t.Fatal(err)
	}
	if title != "Updated Title" {
		t.Errorf("title = %q", title)
	}
	if playCount != 3 || playhead != 42 || lastPlayed != 123 {
		t.Errorf("playback state changed: play_count=%d playhead=%d last_played=%d", playCount, playhead, lastPlayed)
	}
	if del != 0 {
		t.Errorf("re-import should undelete the row, time_deleted = %d", del)
	}
}

func TestCalibreImportPrune(t *testing.T) {
	libraryDir := createImportLibrary(t, []string{"epub"}, []string{"EPUB"})
	dbPath := filepath.Join(t.TempDir(), "books.db")

	if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}); err != nil {
		t.Fatal(err)
	}

	sqlDB := openMediaDB(t, dbPath)
	stalePath := filepath.Join(libraryDir, "Alice", "Test Book (1)", "cover.jpg")
	outsidePath := filepath.Join(t.TempDir(), "outside.epub")
	if _, err := sqlDB.Exec(`
		INSERT INTO media (path, media_type) VALUES (?, 'image'), (?, 'text')`,
		stalePath, outsidePath); err != nil {
		t.Fatal(err)
	}

	if err := runImport(t, &commands.CalibreImportCmd{
		Database: dbPath,
		Library:  libraryDir,
		Prune:    true,
	}); err != nil {
		t.Fatal(err)
	}

	deleted := func(path string) int64 {
		var value int64
		if err := sqlDB.QueryRow(`SELECT time_deleted FROM media WHERE path = ?`, path).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}

	if deleted(stalePath) == 0 {
		t.Error("stale file under the library should be marked deleted")
	}
	if deleted(outsidePath) != 0 {
		t.Error("files outside the library must not be pruned")
	}
	if deleted(filepath.Join(libraryDir, "Alice", "Test Book (1)", "Test Book - Alice.epub")) != 0 {
		t.Error("imported files must not be pruned")
	}
}

func TestCalibreImportSimulateDoesNotCreateDatabase(t *testing.T) {
	libraryDir := createImportLibrary(t, []string{"epub"}, []string{"EPUB"})
	dbPath := filepath.Join(t.TempDir(), "books.db")

	cmd := &commands.CalibreImportCmd{
		Database: dbPath,
		Library:  libraryDir,
		Simulate: true,
	}
	if err := runImport(t, cmd); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Errorf("simulate should not create %s", dbPath)
	}
}

func TestCalibreImportDefaultImportsAllAvailableFormats(t *testing.T) {
	libraryDir := createImportLibrary(t, []string{"epub", "pdf"}, []string{"EPUB", "PDF"})
	dbPath := filepath.Join(t.TempDir(), "books.db")

	if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}); err != nil {
		t.Fatal(err)
	}

	var active int
	if err := openMediaDB(t, dbPath).
		QueryRow(`SELECT COUNT(*) FROM media WHERE time_deleted = 0`).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 2 {
		t.Errorf("active media = %d, want 2", active)
	}
}

func mediaDownloadTimes(t *testing.T, sqlDB *sql.DB) map[string]int64 {
	t.Helper()
	rows, err := sqlDB.Query(`SELECT path, time_downloaded FROM media ORDER BY path`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	times := make(map[string]int64)
	for rows.Next() {
		var path string
		var downloaded int64
		if scanErr := rows.Scan(&path, &downloaded); scanErr != nil {
			t.Fatal(scanErr)
		}
		times[path] = downloaded
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return times
}

func TestCalibreImportRefreshIsIdempotent(t *testing.T) {
	libraryDir := createImportLibrary(t, []string{"epub", "pdf"}, []string{"EPUB", "PDF"})
	dbPath := filepath.Join(t.TempDir(), "books.db")
	cmd := &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}

	if err := runImport(t, cmd); err != nil {
		t.Fatal(err)
	}

	sqlDB := openMediaDB(t, dbPath)
	before := mediaDownloadTimes(t, sqlDB)

	if err := runImport(t, cmd); err != nil {
		t.Fatal(err)
	}

	after := mediaDownloadTimes(t, sqlDB)
	if len(after) != len(before) || len(after) != 2 {
		t.Errorf("media rows after repeat = %d, want %d", len(after), len(before))
	}
	for path, downloaded := range before {
		if after[path] != downloaded {
			t.Errorf("time_downloaded for %s changed from %d to %d", path, downloaded, after[path])
		}
	}
}

func TestCalibreImportRefreshUpdatesChangedMetadata(t *testing.T) {
	libraryDir := createImportLibrary(t, []string{"epub"}, []string{"EPUB"})
	dbPath := filepath.Join(t.TempDir(), "books.db")

	if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}); err != nil {
		t.Fatal(err)
	}

	metadataDB, err := sql.Open("sqlite3", filepath.Join(libraryDir, "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadataDB.Exec(`
		UPDATE books SET title = 'Changed Title' WHERE id = 1;
		UPDATE authors SET name = 'Changed Author' WHERE id = 1;
		UPDATE tags SET name = 'Changed Tag' WHERE id = 1;
		UPDATE comments SET text = '<p>Changed description</p>' WHERE book = 1;
		UPDATE languages SET lang_code = 'fra' WHERE id = 1;
		UPDATE ratings SET rating = 6 WHERE id = 1;
	`); err != nil {
		metadataDB.Close()
		t.Fatal(err)
	}
	metadataDB.Close()

	if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}); err != nil {
		t.Fatal(err)
	}

	var title, artist, categories, description, language string
	var score float64
	if err := openMediaDB(t, dbPath).QueryRow(`
		SELECT title, artist, categories, description, language, score
		FROM media`).Scan(&title, &artist, &categories, &description, &language, &score); err != nil {
		t.Fatal(err)
	}
	if title != "Changed Title" {
		t.Errorf("title = %q", title)
	}
	if artist != "Changed Author" {
		t.Errorf("artist = %q", artist)
	}
	if categories != ";Adventure;Changed Tag;" {
		t.Errorf("categories = %q", categories)
	}
	if description != "Changed description\n\nSeries: The Series #2\n\nPublisher: Example Press" {
		t.Errorf("description = %q", description)
	}
	if language != "fra" || score != 3 {
		t.Errorf("language=%q score=%v, want fra/3", language, score)
	}
}

func TestCalibreImportRefreshAddsFormat(t *testing.T) {
	libraryDir := createImportLibrary(t, []string{"epub"}, []string{"EPUB"})
	dbPath := filepath.Join(t.TempDir(), "books.db")

	if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}); err != nil {
		t.Fatal(err)
	}

	pdfPath := filepath.Join(libraryDir, "Alice", "Test Book (1)", "Test Book - Alice.pdf")
	if err := os.WriteFile(pdfPath, []byte("dummy pdf"), 0o644); err != nil {
		t.Fatal(err)
	}
	metadataDB, err := sql.Open("sqlite3", filepath.Join(libraryDir, "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadataDB.Exec(`
		INSERT INTO data (id, book, format, uncompressed_size, name)
		VALUES (2, 1, 'PDF', 9, 'Test Book - Alice')
	`); err != nil {
		metadataDB.Close()
		t.Fatal(err)
	}
	metadataDB.Close()

	if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}); err != nil {
		t.Fatal(err)
	}

	var active int
	if err := openMediaDB(t, dbPath).
		QueryRow(`SELECT COUNT(*) FROM media WHERE time_deleted = 0`).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 2 {
		t.Errorf("active media after adding format = %d, want 2", active)
	}
}

func TestCalibreImportRefreshRemovesFormat(t *testing.T) {
	libraryDir := createImportLibrary(t, []string{"epub", "pdf"}, []string{"EPUB", "PDF"})
	dbPath := filepath.Join(t.TempDir(), "books.db")

	if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}); err != nil {
		t.Fatal(err)
	}

	pdfPath := filepath.Join(libraryDir, "Alice", "Test Book (1)", "Test Book - Alice.pdf")
	if err := os.Remove(pdfPath); err != nil {
		t.Fatal(err)
	}
	metadataDB, err := sql.Open("sqlite3", filepath.Join(libraryDir, "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadataDB.Exec(`DELETE FROM data WHERE format = 'PDF'`); err != nil {
		metadataDB.Close()
		t.Fatal(err)
	}
	metadataDB.Close()

	if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}); err != nil {
		t.Fatal(err)
	}

	var deleted int64
	if err := openMediaDB(t, dbPath).
		QueryRow(`SELECT time_deleted FROM media WHERE path = ?`, pdfPath).Scan(&deleted); err != nil {
		t.Fatal(err)
	}
	if deleted == 0 {
		t.Error("removed format should be marked deleted")
	}

	var active int
	if err := openMediaDB(t, dbPath).
		QueryRow(`SELECT COUNT(*) FROM media WHERE time_deleted = 0`).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 1 {
		t.Errorf("active media after removing format = %d, want 1", active)
	}
}

func TestCalibreImportRefreshMarksMissingFilesDeleted(t *testing.T) {
	libraryDir := createImportLibrary(t, []string{"epub"}, []string{"EPUB"})
	dbPath := filepath.Join(t.TempDir(), "books.db")
	cmd := &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}

	if err := runImport(t, cmd); err != nil {
		t.Fatal(err)
	}

	epubPath := filepath.Join(libraryDir, "Alice", "Test Book (1)", "Test Book - Alice.epub")
	if err := os.Remove(epubPath); err != nil {
		t.Fatal(err)
	}
	if err := runImport(t, cmd); err != nil {
		t.Fatal(err)
	}

	sqlDB := openMediaDB(t, dbPath)
	var deleted int64
	if err := sqlDB.QueryRow(`SELECT time_deleted FROM media WHERE path = ?`, epubPath).Scan(&deleted); err != nil {
		t.Fatal(err)
	}
	if deleted == 0 {
		t.Error("missing file should be marked deleted")
	}

	if err := os.WriteFile(epubPath, []byte("dummy epub"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runImport(t, cmd); err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.QueryRow(`SELECT time_deleted FROM media WHERE path = ?`, epubPath).Scan(&deleted); err != nil {
		t.Fatal(err)
	}
	if deleted != 0 {
		t.Errorf("restored file should be undeleted, time_deleted = %d", deleted)
	}
}

func TestCalibreImportRefreshScopesToSourceLibrary(t *testing.T) {
	firstLibrary := createImportLibrary(t, []string{"epub", "pdf"}, []string{"EPUB", "PDF"})
	secondLibrary := filepath.Join(firstLibrary, "OtherLibrary")
	createImportLibraryAt(t, secondLibrary, []string{"epub", "pdf"}, []string{"EPUB", "PDF"})
	dbPath := filepath.Join(t.TempDir(), "books.db")

	if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: firstLibrary}); err != nil {
		t.Fatal(err)
	}
	if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: secondLibrary}); err != nil {
		t.Fatal(err)
	}

	firstPDF := filepath.Join(firstLibrary, "Alice", "Test Book (1)", "Test Book - Alice.pdf")
	secondPDF := filepath.Join(secondLibrary, "Alice", "Test Book (1)", "Test Book - Alice.pdf")
	if err := os.Remove(firstPDF); err != nil {
		t.Fatal(err)
	}
	metadataDB, err := sql.Open("sqlite3", filepath.Join(firstLibrary, "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadataDB.Exec(`DELETE FROM data WHERE format = 'PDF'`); err != nil {
		metadataDB.Close()
		t.Fatal(err)
	}
	metadataDB.Close()

	if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: firstLibrary}); err != nil {
		t.Fatal(err)
	}

	sqlDB := openMediaDB(t, dbPath)
	var deleted int64
	if err := sqlDB.QueryRow(`SELECT time_deleted FROM media WHERE path = ?`, firstPDF).Scan(&deleted); err != nil {
		t.Fatal(err)
	}
	if deleted == 0 {
		t.Error("removed format in the refreshed library should be marked deleted")
	}
	if err := sqlDB.QueryRow(`SELECT time_deleted FROM media WHERE path = ?`, secondPDF).Scan(&deleted); err != nil {
		t.Fatal(err)
	}
	if deleted != 0 {
		t.Error("media from the other Calibre library must not be disturbed")
	}

	var firstActive, secondActive int
	if err := sqlDB.QueryRow(
		`SELECT COUNT(*) FROM media WHERE source_library = ? AND time_deleted = 0`, firstLibrary,
	).Scan(&firstActive); err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.QueryRow(
		`SELECT COUNT(*) FROM media WHERE source_library = ? AND time_deleted = 0`, secondLibrary,
	).Scan(&secondActive); err != nil {
		t.Fatal(err)
	}
	if firstActive != 1 || secondActive != 2 {
		t.Errorf("active media by library = %d/%d, want 1/2", firstActive, secondActive)
	}
}

func TestCalibreImportRefreshMultipleDatabases(t *testing.T) {
	libraryDir := createImportLibrary(t, []string{"epub"}, []string{"EPUB"})
	firstDB := filepath.Join(t.TempDir(), "first.db")
	secondDB := filepath.Join(t.TempDir(), "second.db")

	for _, dbPath := range []string{firstDB, secondDB} {
		if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}); err != nil {
			t.Fatal(err)
		}
	}

	epubPath := filepath.Join(libraryDir, "Alice", "Test Book (1)", "Test Book - Alice.epub")
	if err := os.Remove(epubPath); err != nil {
		t.Fatal(err)
	}
	if err := runImport(t, &commands.CalibreImportCmd{Database: firstDB, Library: libraryDir}); err != nil {
		t.Fatal(err)
	}

	var firstDeleted, secondDeleted int64
	if err := openMediaDB(t, firstDB).
		QueryRow(`SELECT time_deleted FROM media WHERE path = ?`, epubPath).Scan(&firstDeleted); err != nil {
		t.Fatal(err)
	}
	if err := openMediaDB(t, secondDB).
		QueryRow(`SELECT time_deleted FROM media WHERE path = ?`, epubPath).Scan(&secondDeleted); err != nil {
		t.Fatal(err)
	}
	if firstDeleted == 0 {
		t.Error("missing file should be deleted in the refreshed database")
	}
	if secondDeleted != 0 {
		t.Error("refreshing one database must not modify another configured database")
	}
}

func TestCalibreImportCachesMetadataDetails(t *testing.T) {
	libraryDir := createImportLibrary(t, []string{"epub", "pdf"}, []string{"EPUB", "PDF"})
	dbPath := filepath.Join(t.TempDir(), "books.db")

	if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}); err != nil {
		t.Fatal(err)
	}

	sqlDB := openMediaDB(t, dbPath)
	var count int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM calibre_metadata WHERE source_library = ?`, libraryDir).
		Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("calibre_metadata rows = %d, want 2", count)
	}

	epubPath := filepath.Join(libraryDir, "Alice", "Test Book (1)", "Test Book - Alice.epub")
	var (
		bookID int64
		raw    string
	)
	if err := sqlDB.QueryRow(
		`SELECT calibre_book_id, details FROM calibre_metadata WHERE media_path = ?`,
		epubPath,
	).Scan(&bookID, &raw); err != nil {
		t.Fatal(err)
	}
	if bookID != 1 {
		t.Errorf("calibre_book_id = %d, want 1", bookID)
	}

	var details models.MetadataDetails
	if err := json.Unmarshal([]byte(raw), &details); err != nil {
		t.Fatal(err)
	}
	assertCatalogMetadataDetails(t, details, epubPath, libraryDir)
}

func assertCatalogMetadataDetails(
	t *testing.T,
	details models.MetadataDetails,
	epubPath string,
	libraryDir string,
) {
	t.Helper()
	if !details.ReadOnly {
		t.Error("metadata details must be read-only")
	}
	if details.Title != "Test Book" || details.Format != "EPUB" || details.Path != epubPath {
		t.Errorf("title=%q format=%q path=%q", details.Title, details.Format, details.Path)
	}
	if !slices.Equal(details.Authors, []string{"Alice"}) {
		t.Errorf("authors = %#v", details.Authors)
	}
	if details.Series != "The Series" || details.SeriesIndex == nil || *details.SeriesIndex != 2 {
		t.Errorf("series=%q index=%v", details.Series, details.SeriesIndex)
	}
	if details.Publisher != "Example Press" || details.Language != "eng" {
		t.Errorf("publisher=%q language=%q", details.Publisher, details.Language)
	}
	if !slices.Equal(details.Tags, []string{"Adventure", "Fantasy"}) {
		t.Errorf("tags = %#v", details.Tags)
	}
	if details.Rating == nil || *details.Rating != 8 {
		t.Errorf("rating = %v, want 8", details.Rating)
	}
	if details.Description != "Hello world" {
		t.Errorf("description = %q", details.Description)
	}
	assertCatalogExtendedDetails(t, details, libraryDir)
}

func assertCatalogExtendedDetails(t *testing.T, details models.MetadataDetails, libraryDir string) {
	t.Helper()
	if details.Identifiers["isbn"] != "9780000000001" || details.Identifiers["doi"] != "10.1000/test" {
		t.Errorf("identifiers = %#v", details.Identifiers)
	}
	if details.Publication == nil ||
		details.Publication.PubDate != "2020-01-02T03:04:05+00:00" ||
		details.Publication.Added != "2021-02-03 04:05:06+00:00" ||
		details.Publication.UUID != "test-uuid" {

		t.Errorf("publication = %#v", details.Publication)
	}
	if details.SourceLibrary != libraryDir {
		t.Errorf("source_library = %q, want %q", details.SourceLibrary, libraryDir)
	}
	if len(details.Formats) != 2 || details.Formats[0].Format != "EPUB" || details.Formats[1].Format != "PDF" {
		t.Fatalf("formats = %#v", details.Formats)
	}
	if details.Formats[0].Size == nil || *details.Formats[0].Size != 100 {
		t.Errorf("EPUB size = %v", details.Formats[0].Size)
	}
	if details.Formats[1].Size == nil || *details.Formats[1].Size != 101 {
		t.Errorf("PDF size = %v", details.Formats[1].Size)
	}
}

func createMinimalImportLibrary(t *testing.T) string {
	t.Helper()
	libraryDir := t.TempDir()
	bookDir := filepath.Join(libraryDir, "Only", "Bare (1)")
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bookDir, "Bare - Only.epub"), []byte("dummy"), 0o644); err != nil {
		t.Fatal(err)
	}

	sqlDB, err := sql.Open("sqlite3", filepath.Join(libraryDir, "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if _, err = sqlDB.Exec(`
		CREATE TABLE books (id INTEGER PRIMARY KEY, title TEXT, path TEXT, series_index REAL);
		CREATE TABLE authors (id INTEGER PRIMARY KEY, name TEXT);
		CREATE TABLE books_authors_link (id INTEGER PRIMARY KEY, book INTEGER, author INTEGER);
		CREATE TABLE series (id INTEGER PRIMARY KEY, name TEXT);
		CREATE TABLE books_series_link (id INTEGER PRIMARY KEY, book INTEGER, series INTEGER);
		CREATE TABLE tags (id INTEGER PRIMARY KEY, name TEXT);
		CREATE TABLE books_tags_link (id INTEGER PRIMARY KEY, book INTEGER, tag INTEGER);
		CREATE TABLE comments (id INTEGER PRIMARY KEY, book INTEGER, text TEXT);
		CREATE TABLE data (id INTEGER PRIMARY KEY, book INTEGER, format TEXT, uncompressed_size INTEGER, name TEXT);
		CREATE TABLE languages (id INTEGER PRIMARY KEY, lang_code TEXT);
		CREATE TABLE books_languages_link (id INTEGER PRIMARY KEY, book INTEGER, lang_code INTEGER, item_order INTEGER);
		CREATE TABLE publishers (id INTEGER PRIMARY KEY, name TEXT);
		CREATE TABLE books_publishers_link (id INTEGER PRIMARY KEY, book INTEGER, publisher INTEGER);
		CREATE TABLE ratings (id INTEGER PRIMARY KEY, rating INTEGER);
		CREATE TABLE books_ratings_link (id INTEGER PRIMARY KEY, book INTEGER, rating INTEGER);
		INSERT INTO books (id, title, path) VALUES (1, 'Bare', 'Only/Bare (1)');
		INSERT INTO data (id, book, format, uncompressed_size, name) VALUES (1, 1, 'EPUB', 5, 'Bare - Only');
	`); err != nil {
		t.Fatal(err)
	}
	return libraryDir
}

func TestCalibreImportMissingMetadataValues(t *testing.T) {
	libraryDir := createMinimalImportLibrary(t)
	dbPath := filepath.Join(t.TempDir(), "books.db")

	if err := runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}); err != nil {
		t.Fatal(err)
	}

	var raw string
	if err := openMediaDB(t, dbPath).
		QueryRow(`SELECT details FROM calibre_metadata LIMIT 1`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var details models.MetadataDetails
	if err := json.Unmarshal([]byte(raw), &details); err != nil {
		t.Fatal(err)
	}
	if details.Title != "Bare" || details.Format != "EPUB" || !details.ReadOnly {
		t.Errorf("details = %#v", details)
	}
	if len(details.Authors) != 0 || details.Series != "" || details.SeriesIndex != nil ||
		details.Publisher != "" || len(details.Tags) != 0 || details.Language != "" ||
		details.Rating != nil || details.Description != "" || len(details.Identifiers) != 0 ||
		details.Publication != nil {

		t.Errorf("expected missing values to stay empty, got %#v", details)
	}
	if len(details.Formats) != 1 || details.Formats[0].Format != "EPUB" {
		t.Errorf("formats = %#v", details.Formats)
	}
}

func TestCalibreImportDoesNotWriteToSourceLibrary(t *testing.T) {
	libraryDir := createImportLibrary(t, []string{"epub"}, []string{"EPUB"})
	dbPath := filepath.Join(t.TempDir(), "books.db")
	catalogPath := filepath.Join(libraryDir, "metadata.db")

	before, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	infoBefore, err := os.Stat(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	entriesBefore, err := os.ReadDir(libraryDir)
	if err != nil {
		t.Fatal(err)
	}
	namesBefore := make([]string, 0, len(entriesBefore))
	for _, entry := range entriesBefore {
		namesBefore = append(namesBefore, entry.Name())
	}
	if runtime.GOOS != "windows" {
		if err = os.Chmod(catalogPath, 0o444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(catalogPath, 0o644) })
	}

	if err = runImport(t, &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}); err != nil {
		t.Fatal(err)
	}

	after, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	infoAfter, err := os.Stat(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("Calibre import must not modify the source metadata.db")
	}
	if !infoBefore.ModTime().Equal(infoAfter.ModTime()) {
		t.Errorf("metadata.db modification time changed from %v to %v", infoBefore.ModTime(), infoAfter.ModTime())
	}
	entriesAfter, err := os.ReadDir(libraryDir)
	if err != nil {
		t.Fatal(err)
	}
	namesAfter := make([]string, 0, len(entriesAfter))
	for _, entry := range entriesAfter {
		namesAfter = append(namesAfter, entry.Name())
	}
	if !slices.Equal(namesBefore, namesAfter) {
		t.Errorf("source library entries changed from %v to %v", namesBefore, namesAfter)
	}
}

func TestCalibreImportRefreshUpdatesMetadataDetails(t *testing.T) {
	libraryDir := createImportLibrary(t, []string{"epub", "pdf"}, []string{"EPUB", "PDF"})
	dbPath := filepath.Join(t.TempDir(), "books.db")
	cmd := &commands.CalibreImportCmd{Database: dbPath, Library: libraryDir}
	if err := runImport(t, cmd); err != nil {
		t.Fatal(err)
	}

	metadataDB, err := sql.Open("sqlite3", filepath.Join(libraryDir, "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = metadataDB.Exec(`
		UPDATE identifiers SET val = '10.1000/updated' WHERE type = 'doi';
		UPDATE books SET pubdate = '2024-06-07T08:09:10+00:00', uuid = 'updated-uuid' WHERE id = 1;
		UPDATE comments SET text = '<p>Updated description</p>' WHERE book = 1;
	`); err != nil {
		metadataDB.Close()
		t.Fatal(err)
	}
	metadataDB.Close()

	if err = runImport(t, cmd); err != nil {
		t.Fatal(err)
	}
	epubPath := filepath.Join(libraryDir, "Alice", "Test Book (1)", "Test Book - Alice.epub")
	var raw string
	sqlDB := openMediaDB(t, dbPath)
	if err = sqlDB.QueryRow(
		`SELECT details FROM calibre_metadata WHERE media_path = ?`,
		epubPath,
	).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var details models.MetadataDetails
	if err = json.Unmarshal([]byte(raw), &details); err != nil {
		t.Fatal(err)
	}
	if details.Identifiers["doi"] != "10.1000/updated" || details.Description != "Updated description" ||
		details.Publication == nil || details.Publication.UUID != "updated-uuid" ||
		details.Publication.PubDate != "2024-06-07T08:09:10+00:00" {

		t.Errorf("metadata details were not refreshed: %#v", details)
	}

	pdfPath := filepath.Join(libraryDir, "Alice", "Test Book (1)", "Test Book - Alice.pdf")
	if err = os.Remove(pdfPath); err != nil {
		t.Fatal(err)
	}
	metadataDB, err = sql.Open("sqlite3", filepath.Join(libraryDir, "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = metadataDB.Exec(`DELETE FROM data WHERE format = 'PDF'`); err != nil {
		metadataDB.Close()
		t.Fatal(err)
	}
	metadataDB.Close()
	if err = runImport(t, cmd); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM calibre_metadata WHERE source_library = ?`, libraryDir).
		Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("calibre_metadata rows after removing a format = %d, want 1", count)
	}
	if err := sqlDB.QueryRow(`SELECT COUNT(*) FROM calibre_metadata WHERE media_path = ?`, pdfPath).
		Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Error("removed format should not remain in metadata cache")
	}
}

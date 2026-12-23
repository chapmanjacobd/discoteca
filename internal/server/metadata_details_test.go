package server_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"

	"github.com/chapmanjacobd/discoteca/internal/db"
	"github.com/chapmanjacobd/discoteca/internal/models"
	"github.com/chapmanjacobd/discoteca/internal/server"
)

func setupMetadataDetailsDB(t *testing.T) (string, *sql.DB) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "details.db")
	sqlDB, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err = db.InitDB(context.Background(), sqlDB); err != nil {
		t.Fatal(err)
	}
	return dbPath, sqlDB
}

func seedMedia(t *testing.T, sqlDB *sql.DB, path, title string) {
	t.Helper()
	if _, err := sqlDB.Exec(`
		INSERT INTO media (path, title, description, language, artist, categories, score, media_type, size)
		VALUES (?, ?, 'Fallback description', 'eng', 'Artist One & Artist Two', ';Adventure;Fantasy;', 4, 'text', 2048)
	`, path, title); err != nil {
		t.Fatal(err)
	}
}

func getMetadataDetails(
	t *testing.T,
	srv *server.Server,
	dbPath, path string,
) *httptest.ResponseRecorder {
	t.Helper()
	values := url.Values{}
	if dbPath != "" {
		values.Set("db", dbPath)
	}
	if path != "" {
		values.Set("path", path)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/metadata/details?"+values.Encode(), nil)
	w := httptest.NewRecorder()
	srv.Mux().ServeHTTP(w, req)
	return w
}

func cacheMetadataDetails(
	t *testing.T,
	sqlDB *sql.DB,
	libraryDir string,
	params db.UpsertCalibreMetadataParams,
) {
	t.Helper()
	if err := db.New(sqlDB).ReplaceCalibreMetadata(
		context.Background(),
		libraryDir,
		[]db.UpsertCalibreMetadataParams{params},
	); err != nil {
		t.Fatal(err)
	}
}

func TestMetadataDetailsReturnsCachedCatalogFields(t *testing.T) {
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	mediaPath := "/library/Alice/Test Book (1)/Test Book - Alice.epub"
	libraryDir := "/library"
	seedMedia(t, sqlDB, mediaPath, "Test Book")

	seriesIndex := 2.5
	rating := 8.0
	sizeEPUB := int64(100)
	sizePDF := int64(200)
	details := models.MetadataDetails{
		Path:          mediaPath,
		ReadOnly:      true,
		Title:         "Test Book",
		Format:        "EPUB",
		Authors:       []string{"Alice", "Bob"},
		Series:        "The Series",
		SeriesIndex:   &seriesIndex,
		Publisher:     "Example Press",
		Tags:          []string{"Adventure", "Fantasy"},
		Language:      "eng",
		Rating:        &rating,
		Description:   "Hello world",
		Identifiers:   map[string]string{"isbn": "9780000000001", "doi": "10.1000/test"},
		Publication:   &models.PublicationMetadata{PubDate: "2020-01-02", Added: "2021-02-03", UUID: "test-uuid"},
		SourceLibrary: libraryDir,
		CalibreBookID: 1,
		UpdatedAt:     123,
		Formats: []models.FormatDetails{
			{Format: "EPUB", Path: mediaPath, Size: &sizeEPUB},
			{Format: "PDF", Path: "/library/Alice/Test Book (1)/Test Book - Alice.pdf", Size: &sizePDF},
		},
	}
	payload, err := json.Marshal(details)
	if err != nil {
		t.Fatal(err)
	}
	cacheMetadataDetails(t, sqlDB, libraryDir, db.UpsertCalibreMetadataParams{
		MediaPath:     mediaPath,
		SourceLibrary: libraryDir,
		CalibreBookID: 1,
		Details:       string(payload),
		UpdatedAt:     123,
	})

	srv := &server.Server{Databases: []string{dbPath}}
	defer srv.Close()
	w := getMetadataDetails(t, srv, dbPath, mediaPath)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}

	var got models.MetadataDetails
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	assertCatalogFieldsResponse(t, got, dbPath, mediaPath, libraryDir)
	assertCatalogExtendedResponse(t, got)
}

func assertCatalogFieldsResponse(
	t *testing.T,
	got models.MetadataDetails,
	dbPath, mediaPath, libraryDir string,
) {
	t.Helper()
	if !got.ReadOnly || got.Path != mediaPath || got.DB != dbPath {
		t.Errorf("identity = %#v", got)
	}
	if got.Title != "Test Book" || got.Format != "EPUB" {
		t.Errorf("title/format = %q/%q", got.Title, got.Format)
	}
	if !slices.Equal(got.Authors, []string{"Alice", "Bob"}) {
		t.Errorf("authors = %#v", got.Authors)
	}
	if got.Series != "The Series" || got.SeriesIndex == nil || *got.SeriesIndex != 2.5 {
		t.Errorf("series = %q index = %v", got.Series, got.SeriesIndex)
	}
	if got.Publisher != "Example Press" || got.Language != "eng" {
		t.Errorf("publisher/language = %q/%q", got.Publisher, got.Language)
	}
	if !slices.Equal(got.Tags, []string{"Adventure", "Fantasy"}) {
		t.Errorf("tags = %#v", got.Tags)
	}
	if got.Rating == nil || *got.Rating != 8 || got.Description != "Hello world" {
		t.Errorf("rating/description = %v/%q", got.Rating, got.Description)
	}
	if got.SourceLibrary != libraryDir || got.CalibreBookID != 1 || got.UpdatedAt != 123 {
		t.Errorf("cache provenance = %#v", got)
	}
}

func assertCatalogExtendedResponse(t *testing.T, got models.MetadataDetails) {
	t.Helper()
	if got.Identifiers["isbn"] != "9780000000001" || got.Identifiers["doi"] != "10.1000/test" {
		t.Errorf("identifiers = %#v", got.Identifiers)
	}
	if got.Publication == nil || got.Publication.PubDate != "2020-01-02" ||
		got.Publication.Added != "2021-02-03" || got.Publication.UUID != "test-uuid" {

		t.Errorf("publication = %#v", got.Publication)
	}
	if len(got.Formats) != 2 || got.Formats[0].Format != "EPUB" || got.Formats[1].Format != "PDF" {
		t.Fatalf("formats = %#v", got.Formats)
	}
	if got.Formats[0].Size == nil || *got.Formats[0].Size != 100 {
		t.Errorf("EPUB size = %v", got.Formats[0].Size)
	}
	if got.Formats[1].Size == nil || *got.Formats[1].Size != 200 {
		t.Errorf("PDF size = %v", got.Formats[1].Size)
	}
}

func TestMetadataDetailsMissingValues(t *testing.T) {
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	missingPath := "/library/Bare/Bare.epub"
	seedMedia(t, sqlDB, missingPath, "Bare")

	payload, err := json.Marshal(models.MetadataDetails{
		Path:     missingPath,
		ReadOnly: true,
		Title:    "Bare",
		Format:   "EPUB",
	})
	if err != nil {
		t.Fatal(err)
	}
	cacheMetadataDetails(t, sqlDB, "/library", db.UpsertCalibreMetadataParams{
		MediaPath:     missingPath,
		SourceLibrary: "/library",
		CalibreBookID: 2,
		Details:       string(payload),
	})

	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()
	w := getMetadataDetails(t, srv, dbPath, missingPath)
	if w.Code != http.StatusOK {
		t.Fatalf("missing values status = %d, body = %s", w.Code, w.Body.String())
	}
	var missing models.MetadataDetails
	if err := json.Unmarshal(w.Body.Bytes(), &missing); err != nil {
		t.Fatal(err)
	}
	if missing.Title != "Bare" || missing.Format != "EPUB" || !missing.ReadOnly {
		t.Errorf("missing-values details = %#v", missing)
	}
	if len(missing.Authors) != 0 || missing.Series != "" || missing.SeriesIndex != nil {
		t.Errorf("unexpected catalog fields: %#v", missing)
	}
	if missing.Publisher != "" || len(missing.Tags) != 0 || missing.Language != "" {
		t.Errorf("unexpected text fields: %#v", missing)
	}
	if missing.Rating != nil || missing.Description != "" || len(missing.Identifiers) != 0 {
		t.Errorf("unexpected rating/description/identifiers: %#v", missing)
	}
	if missing.Publication != nil || len(missing.Formats) != 0 {
		t.Errorf("unexpected publication/formats: %#v", missing)
	}
}

func TestMetadataDetailsMediaFallback(t *testing.T) {
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	fallbackPath := "/media/plain.mp3"
	seedMedia(t, sqlDB, fallbackPath, "Plain Audio")

	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()
	w := getMetadataDetails(t, srv, dbPath, fallbackPath)
	if w.Code != http.StatusOK {
		t.Fatalf("fallback status = %d, body = %s", w.Code, w.Body.String())
	}
	var fallback models.MetadataDetails
	if err := json.Unmarshal(w.Body.Bytes(), &fallback); err != nil {
		t.Fatal(err)
	}
	if fallback.Title != "Plain Audio" || fallback.Description != "Fallback description" {
		t.Errorf("fallback title/description = %q/%q", fallback.Title, fallback.Description)
	}
	if fallback.Language != "eng" || fallback.Rating == nil || *fallback.Rating != 8 {
		t.Errorf("fallback language/rating = %q/%v", fallback.Language, fallback.Rating)
	}
	if !slices.Equal(fallback.Authors, []string{"Artist One", "Artist Two"}) {
		t.Errorf("fallback authors = %#v", fallback.Authors)
	}
	if !slices.Equal(fallback.Tags, []string{"Adventure", "Fantasy"}) {
		t.Errorf("fallback tags = %#v", fallback.Tags)
	}
	if fallback.Format != "MP3" || len(fallback.Formats) != 1 || fallback.Formats[0].Format != "MP3" {
		t.Errorf("fallback formats = %#v", fallback.Formats)
	}
}

func TestMetadataDetailsErrorsAndReadOnly(t *testing.T) {
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	mediaPath := "/library/Alice/Book.epub"
	seedMedia(t, sqlDB, mediaPath, "Book")

	srv := &server.Server{Databases: []string{dbPath}}
	defer srv.Close()

	t.Run("missing path", func(t *testing.T) {
		w := getMetadataDetails(t, srv, dbPath, "")
		if w.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", w.Code)
		}
	})

	t.Run("unknown media", func(t *testing.T) {
		w := getMetadataDetails(t, srv, dbPath, "/missing/book.epub")
		if w.Code != http.StatusNotFound {
			t.Errorf("status = %d, want 404", w.Code)
		}
	})

	t.Run("invalid database does not create file", func(t *testing.T) {
		unlisted := filepath.Join(t.TempDir(), "unlisted.db")
		w := getMetadataDetails(t, srv, unlisted, mediaPath)
		if w.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", w.Code)
		}
		if _, err := os.Stat(unlisted); !os.IsNotExist(err) {
			t.Errorf("unlisted database should not be created")
		}
	})

	t.Run("write method rejected", func(t *testing.T) {
		req := httptest.NewRequest(
			http.MethodPost,
			"/api/metadata/details?path="+url.QueryEscape(mediaPath),
			nil,
		)
		w := httptest.NewRecorder()
		srv.Mux().ServeHTTP(w, req)
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("status = %d, want 405", w.Code)
		}
	})

	t.Run("read-only server still serves details", func(t *testing.T) {
		readOnly := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
		defer readOnly.Close()
		w := getMetadataDetails(t, readOnly, dbPath, mediaPath)
		if w.Code != http.StatusOK {
			t.Errorf("status = %d, want 200", w.Code)
		}
	})
}

func TestDefaultMediaResponsesDoNotExposeDetailsFields(t *testing.T) {
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	mediaPath := "/library/Alice/Book.epub"
	seedMedia(t, sqlDB, mediaPath, "Book")
	payload, err := json.Marshal(models.MetadataDetails{
		Path:        mediaPath,
		ReadOnly:    true,
		Title:       "Book",
		Series:      "Hidden Series",
		Identifiers: map[string]string{"isbn": "123"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cacheMetadataDetails(t, sqlDB, "/library", db.UpsertCalibreMetadataParams{
		MediaPath:     mediaPath,
		SourceLibrary: "/library",
		CalibreBookID: 1,
		Details:       string(payload),
	})

	srv := &server.Server{Databases: []string{dbPath}}
	defer srv.Close()

	for _, target := range []string{
		"/api/metadata?db=" + url.QueryEscape(dbPath) + "&path=" + url.QueryEscape(mediaPath),
		"/api/query?db=" + url.QueryEscape(dbPath),
	} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		w := httptest.NewRecorder()
		srv.Mux().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s status = %d, body = %s", target, w.Code, w.Body.String())
		}
		for _, field := range []string{`"identifiers"`, `"series"`, `"formats"`, `"publication"`} {
			if strings.Contains(w.Body.String(), field) {
				t.Errorf("%s exposed on-demand details field %s: %s", target, field, w.Body.String())
			}
		}
	}
}

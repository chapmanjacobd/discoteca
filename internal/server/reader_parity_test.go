package server_test

import (
	"archive/zip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/chapmanjacobd/discoteca/internal/server"
)

func writeReaderTestCBZ(t *testing.T, path string, pages map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range pages {
		w, createErr := zw.Create(name)
		if createErr != nil {
			t.Fatal(createErr)
		}
		if _, writeErr := w.Write([]byte(content)); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestReaderMarkdownNativeRendering(t *testing.T) {
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	dir := filepath.Dir(dbPath)
	mdPath := filepath.Join(dir, "notes.markdown")
	if err := os.WriteFile(mdPath, []byte("# Heading\n\nMarkdown body"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec(
		`INSERT INTO media (path, title, media_type, time_deleted) VALUES (?, 'Notes', 'text', 0)`,
		mdPath,
	); err != nil {
		t.Fatal(err)
	}

	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()

	w := getOPDS(t, srv, "/api/epub/"+strings.TrimPrefix(mdPath, "/"))
	if w.Code != 200 {
		t.Fatalf("Markdown status = %d, body = %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("Content-Type = %q", ct)
	}
	if !strings.Contains(w.Body.String(), "Markdown body") {
		t.Errorf("Markdown content missing: %s", w.Body.String())
	}
}

func TestReaderTXTNativeRenderingAndSecurity(t *testing.T) {
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	dir := filepath.Dir(dbPath)
	txtPath := filepath.Join(dir, "note.txt")
	content := "Hello <script>alert(1)</script>\nSecond & line"
	if err := os.WriteFile(txtPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec(
		`INSERT INTO media (path, title, media_type, time_deleted) VALUES (?, 'Note', 'text', 0)`,
		txtPath,
	); err != nil {
		t.Fatal(err)
	}

	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()

	w := getOPDS(t, srv, "/api/epub/"+strings.TrimPrefix(txtPath, "/"))
	if w.Code != 200 {
		t.Fatalf("TXT status = %d, body = %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("Content-Type = %q", ct)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'none'") {
		t.Errorf("CSP = %q", csp)
	}
	body := w.Body.String()
	if strings.Contains(body, "<script>") || !strings.Contains(body, "&lt;script&gt;") {
		t.Errorf("text was not safely escaped: %s", body)
	}
	if !strings.Contains(body, "Second &amp; line") || !strings.Contains(body, "<br>") {
		t.Errorf("line breaks or escaping missing: %s", body)
	}
}

func TestReaderCBZNativePagesAndAssets(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG cache behavior is Linux-specific")
	}
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))

	dbPath, sqlDB := setupMetadataDetailsDB(t)
	dir := filepath.Dir(dbPath)
	comicPath := filepath.Join(dir, "comic.cbz")
	writeReaderTestCBZ(t, comicPath, map[string]string{
		"page10.png": "page-ten",
		"page2.jpg":  "page-two",
	})
	if _, err := sqlDB.Exec(
		`INSERT INTO media (path, title, media_type, time_deleted) VALUES (?, 'Comic', 'text', 0)`,
		comicPath,
	); err != nil {
		t.Fatal(err)
	}

	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()

	base := "/api/epub/" + strings.TrimPrefix(comicPath, "/")
	w := getOPDS(t, srv, base)
	if w.Code != 200 {
		t.Fatalf("CBZ status = %d, body = %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, "page-0001.html") || !strings.Contains(body, "page-0002.html") {
		t.Errorf("comic TOC missing pages: %s", body)
	}
	if !strings.Contains(body, `sandbox="allow-same-origin"`) {
		t.Error("comic wrapper should sandbox content")
	}

	page := getOPDS(t, srv, base+"/page-0001.html")
	if page.Code != 200 || !strings.Contains(page.Body.String(), `src="page-0001.jpg"`) {
		t.Errorf("first comic page = %d %s", page.Code, page.Body.String())
	}
	pageTwo := getOPDS(t, srv, base+"/page-0002.html")
	if pageTwo.Code != 200 || !strings.Contains(pageTwo.Body.String(), `src="page-0002.png"`) {
		t.Errorf("second comic page = %d %s", pageTwo.Code, pageTwo.Body.String())
	}
	image := getOPDS(t, srv, base+"/page-0001.jpg")
	if image.Code != 200 || image.Body.String() != "page-two" {
		t.Errorf("comic image = %d %q", image.Code, image.Body.String())
	}
	traversal := getOPDS(t, srv, base+"/../../secret")
	if traversal.Code == 200 {
		t.Error("comic asset traversal must be rejected")
	}
}

func TestReaderSingleHTMLServesAssets(t *testing.T) {
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	dir := filepath.Dir(dbPath)
	htmlPath := filepath.Join(dir, "chapter.html")
	cssPath := filepath.Join(dir, "style.css")
	if err := os.WriteFile(htmlPath, []byte("<html><body>Chapter</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cssPath, []byte("body { color: red; }"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec(
		`INSERT INTO media (path, title, media_type, time_deleted) VALUES (?, 'Chapter', 'text', 0)`,
		htmlPath,
	); err != nil {
		t.Fatal(err)
	}

	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()

	base := "/api/epub/" + strings.TrimPrefix(htmlPath, "/")
	w := getOPDS(t, srv, base)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Chapter") {
		t.Fatalf("HTML status = %d %s", w.Code, w.Body.String())
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'none'") {
		t.Errorf("HTML CSP = %q", csp)
	}
	asset := getOPDS(t, srv, base+"/style.css")
	if asset.Code != 200 || !strings.Contains(asset.Body.String(), "color: red") {
		t.Errorf("HTML asset = %d %q", asset.Code, asset.Body.String())
	}
}

func TestReaderMalformedAndUnsupportedDocuments(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake converter uses a POSIX shell")
	}
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	dir := filepath.Dir(dbPath)
	badEPUB := filepath.Join(dir, "bad.epub")
	unsupported := filepath.Join(dir, "archive.zip")
	if err := os.WriteFile(badEPUB, []byte("not an epub"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unsupported, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec(
		`INSERT INTO media (path, title, media_type, time_deleted) VALUES
			(?, 'Bad', 'text', 0), (?, 'Unsupported', 'text', 0)`,
		badEPUB, unsupported,
	); err != nil {
		t.Fatal(err)
	}

	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(binDir, "ebook-convert"),
		[]byte("#!/bin/sh\necho 'conversion failed' >&2\nexit 1\n"),
		0o755,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))

	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()

	bad := getOPDS(t, srv, "/api/epub/"+strings.TrimPrefix(badEPUB, "/"))
	if bad.Code != 422 {
		t.Errorf("malformed EPUB status = %d, want 422: %s", bad.Code, bad.Body.String())
	}
	if strings.Contains(bad.Body.String(), "not an epub") {
		t.Errorf("error should not echo file content: %s", bad.Body.String())
	}
	unsup := getOPDS(t, srv, "/api/epub/"+strings.TrimPrefix(unsupported, "/"))
	if unsup.Code != 415 {
		t.Errorf("unsupported status = %d, want 415: %s", unsup.Code, unsup.Body.String())
	}
}

func TestReaderMissingConverterIsExplicit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("PATH handling differs on Windows")
	}
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	dir := filepath.Dir(dbPath)
	epubPath := filepath.Join(dir, "book.epub")
	if err := os.WriteFile(epubPath, []byte("dummy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec(
		`INSERT INTO media (path, title, media_type, time_deleted) VALUES (?, 'Book', 'text', 0)`,
		epubPath,
	); err != nil {
		t.Fatal(err)
	}

	emptyBin := t.TempDir()
	t.Setenv("PATH", emptyBin)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))

	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()

	w := getOPDS(t, srv, "/api/epub/"+strings.TrimPrefix(epubPath, "/"))
	if w.Code != 501 {
		t.Fatalf("missing converter status = %d, want 501: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "calibre") {
		t.Errorf("missing converter message = %q", w.Body.String())
	}
}

func TestReaderMissingComicExtractorIsExplicit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("PATH handling differs on Windows")
	}
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	dir := filepath.Dir(dbPath)
	comicPath := filepath.Join(dir, "book.cbr")
	if err := os.WriteFile(comicPath, []byte("dummy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec(
		`INSERT INTO media (path, title, media_type, time_deleted) VALUES (?, 'Comic', 'text', 0)`,
		comicPath,
	); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))

	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()

	w := getOPDS(t, srv, "/api/epub/"+strings.TrimPrefix(comicPath, "/"))
	if w.Code != 501 {
		t.Fatalf("missing comic extractor status = %d, want 501: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "unrar") {
		t.Errorf("missing comic extractor message = %q", w.Body.String())
	}
}

package reading_test

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/chapmanjacobd/discoteca/internal/reading"
)

func writeTestCBZ(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range files {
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

func TestConvertComicToOEBExtractsPagesInNaturalOrder(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG cache behavior is Linux-specific")
	}
	cacheHome := filepath.Join(t.TempDir(), "cache")
	t.Setenv("XDG_CACHE_HOME", cacheHome)
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))

	comicPath := filepath.Join(t.TempDir(), "My Comic.cbz")
	writeTestCBZ(t, comicPath, map[string]string{
		"page10.png": "ten",
		"page2.jpg":  "two",
		"notes.txt":  "ignore",
	})

	dir, err := reading.ConvertComicToOEB(context.Background(), comicPath)
	if err != nil {
		t.Fatalf("ConvertComicToOEB failed: %v", err)
	}
	if want := filepath.Join(cacheHome, "disco", "comic_My_Comic"); dir != want {
		t.Errorf("output dir = %q, want %q", dir, want)
	}

	firstHTML, err := os.ReadFile(filepath.Join(dir, "page-0001.html"))
	if err != nil {
		t.Fatalf("first page HTML missing: %v", err)
	}
	if !strings.Contains(string(firstHTML), `src="page-0001.jpg"`) {
		t.Errorf("first page should be page2.jpg before page10.png: %s", firstHTML)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "page-0001.jpg")); statErr != nil {
		t.Errorf("first page image missing: %v", statErr)
	}
	secondHTML, err := os.ReadFile(filepath.Join(dir, "page-0002.html"))
	if err != nil {
		t.Fatalf("second page HTML missing: %v", err)
	}
	if !strings.Contains(string(secondHTML), `src="page-0002.png"`) {
		t.Errorf("second page should be page10.png: %s", secondHTML)
	}
	if _, err := os.Stat(filepath.Join(dir, "page-0003.html")); !os.IsNotExist(err) {
		t.Errorf("non-image archive entry should not create a page")
	}
}

func TestConvertComicToOEBRejectsMalformedAndUnsupported(t *testing.T) {
	badPath := filepath.Join(t.TempDir(), "broken.cbz")
	if err := os.WriteFile(badPath, []byte("not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := reading.ConvertComicToOEB(context.Background(), badPath); err == nil {
		t.Error("expected malformed CBZ to fail")
	}

	emptyPath := filepath.Join(t.TempDir(), "empty.cbz")
	writeTestCBZ(t, emptyPath, map[string]string{"readme.txt": "no images"})
	if _, err := reading.ConvertComicToOEB(context.Background(), emptyPath); err == nil {
		t.Error("expected comic without images to fail")
	}

	if _, err := reading.ConvertComicToOEB(context.Background(), filepath.Join(t.TempDir(), "book.txt")); err == nil {
		t.Error("expected unsupported format to fail")
	}
}

func TestConvertComicToOEBReportsMissingCBRExtractor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("PATH handling differs on Windows")
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))

	comicPath := filepath.Join(t.TempDir(), "broken.cbr")
	if err := os.WriteFile(comicPath, []byte("not a rar"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := reading.ConvertComicToOEB(context.Background(), comicPath)
	if !errors.Is(err, reading.ErrComicExtractorNotFound) {
		t.Fatalf("error = %v, want ErrComicExtractorNotFound", err)
	}
}

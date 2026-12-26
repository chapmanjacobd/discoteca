package server

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNormalizeRequestPathRejectsTraversalAndUnsafeInput(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"simple relative path", "books/My Book.epub", "books/My Book.epub"},
		{"direct traversal", "../../etc/passwd", ""},
		{"single percent-encoded traversal", "%2e%2e/%2e%2e/etc/passwd", ""},
		{"multi-pass percent-encoded traversal", "%252e%252e/%252e%252e/etc/passwd", ""},
		{"encoded slash traversal", "..%252f..%252fetc/passwd", ""},
		{"NFKC fullwidth dots", "．．/．．/etc/passwd", ""},
		{"NFKC fullwidth slashes", "..／..／etc/passwd", ""},
		{"NUL control character", "books/bad\x00.epub", ""},
		{"newline control character", "books/bad\n.epub", ""},
		{"bidi override character", "books/bad\u202e.epub", ""},
		{"mixed Windows separators", "..\\..\\etc\\passwd", ""},
		{"double slash", "books//chapter.html", ""},
		{"malformed encoding", "books/%zz.epub", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeRequestPath(tc.input)
			if tc.want == "" {
				if err == nil {
					t.Fatalf("normalizeRequestPath(%q) = %q, want error", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeRequestPath(%q): %v", tc.input, err)
			}
			if got != tc.want {
				t.Errorf("normalizeRequestPath(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestValidateFilesystemPathRejectsControlAndTraversal(t *testing.T) {
	tests := []struct {
		name  string
		input string
		ok    bool
	}{
		{"normal absolute path", "/media/books/book.epub", true},
		{"windows style path", `C:\Media\book.epub`, true},
		{"unix traversal", "/media/../etc/passwd", false},
		{"mixed separator traversal", `/media\..\etc/passwd`, false},
		{"NUL", "/media/a\x00.mp4", false},
		{"bidi", "/media/a\u202e.mp4", false},
		{"newline", "/media/a\n.mp4", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateFilesystemPath(tc.input)
			if tc.ok && err != nil {
				t.Fatalf("validateFilesystemPath(%q): %v", tc.input, err)
			}
			if !tc.ok && err == nil {
				t.Fatalf("validateFilesystemPath(%q) unexpectedly succeeded", tc.input)
			}
		})
	}
}

func TestOpenFileCheckedDetectsTOCTOUSwap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "media.mp4")
	if err := os.WriteFile(path, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(dir, "replacement.mp4")
	if err := os.WriteFile(replacement, []byte("replacement"), 0o644); err != nil {
		t.Fatal(err)
	}
	preInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	opener := func(target string) (*os.File, error) {
		// Simulate another process replacing the validated file just before open.
		if renameErr := os.Rename(replacement, target); renameErr != nil {
			return nil, renameErr
		}
		return os.Open(target)
	}

	file, _, err := openFileChecked(path, preInfo, opener, false)
	if file != nil {
		_ = file.Close()
	}
	if !errors.Is(err, errFileChanged) {
		t.Fatalf("openFileChecked error = %v, want %v", err, errFileChanged)
	}
}

func TestValidateMediaPathRejectsSymlinkAndHardlinkEscapes(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	mediaPath := filepath.Join(root, "movie.mp4")
	if err := os.WriteFile(mediaPath, []byte("movie"), 0o644); err != nil {
		t.Fatal(err)
	}
	outsidePath := filepath.Join(outside, "secret.mp4")
	if err := os.WriteFile(outsidePath, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := &Server{MediaRoots: []string{root}}

	t.Run("file inside root is allowed", func(t *testing.T) {
		validated, err := cmd.validateMediaPath(mediaPath, false)
		if err != nil {
			t.Fatalf("validateMediaPath: %v", err)
		}
		if validated.resolved == "" {
			t.Fatal("expected resolved path")
		}
	})

	t.Run("symlink outside root is rejected", func(t *testing.T) {
		linkPath := filepath.Join(root, "link.mp4")
		if err := os.Symlink(outsidePath, linkPath); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlink unavailable: %v", err)
			}
			t.Fatal(err)
		}
		_, err := cmd.validateMediaPath(linkPath, false)
		if !errors.Is(err, errOutsideMediaRoot) {
			t.Fatalf("error = %v, want %v", err, errOutsideMediaRoot)
		}
	})

	t.Run("symlink to blocklisted path is rejected without media roots", func(t *testing.T) {
		blockedDir := filepath.Join(outside, ".ssh")
		if err := os.MkdirAll(blockedDir, 0o755); err != nil {
			t.Fatal(err)
		}
		blockedTarget := filepath.Join(blockedDir, "id_rsa")
		if err := os.WriteFile(blockedTarget, []byte("key"), 0o600); err != nil {
			t.Fatal(err)
		}
		linkPath := filepath.Join(root, "ssh-link.mp4")
		if err := os.Symlink(blockedTarget, linkPath); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlink unavailable: %v", err)
			}
			t.Fatal(err)
		}
		unrestricted := &Server{}
		_, err := unrestricted.validateMediaPath(linkPath, false)
		if !errors.Is(err, errBlocklistedPath) {
			t.Fatalf("error = %v, want %v", err, errBlocklistedPath)
		}
	})

	t.Run("hardlink outside root is rejected", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("link count inspection is not implemented on Windows")
		}
		hardlinkPath := filepath.Join(outside, "hardlink.mp4")
		if err := os.Link(mediaPath, hardlinkPath); err != nil {
			t.Skipf("hard links unavailable: %v", err)
		}
		_, err := cmd.validateMediaPath(mediaPath, false)
		if !errors.Is(err, errHardlinkEscape) {
			t.Fatalf("error = %v, want %v", err, errHardlinkEscape)
		}
	})
}

func TestResolveWithinBaseRejectsSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(base, "asset.txt")
	if err := os.Symlink(outsideFile, linkPath); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink unavailable: %v", err)
		}
		t.Fatal(err)
	}
	if _, ok := resolveWithinBase(base, linkPath); ok {
		t.Fatal("symlink escaping base directory was accepted")
	}
	if strings.Contains(outsideFile, base) {
		t.Fatal("test setup error: outside file should not be under base")
	}
}

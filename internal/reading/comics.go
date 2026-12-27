package reading

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/chapmanjacobd/discoteca/internal/config"
	"github.com/chapmanjacobd/discoteca/internal/sandbox"
	"github.com/chapmanjacobd/discoteca/internal/textutil"
)

var comicImageExtensions = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true,
	".webp": true, ".bmp": true, ".tiff": true, ".tif": true,
	".avif": true,
}

// ErrComicExtractorNotFound reports that neither unrar nor unar is installed
// for reading CBR archives. Callers can distinguish this from a malformed file.
var ErrComicExtractorNotFound = errors.New("no RAR extractor found (install unrar or unar)")

type comicPageSource struct {
	name string
	open func() (io.ReadCloser, error)
}

// ConvertComicToOEB extracts comic archive pages as a browsable HTML folder.
// CBZ archives are read directly; CBR archives require unrar or unar. Each page
// becomes its own HTML file so the existing document wrapper provides page
// navigation and progress tracking without a new reader framework.
func ConvertComicToOEB(ctx context.Context, inputPath string) (string, error) {
	ext := strings.ToLower(filepath.Ext(inputPath))
	if ext != ".cbz" && ext != ".cbr" {
		return "", fmt.Errorf("unsupported comic format: %s", ext)
	}

	cacheDir := config.GetCacheDir()
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", fmt.Errorf("failed to create cache directory: %w", err)
	}
	cleanupOldCacheFiles(cacheDir, 3*24*time.Hour)

	outputDir := filepath.Join(cacheDir, "comic_"+comicCacheBaseName(inputPath))
	if info, err := os.Stat(outputDir); err == nil && info.ModTime().After(time.Now().Add(-24*time.Hour)) {
		return outputDir, nil
	}

	var (
		pages   []comicPageSource
		cleanup func()
		err     error
	)
	switch ext {
	case ".cbz":
		pages, cleanup, err = listCBZComicPages(inputPath)
	case ".cbr":
		pages, cleanup, err = listCBRComicPages(ctx, inputPath)
	}
	if cleanup != nil {
		defer cleanup()
	}
	if err != nil {
		return "", fmt.Errorf("failed to read comic archive: %w", err)
	}
	if len(pages) == 0 {
		return "", errors.New("comic archive contains no page images")
	}

	tmpDir, err := os.MkdirTemp(cacheDir, "comic_tmp_")
	if err != nil {
		return "", fmt.Errorf("failed to create comic cache directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	pageNumber := 0
	for _, page := range pages {
		srcExt := strings.ToLower(filepath.Ext(page.name))
		if !comicImageExtensions[srcExt] {
			continue
		}
		pageNumber++
		imageName := fmt.Sprintf("page-%04d%s", pageNumber, srcExt)
		htmlName := fmt.Sprintf("page-%04d.html", pageNumber)
		if err = writeComicPage(page, filepath.Join(tmpDir, imageName)); err != nil {
			return "", fmt.Errorf("failed to extract comic page %s: %w", page.name, err)
		}
		if err = writeComicPageHTML(filepath.Join(tmpDir, htmlName), imageName, pageNumber); err != nil {
			return "", fmt.Errorf("failed to write comic page %s: %w", htmlName, err)
		}
	}

	if err = os.RemoveAll(outputDir); err != nil {
		return "", fmt.Errorf("failed to remove existing comic output: %w", err)
	}
	if err = os.Rename(tmpDir, outputDir); err != nil {
		return "", fmt.Errorf("failed to publish comic output: %w", err)
	}
	return outputDir, nil
}

func comicCacheBaseName(inputPath string) string {
	baseName := strings.TrimSuffix(filepath.Base(inputPath), filepath.Ext(inputPath))
	safeBaseName := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, baseName)
	if len(safeBaseName) > 100 {
		safeBaseName = safeBaseName[:100]
	}
	return safeBaseName
}

func listCBZComicPages(inputPath string) ([]comicPageSource, func(), error) {
	reader, err := zip.OpenReader(inputPath)
	if err != nil {
		return nil, nil, err
	}
	pages := make([]comicPageSource, 0, len(reader.File))
	for _, file := range reader.File {
		if file.FileInfo().IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(file.Name))
		if !comicImageExtensions[ext] {
			continue
		}
		zipFile := file
		pages = append(pages, comicPageSource{
			name: file.Name,
			open: func() (io.ReadCloser, error) {
				return zipFile.Open()
			},
		})
	}
	sortComicPages(pages)
	cleanup := func() { _ = reader.Close() }
	return pages, cleanup, nil
}

func listCBRComicPages(ctx context.Context, inputPath string) ([]comicPageSource, func(), error) {
	tmpDir, err := os.MkdirTemp("", "disco-cbr-*")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(tmpDir) }

	unrarBin, unrarErr := exec.LookPath("unrar")
	unarBin, unarErr := exec.LookPath("unar")
	if unrarErr != nil && unarErr != nil {
		cleanup()
		return nil, nil, ErrComicExtractorNotFound
	}

	opts := sandbox.Options{ReadOnly: []string{inputPath}, ReadWrite: []string{tmpDir}}
	var cmd *exec.Cmd
	if unrarErr == nil {
		cmd = sandbox.CommandContext(
			ctx,
			opts,
			unrarBin,
			"e", "-y", "-inul", inputPath, tmpDir+string(os.PathSeparator),
		)
	} else {
		cmd = sandbox.CommandContext(ctx, opts, unarBin, "-q", "-o", tmpDir, inputPath)
	}
	if err = cmd.Run(); err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("failed to extract CBR archive: %w", err)
	}

	pages := make([]comicPageSource, 0)
	err = filepath.Walk(tmpDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if !comicImageExtensions[ext] {
			return nil
		}
		rel, relErr := filepath.Rel(tmpDir, path)
		if relErr != nil {
			return relErr
		}
		extractedPath := path
		pages = append(pages, comicPageSource{
			name: filepath.ToSlash(rel),
			open: func() (io.ReadCloser, error) {
				return os.Open(extractedPath)
			},
		})
		return nil
	})
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	sortComicPages(pages)
	return pages, cleanup, nil
}

func sortComicPages(pages []comicPageSource) {
	slices.SortStableFunc(pages, func(a, b comicPageSource) int {
		if a.name == b.name {
			return 0
		}
		if textutil.NaturalLess(a.name, b.name) {
			return -1
		}
		return 1
	})
}

func writeComicPage(page comicPageSource, dstPath string) error {
	rc, err := page.open()
	if err != nil {
		return err
	}
	defer rc.Close()

	out, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, rc); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func writeComicPageHTML(path, imageName string, pageNumber int) error {
	content := fmt.Sprintf(`<!DOCTYPE html>
<html>
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>Page %d</title>
<style>
html, body { margin: 0; padding: 0; width: 100%%; height: 100%%; background: #111; display: flex; align-items: center; justify-content: center; overflow: hidden; }
img { max-width: 100%%; max-height: 100%%; width: auto; height: auto; object-fit: contain; display: block; }
</style>
</head>
<body>
<img src="%s" alt="Page %d">
</body>
</html>
`, pageNumber, html.EscapeString(imageName), pageNumber)
	return os.WriteFile(path, []byte(content), 0o644)
}

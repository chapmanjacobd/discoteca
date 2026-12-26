package server

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/chapmanjacobd/discoteca/internal/logging"
	"github.com/chapmanjacobd/discoteca/internal/reading"
)

var supportedDocumentExtensions = map[string]bool{
	".epub": true, ".mobi": true, ".azw": true, ".azw3": true, ".fb2": true,
	".djvu": true, ".cbz": true, ".cbr": true, ".docx": true, ".odt": true,
	".rtf": true, ".txt": true, ".md": true, ".markdown": true, ".html": true,
	".htm": true, ".xhtml": true, ".pdf": true,
}

// pathWithinBase reports whether p is base itself or a descendant of base.
func pathWithinBase(base, p string) bool {
	rel, err := filepath.Rel(base, p)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

// escapeURLPath escapes a filesystem path for use in an HTML URL attribute
// while preserving path separators.
func escapeURLPath(p string) string {
	p = strings.TrimPrefix(filepath.ToSlash(p), "/")
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return "/" + strings.Join(parts, "/")
}

// setDocumentSecurityHeaders applies a restrictive policy to generated
// document HTML. Book content must not run scripts in the application origin.
func setDocumentSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set(
		"Content-Security-Policy",
		"sandbox allow-same-origin; default-src 'self' data:; script-src 'none'",
	)
}

func setWrapperSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set(
		"Content-Security-Policy",
		"default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; "+
			"img-src 'self' data:; frame-src 'self'; connect-src 'self'",
	)
}

// HandleEpubConvert serves converted EPUB/text documents as HTML format
// URL format: /api/epub/{path} serves index.html with custom TOC header
// URL format: /api/epub/{path}/{asset} serves CSS/images from the HTML directory
func (c *Server) HandleEpubConvert(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	pathParts := c.extractEpubPath(w, r)
	if pathParts == "" {
		return // error already written
	}
	logging.Log.Info("handleEpubConvert request", "pathParts", pathParts)

	docPath, assetPath := c.resolveDocAndAssetPath(pathParts)
	logging.Log.Info("Final resolved paths", "docPath", docPath, "assetPath", assetPath)

	if c.isPathBlocklisted(docPath) {
		http.Error(w, "Access denied: sensitive path", http.StatusForbidden)
		return
	}

	// Only documents listed in a configured database may be served. This is
	// what keeps /api/epub from exposing arbitrary local paths or running
	// ebook-convert on them.
	docKey := strings.TrimSuffix(docPath, "/")
	if found, _ := c.getMediaTypeFromDB(r.Context(), docKey); !found {
		logging.Log.Warn("Access denied: document not in database", "path", docKey)
		http.Error(w, "Document not found in database", http.StatusForbidden)
		return
	}
	docPath = docKey

	validated, err := c.validateMediaPath(docPath, true)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.serveMissingDocumentPath(w, r, docPath, assetPath)
			return
		}
		status := mediaPathErrorStatus(err)
		logging.Log.Warn("Access denied to document path", "path", docPath, "error", err)
		http.Error(w, "Access denied", status)
		return
	}
	fileInfo := validated.info
	if fileInfo.IsDir() {
		c.serveFolderDocument(w, r, docPath, assetPath)
		return
	}
	c.serveDocumentContent(w, r, docPath, assetPath)
}

func (c *Server) serveMissingDocumentPath(w http.ResponseWriter, r *http.Request, docPath, assetPath string) {
	folderPath := c.normalizeFolderPath(docPath)
	if folderPath == "" {
		logging.Log.Error("Document file not found on disk", "path", docPath)
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}
	if _, err := c.validateMediaPath(folderPath, true); err != nil {
		http.Error(w, "Access denied", mediaPathErrorStatus(err))
		return
	}
	c.serveFolderDocument(w, r, folderPath, assetPath)
}

func (c *Server) serveFolderDocument(w http.ResponseWriter, r *http.Request, docPath, assetPath string) {
	indexHTMLPath := filepath.Join(docPath, "index.html")
	if _, err := os.Stat(indexHTMLPath); err != nil {
		logging.Log.Error("Folder does not contain index.html", "path", docPath, "error", err)
		http.Error(w, "Folder does not contain index.html", http.StatusNotFound)
		return
	}
	logging.Log.Info("Serving HTML folder", "path", docPath)
	c.serveHTMLFolder(w, r, docPath, assetPath)
}

func (c *Server) serveDocumentContent(w http.ResponseWriter, r *http.Request, docPath, assetPath string) {
	ext := strings.ToLower(filepath.Ext(docPath))
	if !supportedDocumentExtensions[ext] {
		http.Error(w, "Unsupported document format", http.StatusUnsupportedMediaType)
		return
	}
	switch ext {
	case ".pdf":
		logging.Log.Debug("Serving PDF directly", "path", docPath)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Type", "application/pdf")
		if err := serveMediaFile(c, w, r, docPath); err != nil {
			http.Error(w, "Document not accessible", mediaPathErrorStatus(err))
		}
	case ".txt", ".md", ".markdown":
		c.servePlainTextDocument(w, r, docPath, assetPath)
	case ".html", ".htm", ".xhtml":
		c.serveLocalHTMLDocument(w, r, docPath, assetPath)
	case ".cbz", ".cbr":
		c.serveConvertedWith(w, r, documentConversion{
			docPath:   docPath,
			assetPath: assetPath,
			convert:   reading.ConvertComicToOEB,
		})
	default:
		c.serveConvertedDocument(w, r, docPath, assetPath)
	}
}

// extractEpubPath extracts and validates the path from the request URL.
// Returns empty string if path is missing (error already written to response).
func (c *Server) extractEpubPath(w http.ResponseWriter, r *http.Request) string {
	pathParts := r.PathValue("path")
	if pathParts == "" {
		pathParts = strings.TrimPrefix(r.URL.Path, "/api/epub/")
	}

	// net/http has already decoded the request path once. Normalize the
	// remaining encoding and Unicode forms before resolving the file.
	normalized, err := normalizeRequestPath(pathParts)
	if err != nil {
		logging.Log.Warn("Rejected invalid document path", "path", pathParts, "error", err)
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return ""
	}
	if normalized == "" || normalized == "/" {
		http.Error(w, "Path required", http.StatusBadRequest)
		return ""
	}

	return normalized
}

// resolveDocAndAssetPath splits the URL path into document path and optional asset path
// based on known ebook file extensions.
func (c *Server) resolveDocAndAssetPath(pathParts string) (docPath, assetPath string) {
	docPath = pathParts

	ebookExts := []string{
		".epub", ".mobi", ".azw", ".azw3", ".fb2", ".djvu",
		".cbz", ".cbr", ".docx", ".odt", ".rtf", ".txt",
		".md", ".markdown", ".html", ".htm", ".pdf", ".xhtml", ".opf", ".ncx",
		".oeb", ".oebps", ".xml",
	}

	for _, ext := range ebookExts {
		lowerParts := strings.ToLower(pathParts)
		extIdx := strings.Index(lowerParts, ext)
		if extIdx != -1 {
			endIdx := extIdx + len(ext)
			if endIdx == len(pathParts) || pathParts[endIdx] == '/' {
				docPath = pathParts[:endIdx]
				if endIdx < len(pathParts) {
					assetPath = strings.TrimPrefix(pathParts[endIdx:], "/")
				}
				break
			}
		}
	}

	if !strings.HasPrefix(docPath, "/") && !strings.HasPrefix(docPath, "C:") {
		docPath = "/" + docPath
	}

	return docPath, assetPath
}

// normalizeFolderPath removes a trailing slash from docPath if it exists and the path is a valid directory.
// Returns the folder path if valid, empty string otherwise.
func (c *Server) normalizeFolderPath(docPath string) string {
	folderPath, _ := strings.CutSuffix(docPath, "/")
	folderInfo, err := os.Stat(folderPath)
	if err != nil || !folderInfo.IsDir() {
		return ""
	}
	return folderPath
}

// serveHTMLFolder serves an HTML folder directly, with optional asset or TOC wrapper.
func (c *Server) serveHTMLFolder(w http.ResponseWriter, r *http.Request, docPath, assetPath string) {
	if assetPath != "" {
		if err := validateRelativeAssetPath(assetPath); err != nil {
			http.Error(w, "Invalid asset path", http.StatusBadRequest)
			return
		}
		assetFile := filepath.Join(docPath, filepath.FromSlash(assetPath))
		resolvedAsset, ok := resolveWithinBase(docPath, assetFile)
		if !ok {
			http.Error(w, "Invalid asset path", http.StatusBadRequest)
			return
		}
		if _, err := c.validateMediaPath(resolvedAsset, false); err != nil {
			http.Error(w, "Invalid asset path", mediaPathErrorStatus(err))
			return
		}
		serveFileWithMimeType(w, r, resolvedAsset)
		return
	}
	serveHTMLWithTOC(w, r, docPath, docPath)
}

// servePlainTextDocument serves TXT/Markdown files as escaped HTML so they are
// readable without installing calibre.
func (c *Server) servePlainTextDocument(w http.ResponseWriter, r *http.Request, docPath, assetPath string) {
	if assetPath != "" {
		http.NotFound(w, r)
		return
	}
	content, err := os.ReadFile(docPath)
	if err != nil {
		logging.Log.Error("Failed to read text document", "path", docPath, "error", err)
		http.Error(w, "Unable to open document", http.StatusUnprocessableEntity)
		return
	}
	setDocumentSecurityHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(renderPlainTextDocument(filepath.Base(docPath), string(content))))
}

func renderPlainTextDocument(title, content string) string {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	body := strings.ReplaceAll(html.EscapeString(normalized), "\n", "<br>\n")
	escapedTitle := html.EscapeString(title)
	return `<!DOCTYPE html>
<html>
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>` + escapedTitle + `</title>
<style>
body { max-width: 720px; margin: 0 auto; padding: 1rem; font-family: serif; line-height: 1.6; }
</style>
</head>
<body><div class="plain-text">` + body + `</div></body>
</html>`
}

// serveLocalHTMLDocument serves a single HTML file and its relative assets.
func (c *Server) serveLocalHTMLDocument(w http.ResponseWriter, r *http.Request, docPath, assetPath string) {
	if assetPath != "" {
		if err := validateRelativeAssetPath(assetPath); err != nil {
			http.Error(w, "Invalid asset path", http.StatusBadRequest)
			return
		}
		baseDir := filepath.Dir(docPath)
		assetFile := filepath.Join(baseDir, filepath.FromSlash(assetPath))
		resolvedAsset, ok := resolveWithinBase(baseDir, assetFile)
		if !ok {
			http.Error(w, "Invalid asset path", http.StatusBadRequest)
			return
		}
		if _, err := c.validateMediaPath(resolvedAsset, false); err != nil {
			http.Error(w, "Invalid asset path", mediaPathErrorStatus(err))
			return
		}
		serveFileWithMimeType(w, r, resolvedAsset)
		return
	}
	serveFileWithMimeType(w, r, docPath)
}

type documentConverter func(context.Context, string) (string, error)

type documentConversion struct {
	docPath   string
	assetPath string
	convert   documentConverter
}

// serveConvertedDocument converts the document via calibre and serves the result.
func (c *Server) serveConvertedDocument(w http.ResponseWriter, r *http.Request, docPath, assetPath string) {
	c.serveConvertedWith(w, r, documentConversion{
		docPath:   docPath,
		assetPath: assetPath,
		convert:   reading.ConvertEpubToOEB,
	})
}

func (c *Server) serveConvertedWith(w http.ResponseWriter, r *http.Request, req documentConversion) {
	logging.Log.Info("Converting document to HTML", "path", req.docPath)
	htmlDir, err := req.convert(r.Context(), req.docPath)
	if err != nil {
		if errors.Is(err, reading.ErrEbookConvertNotFound) {
			logging.Log.Warn("Document conversion requires calibre", "path", req.docPath, "error", err)
			http.Error(
				w,
				"Document preview requires calibre (install ebook-convert)",
				http.StatusNotImplemented,
			)
			return
		}
		if errors.Is(err, reading.ErrComicExtractorNotFound) {
			logging.Log.Warn("Comic preview requires a RAR extractor", "path", req.docPath, "error", err)
			http.Error(
				w,
				"Comic preview requires unrar or unar",
				http.StatusNotImplemented,
			)
			return
		}
		logging.Log.Error("Document conversion failed", "path", req.docPath, "error", err)
		http.Error(w, "Unable to open document: malformed or unsupported file", http.StatusUnprocessableEntity)
		return
	}
	logging.Log.Debug("Conversion successful", "htmlDir", htmlDir)

	if req.assetPath != "" {
		if err := validateRelativeAssetPath(req.assetPath); err != nil {
			http.Error(w, "Invalid asset path", http.StatusBadRequest)
			return
		}
		assetFile := filepath.Join(htmlDir, filepath.FromSlash(req.assetPath))
		resolvedAsset, ok := resolveWithinBase(htmlDir, assetFile)
		if !ok {
			http.Error(w, "Invalid asset path", http.StatusBadRequest)
			return
		}
		logging.Log.Debug("Serving asset", "assetFile", resolvedAsset)
		serveFileWithMimeType(w, r, resolvedAsset)
		return
	}

	logging.Log.Info("Serving converted HTML with TOC", "htmlDir", htmlDir)
	serveHTMLWithTOC(w, r, htmlDir, req.docPath)
}

// serveHTMLWithTOC serves calibre HTML output with a sticky TOC header
func serveHTMLWithTOC(w http.ResponseWriter, _ *http.Request, htmlDir, originalPath string) {
	// Get list of HTML files for TOC
	htmlFiles, err := reading.GetHTMLFiles(htmlDir)
	if err != nil {
		http.Error(w, "Failed to get HTML files", http.StatusInternalServerError)
		return
	}

	// Find actual book content HTML for the main frame (relative to htmlDir)
	initialSrc := ""
	contentFile := reading.FindMainContentFile(htmlDir)
	if contentFile != "" && pathWithinBase(htmlDir, contentFile) {
		rel, err := filepath.Rel(htmlDir, contentFile)
		if err == nil {
			initialSrc = escapeURLPath("/api/epub/" + filepath.Join(strings.TrimPrefix(originalPath, "/"), rel))
		}
	}
	// If the converted output has no obvious main file, start with the first
	// chapter rather than an empty iframe (which would reload the TOC wrapper).
	if initialSrc == "" && len(htmlFiles) > 0 {
		rel := filepath.Clean(htmlFiles[0])
		if !filepath.IsAbs(rel) && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			initialSrc = escapeURLPath("/api/epub/" + filepath.Join(strings.TrimPrefix(originalPath, "/"), rel))
		}
	}

	// Create wrapper HTML with sticky TOC
	wrapperHTML := createWrapperHTML(initialSrc, htmlFiles, htmlDir, originalPath)

	setWrapperSecurityHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(wrapperHTML))
}

// createWrapperHTML creates HTML with sticky TOC header
func createWrapperHTML(initialSrc string, htmlFiles []string, htmlDir, originalPath string) string {
	// Extract title from originalPath or use filename
	title := filepath.Base(originalPath)

	originalPrefix := strings.TrimPrefix(originalPath, "/")
	var tocOptions strings.Builder
	for _, file := range htmlFiles {
		// GetHTMLFiles returns paths relative to htmlDir, but tolerate
		// absolute paths from any future caller.
		rel := filepath.Clean(file)
		if filepath.IsAbs(rel) {
			var err error
			rel, err = filepath.Rel(htmlDir, rel)
			if err != nil {
				continue
			}
		}
		if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			continue
		}
		baseName := filepath.Base(rel)
		baseName = strings.TrimSuffix(baseName, filepath.Ext(baseName))
		// Clean up filename for display
		baseName = strings.ReplaceAll(baseName, "_", " ")
		baseName = strings.ReplaceAll(baseName, "-", " ")
		if baseName == "index" {
			baseName = "Start"
		}

		val := escapeURLPath("/api/epub/" + filepath.Join(originalPrefix, rel))

		selected := ""
		if initialSrc != "" && val == initialSrc {
			selected = " selected"
		}

		fmt.Fprintf(&tocOptions, `<option value="%s"%s>%s</option>`,
			html.EscapeString(val), selected, html.EscapeString(baseName))
	}

	wrapper := fmt.Sprintf(`<!DOCTYPE html>
<html>
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>%s</title>
<style>
* { box-sizing: border-box; margin: 0; padding: 0; }
html, body { height: 100%%; overflow: hidden; color-scheme: dark; }
.toc-header {
    position: fixed;
    top: 0;
    left: 0;
    right: 0;
    height: 50px;
    background: #2c3e50;
    color: white;
    display: flex;
    align-items: center;
    padding: 0 15px;
    z-index: 1000;
    box-shadow: 0 2px 5px rgba(0,0,0,0.2);
}
.toc-header h1 {
    font-size: 16px;
    font-weight: normal;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    margin-right: 15px;
}
.toc-nav {
    display: flex;
    align-items: center;
}
.toc-nav select {
    padding: 5px 10px;
    font-size: 14px;
    border: none;
    border-radius: 4px;
    background: #34495e;
    color: white;
    cursor: pointer;
    max-width: 300px;
}
.toc-nav select option {
    background: #2c3e50;
    color: white;
}
.content-frame {
    position: absolute;
    top: 50px;
    left: 0;
    right: 0;
    bottom: 0;
    border: none;
    width: 100%%;
    height: calc(100%% - 50px);
}
</style>
</head>
<body>
<div class="toc-header">
    <h1>%s</h1>
    <nav class="toc-nav">
        <select onchange="document.getElementById('content-frame').src = this.value">
            <option value="">Select chapter...</option>
            %s
        </select>
    </nav>
</div>
<iframe id="content-frame" name="content-frame" class="content-frame" sandbox="allow-same-origin" src="%s"></iframe>
</body>
</html>`,
		html.EscapeString(title),
		html.EscapeString(title),
		tocOptions.String(),
		html.EscapeString(initialSrc))

	return wrapper
}

package server

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	database "github.com/chapmanjacobd/discoteca/internal/db"
	"github.com/chapmanjacobd/discoteca/internal/fileutil"
	"github.com/chapmanjacobd/discoteca/internal/logging"
	"github.com/chapmanjacobd/discoteca/internal/media"
	"github.com/chapmanjacobd/discoteca/internal/models"
	"github.com/chapmanjacobd/discoteca/internal/sandbox"
)

const HlsSegmentDuration = 10

func ffmpegSandbox(readOnly ...string) sandbox.Options {
	paths := make([]string, 0, len(readOnly))
	for _, path := range readOnly {
		if path != "" {
			paths = append(paths, path)
		}
	}
	return sandbox.Options{
		ReadOnly: paths,
		Devices:  []string{"/dev/dri"},
	}
}

func (c *Server) HandleTranscode(
	w http.ResponseWriter,
	r *http.Request,
	path string,
	m models.Media,
	strategy media.TranscodeStrategy,
) {
	w.Header().Set("Content-Type", strategy.TargetMime)
	// Note: We don't support HTTP Range requests for transcoded content.
	// Seeking is handled via the "start" query parameter instead.
	w.Header().Set("Accept-Ranges", "none")
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", filepath.Base(path)))

	args := c.buildTranscodeArgs(r, path, m, strategy)

	ffmpegArgs := append([]string{"-hide_banner", "-loglevel", "error"}, args...)
	logging.Log.Info(
		"Streaming with transcode",
		"path",
		path,
		"strategy",
		strategy,
		"args",
		strings.Join(ffmpegArgs, " "),
	)

	c.runTranscodeCommand(r.Context(), w, path, ffmpegArgs)
}

// buildTranscodeArgs assembles all ffmpeg arguments for transcoding
func (c *Server) buildTranscodeArgs(
	r *http.Request,
	path string,
	m models.Media,
	strategy media.TranscodeStrategy,
) []string {
	var args []string

	// Add seek/start time
	if start := r.URL.Query().Get("start"); start != "" {
		args = append(args, "-ss", start)
	}

	// Input file
	args = append(args, "-fflags", "+genpts", "-i", path)

	// Add duration from metadata if available
	if m.Duration != nil && *m.Duration > 0 {
		args = append(args, "-t", strconv.FormatInt(*m.Duration, 10))
	}

	// Video codec settings
	args = append(args, c.buildVideoCodecArgs(strategy)...)

	// Audio codec settings
	args = append(args, c.buildAudioCodecArgs(strategy)...)

	// Common output flags
	args = append(args, "-avoid_negative_ts", "make_zero", "-map_metadata", "-1", "-sn")

	// Format-specific output flags
	args = append(args, c.buildFormatArgs(strategy)...)

	return args
}

// buildVideoCodecArgs returns the video codec arguments based on the strategy
func (c *Server) buildVideoCodecArgs(strategy media.TranscodeStrategy) []string {
	if strategy.VideoCopy {
		return []string{"-c:v", "copy"}
	}

	if strategy.TargetMime == "video/mp4" {
		return []string{"-c:v", "libx264", "-preset", "ultrafast", "-crf", "28"}
	}

	// WebM
	return []string{
		"-c:v", "libvpx-vp9",
		"-deadline", "realtime",
		"-cpu-used", "8",
		"-crf", "30",
		"-b:v", "0",
	}
}

// buildAudioCodecArgs returns the audio codec arguments based on the strategy
func (c *Server) buildAudioCodecArgs(strategy media.TranscodeStrategy) []string {
	if strategy.AudioCopy {
		return []string{"-c:a", "copy"}
	}

	if strategy.TargetMime == "video/mp4" {
		return []string{"-c:a", "aac", "-b:a", "128k", "-ac", "2"}
	}

	// WebM supports Opus
	return []string{"-c:a", "libopus", "-b:a", "128k", "-ac", "2"}
}

// buildFormatArgs returns the format-specific output arguments
func (c *Server) buildFormatArgs(strategy media.TranscodeStrategy) []string {
	if strategy.TargetMime == "video/mp4" {
		// global_sidx requires a seekable output, which pipe:1 is not.
		return []string{
			"-f", "mp4",
			"-movflags", "frag_keyframe+empty_moov+default_base_moof",
			"pipe:1",
		}
	}

	// Matroska with index space reserved and cluster limits can help browsers determine duration
	return []string{
		"-f", "matroska",
		"-live", "1",
		"-reserve_index_space", "1024k",
		"-cluster_size_limit", "2M",
		"-cluster_time_limit", "5100",
		"pipe:1",
	}
}

type transcodeResponseWriter struct {
	http.ResponseWriter

	bytesWritten int64
}

func (w *transcodeResponseWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.bytesWritten += int64(n)
	return n, err
}

// runTranscodeCommand executes the ffmpeg command and handles errors
func (c *Server) runTranscodeCommand(ctx context.Context, w http.ResponseWriter, path string, ffmpegArgs []string) {
	release, err := c.acquireFFmpegSlot(ctx)
	if err != nil {
		http.Error(w, "Server busy: ffmpeg concurrency limit reached", http.StatusServiceUnavailable)
		return
	}
	defer release()

	cmd := sandbox.CommandContext(ctx, ffmpegSandbox(path), "ffmpeg", ffmpegArgs...)
	output := &transcodeResponseWriter{ResponseWriter: w}
	cmd.Stdout = output
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		logging.Log.Error("Failed to start ffmpeg", "path", path, "error", err)
		http.Error(w, "Unplayable: transcode failed", http.StatusUnsupportedMediaType)
		return
	}

	if err := cmd.Wait(); err != nil {
		if ctx.Err() == nil {
			logging.Log.Error(
				"ffmpeg failed",
				"path",
				path,
				"error",
				err,
				"output",
				strings.TrimSpace(stderr.String()),
			)
			if output.bytesWritten == 0 {
				http.Error(w, "Unplayable: transcode failed", http.StatusUnsupportedMediaType)
			}
		} else {
			logging.Log.Debug("ffmpeg finished (client disconnected)", "path", path)
		}
	}
}

// checkPathInDB verifies the path exists in any database and checks for embedded subtitles
func (c *Server) checkFuzzyPathMatch(
	ctx context.Context,
	queries *database.Queries,
	path string,
) (found, hasSubtitles bool) {
	// Check if any media in the database shares the same directory and base name
	dir := filepath.Dir(path)
	filename := filepath.Base(path)
	base := strings.TrimSuffix(filename, filepath.Ext(filename))
	if secondExt := filepath.Ext(base); secondExt != "" {
		base = strings.TrimSuffix(base, secondExt)
	}

	// Look up only the indexed path range that can contain a sibling with this
	// base name, instead of scanning the first 1000 rows of the database.
	lower := filepath.Join(dir, base)
	upper := lower + "\U0010FFFF"
	mediaInDir, _ := queries.GetMediaByPathRange(ctx, lower, upper, 1000)
	for _, m := range mediaInDir {
		if filepath.Dir(m.Path) == dir {
			mBase := strings.TrimSuffix(filepath.Base(m.Path), filepath.Ext(m.Path))
			if mBase == base {
				found = true
				if m.SubtitleCount.Valid && m.SubtitleCount.Int64 > 0 {
					hasSubtitles = true
				}
				break
			}
		}
	}
	return found, hasSubtitles
}

func (c *Server) checkPathInDB(ctx context.Context, path string) (found, hasSubtitles bool) {
	for _, dbPath := range c.Databases {
		err := c.execDB(ctx, dbPath, func(ctx context.Context, sqlDB *sql.DB) error {
			queries := database.New(sqlDB)
			media, err := queries.GetMediaByPathExact(ctx, path)
			if err == nil {
				found = true
				if media.SubtitleCount.Valid && media.SubtitleCount.Int64 > 0 {
					hasSubtitles = true
				}
				return nil
			}

			found, hasSubtitles = c.checkFuzzyPathMatch(ctx, queries, path)
			return nil
		})
		if found {
			break
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			logging.Log.Error("Database error in handleSubtitles", "db", dbPath, "error", err)
		}
	}
	return found, hasSubtitles
}

// isContainerWithSidecarSupport reports whether a sidecar subtitle/lyric can
// live next to this media file. Audio is included because .lrc/.srt lyrics are
// commonly stored beside music files; without this, HandleSubtitles tried to
// remux the audio container itself and ffmpeg failed on every playback.
func isContainerWithSidecarSupport(ext string) bool {
	switch ext {
	case ".mkv", ".mp4", ".m4v", ".mov", ".webm",
		".mp3", ".m4a", ".aac", ".flac", ".ogg", ".oga", ".opus", ".wav":
		return true
	default:
		return false
	}
}

// resolveSidecarSubtitle finds an external subtitle file for a media container
func (c *Server) resolveSidecarSubtitle(
	path, requestedExt string,
	hasSubtitles bool,
) (subPath, subType string, err error) {
	sidecars := media.GetExternalSubtitles(path)
	if len(sidecars) == 0 {
		if !hasSubtitles {
			logging.Log.Debug("No subtitles found (DB check)", "path", path)
			return "", "", errors.New("no subtitles available")
		}
		return "", "", errors.New("no index specified and no sidecar found")
	}

	if requestedExt != "" {
		for _, sub := range sidecars {
			if strings.ToLower(filepath.Ext(sub)) == "."+requestedExt {
				logging.Log.Debug(
					"Found matching sidecar for media file",
					"media",
					path,
					"sidecar",
					sub,
				)
				return sub, strings.ToLower(filepath.Ext(sub)), nil
			}
		}
		// No matching extension found, use the first one
		logging.Log.Debug(
			"Requested extension not found, using first sidecar",
			"media",
			path,
			"sidecar",
			sidecars[0],
		)
		return sidecars[0], strings.ToLower(filepath.Ext(sidecars[0])), nil
	}

	logging.Log.Debug("Found sidecar for media file", "media", path, "sidecar", sidecars[0])
	return sidecars[0], strings.ToLower(filepath.Ext(sidecars[0])), nil
}

// validateVobSubFiles checks that both .idx and .sub files exist for VobSub subtitles
func (c *Server) validateVobSubFiles(path string) (string, error) {
	subPath := strings.TrimSuffix(path, ".idx") + ".sub"
	if !fileutil.FileExists(subPath) {
		logging.Log.Warn("VobSub conversion requested but .sub file is missing", "idx", path)
		return "", errors.New("corresponding .sub file not found")
	}
	return subPath, nil
}

// convertSubtitleToVTT converts a subtitle file to WebVTT format using ffmpeg
func (c *Server) convertSubtitleToVTT(ctx context.Context, path, streamIndex string) ([]byte, error) {
	var args []string
	isImageSub := func() bool {
		ext := strings.ToLower(filepath.Ext(path))
		return ext == ".idx" || ext == ".sub" || ext == ".sup"
	}()

	if streamIndex != "" {
		args = append(args, "-i", path, "-map", "0:s:"+streamIndex, "-f", "webvtt", "pipe:1")
	} else {
		args = append(args, "-i", path, "-f", "webvtt", "pipe:1")
	}

	ffmpegArgs := append([]string{"-hide_banner", "-loglevel", "error"}, args...)
	logging.Log.Debug("subtitle ffmpeg command", "args", strings.Join(ffmpegArgs, " "))

	readOnly := []string{path}
	if strings.EqualFold(filepath.Ext(path), ".idx") {
		readOnly = append(readOnly, strings.TrimSuffix(path, ".idx")+".sub")
	}
	cmd := sandbox.CommandContext(ctx, ffmpegSandbox(readOnly...), "ffmpeg", ffmpegArgs...)
	stdout := &limitedBuffer{limit: maxSubtitleBytes}
	stderr := &limitedBuffer{limit: 8 << 10}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	if errors.Is(stdout.err, errSubtitleTooLarge) {
		return nil, errSubtitleTooLarge
	}
	if err != nil {
		if ctx.Err() == nil {
			msg := "Failed to convert subtitles"
			if isImageSub || streamIndex != "" {
				msg = "Failed to convert subtitles (image-based formats require OCR which is not yet supported for direct VTT streaming)"
			}
			logging.Log.Error(msg, "path", path, "error", err, "output", string(stderr.buf))
		}
		return nil, err
	}
	return stdout.buf, nil
}

func (c *Server) readSubtitleFileLimited(path string) ([]byte, error) {
	file, validated, err := c.openMediaFile(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	if validated.info.Size() > maxSubtitleBytes {
		return nil, errSubtitleTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(file, maxSubtitleBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxSubtitleBytes {
		return nil, errSubtitleTooLarge
	}
	return data, nil
}

func writeSanitizedSubtitleResponse(w http.ResponseWriter, content []byte) {
	sanitized := sanitizeSubtitleContent(string(content))
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(sanitized))
}

func (c *Server) serveSubtitleResponse(
	w http.ResponseWriter,
	r *http.Request,
	path, ext, streamIndex string,
) {
	validated, err := c.validateMediaPath(path, false)
	if err != nil {
		status := mediaPathErrorStatus(err)
		if status == http.StatusForbidden {
			http.Error(w, "Access denied", status)
			return
		}
		http.Error(w, "Subtitle not found", status)
		return
	}
	if validated.info.Size() > maxSubtitleBytes {
		logging.Log.Warn("Subtitle file exceeds maximum size", "path", path, "size", validated.info.Size())
		http.Error(w, "Subtitle file exceeds maximum allowed size", http.StatusRequestEntityTooLarge)
		return
	}

	if ext == ".vtt" {
		content, readErr := c.readSubtitleFileLimited(path)
		if errors.Is(readErr, errSubtitleTooLarge) {
			logging.Log.Warn("Subtitle file exceeds maximum size", "path", path)
			http.Error(w, "Subtitle file exceeds maximum allowed size", http.StatusRequestEntityTooLarge)
			return
		}
		if readErr != nil {
			logging.Log.Warn("Unable to read subtitle file", "path", path, "error", readErr)
			http.Error(w, "Unable to read subtitle", mediaPathErrorStatus(readErr))
			return
		}
		writeSanitizedSubtitleResponse(w, content)
		return
	}

	output, err := c.convertSubtitleToVTT(r.Context(), validated.resolved, streamIndex)
	if errors.Is(err, errSubtitleTooLarge) {
		logging.Log.Warn("Converted subtitle exceeds maximum size", "path", path)
		http.Error(w, "Subtitle file exceeds maximum allowed size", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		http.Error(w, "Unplayable: subtitle conversion failed", http.StatusUnsupportedMediaType)
		return
	}
	writeSanitizedSubtitleResponse(w, output)
}

func (c *Server) HandleSubtitles(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "Path required", http.StatusBadRequest)
		return
	}

	logging.Log.Debug("handleSubtitles request", "path", path, "index", r.URL.Query().Get("index"))
	found, hasSubtitles := c.checkPathInDB(r.Context(), path)
	if !found {
		http.Error(w, "Access denied", http.StatusForbidden)
		return
	}
	if !fileutil.FileExists(path) {
		logging.Log.Warn("File not found on disk", "path", path)
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}

	ext := strings.ToLower(filepath.Ext(path))
	streamIndex := r.URL.Query().Get("index")
	requestedExt := r.URL.Query().Get("ext")

	if streamIndex == "" && isContainerWithSidecarSupport(ext) {
		resolvedPath, resolvedExt, err := c.resolveSidecarSubtitle(path, requestedExt, hasSubtitles)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		path = resolvedPath
		ext = resolvedExt
	}

	if ext == ".idx" {
		subPath, err := c.validateVobSubFiles(path)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		if _, err := c.validateMediaPath(subPath, false); err != nil {
			http.Error(w, "Subtitle not found", mediaPathErrorStatus(err))
			return
		}
	}
	c.serveSubtitleResponse(w, r, path, ext, streamIndex)
}

// generatePDFThumbnail generates a thumbnail for PDF files using pdftoppm or fallback
func (c *Server) generatePDFThumbnail(ctx context.Context, path string) ([]byte, string, error) {
	// Try pdftoppm first (fastest, best quality)
	tmpDir, err := os.MkdirTemp("", "disco-thumb-*")
	if err == nil {
		defer os.RemoveAll(tmpDir)
		tmpPath := filepath.Join(tmpDir, "thumb")
		cmd := sandbox.CommandContext(
			ctx,
			sandbox.Options{ReadOnly: []string{path}, ReadWrite: []string{tmpDir}},
			"pdftoppm",
			"-png", "-f", "1", "-singlefile", "-scale-to", "320", path, tmpPath,
		)
		if err = cmd.Run(); err == nil {
			if data, err2 := os.ReadFile(tmpPath + ".png"); err2 == nil {
				return data, "image/png", nil
			}
		}
	}

	// Fallback: read first page text and render as SVG
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()

	// Read first 1KB to find text
	buf := make([]byte, 1024)
	n, _ := f.Read(buf)
	text := string(buf[:n])

	// Fallback: render a text card when poppler is unavailable. This is not
	// a page image, but it is more useful than an empty response.
	title := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	subtitle := ""
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if len(line) > 3 && !strings.HasPrefix(line, "%") && !strings.HasPrefix(line, "/") {
			subtitle = line
			break
		}
	}

	return renderTextThumbnail(title, subtitle), "image/svg+xml", nil
}

func renderTextThumbnail(title, subtitle string) []byte {
	truncate := func(s string, limit int) string {
		runes := []rune(strings.TrimSpace(s))
		if len(runes) > limit {
			return string(runes[:limit-1]) + "…"
		}
		return string(runes)
	}

	title = truncate(title, 34)
	subtitle = truncate(subtitle, 44)
	subtitleSVG := ""
	if subtitle != "" {
		subtitleSVG = fmt.Sprintf(
			`<text x="160" y="118" text-anchor="middle" fill="#a9b4c0" font-size="13" font-family="sans-serif">%s</text>`,
			html.EscapeString(subtitle),
		)
	}

	return []byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="320" height="180" viewBox="0 0 320 180">
<rect width="320" height="180" fill="#24313f"/>
<rect x="24" y="24" width="272" height="132" rx="8" fill="#2f4052" stroke="#4b6077"/>
<text x="160" y="82" text-anchor="middle" fill="#f2f5f8" font-size="18" font-weight="600" font-family="sans-serif">%s</text>
%s
</svg>`, html.EscapeString(title), subtitleSVG))
}

// extractEpubCover extracts the cover image from an EPUB file
func (c *Server) extractEpubCover(path string) ([]byte, error) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	// Look for cover image in common locations
	coverPatterns := []string{"cover.jpg", "cover.png", "Cover.jpg", "Cover.png", "cover.jpeg"}
	imageExts := []string{".jpg", ".jpeg", ".png"}

	var coverFile *zip.File
	var imageFile *zip.File

	for _, f := range r.File {
		name := f.Name
		base := filepath.Base(name)

		// Check for explicit cover files
		for _, pattern := range coverPatterns {
			if strings.HasSuffix(name, pattern) || strings.HasSuffix(base, pattern) {
				coverFile = f
				break
			}
		}

		// Also look for images in images/ or cover/ directories
		if coverFile == nil {
			dir := filepath.Dir(name)
			if strings.Contains(strings.ToLower(dir), "cover") || strings.Contains(strings.ToLower(dir), "image") {
				for _, ext := range imageExts {
					if strings.HasSuffix(strings.ToLower(base), ext) {
						imageFile = f
						break
					}
				}
			}
		}
	}

	// Prefer explicit cover, fallback to any image
	target := coverFile
	if target == nil {
		target = imageFile
	}

	if target != nil {
		rc, err := target.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(rc)
	}

	return nil, errors.New("no cover image found")
}

// generateEpubThumbnail generates a thumbnail for EPUB files
func (c *Server) generateEpubThumbnail(path string) ([]byte, string, error) {
	// Try to extract cover image first
	if coverData, err := c.extractEpubCover(path); err == nil && coverData != nil {
		// Detect cover image type
		if bytes.HasPrefix(coverData, []byte{0xFF, 0xD8, 0xFF}) {
			return coverData, "image/jpeg", nil
		}
		if bytes.HasPrefix(coverData, []byte{0x89, 0x50, 0x4E, 0x47}) {
			return coverData, "image/png", nil
		}
		return coverData, "image/jpeg", nil
	}

	// Fallback: extract title/author from metadata and render as SVG
	r, err := zip.OpenReader(path)
	if err != nil {
		return nil, "", err
	}
	defer r.Close()

	// Look for content.opf or .opf files for metadata
	var opfFile *zip.File
	for _, f := range r.File {
		if strings.HasSuffix(strings.ToLower(f.Name), ".opf") {
			opfFile = f
			break
		}
	}

	title := ""
	if opfFile != nil {
		rc, err := opfFile.Open()
		if err == nil {
			content, _ := io.ReadAll(rc)
			rc.Close()
			contentStr := string(content)
			if idx := strings.Index(contentStr, "<dc:title"); idx != -1 {
				start := strings.Index(contentStr[idx:], ">")
				end := strings.Index(contentStr[idx:], "</dc:title>")
				if start != -1 && end != -1 && end > start {
					title = strings.TrimSpace(contentStr[idx+start+1 : idx+end])
				}
			}
		}
	}

	return renderTextThumbnail(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), title), "image/svg+xml", nil
}

// getMediaTypeFromDB looks up the media type for a given path across all databases
func (c *Server) getMediaTypeFromDB(ctx context.Context, path string) (found bool, mediaType string) {
	for _, dbPath := range c.Databases {
		err := c.execDB(ctx, dbPath, func(ctx context.Context, sqlDB *sql.DB) error {
			queries := database.New(sqlDB)
			dbMedia, err := queries.GetMediaByPathExact(ctx, path)
			if err == nil {
				found = true
				if dbMedia.MediaType.Valid {
					mediaType = dbMedia.MediaType.String
				}
			}
			return err
		})
		if found {
			break
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			logging.Log.Error("Database error in handleThumbnail", "db", dbPath, "error", err)
		}
	}
	return found, mediaType
}

// writeThumbnailResponse writes the thumbnail bytes with appropriate headers
func (c *Server) writeThumbnailResponse(w http.ResponseWriter, data []byte, contentType string) {
	w.Header().Set("Content-Type", contentType)
	if !c.Dev {
		w.Header().Set("Cache-Control", "public, max-age=31536000")
	} else {
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	}
	_, _ = w.Write(data)
}

// tryServeSmallImage serves the original file if it is small enough to be used directly as a thumbnail
func (c *Server) tryServeSmallImage(w http.ResponseWriter, path string) bool {
	file, validated, err := c.openMediaFile(path)
	if err != nil {
		return false
	}
	defer file.Close()
	if validated.info.Size() >= 500*1024 {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(file, 500*1024))
	if err != nil {
		return false
	}
	ext := strings.ToLower(filepath.Ext(path))
	contentType := fileutil.GetContentTypeFromExt(ext)
	c.writeThumbnailResponse(w, data, contentType)
	return true
}

// siblingCoverNames are image files that ebook and media tools place next to a
// media file. Calibre writes cover.jpg into every book folder.
var siblingCoverNames = []string{
	"cover.jpg", "cover.jpeg", "cover.png", "cover.webp",
	"folder.jpg", "folder.jpeg", "folder.png", "folder.webp",
	"poster.jpg", "poster.jpeg", "poster.png", "poster.webp",
}

// findSiblingCover returns a cover image that lives next to path, or an empty
// string when no candidate exists.
func findSiblingCover(path string) string {
	dir := filepath.Dir(path)
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	candidates := make([]string, 0, len(siblingCoverNames)+3)
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
		candidates = append(candidates, stem+ext)
	}
	candidates = append(candidates, siblingCoverNames...)

	for _, name := range candidates {
		candidate := filepath.Join(dir, name)
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// tryServeSiblingCover serves a sidecar cover image for media that has no
// embedded thumbnail (for example a Calibre book folder with cover.jpg).
func (c *Server) tryServeSiblingCover(w http.ResponseWriter, path string) bool {
	cover := findSiblingCover(path)
	if cover == "" {
		return false
	}
	file, validated, err := c.openMediaFile(cover)
	if err != nil || validated.info.IsDir() || validated.info.Size() > 10*1024*1024 {
		if file != nil {
			_ = file.Close()
		}
		return false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 10*1024*1024+1))
	if err != nil {
		return false
	}
	contentType := fileutil.GetContentTypeFromExt(strings.ToLower(filepath.Ext(cover)))
	c.writeThumbnailResponse(w, data, contentType)
	return true
}

// generateFallbackThumbnail creates a thumbnail for video or audio files using ffmpeg.
// For video, it seeks to 25s and falls back to the first frame for short clips.
// It retries at 85s if the frame is too dark. For audio, it tries to extract
// embedded album art.
func (c *Server) generateFallbackThumbnail(ctx context.Context, path, mediaType string) ([]byte, error) {
	release, err := c.acquireFFmpegSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	if mediaType == "video" {
		// Seek into the video to avoid black intro frames. Short clips have no
		// frame at 25s, so fall back to the first frame instead of returning 404.
		thumb, err := c.generateVideoFrame(ctx, path, "25")
		if err != nil || len(thumb) == 0 {
			thumb, err = c.generateVideoFrame(ctx, path, "0")
		}

		// If the first usable frame is too dark, try seeking further.
		if err == nil && len(thumb) > 0 && media.IsImageTooDark(thumb, 0.05) {
			logging.Log.Debug("Thumbnail too dark, retrying further in the video", "path", path)
			if retryThumb, retryErr := c.generateVideoFrame(ctx, path, "85"); retryErr == nil && len(retryThumb) > 0 {
				thumb = retryThumb
			}
		}

		return thumb, err
	}

	if mediaType != "audio" {
		return nil, errors.New("unsupported media type for thumbnail")
	}

	args := []string{
		"-hide_banner", "-loglevel", "error",
		"-i", path, "-an", "-vcodec", "copy",
		"-f", "image2", "pipe:1",
	}
	cmd := sandbox.CommandContext(ctx, ffmpegSandbox(path), "ffmpeg", args...)
	return cmd.Output()
}

// generateVideoFrame extracts one scaled frame from path at the given seek
// position. An empty result is treated as a failure by callers.
func (c *Server) generateVideoFrame(ctx context.Context, path, seek string) ([]byte, error) {
	args := []string{
		"-hide_banner", "-loglevel", "error",
		"-ss", seek, "-i", path,
		"-frames:v", "1", "-q:v", "4",
		"-vf", "scale=320:-1", "-f", "image2", "pipe:1",
	}
	cmd := sandbox.CommandContext(ctx, ffmpegSandbox(path), "ffmpeg", args...)
	return cmd.Output()
}

func (c *Server) HandleThumbnail(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "Path required", http.StatusBadRequest)
		return
	}

	// Verify path exists in database to prevent arbitrary file access
	found, mediaType := c.getMediaTypeFromDB(r.Context(), path)
	if !found {
		http.Error(w, "Access denied", http.StatusForbidden)
		return
	}
	validatedPath, err := c.validateMediaPath(path, false)
	if err != nil {
		http.Error(w, "Unable to open media", mediaPathErrorStatus(err))
		return
	}
	resolvedPath := validatedPath.resolved

	// Check cache (skip cache in dev mode)
	if !c.Dev {
		if val, ok := c.thumbnailCache.Load(path); ok {
			if data, ok := val.([]byte); ok {
				c.writeThumbnailResponse(w, data, "image/jpeg")
				return
			}
		}
	}

	// Handle image files
	if mediaType == "image" && c.tryServeSmallImage(w, resolvedPath) {
		return
	}

	// Prefer a sidecar cover (Calibre, audiobook folders) over generated
	// thumbnails, which cannot be produced for text-only formats.
	if c.tryServeSiblingCover(w, resolvedPath) {
		return
	}

	// Handle document types with smart thumbnails
	ext := strings.ToLower(filepath.Ext(resolvedPath))
	switch ext {
	case ".pdf":
		thumb, contentType, genErr := c.generatePDFThumbnail(r.Context(), resolvedPath)
		if genErr != nil {
			logging.Log.Warn("PDF thumbnail generation failed", "path", path, "error", genErr)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if len(thumb) == 0 {
			logging.Log.Debug("PDF has no thumbnail", "path", path)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		c.writeThumbnailResponse(w, thumb, contentType)
		return

	case ".epub":
		thumb, contentType, genErr := c.generateEpubThumbnail(resolvedPath)
		if genErr != nil {
			logging.Log.Warn("EPUB thumbnail generation failed", "path", path, "error", genErr)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if len(thumb) == 0 {
			logging.Log.Debug("EPUB has no thumbnail", "path", path)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		c.writeThumbnailResponse(w, thumb, contentType)
		return

	case ".txt", ".md", ".markdown", ".rtf":
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Default: handle video/audio with ffmpeg
	thumb, err := c.generateFallbackThumbnail(r.Context(), resolvedPath, mediaType)
	if err != nil || len(thumb) == 0 {
		logging.Log.Debug("Thumbnail generation failed", "path", path, "error", err)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Cache it (skip in dev mode)
	if !c.Dev {
		c.thumbnailCache.Store(path, thumb)
	}

	c.writeThumbnailResponse(w, thumb, "image/jpeg")
}

func (c *Server) HandleHLSPlaylist(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "Path required", http.StatusBadRequest)
		return
	}
	if err := validateFilesystemPath(path); err != nil {
		http.Error(w, "Invalid path", mediaPathErrorStatus(err))
		return
	}

	// Fetch media to get duration
	var m models.Media
	found := false
	for _, dbPath := range c.Databases {
		err := c.execDB(r.Context(), dbPath, func(ctx context.Context, sqlDB *sql.DB) error {
			queries := database.New(sqlDB)
			dbMedia, err := queries.GetMediaByPathExact(ctx, path)
			if err == nil {
				m = dbMedia.ToModel()
				found = true
			}
			return err
		})
		if found {
			break
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			logging.Log.Error("Database error in handleHLSPlaylist", "db", dbPath, "error", err)
		}
	}

	if !found {
		http.Error(w, "Media not found in database", http.StatusForbidden)
		return
	}
	if m.Duration == nil {
		http.Error(w, "Media not found or no duration", http.StatusNotFound)
		return
	}

	duration := float64(*m.Duration)

	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-cache")

	playlist := media.GenerateHLSPlaylist(path, duration, HlsSegmentDuration, BasePathFromContext(r.Context()))
	fmt.Fprint(w, playlist)
}

func (c *Server) HandleHLSSegment(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	indexStr := r.URL.Query().Get("index")
	if path == "" || indexStr == "" {
		http.Error(w, "Path and index required", http.StatusBadRequest)
		return
	}

	index, err := strconv.Atoi(indexStr)
	if err != nil {
		http.Error(w, "Invalid index", http.StatusBadRequest)
		return
	}

	// Only stream files that are listed in a configured database.
	if found, _ := c.getMediaTypeFromDB(r.Context(), path); !found {
		http.Error(w, "Media not found in database", http.StatusForbidden)
		return
	}
	validatedPath, err := c.validateMediaPath(path, false)
	if err != nil {
		status := mediaPathErrorStatus(err)
		logging.Log.Warn("Unable to stream HLS segment", "path", path, "error", err)
		http.Error(w, "Media not accessible", status)
		return
	}
	resolvedPath := validatedPath.resolved

	startTime := float64(index * HlsSegmentDuration)

	// Check if we have ffmpeg
	if _, lookErr := exec.LookPath("ffmpeg"); lookErr != nil {
		http.Error(w, "ffmpeg not found", http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Content-Type", "video/MP2T")

	// Fetch media to get codec info
	var m models.Media
	found := false
	for _, dbPath := range c.Databases {
		_ = c.execDB(r.Context(), dbPath, func(ctx context.Context, sqlDB *sql.DB) error {
			queries := database.New(sqlDB)
			dbMedia, dbErr := queries.GetMediaByPathExact(ctx, path)
			if dbErr == nil {
				m = dbMedia.ToModel()
				found = true
			}
			return dbErr
		})
		if found {
			break
		}
	}

	strategy := media.GetTranscodeStrategy(m)
	logging.Log.Debug("HLS Segment request", "index", index, "start", startTime, "strategy", strategy, "path", path)

	args := media.GetHLSSegmentArgs(resolvedPath, startTime, HlsSegmentDuration, strategy)

	// Skip logging for segments to avoid spam
	// logging.Log.Debug("HLS Segment", "index", index, "start", startTime)

	release, err := c.acquireFFmpegSlot(r.Context())
	if err != nil {
		http.Error(w, "Server busy: ffmpeg concurrency limit reached", http.StatusServiceUnavailable)
		return
	}
	defer release()

	cmd := sandbox.CommandContext(
		r.Context(),
		ffmpegSandbox(resolvedPath),
		"ffmpeg",
		append([]string{"-hide_banner", "-loglevel", "error"}, args...)...,
	)
	cmd.Stdout = w

	if err := cmd.Run(); err != nil {
		if r.Context().Err() != nil {
			logging.Log.Debug("Client disconnected during HLS transcoding", "path", path, "index", index)
		} else {
			logging.Log.Error("HLS transcoding failed", "path", path, "index", index, "error", err)
		}
	}
}

// serveFileWithMimeType serves a file with the correct MIME type based on extension
func serveFileWithMimeType(w http.ResponseWriter, r *http.Request, filePath string) {
	ext := strings.ToLower(filepath.Ext(filePath))

	// Set proper MIME types for common ebook formats
	mimeTypes := map[string]string{
		".css":   "text/css",
		".html":  "text/html",
		".htm":   "text/html",
		".xhtml": "application/xhtml+xml",
		".xml":   "application/xml",
		".ncx":   "application/xml",
		".opf":   "application/xml",
		".jpeg":  "image/jpeg",
		".jpg":   "image/jpeg",
		".png":   "image/png",
		".gif":   "image/gif",
		".svg":   "image/svg+xml",
		".pdf":   "application/pdf",
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	if ext == ".html" || ext == ".htm" || ext == ".xhtml" {
		setDocumentSecurityHeaders(w)
	}
	if mimeType, ok := mimeTypes[ext]; ok {
		w.Header().Set("Content-Type", mimeType)
	}

	// Do not use http.ServeFile here: it redirects URLs ending in
	// "/index.html" to the directory, which makes the EPUB/text TOC wrapper
	// request itself recursively. ServeContent serves the actual file.
	f, err := os.Open(filePath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

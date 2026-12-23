package commands

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chapmanjacobd/discoteca/internal/calibre"
	"github.com/chapmanjacobd/discoteca/internal/db"
	"github.com/chapmanjacobd/discoteca/internal/logging"
	"github.com/chapmanjacobd/discoteca/internal/media"
	"github.com/chapmanjacobd/discoteca/internal/metadata"
	"github.com/chapmanjacobd/discoteca/internal/models"
	"github.com/chapmanjacobd/discoteca/internal/textutil"
	"github.com/chapmanjacobd/discoteca/internal/utils"
)

type CalibreImportCmd struct {
	models.CoreFlags `embed:""`

	Database string `help:"SQLite database file to import into"                                required:"true" arg:""`
	Library  string `help:"Calibre library directory or metadata.db"                                                  type:"path"`
	WebDir   string `help:"Calibre-Web directory containing app.db (reads config_calibre_dir)"                        type:"path" name:"calibre-web-dir"`

	FormatPriority []string `help:"Preferred formats in order for --one-format (default: epub,azw3,mobi,...)"                     name:"format-priority"`
	OneFormat      bool     `help:"Import only the highest-priority format for each book (default imports all available formats)"`
	IncludeMissing bool     `help:"Import formats recorded in Calibre even when the file is missing on disk"`
	Prune          bool     `help:"Mark removed Calibre media as deleted (disable with --no-prune)"                               name:"prune"           default:"true"`
	NoPrune        bool     `help:"Do not mark media missing from the Calibre catalog as deleted"                                 name:"no-prune"`
	ProbeMedia     bool     `help:"Run ffprobe on video and audio files (disable with --probe-media=false)"                       name:"probe-media"     default:"true"`
}

// defaultCalibreFormatPriority is the order used when --one-format is set and
// the caller does not provide --format-priority.
var defaultCalibreFormatPriority = []string{
	"epub", "azw3", "mobi", "azw", "pdf", "fb2", "djvu", "djv",
	"txt", "rtf", "html", "htm", "docx", "odt", "lit", "prc", "cbz", "cbr",
}

func (c *CalibreImportCmd) AfterApply() error {
	if err := c.CoreFlags.AfterApply(); err != nil {
		return err
	}
	if strings.TrimSpace(c.Database) == "" {
		return errors.New("a database file is required")
	}
	if strings.TrimSpace(c.Library) == "" && strings.TrimSpace(c.WebDir) == "" {
		return errors.New("either --library or --calibre-web-dir is required")
	}
	if strings.TrimSpace(c.Library) != "" && strings.TrimSpace(c.WebDir) != "" {
		return errors.New("use either --library or --calibre-web-dir, not both")
	}
	if c.OneFormat && len(c.FormatPriority) == 0 {
		c.FormatPriority = slices.Clone(defaultCalibreFormatPriority)
	}
	for i, format := range c.FormatPriority {
		c.FormatPriority[i] = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), "."))
	}
	return nil
}

func (c *CalibreImportCmd) Run(ctx context.Context) error {
	logging.SetupLogging(c.Verbose)
	db.InitFtsConfig()

	libraryPath := c.Library
	if strings.TrimSpace(libraryPath) == "" {
		var err error
		libraryPath, err = calibre.LibraryFromCalibreWebDir(ctx, c.WebDir)
		if err != nil {
			return err
		}
		logging.Log.Info("Using Calibre-Web library", "path", libraryPath)
	}

	library, err := calibre.Open(ctx, libraryPath)
	if err != nil {
		return err
	}
	defer library.Close()

	books, err := library.Books(ctx)
	if err != nil {
		return err
	}
	logging.Log.Info("Loaded Calibre catalog", "books", len(books), "library", library.Dir)

	result := buildCalibreMedia(ctx, books, calibreMediaOptions{
		formatPriority: c.FormatPriority,
		oneFormat:      c.OneFormat,
		includeMissing: c.IncludeMissing,
		probeMedia:     c.ProbeMedia && !c.Simulate,
		libraryDir:     library.Dir,
	})

	if c.Simulate {
		fmt.Printf(
			"Would refresh %d files from %d books into %s (skipped %d missing files, unavailable source fields: %s)\n",
			len(
				result.items,
			),
			len(books),
			c.Database,
			result.skipped,
			formatUnavailableFields(result.unavailableFields),
		)
		return nil
	}

	return c.applyRefresh(ctx, library.Dir, len(books), result)
}

func (c *CalibreImportCmd) applyRefresh(ctx context.Context, root string, books int, result calibreBuildResult) error {
	sqlDB, queries, err := db.ConnectWithInit(ctx, c.Database)
	if err != nil {
		return err
	}
	defer sqlDB.Close()

	existingMedia, err := queries.GetAllMediaIncludingDeleted(ctx)
	if err != nil {
		return fmt.Errorf("failed to load existing media: %w", err)
	}
	existingByPath := make(map[string]db.Media, len(existingMedia))
	for _, media := range existingMedia {
		existingByPath[media.Path] = media
	}

	stats := calibreRefreshStats{skipped: result.skipped, unavailableFields: result.unavailableFields}
	for _, item := range result.items {
		existing, ok := existingByPath[item.Path]
		switch {
		case !ok:
			stats.added++
		case calibreMediaChanged(existing, item):
			stats.updated++
		default:
			stats.unchanged++
		}
	}

	if _, err = queries.InsertPlaylist(ctx, db.InsertPlaylistParams{
		Path:         sql.NullString{String: root, Valid: true},
		ExtractorKey: sql.NullString{String: "Calibre", Valid: true},
	}); err != nil {
		logging.Log.Warn("Failed to record Calibre library as a playlist root", "path", root, "error", err)
	}

	const batchSize = 500
	for start := 0; start < len(result.items); start += batchSize {
		end := min(start+batchSize, len(result.items))
		if err = queries.BulkUpsertMedia(ctx, result.items[start:end]); err != nil {
			return fmt.Errorf("failed to import Calibre media: %w", err)
		}
	}

	if !c.NoPrune {
		stats.removed, err = pruneCalibreMedia(ctx, queries, root, result.importedPaths)
		if err != nil {
			return err
		}
	}

	if err := db.RebuildFTS(ctx, sqlDB, c.Database); err != nil {
		logging.Log.Error("Failed to rebuild FTS", "error", err)
	}
	if err := db.RefreshFolderStats(ctx, sqlDB); err != nil {
		logging.Log.Error("Failed to refresh folder_stats", "error", err)
	}

	report := stats.report()
	fmt.Println(report)
	logging.Log.Info("Calibre refresh complete",
		"books", books,
		"files", len(result.items),
		"added", stats.added,
		"updated", stats.updated,
		"unchanged", stats.unchanged,
		"removed", stats.removed,
		"skipped", stats.skipped,
		"unavailable_source_fields", formatUnavailableFields(stats.unavailableFields),
		"library", root,
		"database", c.Database,
	)
	return nil
}

type calibreMediaOptions struct {
	formatPriority []string
	oneFormat      bool
	includeMissing bool
	probeMedia     bool
	libraryDir     string
}

type calibreBuildResult struct {
	items             []db.UpsertMediaParams
	importedPaths     map[string]bool
	skipped           int
	unavailableFields map[string]int
}

type calibreRefreshStats struct {
	added             int
	updated           int
	unchanged         int
	removed           int
	skipped           int
	unavailableFields map[string]int
}

func (s calibreRefreshStats) report() string {
	return fmt.Sprintf(
		"Calibre refresh complete: added=%d updated=%d unchanged=%d removed=%d skipped=%d unavailable_source_fields=%s",
		s.added,
		s.updated,
		s.unchanged,
		s.removed,
		s.skipped,
		formatUnavailableFields(s.unavailableFields),
	)
}

func formatUnavailableFields(fields map[string]int) string {
	if len(fields) == 0 {
		return "none"
	}
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	slices.Sort(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s=%d", name, fields[name]))
	}
	return strings.Join(parts, ",")
}

func buildCalibreMedia(
	ctx context.Context,
	books []calibre.Book,
	opts calibreMediaOptions,
) calibreBuildResult {
	priority := make(map[string]int, len(opts.formatPriority))
	for i, format := range opts.formatPriority {
		if _, exists := priority[format]; !exists {
			priority[format] = i
		}
	}

	now := time.Now().Unix()
	seen := make(map[string]bool)
	importedPaths := make(map[string]bool)
	unavailableFields := make(map[string]int)
	totalFiles := 0
	for _, book := range books {
		totalFiles += len(book.Files)
	}
	items := make([]db.UpsertMediaParams, 0, totalFiles)
	skipped := 0

	type candidate struct {
		file     calibre.File
		size     int64
		modified int64
	}

	for _, book := range books {
		recordUnavailableCalibreFields(unavailableFields, book)

		candidates := make([]candidate, 0, len(book.Files))
		for _, file := range book.Files {
			info, statErr := os.Stat(file.Path)
			if statErr != nil && !opts.includeMissing {
				skipped++
				logging.Log.Info(
					"Skipping Calibre file unavailable on disk",
					"path",
					file.Path,
					"library",
					opts.libraryDir,
				)
				continue
			}

			entry := candidate{file: file, size: file.Size, modified: now}
			if statErr == nil {
				entry.size = info.Size()
				entry.modified = info.ModTime().Unix()
			}
			candidates = append(candidates, entry)
		}

		slices.SortStableFunc(candidates, func(a, b candidate) int {
			return calibreFormatRank(a.file.Format, priority) - calibreFormatRank(b.file.Format, priority)
		})

		if opts.oneFormat && len(candidates) > 1 {
			candidates = candidates[:1]
		}

		for _, entry := range candidates {
			if seen[entry.file.Path] {
				continue
			}

			seen[entry.file.Path] = true
			importedPaths[entry.file.Path] = true
			items = append(items, db.UpsertMediaParams{
				Path:           entry.file.Path,
				PathTokenized:  utils.ToNullString(textutil.PathToTokenized(entry.file.Path)),
				Title:          utils.ToNullString(book.Title),
				Size:           utils.ToNullInt64(entry.size),
				TimeCreated:    utils.ToNullInt64(entry.modified),
				TimeModified:   utils.ToNullInt64(entry.modified),
				MediaType:      utils.ToNullString(calibreMediaType(entry.file.Format)),
				Artist:         utils.ToNullString(calibreArtists(book.Authors)),
				Categories:     utils.ToNullString(calibreCategories(book.Tags)),
				Description:    utils.ToNullString(calibreDescription(book)),
				Language:       utils.ToNullString(book.Language),
				TimeDownloaded: utils.ToNullInt64(now),
				Score:          calibreScore(book.Rating),
				SourceLibrary:  utils.ToNullString(opts.libraryDir),
			})
		}
	}

	if opts.probeMedia {
		probeCalibreMedia(ctx, items)
	}

	return calibreBuildResult{
		items:             items,
		importedPaths:     importedPaths,
		skipped:           skipped,
		unavailableFields: unavailableFields,
	}
}

func recordUnavailableCalibreFields(fields map[string]int, book calibre.Book) {
	if strings.TrimSpace(book.Title) == "" {
		fields["title"]++
	}
	if len(book.Authors) == 0 {
		fields["authors"]++
	}
	if strings.TrimSpace(book.Series) == "" {
		fields["series"]++
	}
	if strings.TrimSpace(book.Publisher) == "" {
		fields["publisher"]++
	}
	if len(book.Tags) == 0 {
		fields["tags"]++
	}
	if strings.TrimSpace(book.Language) == "" {
		fields["language"]++
	}
	if book.Rating <= 0 {
		fields["rating"]++
	}
	if strings.TrimSpace(book.Description) == "" {
		fields["description"]++
	}
	if len(book.Files) == 0 {
		fields["formats"]++
	}
}

func calibreMediaChanged(existing db.Media, item db.UpsertMediaParams) bool {
	if existing.TimeDeleted.Int64 > 0 {
		return true
	}
	if !existing.TimeDownloaded.Valid && item.TimeDownloaded.Valid {
		return true
	}
	return !nullStringEqual(existing.PathTokenized, item.PathTokenized) ||
		!nullStringEqual(existing.Title, item.Title) ||
		!nullInt64Equal(existing.Duration, item.Duration) ||
		!nullInt64Equal(existing.Size, item.Size) ||
		!nullInt64Equal(existing.TimeModified, item.TimeModified) ||
		!nullStringEqual(existing.MediaType, item.MediaType) ||
		!nullInt64Equal(existing.Width, item.Width) ||
		!nullInt64Equal(existing.Height, item.Height) ||
		!nullFloat64Equal(existing.Fps, item.Fps) ||
		!nullStringEqual(existing.VideoCodecs, item.VideoCodecs) ||
		!nullStringEqual(existing.AudioCodecs, item.AudioCodecs) ||
		!nullStringEqual(existing.SubtitleCodecs, item.SubtitleCodecs) ||
		!nullInt64Equal(existing.VideoCount, item.VideoCount) ||
		!nullInt64Equal(existing.AudioCount, item.AudioCount) ||
		!nullInt64Equal(existing.SubtitleCount, item.SubtitleCount) ||
		!nullStringEqual(existing.Album, item.Album) ||
		!nullStringEqual(existing.Artist, item.Artist) ||
		!nullStringEqual(existing.Genre, item.Genre) ||
		!nullStringEqual(existing.Categories, item.Categories) ||
		!nullStringEqual(existing.Description, item.Description) ||
		!nullStringEqual(existing.Language, item.Language) ||
		!nullFloat64Equal(existing.Score, item.Score) ||
		!nullStringEqual(existing.Fasthash, item.Fasthash) ||
		!nullStringEqual(existing.Sha256, item.Sha256) ||
		!nullInt64Equal(existing.IsDeduped, item.IsDeduped)
}

func nullStringEqual(a, b sql.NullString) bool {
	return a.Valid == b.Valid && a.String == b.String
}

func nullInt64Equal(a, b sql.NullInt64) bool {
	return a.Valid == b.Valid && a.Int64 == b.Int64
}

func nullFloat64Equal(a, b sql.NullFloat64) bool {
	return a.Valid == b.Valid && a.Float64 == b.Float64
}

func probeCalibreMedia(ctx context.Context, items []db.UpsertMediaParams) {
	indices := make([]int, 0, len(items))
	for i := range items {
		if isProbeableMediaType(items[i].MediaType.String) {
			indices = append(indices, i)
		}
	}
	if len(indices) == 0 {
		return
	}

	if _, err := exec.LookPath("ffprobe"); err != nil {
		logging.Log.Warn("ffprobe not found; skipping media metadata probing", "error", err)
		return
	}

	workers := min(len(indices), runtime.NumCPU()*4)
	logging.Log.Info("Probing media metadata", "count", len(indices), "workers", workers)

	jobs := make(chan int)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for i := range jobs {
				probeCalibreItem(ctx, &items[i])
			}
		})
	}
	for _, i := range indices {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
}

func isProbeableMediaType(mediaType string) bool {
	return mediaType == "video" || mediaType == "audio"
}

func probeCalibreItem(ctx context.Context, item *db.UpsertMediaParams) {
	baseType := item.MediaType.String
	if !isProbeableMediaType(baseType) {
		return
	}

	probed, err := metadata.Extract(ctx, item.Path, metadata.ExtractOptions{})
	if err != nil {
		logging.Log.Debug("Failed to probe media metadata", "path", item.Path, "error", err)
		return
	}

	item.Duration = probed.Media.Duration
	item.Width = probed.Media.Width
	item.Height = probed.Media.Height
	item.Fps = probed.Media.Fps
	item.VideoCodecs = probed.Media.VideoCodecs
	item.AudioCodecs = probed.Media.AudioCodecs
	item.SubtitleCodecs = probed.Media.SubtitleCodecs
	item.VideoCount = probed.Media.VideoCount
	item.AudioCount = probed.Media.AudioCount
	item.SubtitleCount = probed.Media.SubtitleCount

	if !probed.Media.MediaType.Valid {
		return
	}
	switch baseType {
	case "video":
		if probed.Media.MediaType.String == "video" {
			item.MediaType = probed.Media.MediaType
		}
	case "audio":
		if probed.Media.MediaType.String == "audio" || probed.Media.MediaType.String == "audiobook" {
			item.MediaType = probed.Media.MediaType
		}
	}
}

func calibreFormatRank(format string, priority map[string]int) int {
	if rank, ok := priority[strings.ToLower(format)]; ok {
		return rank
	}
	return len(priority)
}

func calibreMediaType(format string) string {
	ext := "." + strings.ToLower(format)
	switch {
	case media.TextExtensionMap[ext] || media.ComicExtensionMap[ext] || media.ArchiveExtensionMap[ext]:
		return "text"
	case media.ImageExtensionMap[ext]:
		return "image"
	case media.AudioExtensionMap[ext]:
		return "audio"
	case media.VideoExtensionMap[ext]:
		return "video"
	default:
		return "text"
	}
}

func calibreArtists(authors []string) string {
	if len(authors) == 0 {
		return "Unknown"
	}
	return strings.Join(authors, " & ")
}

func calibreCategories(tags []string) string {
	if len(tags) == 0 {
		return ""
	}
	cleaned := make(map[string]bool, len(tags))
	for _, tag := range tags {
		tag = strings.TrimSpace(strings.ReplaceAll(tag, ";", ","))
		if tag != "" {
			cleaned[tag] = true
		}
	}
	if len(cleaned) == 0 {
		return ""
	}
	categories := make([]string, 0, len(cleaned))
	for category := range cleaned {
		categories = append(categories, category)
	}
	slices.Sort(categories)
	return ";" + strings.Join(categories, ";") + ";"
}

func calibreDescription(book calibre.Book) string {
	var parts []string
	if description := strings.TrimSpace(book.Description); description != "" {
		parts = append(parts, description)
	}
	if book.Series != "" {
		series := "Series: " + book.Series
		if book.HasSeriesIndex && book.SeriesIndex > 0 {
			series += " #" + strconv.FormatFloat(book.SeriesIndex, 'f', -1, 64)
		}
		parts = append(parts, series)
	}
	if book.Publisher != "" {
		parts = append(parts, "Publisher: "+book.Publisher)
	}
	return strings.Join(parts, "\n\n")
}

func calibreScore(rating float64) sql.NullFloat64 {
	if rating <= 0 {
		return sql.NullFloat64{}
	}
	// Calibre ratings are 0-10; discoteca stores 0-5 stars.
	return sql.NullFloat64{Float64: rating / 2, Valid: true}
}

func pruneCalibreMedia(
	ctx context.Context,
	queries *db.Queries,
	libraryDir string,
	importedPaths map[string]bool,
) (int, error) {
	allMedia, err := queries.GetAllMediaMetadata(ctx)
	if err != nil {
		return 0, fmt.Errorf("failed to list media for pruning: %w", err)
	}

	libraryRoot := filepath.Clean(libraryDir)
	prefix := libraryRoot + string(os.PathSeparator)
	now := time.Now().Unix()
	pruned := 0
	for _, row := range allMedia {
		if row.TimeDeleted.Int64 > 0 || importedPaths[row.Path] {
			continue
		}
		if row.SourceLibrary.Valid && row.SourceLibrary.String != "" {
			if filepath.Clean(row.SourceLibrary.String) != libraryRoot {
				continue
			}
		} else if !strings.HasPrefix(row.Path, prefix) {
			continue
		}
		logging.Log.Info(
			"Marking media missing from the Calibre catalog as deleted",
			"path", row.Path,
			"library", libraryRoot,
		)
		if err := queries.MarkDeleted(ctx, db.MarkDeletedParams{
			TimeDeleted: sql.NullInt64{Int64: now, Valid: true},
			Path:        row.Path,
		}); err != nil {
			return pruned, fmt.Errorf("failed to mark %s as deleted: %w", row.Path, err)
		}
		pruned++
	}
	return pruned, nil
}

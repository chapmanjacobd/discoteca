package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	database "github.com/chapmanjacobd/discoteca/internal/db"
	"github.com/chapmanjacobd/discoteca/internal/fileutil"
	"github.com/chapmanjacobd/discoteca/internal/logging"
	"github.com/chapmanjacobd/discoteca/internal/media"
	"github.com/chapmanjacobd/discoteca/internal/models"
	"github.com/chapmanjacobd/discoteca/internal/query"
)

func (c *Server) lookupRawMedia(
	ctx context.Context,
	path, dbParam string,
) (models.Media, int, string) {
	if path == "" {
		return models.Media{}, http.StatusBadRequest, "Path required"
	}
	if err := validateFilesystemPath(path); err != nil {
		logging.Log.Warn("Access denied: invalid path", "path", path, "error", err)
		return models.Media{}, mediaPathErrorStatus(err), "Invalid path"
	}
	if c.isPathBlocklisted(path) {
		logging.Log.Warn("Access denied: path is blocklisted", "path", path)
		return models.Media{}, http.StatusForbidden, "Access denied: sensitive path"
	}

	dbs := c.Databases
	if dbParam != "" {
		filtered, err := c.filterDatabases([]string{dbParam})
		if err != nil {
			return models.Media{}, http.StatusBadRequest, invalidDatabaseFilterMessage
		}
		dbs = filtered
	}

	logging.Log.Debug("handleRaw request", "path", path)
	var m models.Media
	found := false
	for _, dbPath := range dbs {
		_ = c.execDB(ctx, dbPath, func(ctx context.Context, sqlDB *sql.DB) error {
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
	}
	if !found {
		logging.Log.Warn("Access denied: file not in database", "path", path)
		return models.Media{}, http.StatusNotFound, "Media not found in database"
	}
	return m, 0, ""
}

func (c *Server) HandleRaw(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	dbParam := r.URL.Query().Get("db")

	m, errorStatus, errorMessage := c.lookupRawMedia(r.Context(), path, dbParam)
	if errorStatus != 0 {
		http.Error(w, errorMessage, errorStatus)
		return
	}

	validated, err := c.validateMediaPath(path, false)
	if err != nil {
		status := mediaPathErrorStatus(err)
		if status == http.StatusForbidden {
			logging.Log.Warn("Access denied to media path", "path", path, "error", err)
			http.Error(w, "Access denied", status)
			return
		}
		logging.Log.Warn("File not found on disk", "path", path, "error", err)
		http.Error(w, "File not found", status)
		return
	}
	localPath := validated.resolved

	strategy := media.GetTranscodeStrategy(m)
	logging.Log.Debug(
		"handleRaw strategy",
		"path",
		path,
		"needs_transcode",
		strategy.NeedsTranscode,
		"vcopy",
		strategy.VideoCopy,
		"acopy",
		strategy.AudioCopy,
	)

	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", filepath.Base(localPath)))

	if strategy.NeedsTranscode {
		if c.hasFfmpeg {
			c.HandleTranscode(w, r, localPath, m, strategy)
			return
		} else {
			logging.Log.Error("ffmpeg not found in PATH, skipping transcoding", "path", path)
		}
	}

	logging.Log.Debug("Serving local file", "path", localPath)
	if err := serveMediaFile(c, w, r, path); err != nil {
		status := mediaPathErrorStatus(err)
		if status == http.StatusForbidden {
			logging.Log.Warn("Access denied while serving media", "path", path, "error", err)
			http.Error(w, "Access denied", status)
			return
		}
		logging.Log.Warn("Unable to serve media file", "path", path, "error", err)
		http.Error(w, "File not found", status)
	}
}

func (c *Server) HandleTrash(w http.ResponseWriter, r *http.Request) {
	flags := c.ParseFlags(r)
	if rejectInvalidFlags(w, flags) {
		return
	}
	flags.OnlyDeleted = true
	flags.HideDeleted = false
	if sortBy := r.URL.Query().Get("sort"); sortBy == "" || sortBy == "default" {
		flags.SortBy = "time_deleted"
		flags.Reverse = true
	}

	dbs, err := c.getDBs(flags)
	if err != nil {
		http.Error(w, invalidDatabaseFilterMessage, http.StatusBadRequest)
		return
	}
	c.applySearchMode(r.Context(), &flags, dbs)

	totalFlags := flags
	totalFlags.All = true
	totalFlags.Limit = 0
	totalFlags.Offset = 0
	total, countErr := query.MediaQueryCount(r.Context(), dbs, totalFlags)
	if countErr != nil {
		logging.Log.Error("Trash count query failed", "error", countErr)
	}

	media, err := query.MediaQuery(r.Context(), dbs, flags)
	if err != nil {
		logging.Log.Error("Trash query failed", "error", err)
		http.Error(w, "Query failed", http.StatusInternalServerError)
		return
	}
	if countErr != nil {
		total = int64(len(media))
	}

	w.Header().Set("X-Total-Count", strconv.FormatInt(total, 10))
	sendJSON(w, http.StatusOK, media)
}

// EmptyBinResult describes what an /api/empty-bin request did. Counts refer to
// unique paths, not databases or rows.
type EmptyBinResult struct {
	Deleted int    `json:"deleted"`
	Failed  int    `json:"failed"`
	Skipped int    `json:"skipped"`
	Error   string `json:"error,omitempty"`
}

func (c *Server) pathIsTrashed(ctx context.Context, path string) bool {
	found := false
	for _, dbPath := range c.Databases {
		err := c.execDB(ctx, dbPath, func(ctx context.Context, sqlDB *sql.DB) error {
			var exists int
			err := sqlDB.QueryRowContext(
				ctx,
				"SELECT 1 FROM media WHERE path = ? AND COALESCE(time_deleted, 0) > 0 LIMIT 1",
				path,
			).Scan(&exists)
			if err == nil {
				found = true
				return nil
			}
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		})
		if err != nil {
			logging.Log.Error("Failed to validate trashed path", "db", dbPath, "path", path, "error", err)
		}
		if found {
			break
		}
	}
	return found
}

// dbHasTrashedPath reports whether an exact path is present in one database.
func (c *Server) dbHasTrashedPath(ctx context.Context, dbPath, path string) bool {
	found := false
	_ = c.execDB(ctx, dbPath, func(ctx context.Context, sqlDB *sql.DB) error {
		var exists int
		err := sqlDB.QueryRowContext(
			ctx,
			"SELECT 1 FROM media WHERE path = ? AND COALESCE(time_deleted, 0) > 0 LIMIT 1",
			path,
		).Scan(&exists)
		if err == nil {
			found = true
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	return found
}

// emptyBinDelete removes files and rows for paths that have already been
// validated. It returns a per-path result summary.
func (c *Server) emptyBinDelete(ctx context.Context, paths []string) EmptyBinResult {
	result := EmptyBinResult{}
	if len(paths) == 0 {
		return result
	}

	// Validate membership before mutating anything.
	valid, skipped := c.validateTrashedPaths(ctx, paths)
	result.Skipped = skipped
	if len(valid) == 0 {
		return result
	}

	// Remove files first. A file that cannot be removed keeps its trash row so
	// the user can retry instead of leaving an orphaned file behind.
	fileRemoved, failedPaths := removeBinFiles(valid)
	rowDeleted := c.deleteBinRows(ctx, valid, failedPaths)

	for _, p := range valid {
		switch {
		case failedPaths[p]:
			result.Failed++
		case fileRemoved[p] || rowDeleted[p]:
			result.Deleted++
		default:
			result.Failed++
		}
	}
	return result
}

func (c *Server) validateTrashedPaths(ctx context.Context, paths []string) ([]string, int) {
	valid := make([]string, 0, len(paths))
	skipped := 0
	for _, p := range paths {
		if c.pathIsTrashed(ctx, p) {
			valid = append(valid, p)
		} else {
			skipped++
		}
	}
	return valid, skipped
}

func removeBinFiles(paths []string) (removed, failed map[string]bool) {
	removed = make(map[string]bool)
	failed = make(map[string]bool)
	for _, p := range paths {
		if !fileutil.FileExists(p) {
			continue
		}
		if err := os.Remove(p); err != nil {
			logging.Log.Error("Failed to delete file", "path", p, "error", err)
			failed[p] = true
			continue
		}
		removed[p] = true
	}
	return removed, failed
}

func (c *Server) deleteBinRows(ctx context.Context, valid []string, failedPaths map[string]bool) map[string]bool {
	rowDeleted := make(map[string]bool)
	for _, dbPath := range c.Databases {
		present := c.presentTrashedPaths(ctx, dbPath, valid, failedPaths)
		if len(present) == 0 {
			continue
		}
		if err := c.deleteRowsForPaths(ctx, dbPath, present); err != nil {
			logging.Log.Error("Failed to delete rows from DB", "db", dbPath, "error", err)
			for _, p := range present {
				failedPaths[p] = true
			}
			continue
		}
		for _, p := range present {
			rowDeleted[p] = true
		}
	}
	return rowDeleted
}

func (c *Server) presentTrashedPaths(
	ctx context.Context,
	dbPath string,
	valid []string,
	failedPaths map[string]bool,
) []string {
	present := make([]string, 0, len(valid))
	for _, p := range valid {
		if failedPaths[p] {
			continue
		}
		if c.dbHasTrashedPath(ctx, dbPath, p) {
			present = append(present, p)
		}
	}
	return present
}

func (c *Server) deleteRowsForPaths(ctx context.Context, dbPath string, paths []string) error {
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(paths)), ",")
	args := make([]any, 0, len(paths))
	for _, p := range paths {
		args = append(args, p)
	}
	return c.execDB(ctx, dbPath, func(ctx context.Context, sqlDB *sql.DB) error {
		tx, err := sqlDB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM media WHERE path IN ("+placeholders+")", args...); err != nil {
			_ = tx.Rollback()
			return err
		}
		return tx.Commit()
	})
}

type emptyBinSelection struct {
	paths   []string
	invalid int
	status  int
	message string
}

func (c *Server) selectRequestedTrashPaths(ctx context.Context, requested []string) emptyBinSelection {
	selection := emptyBinSelection{}
	seen := make(map[string]bool, len(requested))
	for _, p := range requested {
		if err := validateFilesystemPath(p); err != nil {
			selection.status = mediaPathErrorStatus(err)
			selection.message = "Invalid path"
			return selection
		}
		if c.isPathBlocklisted(p) {
			selection.status = http.StatusForbidden
			selection.message = "Access denied: sensitive path"
			return selection
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		if !c.pathIsTrashed(ctx, p) {
			selection.invalid++
			continue
		}
		selection.paths = append(selection.paths, p)
	}
	return selection
}

func (c *Server) allTrashPaths(ctx context.Context) ([]string, error) {
	flags := c.GetGlobalFlags()
	flags.OnlyDeleted = true
	flags.HideDeleted = false
	flags.All = true
	media, err := query.MediaQuery(ctx, c.Databases, flags)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(media))
	paths := make([]string, 0, len(media))
	for _, m := range media {
		if c.isPathBlocklisted(m.Path) || seen[m.Path] {
			continue
		}
		seen[m.Path] = true
		paths = append(paths, m.Path)
	}
	return paths, nil
}

func (c *Server) HandleEmptyBin(w http.ResponseWriter, r *http.Request) {
	if c.ReadOnly {
		http.Error(w, "Read-only mode", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Paths []string `json:"paths"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	var paths []string
	if len(req.Paths) > 0 {
		selection := c.selectRequestedTrashPaths(r.Context(), req.Paths)
		if selection.status != 0 {
			http.Error(w, selection.message, selection.status)
			return
		}
		if selection.invalid > 0 {
			sendJSON(w, http.StatusBadRequest, EmptyBinResult{
				Skipped: selection.invalid,
				Error:   "one or more paths are not in the trash of a configured database",
			})
			return
		}
		paths = selection.paths
	} else {
		var err error
		paths, err = c.allTrashPaths(r.Context())
		if err != nil {
			logging.Log.Error("Trash query failed", "error", err)
			http.Error(w, "Query failed", http.StatusInternalServerError)
			return
		}
	}

	result := c.emptyBinDelete(r.Context(), paths)
	logging.Audit(
		r.Context(),
		"empty_bin",
		"deleted",
		result.Deleted,
		"failed",
		result.Failed,
		"skipped",
		result.Skipped,
	)
	logging.Log.Info("Bin emptied", "files_removed", result.Deleted, "failed", result.Failed, "skipped", result.Skipped)

	status := http.StatusOK
	if result.Failed > 0 && result.Deleted == 0 {
		status = http.StatusInternalServerError
	} else if result.Failed > 0 {
		status = http.StatusMultiStatus
	}
	sendJSON(w, status, result)
}

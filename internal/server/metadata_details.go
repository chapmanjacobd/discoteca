package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	database "github.com/chapmanjacobd/discoteca/internal/db"
	"github.com/chapmanjacobd/discoteca/internal/logging"
	"github.com/chapmanjacobd/discoteca/internal/models"
)

// HandleMetadataDetails returns the on-demand, read-only metadata view for a
// media item. Cached catalog metadata (for example Calibre fields) is returned
// when available; otherwise the response falls back to the basic media fields.
// GET /api/metadata/details?db=...&path=...
func (c *Server) HandleMetadataDetails(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		sendError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	path := r.URL.Query().Get("path")
	if path == "" {
		sendError(w, http.StatusBadRequest, "Path required")
		return
	}

	dbs, ok := c.metadataDetailsDatabases(w, r.URL.Query().Get("db"))
	if !ok {
		return
	}

	result, found, err := c.lookupMetadataDetails(r.Context(), dbs, path)
	if err != nil {
		sendError(w, http.StatusInternalServerError, "Failed to load metadata details")
		return
	}
	if !found || result == nil {
		sendError(w, http.StatusNotFound, "Media not found")
		return
	}
	sendJSON(w, http.StatusOK, result)
}

func (c *Server) metadataDetailsDatabases(w http.ResponseWriter, dbPath string) ([]string, bool) {
	if dbPath == "" {
		return c.Databases, true
	}
	filtered, err := c.filterDatabases([]string{dbPath})
	if err != nil {
		sendError(w, http.StatusBadRequest, fmt.Sprintf("Invalid database filter: %v", err))
		return nil, false
	}
	return filtered, true
}

func (c *Server) lookupMetadataDetails(
	ctx context.Context,
	dbs []string,
	path string,
) (*models.MetadataDetails, bool, error) {
	var queryErr error
	for _, dbPath := range dbs {
		details, found, err := c.metadataDetailsFromDB(ctx, dbPath, path)
		if err != nil {
			if queryErr == nil {
				queryErr = err
			}
			logging.Log.Error("Failed to load metadata details", "db", dbPath, "path", path, "error", err)
		}
		if found && details != nil {
			return details, true, nil
		}
	}
	return nil, false, queryErr
}

func (c *Server) metadataDetailsFromDB(
	ctx context.Context,
	dbPath string,
	path string,
) (*models.MetadataDetails, bool, error) {
	var (
		result *models.MetadataDetails
		found  bool
	)
	err := c.execDB(ctx, dbPath, func(ctx context.Context, sqlDB *sql.DB) error {
		queries := database.New(sqlDB)
		media, err := queries.GetMediaByPathExact(ctx, path)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		found = true

		cached, err := queries.GetCalibreMetadata(ctx, path)
		if err == nil {
			details, decodeErr := decodeCachedMetadataDetails(cached, path, dbPath)
			if decodeErr != nil {
				return decodeErr
			}
			result = details
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		fallback := metadataDetailsFromMedia(media, dbPath)
		result = &fallback
		return nil
	})
	return result, found, err
}

func decodeCachedMetadataDetails(
	row database.CalibreMetadataRow,
	path string,
	dbPath string,
) (*models.MetadataDetails, error) {
	var details models.MetadataDetails
	if err := json.Unmarshal([]byte(row.Details), &details); err != nil {
		return nil, fmt.Errorf("failed to decode cached metadata details: %w", err)
	}
	if details.Path == "" {
		details.Path = path
	}
	details.DB = dbPath
	details.ReadOnly = true
	if details.SourceLibrary == "" {
		details.SourceLibrary = row.SourceLibrary
	}
	if details.CalibreBookID == 0 {
		details.CalibreBookID = row.CalibreBookID
	}
	if details.UpdatedAt == 0 {
		details.UpdatedAt = row.UpdatedAt
	}
	return &details, nil
}

func metadataDetailsFromMedia(media database.Media, dbPath string) models.MetadataDetails {
	details := models.MetadataDetails{
		Path:     media.Path,
		DB:       dbPath,
		ReadOnly: true,
	}
	if media.Title.Valid {
		details.Title = media.Title.String
	}
	if media.Description.Valid {
		details.Description = media.Description.String
	}
	if media.Language.Valid {
		details.Language = media.Language.String
	}
	if media.Artist.Valid {
		artist := strings.TrimSpace(media.Artist.String)
		if artist != "" && !strings.EqualFold(artist, "Unknown") {
			for author := range strings.SplitSeq(artist, " & ") {
				if author = strings.TrimSpace(author); author != "" {
					details.Authors = append(details.Authors, author)
				}
			}
		}
	}
	if media.Categories.Valid {
		details.Tags = parseCategoryTags(media.Categories.String)
	}
	if media.Score.Valid && media.Score.Float64 > 0 {
		rating := media.Score.Float64 * 2
		details.Rating = &rating
	}
	if ext := strings.TrimPrefix(strings.ToUpper(filepath.Ext(media.Path)), "."); ext != "" {
		details.Format = ext
		var size *int64
		if media.Size.Valid {
			value := media.Size.Int64
			size = &value
		}
		details.Formats = []models.FormatDetails{{
			Format: ext,
			Path:   media.Path,
			Size:   size,
		}}
	}
	return details
}

func parseCategoryTags(raw string) []string {
	trimmed := strings.Trim(strings.TrimSpace(raw), ";")
	if trimmed == "" {
		return nil
	}
	seen := make(map[string]bool)
	var tags []string
	for tag := range strings.SplitSeq(trimmed, ";") {
		tag = strings.TrimSpace(tag)
		if tag == "" || seen[tag] {
			continue
		}
		seen[tag] = true
		tags = append(tags, tag)
	}
	return tags
}

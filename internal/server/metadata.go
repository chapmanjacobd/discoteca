package server

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"sort"
	"strings"

	database "github.com/chapmanjacobd/discoteca/internal/db"
	"github.com/chapmanjacobd/discoteca/internal/logging"
	"github.com/chapmanjacobd/discoteca/internal/models"
)

// HandleMetadata returns detailed metadata for a specific media file.
// GET /api/metadata?db=...&path=...
func (c *Server) HandleMetadata(w http.ResponseWriter, r *http.Request) {
	dbPath := r.URL.Query().Get("db")
	path := r.URL.Query().Get("path")

	if path == "" {
		http.Error(w, "Path required", http.StatusBadRequest)
		return
	}

	var metadata models.Media
	found := false

	// If dbPath is provided, only check that database. The parameter must name
	// one of the configured databases; opening an arbitrary path can create a
	// new SQLite file as a side effect.
	dbs := c.Databases
	if dbPath != "" {
		filtered, err := c.filterDatabases([]string{dbPath})
		if err != nil {
			http.Error(w, fmt.Sprintf("Invalid database filter: %v", err), http.StatusBadRequest)
			return
		}
		dbs = filtered
	}

	for _, dp := range dbs {
		_ = c.execDB(r.Context(), dp, func(ctx context.Context, sqlDB *sql.DB) error {
			queries := database.New(sqlDB)
			dbMedia, err := queries.GetMediaByPathExact(ctx, path)
			if err == nil {
				metadata = dbMedia.ToModel()
				found = true
			}
			return err
		})
		if found {
			break
		}
	}

	if !found {
		http.Error(w, "Media not found", http.StatusNotFound)
		return
	}

	sendJSON(w, http.StatusOK, metadata)
}

// HandleDatabases returns server configuration.
// GET /api/databases
func (c *Server) HandleDatabases(w http.ResponseWriter, _ *http.Request) {
	resp := models.DatabaseInfo{
		Databases: c.Databases,
		ReadOnly:  c.ReadOnly,
		Dev:       c.Dev,
		MaxLimit:  c.MaxLimit,
	}
	if c.downloadManager != nil {
		cfg := c.downloadManager.Config()
		resp.DownloadAvailable = true
		resp.DownloadCommand = string(cfg.Kind)
		resp.DownloadDir = cfg.DownloadDir
	}
	if c.uploadManager != nil {
		resp.UploadAvailable = true
		resp.UploadDir = c.uploadManager.Config().UploadDir
	}
	sendJSON(w, http.StatusOK, resp)
}

// HandleCategories returns a list of categories and their media counts.
// GET /api/categories
func (c *Server) processUsedCategories(
	ctx context.Context,
	queries *database.Queries,
	counts map[string]int64,
) error {
	rows, err := queries.GetUsedCategories(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.Categories.Valid {
			trimmed := strings.Trim(row.Categories.String, ";")
			if trimmed == "" {
				continue
			}
			cats := strings.SplitSeq(trimmed, ";")
			for cat := range cats {
				if cat != "" {
					counts[cat] += row.Count
				}
			}
		}
	}
	return nil
}

func (c *Server) processCustomCategories(
	ctx context.Context,
	queries *database.Queries,
	counts map[string]int64,
	isCustom map[string]bool,
) {
	customCats, err := queries.GetCustomCategories(ctx)
	if err == nil {
		for _, cat := range customCats {
			isCustom[cat] = true
			if _, ok := counts[cat]; !ok {
				counts[cat] = 0
			}
		}
	}
}

func (c *Server) fetchCategoryCounts(
	ctx context.Context,
	dbs []string,
	counts map[string]int64,
	isCustom map[string]bool,
) {
	for _, dbPath := range dbs {
		err := c.execDB(ctx, dbPath, func(ctx context.Context, sqlDB *sql.DB) error {
			queries := database.New(sqlDB)

			if err := c.processUsedCategories(ctx, queries, counts); err != nil {
				return err
			}

			c.processCustomCategories(ctx, queries, counts, isCustom)
			return nil
		})
		if err != nil {
			logging.Log.Error("Failed to fetch categories", "db", dbPath, "error", err)
		}
	}
}

func (c *Server) fetchUncategorizedCount(ctx context.Context, dbs []string) int64 {
	var totalCount int64
	for _, dbPath := range dbs {
		_ = c.execDB(ctx, dbPath, func(ctx context.Context, sqlDB *sql.DB) error {
			var count int64
			err := sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM media WHERE time_deleted = 0 AND "+database.SubtitlePathExclusion+" AND (categories IS NULL OR categories = '')").
				Scan(&count)
			if err == nil {
				totalCount += count
			}
			return nil
		})
	}
	return totalCount
}

func (c *Server) HandleCategories(w http.ResponseWriter, r *http.Request) {
	flags := c.ParseFlags(r)
	if rejectInvalidFlags(w, flags) {
		return
	}
	dbs, err := c.getDBs(flags)
	if err != nil {
		http.Error(w, fmt.Sprintf("Invalid database filter: %v", err), http.StatusBadRequest)
		return
	}

	counts := make(map[string]int64)
	isCustom := make(map[string]bool)

	c.fetchCategoryCounts(r.Context(), dbs, counts, isCustom)
	counts["Uncategorized"] = c.fetchUncategorizedCount(r.Context(), dbs)

	res := make([]models.CatStat, 0, len(counts))
	for k, v := range counts {
		res = append(res, models.CatStat{Category: k, Count: v})
	}

	sort.Slice(res, func(i, j int) bool {
		if res[i].Category == "Uncategorized" {
			return false
		}
		if res[j].Category == "Uncategorized" {
			return true
		}
		if res[i].Count != res[j].Count {
			return res[i].Count > res[j].Count
		}
		return res[i].Category < res[j].Category
	})

	sendJSON(w, http.StatusOK, res)
}

func (c *Server) handleCommonStats(
	w http.ResponseWriter,
	r *http.Request,
	fetch func(context.Context, *database.Queries) ([]models.CatStat, error),
	errorMsg string,
) {
	flags := c.ParseFlags(r)
	if rejectInvalidFlags(w, flags) {
		return
	}
	dbs, err := c.getDBs(flags)
	if err != nil {
		http.Error(w, fmt.Sprintf("Invalid database filter: %v", err), http.StatusBadRequest)
		return
	}

	counts := make(map[string]int64)

	for _, dbPath := range dbs {
		err := c.execDB(r.Context(), dbPath, func(ctx context.Context, sqlDB *sql.DB) error {
			queries := database.New(sqlDB)
			stats, err := fetch(ctx, queries)
			if err != nil {
				return err
			}
			for _, s := range stats {
				counts[s.Category] += s.Count
			}
			return nil
		})
		if err != nil {
			logging.Log.Error(errorMsg, "db", dbPath, "error", err)
			continue
		}
	}

	res := make([]models.CatStat, 0, len(counts))
	for k, v := range counts {
		res = append(res, models.CatStat{Category: k, Count: v})
	}

	sort.Slice(res, func(i, j int) bool {
		if res[i].Count != res[j].Count {
			return res[i].Count > res[j].Count
		}
		return res[i].Category < res[j].Category
	})

	sendJSON(w, http.StatusOK, res)
}

// HandleGenres returns genre statistics.
// GET /api/genres
func (c *Server) HandleGenres(w http.ResponseWriter, r *http.Request) {
	c.handleCommonStats(w, r, func(ctx context.Context, q *database.Queries) ([]models.CatStat, error) {
		rows, err := q.GetGenreStats(ctx)
		if err != nil {
			return nil, err
		}
		res := make([]models.CatStat, len(rows))
		for i, row := range rows {
			cat := ""
			if row.Genre.Valid {
				cat = row.Genre.String
			}
			res[i] = models.CatStat{Category: cat, Count: row.Count}
		}
		return res, nil
	}, "Failed to fetch genres")
}

// HandleRatings returns rating statistics.
// GET /api/ratings
func (c *Server) HandleRatings(w http.ResponseWriter, r *http.Request) {
	flags := c.ParseFlags(r)
	if rejectInvalidFlags(w, flags) {
		return
	}
	dbs, err := c.getDBs(flags)
	if err != nil {
		http.Error(w, fmt.Sprintf("Invalid database filter: %v", err), http.StatusBadRequest)
		return
	}

	counts := make(map[int64]int64)

	for _, dbPath := range dbs {
		err := c.execDB(r.Context(), dbPath, func(ctx context.Context, sqlDB *sql.DB) error {
			queries := database.New(sqlDB)
			stats, err := queries.GetRatingStats(ctx)
			if err != nil {
				return err
			}
			for _, s := range stats {
				counts[s.Rating] += s.Count
			}
			return nil
		})
		if err != nil {
			logging.Log.Error("Failed to fetch ratings", "db", dbPath, "error", err)
			sendError(w, http.StatusInternalServerError, "Failed to fetch ratings")
			return
		}
	}

	var res []models.RatStat
	res = make([]models.RatStat, 0)
	for k, v := range counts {
		res = append(res, models.RatStat{Rating: k, Count: v})
	}

	sort.Slice(res, func(i, j int) bool {
		return res[i].Rating > res[j].Rating
	})

	sendJSON(w, http.StatusOK, res)
}

// HandleLanguages returns language statistics.
// GET /api/languages
func (c *Server) HandleLanguages(w http.ResponseWriter, r *http.Request) {
	c.handleCommonStats(w, r, func(ctx context.Context, q *database.Queries) ([]models.CatStat, error) {
		rows, err := q.GetLanguageStats(ctx)
		if err != nil {
			return nil, err
		}
		res := make([]models.CatStat, len(rows))
		for i, row := range rows {
			cat := ""
			if row.Language.Valid {
				cat = row.Language.String
			}
			res[i] = models.CatStat{Category: cat, Count: row.Count}
		}
		return res, nil
	}, "Failed to fetch languages")
}

// CaptionsQueryParams contains the search query and filter options for caption retrieval
type CaptionsQueryParams struct {
	QueryStr  string
	Limit     int64
	VideoOnly bool
	AudioOnly bool
	ImageOnly bool
	TextOnly  bool
	UseFTS    bool
}

func (c *Server) fetchAllCaptionsForPaths(
	ctx context.Context,
	queries *database.Queries,
	matches []database.SearchCaptionsRow,
) []database.Captions {
	pathSet := make(map[string]bool)
	for _, m := range matches {
		pathSet[m.MediaPath] = true
	}
	var allCaptions []database.Captions
	for path := range pathSet {
		captions, err := queries.GetCaptionsForMedia(ctx, path)
		if err != nil {
			logging.Log.Warn("Failed to get captions for media", "path", path, "error", err)
			continue
		}
		allCaptions = append(allCaptions, captions...)
	}
	return allCaptions
}

type nearbyCaptionsParams struct {
	path        string
	matchTime   float64
	allCaptions []database.Captions
	matchTimes  map[string]map[float64]bool
	added       map[string]map[float64]bool
	isBefore    bool
}

func (c *Server) findNearbyCaptions(params nearbyCaptionsParams) []database.SearchCaptionsRow {
	var nearby []database.SearchCaptionsRow
	count := 0
	for _, caption := range params.allCaptions {
		if caption.MediaPath != params.path || !caption.Time.Valid {
			continue
		}
		capTime := caption.Time.Float64
		var matchesCondition bool
		if params.isBefore {
			matchesCondition = capTime < params.matchTime
		} else {
			matchesCondition = capTime > params.matchTime
		}

		if matchesCondition && !params.matchTimes[params.path][capTime] {
			if count < 2 && !params.added[params.path][capTime] {
				nearby = append(nearby, database.SearchCaptionsRow{
					MediaPath: caption.MediaPath,
					Time:      caption.Time,
					Text:      caption.Text,
				})
				params.added[params.path][capTime] = true
				count++
			}
		}
	}
	return nearby
}

// getCaptionsWithContext fetches captions matching a query along with 2 captions before and after each match
func (c *Server) getCaptionsWithContext(
	ctx context.Context,
	queries *database.Queries,
	params CaptionsQueryParams,
) ([]database.SearchCaptionsRow, error) {
	// First, get the matching captions with media type filters.
	captionParams := database.SearchCaptionsParams{
		Query:     params.QueryStr,
		VideoOnly: params.VideoOnly,
		AudioOnly: params.AudioOnly,
		ImageOnly: params.ImageOnly,
		TextOnly:  params.TextOnly,
		Limit:     params.Limit,
	}
	var matches []database.SearchCaptionsRow
	var err error
	if params.UseFTS {
		matches, err = queries.SearchCaptions(ctx, captionParams)
	} else {
		matches, err = queries.SearchCaptionsSubstring(ctx, captionParams)
	}
	if err != nil {
		return nil, err
	}

	// Apply in-memory ranking for better relevance
	database.RankCaptionsResults(matches, params.QueryStr)

	if len(matches) == 0 {
		return matches, nil
	}

	allCaptions := c.fetchAllCaptionsForPaths(ctx, queries, matches)

	// Create a set of match times for each path
	matchTimes := make(map[string]map[float64]bool)
	for _, m := range matches {
		if matchTimes[m.MediaPath] == nil {
			matchTimes[m.MediaPath] = make(map[float64]bool)
		}
		if m.Time.Valid {
			matchTimes[m.MediaPath][m.Time.Float64] = true
		}
	}

	var result []database.SearchCaptionsRow
	added := make(map[string]map[float64]bool)

	for _, m := range matches {
		if !m.Time.Valid {
			continue
		}
		matchTime := m.Time.Float64
		path := m.MediaPath

		if added[path] == nil {
			added[path] = make(map[float64]bool)
		}

		// Add the match itself
		if !added[path][matchTime] {
			result = append(result, m)
			added[path][matchTime] = true
		}

		// Find 2 captions before
		result = append(result, c.findNearbyCaptions(nearbyCaptionsParams{
			path:        path,
			matchTime:   matchTime,
			allCaptions: allCaptions,
			matchTimes:  matchTimes,
			added:       added,
			isBefore:    true,
		})...)
		// Find 2 captions after
		result = append(result, c.findNearbyCaptions(nearbyCaptionsParams{
			path:        path,
			matchTime:   matchTime,
			allCaptions: allCaptions,
			matchTimes:  matchTimes,
			added:       added,
			isBefore:    false,
		})...)
	}

	// Sort by media_path and time
	sort.Slice(result, func(i, j int) bool {
		if result[i].MediaPath != result[j].MediaPath {
			return result[i].MediaPath < result[j].MediaPath
		}
		return result[i].Time.Float64 < result[j].Time.Float64
	})

	return result, nil
}

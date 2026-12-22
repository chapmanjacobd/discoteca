// Package ingest imports media files into a Discoteca database.
package ingest

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/chapmanjacobd/discoteca/internal/db"
	"github.com/chapmanjacobd/discoteca/internal/logging"
	"github.com/chapmanjacobd/discoteca/internal/metadata"
)

// ImportFiles extracts metadata from paths and upserts the results into dbPath.
// Files that cannot be probed are skipped while database maintenance failures
// are logged after the media rows have been written.
func ImportFiles(ctx context.Context, dbPath string, paths []string) (int, error) {
	if strings.TrimSpace(dbPath) == "" {
		return 0, errors.New("no target database was selected")
	}

	sqlDB, queries, err := db.ConnectWithInit(ctx, dbPath)
	if err != nil {
		return 0, fmt.Errorf("failed to open target database: %w", err)
	}
	defer sqlDB.Close()

	mediaBatch := make([]db.UpsertMediaParams, 0, len(paths))
	captionBatch := make([]db.InsertCaptionParams, 0, len(paths))
	for _, path := range paths {
		extracted, extractErr := metadata.Extract(ctx, path, metadata.ExtractOptions{ScanSubtitles: true})
		if extractErr != nil {
			logging.Log.Warn("Failed to import media", "path", path, "error", extractErr)
			continue
		}
		mediaBatch = append(mediaBatch, extracted.Media)
		captionBatch = append(captionBatch, extracted.Captions...)
	}
	if len(mediaBatch) == 0 {
		return 0, nil
	}

	if err := queries.BulkUpsertMedia(ctx, mediaBatch); err != nil {
		return 0, fmt.Errorf("failed to upsert media: %w", err)
	}
	if err := queries.BulkInsertCaptions(ctx, captionBatch); err != nil {
		return 0, fmt.Errorf("failed to insert captions: %w", err)
	}

	if err := db.RebuildFTS(ctx, sqlDB, dbPath); err != nil {
		logging.Log.Warn("Failed to rebuild FTS after import", "error", err)
	}
	if err := db.RefreshFolderStats(ctx, sqlDB); err != nil {
		logging.Log.Warn("Failed to refresh folder_stats after import", "error", err)
	}
	return len(mediaBatch), nil
}

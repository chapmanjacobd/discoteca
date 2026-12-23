package db

import "context"

// CalibreMetadataRow is a cached on-demand metadata view stored for a media
// path imported from a Calibre library.
type CalibreMetadataRow struct {
	MediaPath     string
	SourceLibrary string
	CalibreBookID int64
	Details       string
	UpdatedAt     int64
}

// UpsertCalibreMetadataParams are parameters for storing a cached metadata
// view row.
type UpsertCalibreMetadataParams struct {
	MediaPath     string
	SourceLibrary string
	CalibreBookID int64
	Details       string
	UpdatedAt     int64
}

// GetCalibreMetadata retrieves the cached metadata view for a media path.
func (q *Queries) GetCalibreMetadata(ctx context.Context, mediaPath string) (CalibreMetadataRow, error) {
	const query = `
		SELECT media_path, source_library, calibre_book_id, details, updated_at
		FROM calibre_metadata
		WHERE media_path = ?`
	var row CalibreMetadataRow
	err := q.db.QueryRowContext(ctx, query, mediaPath).Scan(
		&row.MediaPath,
		&row.SourceLibrary,
		&row.CalibreBookID,
		&row.Details,
		&row.UpdatedAt,
	)
	return row, err
}

// ReplaceCalibreMetadata replaces every cached metadata row for sourceLibrary.
// Callers should run this in a transaction with the associated media upserts.
func (q *Queries) ReplaceCalibreMetadata(
	ctx context.Context,
	sourceLibrary string,
	items []UpsertCalibreMetadataParams,
) error {
	if _, err := q.db.ExecContext(
		ctx,
		`DELETE FROM calibre_metadata WHERE source_library = ?`,
		sourceLibrary,
	); err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}

	stmt, err := q.db.PrepareContext(ctx, `
		INSERT INTO calibre_metadata (media_path, source_library, calibre_book_id, details, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(media_path) DO UPDATE SET
			source_library = excluded.source_library,
			calibre_book_id = excluded.calibre_book_id,
			details = excluded.details,
			updated_at = excluded.updated_at`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, item := range items {
		if _, err := stmt.ExecContext(
			ctx,
			item.MediaPath,
			item.SourceLibrary,
			item.CalibreBookID,
			item.Details,
			item.UpdatedAt,
		); err != nil {
			return err
		}
	}
	return nil
}

// DeleteCalibreMetadata removes cached metadata rows for a library when no
// imported items remain.
func (q *Queries) DeleteCalibreMetadata(ctx context.Context, sourceLibrary string) error {
	_, err := q.db.ExecContext(
		ctx,
		`DELETE FROM calibre_metadata WHERE source_library = ?`,
		sourceLibrary,
	)
	return err
}

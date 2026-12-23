package models

// MetadataDetails is a read-only, on-demand metadata view for a single media
// item. It is kept separate from Media so the default media cards, folder
// navigation, and filters do not grow every catalog field.
type MetadataDetails struct {
	Path     string `json:"path"`
	DB       string `json:"db,omitempty"`
	ReadOnly bool   `json:"read_only"`

	Title       string   `json:"title,omitempty"`
	Format      string   `json:"format,omitempty"`
	Authors     []string `json:"authors,omitempty"`
	Series      string   `json:"series,omitempty"`
	SeriesIndex *float64 `json:"series_index,omitempty"`
	Publisher   string   `json:"publisher,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Language    string   `json:"language,omitempty"`
	Rating      *float64 `json:"rating,omitempty"`
	Description string   `json:"description,omitempty"`

	Identifiers map[string]string    `json:"identifiers,omitempty"`
	Publication *PublicationMetadata `json:"publication,omitempty"`
	Formats     []FormatDetails      `json:"formats,omitempty"`

	SourceLibrary string `json:"source_library,omitempty"`
	CalibreBookID int64  `json:"calibre_book_id,omitempty"`
	UpdatedAt     int64  `json:"updated_at,omitempty"`
}

// PublicationMetadata preserves the publication fields stored by a source
// catalog such as Calibre.
type PublicationMetadata struct {
	PubDate string `json:"pubdate,omitempty"`
	Added   string `json:"added,omitempty"`
	UUID    string `json:"uuid,omitempty"`
}

// FormatDetails describes one file format available for an item.
type FormatDetails struct {
	Format string `json:"format"`
	Path   string `json:"path"`
	Size   *int64 `json:"size,omitempty"`
}

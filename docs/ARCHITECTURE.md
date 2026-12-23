# Architecture

discoteca is organized by domain. Packages point inward: the CLI and HTTP
server depend on domain packages, and domain packages depend on the database,
models, and small shared helpers. Nothing in `internal/models` imports
`internal/db`; persistence converts rows with `db.Media.ToModel()`.

## Product scope

Discoteca is intended to provide a simple, read-first library experience.
These are deliberate non-goals:

- Keep the interface simple rather than reproducing every Calibre-Web
  configuration and administration screen.
- Minimize configuration options by choosing sensible defaults.
- Prioritize browsing, searching, reading, and downloading over write-heavy
  workflows.
- Do not create a special multi-format book experience. Folders remain the
  primary grouping and navigation model.
- Do not put every Calibre field into the default cards, lists, or filters.
  Formats, authors, series/index, publisher, tags, language, rating,
  description, identifiers, and publication metadata are on-demand views.
- Do not provide direct metadata editing or manual ebook-conversion tools.
  Calibre remains the source of truth for ebook metadata and conversion.
- Do not add service-specific integrations when a generic mechanism can solve
  the problem, such as Calibre for ebook management or rclone for remote
  storage.

## Packages

| Package | Responsibility |
| --- | --- |
| `cmd/disco` | Process entry point, kong CLI wiring, profiling. |
| `internal/commands` | One file per CLI command; no HTTP handlers. |
| `internal/server` | HTTP server lifecycle, routing, flags parsing, and API handlers. |
| `internal/query` | SQL/filter/sort construction, FTS syntax, and aggregation entry points. |
| `internal/aggregate` | In-memory grouping, statistics, and similarity logic. |
| `internal/db` | SQLite connections, schema/migrations, row types, and queries. |
| `internal/db/schema` | Embedded SQL schema files. |
| `internal/models` | Shared domain and API types plus CLI flag definitions. |
| `internal/metadata` | ffprobe-driven media metadata extraction. |
| `internal/calibre` | Read-only Calibre library catalog and file discovery. |
| `internal/downloader` | lb/lb-wrapper download jobs and post-download import. |
| `internal/fs` | Filesystem walking and media discovery. |
| `internal/history` | Playback history persistence. |
| `internal/categorize` | Keyword-to-category matching shared by CLI and server. |
| `internal/media` | Media probing, playback (mpv), transcoding, images, and subtitles. |
| `internal/reading` | Document text extraction, word counts, RSVP, and TTS. |
| `internal/textutil` | String, path-token, and corpus processing. |
| `internal/formatutil` | Human-readable sizes/durations/dates and date parsing. |
| `internal/fileutil` | Filesystem, hashing, process, and terminal I/O helpers. |
| `internal/selfupdate` | Release checking, download, and version information. |
| `internal/config` | Platform-specific configuration and cache paths. |
| `internal/logging` | Process-wide structured logger. |
| `internal/pathutil` | Cross-platform path splitting and joining. |
| `internal/utils` | Small generic numeric, range, nullable-SQL, and iterator helpers. |
| `internal/shellquote` | POSIX shell quoting. |
| `internal/testutils` | Shared test fixtures. |
| `web` | Embedded frontend assets. |

## On-demand metadata views

Calibre is the source of truth for imported ebook metadata. `internal/calibre`
reads the catalog read-only, and the import refreshes a local read-only
snapshot in the `calibre_metadata` table from the catalog fields (formats,
authors, series/index, publisher, tags, language, rating, description,
identifiers, and publication metadata). The `GET /api/metadata/details`
response reads that snapshot, falling back to basic media fields for non-catalog
items. It never writes back to Calibre, remains available with
`disco serve --read-only`, and keeps those fields out of default media cards,
folder navigation, search controls, and filters. The web metadata modal loads
the view only when the user opens details.

## Read-only OPDS catalog

`GET /opds` exposes a navigable, read-only OPDS 1.2 catalog using the same
library databases, media filters, folder paths, and category/language queries
as the web UI. The root feed links to folders, categories, OpenSearch
(`/opds/search.xml`), search results (`/opds/search`), and item detail
(`/opds/item?path=...`). Feeds are paginated with stable offset continuation
links. Acquisition links point directly to `/api/raw` for every available
format, thumbnails use `/api/thumbnail`, and on-demand Calibre metadata
(authors, series, tags, language, rating, description, identifiers, and
publication metadata) is included when cached. No OPDS endpoint writes to a
database or to Calibre.

## Reader parity

The document viewer uses format-specific read-only paths: PDFs are served
directly, TXT/Markdown and single HTML/XHTML files are rendered without
requiring an external converter, CBZ comics are read natively, and CBR comics
use `unrar`/`unar`. Other ebook formats (EPUB, MOBI, AZW3, FB2, DjVu, DOCX,
ODT, RTF) use calibre's `ebook-convert`. Converted documents and comics are
served through a TOC wrapper with page/chapter navigation, and all document and
asset requests require the file to be present in a configured database and
remain within the document directory. Reading progress is stored through
`/api/document-progress` and the local fallback, separate from playback
progress. Unsupported extensions return 415, malformed documents return 422,
and a missing converter or comic extractor returns 501 with an explicit
message.

## Dependency rules

- `models` must not import `db`.
- In production code, `commands` and `server` must not import each other.
- Domain packages must not import `commands` or `server`.
- `logging` owns the logger; do not add per-package loggers or `models.Log`.
- Keep tests next to the package they exercise. Name test files after the
  behavior, not a project phase.

## Build tags

SQLite FTS5 support is enabled with `-tags fts5`, which is the default in the
`Makefile` targets.

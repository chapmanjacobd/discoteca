# discoteca

Golang implementation of xklb/library

## Quick Start

```bash
go install -tags fts5 github.com/chapmanjacobd/discoteca/cmd/disco@latest

disco database add library.db ./audio
disco database add library.db ./video --scan-subtitles
disco database import calibre library.db --calibre-web-dir ~/calibre-web
disco serve library.db
```

## Downloads

Paste an http(s) URL into the search bar and click the download button. Downloads use `lb`, or `lb-wrapper` when `lb` is unavailable. Set `--download-command` to choose a command and `--download-dir` to change the output directory. Downloaded files are imported into the selected database automatically. Downloads are disabled with `--read-only`.

## Uploads

Uploads are disabled unless an upload directory is configured:

```bash
disco serve library.db --upload-dir ./uploads
curl -F file=@movie.mp4 http://127.0.0.1:5555/api/upload
curl http://127.0.0.1:5555/api/upload
```

Send one file as the `file` field in a `multipart/form-data` `POST` to `/api/upload`; use `?db=/path/to/library.db` to select a database, or omit it to use the first configured database. The file is streamed to the upload directory and imported asynchronously. `GET /api/upload` returns the current or most recent upload status. One upload runs at a time and each file is limited to 50 GiB. There is no upload format allowlist; files unsupported by metadata extraction remain in the upload directory with an import count of zero. Uploads are disabled with `--read-only`.

## Screenshots

### Grid View

![Grid View](docs/screenshots/search-results.png)

### Group View

![Group View](docs/screenshots/group-view.png)

### Details View

![Details View](docs/screenshots/home-details-view.png)

### Disk Usage View

![Disk Usage View](docs/screenshots/disk-usage-view.png)

### Video Player

![Video Player](docs/screenshots/video-player.png)

### Audio Player

![Audio Player](docs/screenshots/audio-player.png)

### EPUB Viewer

![EPUB Viewer](docs/screenshots/epub-viewer.png)

### Settings Modal

![Settings Modal](docs/screenshots/settings-modal.png)

## Requirements

- Go 1.27.4 or newer to build from source
- SQLite **3.37.0 or newer** (required by the schema; pre-built binaries bundle SQLite)
- The `fts5` build tag (required for full-text search)

## Optional dependencies

### Core Media Features

- `ffmpeg` - Media transcoding, streaming, duration detection, subtitle extraction, image conversion
- `mpv` - Playback control, keyboard shortcuts, playlist management

### Document & Ebook Support

- `calibre` - Ebook conversion (mobi, azw, fb2, djvu, old Office formats)
- `poppler-utils` - PDF text extraction (`pdftotext`) and thumbnails (`pdftoppm`)
- `unrtf` - RTF document text extraction
- `ghostscript` - PostScript text extraction (`ps2ascii`, `pstotext`)

### OCR & Image Processing

- `tesseract` - OCR text extraction from images (ingest scanning)
- `paddleocr` - Advanced OCR with better accuracy on complex layouts (optional, requires Python)
- `imagemagick` - Image format conversion and manipulation

### Speech Recognition

- `vosk` + `python3` - Speech-to-text extraction from audio/video (offline, lightweight)
- `whisper` (openai-whisper) - High-accuracy speech-to-text (optional, requires Python, GPU recommended)

### Archive & Legacy Formats

- `catdoc` - Old Microsoft Office formats (.doc, .xls, .ppt)
- `xls2csv` - Excel .xls spreadsheet extraction
- `unar` or `p7zip-full` - 7-Zip archive listing (`7z`)
- `unar` or `unrar` - RAR archive listing and CBR extraction
- `chmextractor` or `libmspack-tools` - CHM help file extraction

### Accessibility & TTS

- `espeak-ng` - Text-to-speech generation

### Web & Proxy

- `kiwix-serve` or `zimantic` - ZIM file serving and search (Wikipedia offline)

### Sandboxing

- `bubblewrap` (Linux) - Per-tool filesystem, network, and PID sandbox for external media, document, archive, and OCR parsers; `unshare` is a weaker fallback

See [INSTALL.md](docs/INSTALL.md) for installation instructions on your platform.
See [DEPLOYMENT.md](docs/DEPLOYMENT.md) for systemd, nginx, and URL-prefix setup.

## Pre-built Binaries

Download from [GitHub Releases](https://github.com/chapmanjacobd/discoteca/releases) for:
- **Linux**: amd64, arm64
- **Windows**: amd64
- **macOS**: amd64, arm64 (Apple Silicon)

## Build from Source

```bash
git clone https://github.com/chapmanjacobd/discoteca.git
cd discoteca
go build -tags "fts5" -o disco ./cmd/disco
```

## Usage

Commands are organized by workflow. Nested paths are canonical; the shorter flat command name remains available as an alias.
For example, `disco database add` and `disco add` run the same command.

## Calibre library refresh

`disco database import calibre` is a repeatable, read-only refresh workflow. Calibre remains the source of truth: each run imports all available formats and metadata, updates changed rows, and marks media from that library as deleted when files are missing or formats are removed (disable with `--no-prune`). Each imported row retains its source library association, so refreshing one Calibre library does not disturb media from another library or unrelated media. Repeated refreshes are idempotent.

The default media cards, folder navigation, search controls, and filters are unchanged. Richer catalog fields (formats, authors, series and series index, publisher, tags, language, rating, description, identifiers, and publication metadata) are available on demand from the metadata modal's `Show details` button or `GET /api/metadata/details?db=...&path=...`. The API reads a local read-only snapshot of the imported catalog fields that is refreshed from Calibre on each import, and it never writes back to Calibre. The details view remains available with `disco serve --read-only`.

## Reader and OPDS catalog

The document viewer opens PDFs directly, renders TXT/Markdown and single HTML/XHTML files without an external converter, reads CBZ comics natively, and uses `unrar`/`unar` for CBR comics. Other ebook formats use calibre. Converted documents and comics get chapter or page navigation, and reading progress is saved through `/api/document-progress` plus a local fallback (read-only mode keeps local progress only). Document and asset requests are limited to files in configured databases and their document directories. Unsupported formats return 415, malformed documents return 422, and a missing converter or comic extractor returns 501.

`GET /opds` serves a read-only OPDS 1.2 catalog that reuses the same library databases, filters, folders, and categories as the web UI. It provides root navigation, folders, categories/languages, OpenSearch (`/opds/search.xml`), paginated search results (`/opds/search`), and item detail/acquisition (`/opds/item?path=...`). Entries include available on-demand metadata, thumbnails, stable continuation links, and direct acquisition links for every available format. OPDS never edits metadata or writes to Calibre.

## Commands

### Media collection

- `disco database add` - Add media to database
- `disco database import calibre` - Import a Calibre library into a database
- `disco database import mpv-watchlater` - Import mpv watchlater files to history
- `disco database check` - Check for missing files and mark as deleted

### Playback

- `disco play video` - Watch videos with mpv
- `disco play audio` - Listen to audio with mpv
- `disco open` - Open files with default application
- `disco browse` - Open URLs in browser
- `disco playback now` - Show current mpv playback status
- `disco playback next` - Skip to next file in mpv
- `disco playback pause` - Toggle mpv pause state
- `disco playback seek` - Seek mpv playback
- `disco playback stop` - Stop mpv playback

### Search and reporting

- `disco print` - Print media information
- `disco search` - Search media using FTS
- `disco captions` - Search captions using FTS
- `disco database playlists` - List scan roots (playlists)
- `disco database stats` - Show library statistics
- `disco database history` - Show playback history
- `disco database history add` - Add paths to playback history

### Database management

- `disco database search` - Search arbitrary database table
- `disco database dedupe` - Dedupe similar media
- `disco database merge` - Merge multiple SQLite databases
- `disco database optimize` - Optimize database (VACUUM, ANALYZE, FTS optimize)
- `disco database repair` - Repair malformed database using sqlite3

### File and folder analysis

- `disco file check` - Check media files for corruption
- `disco file hash` - Calculate a hash based on small file segments
- `disco file similar` - Find similar files
- `disco folder similar` - Find similar folders
- `disco folder large` - Show big directories aggregation
- `disco folder categorize` - Auto-group media into categories

### Filesystem inspection

- `disco filesystem list` - Show information about files
- `disco filesystem usage` - Show disk usage aggregation

### Text processing

- `disco text sort regex` - Sort by splitting lines and sorting words
- `disco text sort cluster` - Group items by similarity

### Web

- `disco serve` - Start Web UI server

### Help and maintenance

- `disco readme` - Print README content
- `disco explode` - Create symlinks for all subcommands (busybox-style)
- `disco update` - Check for and install updates from GitHub
- `disco version` - Show version and build information

## Command reference

### database add

Add media to database

Flat alias: `disco add`

Examples:

```bash
$ disco database add my_videos.db ~/Videos
$ disco database add --video-only my_videos.db /mnt/media
```

<details><summary>All Options</summary>

```bash
$ disco database add --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  -p, --parallel
        Number of parallel extractors (default: CPU count * 4)
  --extract-text
        Extract full text from documents (PDF, EPUB, TXT, MD) for caption search
  --ocr
        Extract text from images using OCR (tesseract) for caption search
  --ocr-engine
        OCR engine to use
  --speech-recognition
        Extract speech-to-text from audio/video files for caption search
  --speech-recognition-engine
        Speech recognition engine to use
```

</details>

### database import calibre

Import a Calibre library into a database

Flat alias: `disco calibre-import`

Examples:

```bash
$ disco database import calibre my_videos.db --library ~/Calibre
$ disco database import calibre my_videos.db --calibre-web-dir ~/calibre-web
$ disco database import calibre my_videos.db --library ~/Calibre --one-format
```

<details><summary>All Options</summary>

```bash
$ disco database import calibre --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  --library
        Calibre library directory or metadata.db
  --calibre-web-dir
        Calibre-Web directory containing app.db (reads config_calibre_dir)
  --format-priority
        Preferred formats in order for --one-format (default: epub,azw3,mobi,...)
  --one-format
        Import only the highest-priority format for each book (default imports all available formats)
  --include-missing
        Import formats recorded in Calibre even when the file is missing on disk
  --prune
        Mark removed Calibre media as deleted (disable with --no-prune)
  --no-prune
        Do not mark media missing from the Calibre catalog as deleted
  --probe-media
        Run ffprobe on video and audio files (disable with --probe-media=false)
```

</details>

### database import mpv-watchlater

Import mpv watchlater files to history

Flat alias: `disco mpv-watchlater`

<details><summary>All Options</summary>

```bash
$ disco database import mpv-watchlater --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  --hide-deleted
        Exclude deleted files from results
  --only-deleted
        Include only deleted files in results
  --watch-later-dir
        Mpv watch_later directory
```

</details>

### database check

Check for missing files and mark as deleted

Flat alias: `disco check`

Examples:

```bash
$ disco database check my_videos.db ~/Videos
```

<details><summary>All Options</summary>

```bash
$ disco database check --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --dry-run
        Don't actually mark files as deleted
```

</details>

### play video

Watch videos with mpv

Flat alias: `disco watch`

Examples:

```bash
$ disco play video my_videos.db
$ disco play video my_videos.db -r --limit 10
$ disco play video my_videos.db --size '>1GB'
```

<details><summary>All Options</summary>

```bash
$ disco play video --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -q, --query
        Raw SQL query (overrides all query building)
  -L, --limit
        Limit results per database
  -a, --all
        Return all results (no limit)
  --offset
        Skip N results
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  --hide-deleted
        Exclude deleted files from results
  --only-deleted
        Include only deleted files in results
  -u, --sort-by
        Sort by field (default, path, or a column)
  -V, --reverse
        Reverse sort order
  -n, --nat-sort
        Use natural sorting
  -r, --random
        Random order
  -k, --re-rank
        Add key/value pairs re-rank sorting by multiple attributes (COLUMN=WEIGHT)
  -c, --columns
        Columns to display
  -j, --json
        Output results as JSON
  --summarize
        Print aggregate statistics
  --fts
        Use FTS5 full-text search
  --fts-table
        FTS table name
  --no-fts
        Disable full-text search, use substring search only
  -R, --related
        Find media related to the first result
  -O, --play-in-order
        Play media in order
  --no-play-in-order
        Don't play media in order
  --loop
        Loop playback
  -M, --mute
        Start playback muted
  --override-player
        Override default player (e.g. --player 'vlc')
  --start
        Start playback at specific time/percentage
  --end
        Stop playback at specific time/percentage
  --volume
        Set initial volume (0-100)
  --fullscreen
        Start in fullscreen
  --no-subtitles
        Disable subtitles
  --subtitle-mix
        Probability to play no-subtitle content
  -4, --interdimensional-cable
        Duration to play (in seconds) while changing the channel
  --speed
        Playback speed
  --save-playhead
        Save playback position on quit
  --mpv-socket
        Mpv socket path
  --watch-later-dir
        Mpv watch_later directory
  --player-args-sub
        Player arguments for videos with subtitles
  --player-args-no-sub
        Player arguments for videos without subtitles
  --cast
        Cast to chromecast groups
  --cast-device
        Chromecast device name
  --cast-with-local
        Play music locally at the same time as chromecast
  --cmd-0
        Command to run if mpv exits with code 0
  --cmd-1
        Command to run if mpv exits with code 1
  --cmd-2
        Command to run if mpv exits with code 2
  --cmd-3
        Command to run if mpv exits with code 3
  --cmd-4
        Command to run if mpv exits with code 4
  --cmd-5
        Command to run if mpv exits with code 5
  --cmd-6
        Command to run if mpv exits with code 6
  --cmd-7
        Command to run if mpv exits with code 7
  --cmd-8
        Command to run if mpv exits with code 8
  --cmd-9
        Command to run if mpv exits with code 9
  --cmd-10
        Command to run if mpv exits with code 10
  --cmd-11
        Command to run if mpv exits with code 11
  --cmd-12
        Command to run if mpv exits with code 12
  --cmd-13
        Command to run if mpv exits with code 13
  --cmd-14
        Command to run if mpv exits with code 14
  --cmd-15
        Command to run if mpv exits with code 15
  --cmd-20
        Command to run if mpv exits with code 20
  --cmd-127
        Command to run if mpv exits with code 127
  -I, --interactive
        Interactive decision making after playback
  --trash
        Trash files after action
  --post-action
        Post-action: none, delete, mark-deleted, move, copy
  --delete-files
        Delete files after action
  --delete-rows
        Delete rows from database
  --mark-deleted
        Mark as deleted in database
  --move-to
        Move files to directory
  --copy-to
        Copy files to directory
  --action-limit
        Stop after N files
  --action-size
        Stop after N bytes (e.g., 10GB)
  --track-history
        Track playback history
```

</details>

### play audio

Listen to audio with mpv

Flat alias: `disco listen`

Examples:

```bash
$ disco play audio my_music.db
$ disco play audio my_music.db --random
```

<details><summary>All Options</summary>

```bash
$ disco play audio --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -q, --query
        Raw SQL query (overrides all query building)
  -L, --limit
        Limit results per database
  -a, --all
        Return all results (no limit)
  --offset
        Skip N results
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  --hide-deleted
        Exclude deleted files from results
  --only-deleted
        Include only deleted files in results
  -u, --sort-by
        Sort by field (default, path, or a column)
  -V, --reverse
        Reverse sort order
  -n, --nat-sort
        Use natural sorting
  -r, --random
        Random order
  -k, --re-rank
        Add key/value pairs re-rank sorting by multiple attributes (COLUMN=WEIGHT)
  -c, --columns
        Columns to display
  -j, --json
        Output results as JSON
  --summarize
        Print aggregate statistics
  --fts
        Use FTS5 full-text search
  --fts-table
        FTS table name
  --no-fts
        Disable full-text search, use substring search only
  -R, --related
        Find media related to the first result
  -O, --play-in-order
        Play media in order
  --no-play-in-order
        Don't play media in order
  --loop
        Loop playback
  -M, --mute
        Start playback muted
  --override-player
        Override default player (e.g. --player 'vlc')
  --start
        Start playback at specific time/percentage
  --end
        Stop playback at specific time/percentage
  --volume
        Set initial volume (0-100)
  --fullscreen
        Start in fullscreen
  --no-subtitles
        Disable subtitles
  --subtitle-mix
        Probability to play no-subtitle content
  -4, --interdimensional-cable
        Duration to play (in seconds) while changing the channel
  --speed
        Playback speed
  --save-playhead
        Save playback position on quit
  --mpv-socket
        Mpv socket path
  --watch-later-dir
        Mpv watch_later directory
  --player-args-sub
        Player arguments for videos with subtitles
  --player-args-no-sub
        Player arguments for videos without subtitles
  --cast
        Cast to chromecast groups
  --cast-device
        Chromecast device name
  --cast-with-local
        Play music locally at the same time as chromecast
  --cmd-0
        Command to run if mpv exits with code 0
  --cmd-1
        Command to run if mpv exits with code 1
  --cmd-2
        Command to run if mpv exits with code 2
  --cmd-3
        Command to run if mpv exits with code 3
  --cmd-4
        Command to run if mpv exits with code 4
  --cmd-5
        Command to run if mpv exits with code 5
  --cmd-6
        Command to run if mpv exits with code 6
  --cmd-7
        Command to run if mpv exits with code 7
  --cmd-8
        Command to run if mpv exits with code 8
  --cmd-9
        Command to run if mpv exits with code 9
  --cmd-10
        Command to run if mpv exits with code 10
  --cmd-11
        Command to run if mpv exits with code 11
  --cmd-12
        Command to run if mpv exits with code 12
  --cmd-13
        Command to run if mpv exits with code 13
  --cmd-14
        Command to run if mpv exits with code 14
  --cmd-15
        Command to run if mpv exits with code 15
  --cmd-20
        Command to run if mpv exits with code 20
  --cmd-127
        Command to run if mpv exits with code 127
  -I, --interactive
        Interactive decision making after playback
  --trash
        Trash files after action
  --post-action
        Post-action: none, delete, mark-deleted, move, copy
  --delete-files
        Delete files after action
  --delete-rows
        Delete rows from database
  --mark-deleted
        Mark as deleted in database
  --move-to
        Move files to directory
  --copy-to
        Copy files to directory
  --action-limit
        Stop after N files
  --action-size
        Stop after N bytes (e.g., 10GB)
  --track-history
        Track playback history
```

</details>

### open

Open files with default application

<details><summary>All Options</summary>

```bash
$ disco open --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  -u, --sort-by
        Sort by field (default, path, or a column)
  -V, --reverse
        Reverse sort order
  -n, --nat-sort
        Use natural sorting
  -r, --random
        Random order
  -k, --re-rank
        Add key/value pairs re-rank sorting by multiple attributes (COLUMN=WEIGHT)
  --trash
        Trash files after action
  --post-action
        Post-action: none, delete, mark-deleted, move, copy
  --delete-files
        Delete files after action
  --delete-rows
        Delete rows from database
  --mark-deleted
        Mark as deleted in database
  --move-to
        Move files to directory
  --copy-to
        Copy files to directory
  --action-limit
        Stop after N files
  --action-size
        Stop after N bytes (e.g., 10GB)
  --track-history
        Track playback history
```

</details>

### browse

Open URLs in browser

<details><summary>All Options</summary>

```bash
$ disco browse --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  -u, --sort-by
        Sort by field (default, path, or a column)
  -V, --reverse
        Reverse sort order
  -n, --nat-sort
        Use natural sorting
  -r, --random
        Random order
  -k, --re-rank
        Add key/value pairs re-rank sorting by multiple attributes (COLUMN=WEIGHT)
  --browser
        Browser to use
```

</details>

### playback now

Show current mpv playback status

Flat alias: `disco now`

<details><summary>All Options</summary>

```bash
$ disco playback now --help

Flags:
  --mpv-socket
        Mpv socket path
  --cast-device
        Chromecast device name
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
```

</details>

### playback next

Skip to next file in mpv

Flat alias: `disco next`

<details><summary>All Options</summary>

```bash
$ disco playback next --help

Flags:
  --mpv-socket
        Mpv socket path
  --cast-device
        Chromecast device name
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
```

</details>

### playback pause

Toggle mpv pause state

Flat alias: `disco pause`

<details><summary>All Options</summary>

```bash
$ disco playback pause --help

Flags:
  --mpv-socket
        Mpv socket path
  --cast-device
        Chromecast device name
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
```

</details>

### playback seek

Seek mpv playback

Flat alias: `disco seek`

<details><summary>All Options</summary>

```bash
$ disco playback seek --help

Flags:
  --mpv-socket
        Mpv socket path
  --cast-device
        Chromecast device name
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
```

</details>

### playback stop

Stop mpv playback

Flat alias: `disco stop`

<details><summary>All Options</summary>

```bash
$ disco playback stop --help

Flags:
  --mpv-socket
        Mpv socket path
  --cast-device
        Chromecast device name
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
```

</details>

### print

Print media information

Examples:

```bash
$ disco print my_videos.db
$ disco print my_videos.db -u size --reverse
$ disco print my_videos.db --big-dirs -u count
```

<details><summary>All Options</summary>

```bash
$ disco print --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -q, --query
        Raw SQL query (overrides all query building)
  -L, --limit
        Limit results per database
  -a, --all
        Return all results (no limit)
  --offset
        Skip N results
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  --hide-deleted
        Exclude deleted files from results
  --only-deleted
        Include only deleted files in results
  -u, --sort-by
        Sort by field (default, path, or a column)
  -V, --reverse
        Reverse sort order
  -n, --nat-sort
        Use natural sorting
  -r, --random
        Random order
  -k, --re-rank
        Add key/value pairs re-rank sorting by multiple attributes (COLUMN=WEIGHT)
  -c, --columns
        Columns to display
  -j, --json
        Output results as JSON
  --summarize
        Print aggregate statistics
  -B, --big-dirs
        Aggregate by parent directory
  --file-counts
        Filter by number of files in directory (e.g., >5, 10%1)
  --group-by-extensions
        Group by file extensions
  --group-by-size
        Group by size buckets
  --group-by-parent
        Group media by parent directory with counts and totals
  -D, --depth
        Aggregate at specific directory depth
  --min-depth
        Minimum depth for aggregation
  --max-depth
        Maximum depth for aggregation
  --parents
        Include parent directories in aggregation
  --folders-only
        Only show folders
  --files-only
        Only show files
  --folder-sizes
        Filter folders by total size
  --regex-sort
        Sort by splitting lines and sorting words
  --regexs
        Regex patterns for line splitting
  --word-sorts
        Word sorting strategies
  --line-sorts
        Line sorting strategies
  --preprocess
        Remove junk common to filenames and URLs
  --stop-words
        List of words to ignore
  --duplicates
        Filter for duplicate words (true/false)
  --unique-only
        Filter for unique words (true/false)
  --fts
        Use FTS5 full-text search
  --fts-table
        FTS table name
  --no-fts
        Disable full-text search, use substring search only
  -R, --related
        Find media related to the first result
```

</details>

### search

Search media using FTS

Examples:

```bash
$ disco search my_videos.db --search matrix
$ disco search my_videos.db --search cyberpunk --video-only
```

<details><summary>All Options</summary>

```bash
$ disco search --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -q, --query
        Raw SQL query (overrides all query building)
  -L, --limit
        Limit results per database
  -a, --all
        Return all results (no limit)
  --offset
        Skip N results
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  --hide-deleted
        Exclude deleted files from results
  --only-deleted
        Include only deleted files in results
  -u, --sort-by
        Sort by field (default, path, or a column)
  -V, --reverse
        Reverse sort order
  -n, --nat-sort
        Use natural sorting
  -r, --random
        Random order
  -k, --re-rank
        Add key/value pairs re-rank sorting by multiple attributes (COLUMN=WEIGHT)
  -c, --columns
        Columns to display
  -j, --json
        Output results as JSON
  --summarize
        Print aggregate statistics
  --fts
        Use FTS5 full-text search
  --fts-table
        FTS table name
  --no-fts
        Disable full-text search, use substring search only
  -R, --related
        Find media related to the first result
```

</details>

### captions

Search captions using FTS

Flat alias: `disco search-captions`

<details><summary>All Options</summary>

```bash
$ disco captions --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  --fts
        Use FTS5 full-text search
  --fts-table
        FTS table name
  --no-fts
        Disable full-text search, use substring search only
  -R, --related
        Find media related to the first result
  --video-only
        Only search video captions
  --audio-only
        Only search audio captions
  --image-only
        Only search image captions
  --text-only
        Only search text captions
  -O, --play-in-order
        Play media in order
  --no-play-in-order
        Don't play media in order
  --loop
        Loop playback
  -M, --mute
        Start playback muted
  --override-player
        Override default player (e.g. --player 'vlc')
  --start
        Start playback at specific time/percentage
  --end
        Stop playback at specific time/percentage
  --volume
        Set initial volume (0-100)
  --fullscreen
        Start in fullscreen
  --no-subtitles
        Disable subtitles
  --subtitle-mix
        Probability to play no-subtitle content
  -4, --interdimensional-cable
        Duration to play (in seconds) while changing the channel
  --speed
        Playback speed
  --save-playhead
        Save playback position on quit
  --mpv-socket
        Mpv socket path
  --watch-later-dir
        Mpv watch_later directory
  --player-args-sub
        Player arguments for videos with subtitles
  --player-args-no-sub
        Player arguments for videos without subtitles
  --cast
        Cast to chromecast groups
  --cast-device
        Chromecast device name
  --cast-with-local
        Play music locally at the same time as chromecast
  --open
        Open results in media player
  --overlap
        Overlap in seconds for merging captions
  -L, --limit
        Limit results
  -a, --all
        Return all results (no limit)
  --offset
        Skip N merged captions
```

</details>

### database playlists

List scan roots (playlists)

Flat alias: `disco playlists`

<details><summary>All Options</summary>

```bash
$ disco database playlists --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -j, --json
        Output results as JSON
```

</details>

### database stats

Show library statistics

Flat alias: `disco stats`

<details><summary>All Options</summary>

```bash
$ disco database stats --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  --hide-deleted
        Exclude deleted files from results
  --only-deleted
        Include only deleted files in results
  --facet
        Time facet for --frequency (watched, deleted, created, modified); requires --frequency
  -f, --frequency
        Group statistics by time frequency (daily, weekly, monthly, quarterly, yearly, decadally, hourly, minutely)
  -j, --json
        Output results as JSON
```

</details>

### database history

Show playback history

Flat alias: `disco history`

Examples:

```bash
$ disco database history my_videos.db
$ disco database history my_videos.db --in-progress
```

<details><summary>All Options</summary>

```bash
$ disco database history --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -q, --query
        Raw SQL query (overrides all query building)
  -L, --limit
        Limit results per database
  -a, --all
        Return all results (no limit)
  --offset
        Skip N results
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  --hide-deleted
        Exclude deleted files from results
  --only-deleted
        Include only deleted files in results
  -u, --sort-by
        Sort by field (default, path, or a column)
  -V, --reverse
        Reverse sort order
  -n, --nat-sort
        Use natural sorting
  -r, --random
        Random order
  -k, --re-rank
        Add key/value pairs re-rank sorting by multiple attributes (COLUMN=WEIGHT)
  -c, --columns
        Columns to display
  -j, --json
        Output results as JSON
  --summarize
        Print aggregate statistics
  --delete-rows
        Delete matching history rows
```

</details>

### database history add

Add paths to playback history

Flat alias: `disco history-add`

<details><summary>All Options</summary>

```bash
$ disco database history add --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  --done
        Mark as done
```

</details>

### database search

Search arbitrary database table

Flat alias: `disco search-db`

<details><summary>All Options</summary>

```bash
$ disco database search --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  --search
        Search terms (space-separated for AND)
  -s, --include
        Include rows matching pattern
  -E, --exclude
        Exclude rows matching pattern
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  -L, --limit
        Limit printed rows (does not affect destructive actions)
  -a, --all
        Print all rows (no limit)
  --offset
        Skip N printed rows
  -j, --json
        Output results as JSON
  --delete-rows
        Delete matching rows
  --mark-deleted
        Mark matching rows as deleted
  --all-rows
        Allow --delete-rows/--mark-deleted without a predicate (whole table)
```

</details>

### database dedupe

Dedupe similar media

Flat alias: `disco dedupe`

Examples:

```bash
$ disco database dedupe my_videos.db
```

<details><summary>All Options</summary>

```bash
$ disco database dedupe --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  --hide-deleted
        Exclude deleted files from results
  --only-deleted
        Include only deleted files in results
  --audio
        Group by title + artist + album
  --extractor-id
        Group by webpath (extractor ID)
  --title-only
        Group by title
  --duration-only
        Group by duration
  --filesystem
        Group by size, then sample hash, then sha256
  --compare-dirs
        Require matching parent directories before grouping
  --basename
        Match by basename similarity
  --dirname
        Match by dirname similarity
  --min-similarity-ratio
        Filter out matches with less than this ratio (0.7-0.9)
  --dedupe-cmd
        Command to run for deduplication (rmlint-style: cmd duplicate keep)
  --hash-gap
        Gap between segments (0.0-1.0 as percentage of file size, or absolute bytes if >1)
  --hash-chunk-size
        Size of each segment to hash
  --hash-threads
        Number of threads to use for hashing a single file
  --trash
        Trash duplicates instead of deleting them
```

</details>

### database merge

Merge multiple SQLite databases

Flat alias: `disco merge-dbs`

<details><summary>All Options</summary>

```bash
$ disco database merge --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -t, --only-tables
        Comma separated specific table(s)
  --primary-keys
        Comma separated primary keys
  --business-keys
        Comma separated business keys
  --upsert
        Upsert rows on conflict
  --ignore
        Ignore rows on conflict (only-new-rows)
  --only-target-columns
        Only copy columns that exist in target
  --skip-columns
        Columns to skip during merge
  -w, --where
        SQL where clause(s) applied to the media table
  --where-table
        Per-table WHERE clause TABLE=CLAUSE (repeatable)
```

</details>

### database optimize

Optimize database (VACUUM, ANALYZE, FTS optimize)

Flat alias: `disco optimize`

Examples:

```bash
$ disco database optimize my_videos.db
```

<details><summary>All Options</summary>

```bash
$ disco database optimize --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
```

</details>

### database repair

Repair malformed database using sqlite3

Flat alias: `disco repair`

<details><summary>All Options</summary>

```bash
$ disco database repair --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
```

</details>

### file check

Check media files for corruption

Flat alias: `disco media-check`

<details><summary>All Options</summary>

```bash
$ disco file check --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --hide-deleted
        Exclude deleted files from results
  --only-deleted
        Include only deleted files in results
  --chunk-size
        Chunk size in seconds. If set, recommended to use >0.1 seconds
  --gap
        Width between chunks to skip. Values greater than 1 are treated as number of seconds
  --delete-corrupt
        Delete media whose corruption ratio is >= this value (e.g. 0.5 or 50%)
  --full-scan-if-corrupt
        Full scan as a second pass when the quick-scan corruption ratio is >= this value (e.g. 0.2 or 20%)
  --full-scan
        Decode the full media file
```

</details>

### file hash

Calculate a hash based on small file segments

Flat alias: `disco sample-hash`

<details><summary>All Options</summary>

```bash
$ disco file hash --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  --hash-gap
        Gap between segments (0.0-1.0 as percentage of file size, or absolute bytes if >1)
  --hash-chunk-size
        Size of each segment to hash
  --hash-threads
        Number of threads to use for hashing a single file
  -j, --json
        Output results as JSON
```

</details>

### file similar

Find similar files

Flat alias: `disco similar-files`

<details><summary>All Options</summary>

```bash
$ disco file similar --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  -c, --columns
        Columns to display
  -j, --json
        Output results as JSON
  --summarize
        Print aggregate statistics
  --similar
        Find similar files or folders
  --sizes-delta
        Size difference threshold (%)
  --counts-delta
        File count difference threshold (%)
  --durations-delta
        Duration difference threshold (%)
  --filter-names
        Cluster by name similarity
  --filter-sizes
        Cluster by size similarity
  --filter-counts
        Cluster by count similarity
  --filter-durations
        Cluster by duration similarity
  --total-sizes
        Compare total sizes (folders only)
  --total-durations
        Compare total durations (folders only)
  --name-full-path
        Match folder names using full paths
  --only-duplicates
        Only show duplicate items
  --only-originals
        Only show original items
```

</details>

### folder similar

Find similar folders

Flat alias: `disco similar-folders`

<details><summary>All Options</summary>

```bash
$ disco folder similar --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  -c, --columns
        Columns to display
  -j, --json
        Output results as JSON
  --summarize
        Print aggregate statistics
  --similar
        Find similar files or folders
  --sizes-delta
        Size difference threshold (%)
  --counts-delta
        File count difference threshold (%)
  --durations-delta
        Duration difference threshold (%)
  --filter-names
        Cluster by name similarity
  --filter-sizes
        Cluster by size similarity
  --filter-counts
        Cluster by count similarity
  --filter-durations
        Cluster by duration similarity
  --total-sizes
        Compare total sizes (folders only)
  --total-durations
        Compare total durations (folders only)
  --name-full-path
        Match folder names using full paths
  --only-duplicates
        Only show duplicate items
  --only-originals
        Only show original items
```

</details>

### folder large

Show big directories aggregation

Flat alias: `disco big-dirs`

Examples:

```bash
$ disco folder large my_videos.db
```

<details><summary>All Options</summary>

```bash
$ disco folder large --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -q, --query
        Raw SQL query (overrides all query building)
  -L, --limit
        Limit results per database
  -a, --all
        Return all results (no limit)
  --offset
        Skip N results
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  --hide-deleted
        Exclude deleted files from results
  --only-deleted
        Include only deleted files in results
  -u, --sort-by
        Sort by field (default, path, or a column)
  -V, --reverse
        Reverse sort order
  -n, --nat-sort
        Use natural sorting
  -r, --random
        Random order
  -k, --re-rank
        Add key/value pairs re-rank sorting by multiple attributes (COLUMN=WEIGHT)
  -c, --columns
        Columns to display
  -j, --json
        Output results as JSON
  --summarize
        Print aggregate statistics
  -B, --big-dirs
        Aggregate by parent directory
  --file-counts
        Filter by number of files in directory (e.g., >5, 10%1)
  --group-by-extensions
        Group by file extensions
  --group-by-size
        Group by size buckets
  --group-by-parent
        Group media by parent directory with counts and totals
  -D, --depth
        Aggregate at specific directory depth
  --min-depth
        Minimum depth for aggregation
  --max-depth
        Maximum depth for aggregation
  --parents
        Include parent directories in aggregation
  --folders-only
        Only show folders
  --files-only
        Only show files
  --folder-sizes
        Filter folders by total size
  --regex-sort
        Sort by splitting lines and sorting words
  --regexs
        Regex patterns for line splitting
  --word-sorts
        Word sorting strategies
  --line-sorts
        Line sorting strategies
  --preprocess
        Remove junk common to filenames and URLs
  --stop-words
        List of words to ignore
  --duplicates
        Filter for duplicate words (true/false)
  --unique-only
        Filter for unique words (true/false)
  --fts
        Use FTS5 full-text search
  --fts-table
        FTS table name
  --no-fts
        Disable full-text search, use substring search only
  -R, --related
        Find media related to the first result
```

</details>

### folder categorize

Auto-group media into categories

Flat alias: `disco categorize`

<details><summary>All Options</summary>

```bash
$ disco folder categorize --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -q, --query
        Raw SQL query (overrides all query building)
  -L, --limit
        Limit results per database
  -a, --all
        Return all results (no limit)
  --offset
        Skip N results
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  --hide-deleted
        Exclude deleted files from results
  --only-deleted
        Include only deleted files in results
  --trash
        Trash files after action
  --post-action
        Post-action: none, delete, mark-deleted, move, copy
  --delete-files
        Delete files after action
  --delete-rows
        Delete rows from database
  --mark-deleted
        Mark as deleted in database
  --move-to
        Move files to directory
  --copy-to
        Copy files to directory
  --action-limit
        Stop after N files
  --action-size
        Stop after N bytes (e.g., 10GB)
  --track-history
        Track playback history
  --other
        Analyze 'other' category to find potential new categories
  --full-path
        Use full path for categorization suggestions instead of just filename
```

</details>

### filesystem list

Show information about files

Flat alias: `disco files-info`

Examples:

```bash
$ disco filesystem list my_videos.db
```

<details><summary>All Options</summary>

```bash
$ disco filesystem list --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  -j, --json
        Output results as JSON
```

</details>

### filesystem usage

Show disk usage aggregation

Flat alias: `disco disk-usage`

Examples:

```bash
$ disco filesystem usage my_videos.db
$ disco filesystem usage my_videos.db --depth 2
```

<details><summary>All Options</summary>

```bash
$ disco filesystem usage --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -q, --query
        Raw SQL query (overrides all query building)
  -L, --limit
        Limit results per database
  -a, --all
        Return all results (no limit)
  --offset
        Skip N results
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  --hide-deleted
        Exclude deleted files from results
  --only-deleted
        Include only deleted files in results
  -u, --sort-by
        Sort by field (default, path, or a column)
  -V, --reverse
        Reverse sort order
  -n, --nat-sort
        Use natural sorting
  -r, --random
        Random order
  -k, --re-rank
        Add key/value pairs re-rank sorting by multiple attributes (COLUMN=WEIGHT)
  -c, --columns
        Columns to display
  -j, --json
        Output results as JSON
  --summarize
        Print aggregate statistics
  -B, --big-dirs
        Aggregate by parent directory
  --file-counts
        Filter by number of files in directory (e.g., >5, 10%1)
  --group-by-extensions
        Group by file extensions
  --group-by-size
        Group by size buckets
  --group-by-parent
        Group media by parent directory with counts and totals
  -D, --depth
        Aggregate at specific directory depth
  --min-depth
        Minimum depth for aggregation
  --max-depth
        Maximum depth for aggregation
  --parents
        Include parent directories in aggregation
  --folders-only
        Only show folders
  --files-only
        Only show files
  --folder-sizes
        Filter folders by total size
  --regex-sort
        Sort by splitting lines and sorting words
  --regexs
        Regex patterns for line splitting
  --word-sorts
        Word sorting strategies
  --line-sorts
        Line sorting strategies
  --preprocess
        Remove junk common to filenames and URLs
  --stop-words
        List of words to ignore
  --duplicates
        Filter for duplicate words (true/false)
  --unique-only
        Filter for unique words (true/false)
  --fts
        Use FTS5 full-text search
  --fts-table
        FTS table name
  --no-fts
        Disable full-text search, use substring search only
  -R, --related
        Find media related to the first result
```

</details>

### text sort regex

Sort by splitting lines and sorting words

Flat alias: `disco regex-sort`

<details><summary>All Options</summary>

```bash
$ disco text sort regex --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  --regexs
        Regex patterns for line splitting
  --word-sorts
        Word sorting strategies
  --line-sorts
        Line sorting strategies
  --preprocess
        Remove junk common to filenames and URLs
  --stop-words
        List of words to ignore
  --duplicates
        Filter for duplicate words (true/false)
  --unique-only
        Filter for unique words (true/false)
  --output-path
        Output file path (default stdout)
```

</details>

### text sort cluster

Group items by similarity

Flat alias: `disco cluster-sort`

<details><summary>All Options</summary>

```bash
$ disco text sort cluster --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  --duplicates
        Filter for duplicate words (true/false)
  --unique-only
        Filter for unique words (true/false)
  --output-path
        Output file path (default stdout)
  --clusters
        Number of clusters (default: sqrt(number of lines))
  -j, --json
        Output results as JSON
```

</details>

### serve

Start Web UI server

Examples:

```bash
$ disco serve my_videos.db my_music.db
$ disco serve --read-only my_videos.db
```

<details><summary>All Options</summary>

```bash
$ disco serve --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -q, --query
        Raw SQL query (overrides all query building)
  -L, --limit
        Limit results per database
  -a, --all
        Return all results (no limit)
  --offset
        Skip N results
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  --hide-deleted
        Exclude deleted files from results
  --only-deleted
        Include only deleted files in results
  -u, --sort-by
        Sort by field (default, path, or a column)
  -V, --reverse
        Reverse sort order
  -n, --nat-sort
        Use natural sorting
  -r, --random
        Random order
  -k, --re-rank
        Add key/value pairs re-rank sorting by multiple attributes (COLUMN=WEIGHT)
  -c, --columns
        Columns to display
  -j, --json
        Output results as JSON
  --summarize
        Print aggregate statistics
  -B, --big-dirs
        Aggregate by parent directory
  --file-counts
        Filter by number of files in directory (e.g., >5, 10%1)
  --group-by-extensions
        Group by file extensions
  --group-by-size
        Group by size buckets
  --group-by-parent
        Group media by parent directory with counts and totals
  -D, --depth
        Aggregate at specific directory depth
  --min-depth
        Minimum depth for aggregation
  --max-depth
        Maximum depth for aggregation
  --parents
        Include parent directories in aggregation
  --folders-only
        Only show folders
  --files-only
        Only show files
  --folder-sizes
        Filter folders by total size
  -O, --play-in-order
        Play media in order
  --no-play-in-order
        Don't play media in order
  --loop
        Loop playback
  -M, --mute
        Start playback muted
  --override-player
        Override default player (e.g. --player 'vlc')
  --start
        Start playback at specific time/percentage
  --end
        Stop playback at specific time/percentage
  --volume
        Set initial volume (0-100)
  --fullscreen
        Start in fullscreen
  --no-subtitles
        Disable subtitles
  --subtitle-mix
        Probability to play no-subtitle content
  -4, --interdimensional-cable
        Duration to play (in seconds) while changing the channel
  --speed
        Playback speed
  --save-playhead
        Save playback position on quit
  --mpv-socket
        Mpv socket path
  --watch-later-dir
        Mpv watch_later directory
  --player-args-sub
        Player arguments for videos with subtitles
  --player-args-no-sub
        Player arguments for videos without subtitles
  --cast
        Cast to chromecast groups
  --cast-device
        Chromecast device name
  --cast-with-local
        Play music locally at the same time as chromecast
  --trash
        Trash files after action
  --post-action
        Post-action: none, delete, mark-deleted, move, copy
  --delete-files
        Delete files after action
  --delete-rows
        Delete rows from database
  --mark-deleted
        Mark as deleted in database
  --move-to
        Move files to directory
  --copy-to
        Copy files to directory
  --action-limit
        Stop after N files
  --action-size
        Stop after N bytes (e.g., 10GB)
  --track-history
        Track playback history
  --fts
        Use FTS5 full-text search
  --fts-table
        FTS table name
  --no-fts
        Disable full-text search, use substring search only
  -R, --related
        Find media related to the first result
  --host
        Address to listen on (loopback by default)
  -p, --port
        Port to listen on
  --download-command
        Downloader command: auto, lb, lb-wrapper, or a path
  --download-dir
        Directory for downloaded media (default: ~/Downloads/disco)
  --upload-dir
        Upload directory (enables uploads)
  --kiwix-host
        Host of the externally managed kiwix-serve
  --kiwix-port
        Port of the externally managed kiwix-serve (0 disables kiwix-serve)
  --zimantic-host
        Host of the externally managed zimantic
  --zimantic-port
        Port of the externally managed zimantic (0 disables zimantic; overrides kiwix-serve)
  --trust-forwarded-prefix
        Trust X-Forwarded-Prefix from non-loopback peers
  --allowed-hosts
        Additional Host header hostnames allowed by browser requests (repeatable)
  --media-roots
        Restrict served files to these directories (repeatable; default allows any path in a configured database)
  --public-dir
        Override embedded web assets with local directory
  --base-path
        URL prefix when served behind a reverse proxy (for example /disco)
  --dev
        Enable development mode (auto-reload)
  --read-only
        Disable write operations (progress tracking, playlist modifications, deletions)
  --validate
        Validate server configuration and exit
  --no-browser
        Don't open browser on startup
  --search-timeout
        Timeout for a single /api/query search
  --max-concurrent-searches
        Maximum concurrent /api/query searches (0 = unlimited)
  --max-concurrent-ffmpeg
        Maximum concurrent ffmpeg transcode/thumbnail/RSVP jobs (0 = unlimited)
  --max-limit
        Maximum number of results a client may request per database (0 = unlimited)
  --db-cache-mb
        SQLite page cache size in MiB per connection
  --rate-limit-per-minute
        Per-IP request limit for API/UI requests (0 disables)
  --stream-rate-limit-per-minute
        Per-IP request limit for streaming endpoints (0 disables)
  --health-rate-limit-per-minute
        Per-IP request limit for /health (0 disables)
  --behind-proxy
        Trust X-Forwarded-For from a reverse proxy (requires --trusted-proxy)
  --trusted-proxy
        Trust X-Forwarded-For when --behind-proxy is also set
```

</details>

### readme

Print README content

<details><summary>All Options</summary>

```bash
$ disco readme --help

Flags:
  -v, --verbose
        Enable verbose logging (-v for info, -vv for debug)
  --simulate
        Dry run; don't actually do anything
  -y, --no-confirm
        Don't ask for confirmation
  -q, --query
        Raw SQL query (overrides all query building)
  -L, --limit
        Limit results per database
  -a, --all
        Return all results (no limit)
  --offset
        Skip N results
  -s, --include
        Include paths matching pattern
  -E, --exclude
        Exclude paths matching pattern
  --regex
        Filter paths by regex pattern
  --path-contains
        Path must contain all these strings
  --paths
        Exact paths to include
  --search
        Search terms (space-separated for AND, | for OR)
  -S, --size
        Size range (e.g., >100MB, 1GB%10)
  -d, --duration
        Duration range (e.g., >1hour, 30min%10)
  --modified
        Filter by modification time
  --created
        Filter by creation time
  --downloaded
        Filter by download time
  --duration-from-size
        Constrain media to duration of videos which match any size constraints
  --watched
        Filter by watched status (true/false)
  --unfinished
        Has playhead but not finished
  -P, --partial
        Filter by partial playback status
  --play-count-min
        Minimum play count
  --play-count-max
        Maximum play count
  --completed
        Show only completed items
  --in-progress
        Show only items in progress
  --with-captions
        Show only items with captions
  --flexible-search
        Flexible search (fuzzy)
  --exact
        Exact match for search
  -w, --where
        SQL where clause(s)
  --exists
        Filter out non-existent files
  -o, --fetch-siblings
        Fetch siblings of matched files (each, all, if-audiobook)
  --fetch-siblings-max
        Maximum number of siblings to fetch
  --category
        Filter by category
  --genre
        Filter by genre
  --language
        Filter by language
  -e, --ext
        Filter by extensions (e.g., .mp4,.mkv)
  --video-only
        Only video files
  --audio-only
        Only audio files
  --image-only
        Only image files
  --text-only
        Only text/ebook files
  --portrait
        Only portrait orientation files
  --scan-subtitles
        Scan for external subtitles during import
  --online-media-only
        Exclude local media
  --local-media-only
        Exclude online media
  --probe-images
        Run ffprobe on image files (default: skip)
  --created-after
        Created after date (YYYY-MM-DD)
  --created-before
        Created before date (YYYY-MM-DD)
  --modified-after
        Modified after date (YYYY-MM-DD)
  --modified-before
        Modified before date (YYYY-MM-DD)
  --downloaded-after
        Downloaded after date (YYYY-MM-DD)
  --downloaded-before
        Downloaded before date (YYYY-MM-DD)
  --deleted-after
        Deleted after date (YYYY-MM-DD)
  --deleted-before
        Deleted before date (YYYY-MM-DD)
  --played-after
        Last played after date (YYYY-MM-DD)
  --played-before
        Last played before date (YYYY-MM-DD)
  --hide-deleted
        Exclude deleted files from results
  --only-deleted
        Include only deleted files in results
  -u, --sort-by
        Sort by field (default, path, or a column)
  -V, --reverse
        Reverse sort order
  -n, --nat-sort
        Use natural sorting
  -r, --random
        Random order
  -k, --re-rank
        Add key/value pairs re-rank sorting by multiple attributes (COLUMN=WEIGHT)
  -c, --columns
        Columns to display
  -j, --json
        Output results as JSON
  --summarize
        Print aggregate statistics
  -B, --big-dirs
        Aggregate by parent directory
  --file-counts
        Filter by number of files in directory (e.g., >5, 10%1)
  --group-by-extensions
        Group by file extensions
  --group-by-size
        Group by size buckets
  --group-by-parent
        Group media by parent directory with counts and totals
  -D, --depth
        Aggregate at specific directory depth
  --min-depth
        Minimum depth for aggregation
  --max-depth
        Maximum depth for aggregation
  --parents
        Include parent directories in aggregation
  --folders-only
        Only show folders
  --files-only
        Only show files
  --folder-sizes
        Filter folders by total size
  --regex-sort
        Sort by splitting lines and sorting words
  --regexs
        Regex patterns for line splitting
  --word-sorts
        Word sorting strategies
  --line-sorts
        Line sorting strategies
  --preprocess
        Remove junk common to filenames and URLs
  --stop-words
        List of words to ignore
  --duplicates
        Filter for duplicate words (true/false)
  --unique-only
        Filter for unique words (true/false)
  --similar
        Find similar files or folders
  --sizes-delta
        Size difference threshold (%)
  --counts-delta
        File count difference threshold (%)
  --durations-delta
        Duration difference threshold (%)
  --filter-names
        Cluster by name similarity
  --filter-sizes
        Cluster by size similarity
  --filter-counts
        Cluster by count similarity
  --filter-durations
        Cluster by duration similarity
  --total-sizes
        Compare total sizes (folders only)
  --total-durations
        Compare total durations (folders only)
  --name-full-path
        Match folder names using full paths
  --only-duplicates
        Only show duplicate items
  --only-originals
        Only show original items
  --audio
        Group by title + artist + album
  --extractor-id
        Group by webpath (extractor ID)
  --title-only
        Group by title
  --duration-only
        Group by duration
  --filesystem
        Group by size, then sample hash, then sha256
  --compare-dirs
        Require matching parent directories before grouping
  --basename
        Match by basename similarity
  --dirname
        Match by dirname similarity
  --min-similarity-ratio
        Filter out matches with less than this ratio (0.7-0.9)
  --dedupe-cmd
        Command to run for deduplication (rmlint-style: cmd duplicate keep)
  --fts
        Use FTS5 full-text search
  --fts-table
        FTS table name
  --no-fts
        Disable full-text search, use substring search only
  -R, --related
        Find media related to the first result
  -O, --play-in-order
        Play media in order
  --no-play-in-order
        Don't play media in order
  --loop
        Loop playback
  -M, --mute
        Start playback muted
  --override-player
        Override default player (e.g. --player 'vlc')
  --start
        Start playback at specific time/percentage
  --end
        Stop playback at specific time/percentage
  --volume
        Set initial volume (0-100)
  --fullscreen
        Start in fullscreen
  --no-subtitles
        Disable subtitles
  --subtitle-mix
        Probability to play no-subtitle content
  -4, --interdimensional-cable
        Duration to play (in seconds) while changing the channel
  --speed
        Playback speed
  --save-playhead
        Save playback position on quit
  --mpv-socket
        Mpv socket path
  --watch-later-dir
        Mpv watch_later directory
  --player-args-sub
        Player arguments for videos with subtitles
  --player-args-no-sub
        Player arguments for videos without subtitles
  --cast
        Cast to chromecast groups
  --cast-device
        Chromecast device name
  --cast-with-local
        Play music locally at the same time as chromecast
  --cmd-0
        Command to run if mpv exits with code 0
  --cmd-1
        Command to run if mpv exits with code 1
  --cmd-2
        Command to run if mpv exits with code 2
  --cmd-3
        Command to run if mpv exits with code 3
  --cmd-4
        Command to run if mpv exits with code 4
  --cmd-5
        Command to run if mpv exits with code 5
  --cmd-6
        Command to run if mpv exits with code 6
  --cmd-7
        Command to run if mpv exits with code 7
  --cmd-8
        Command to run if mpv exits with code 8
  --cmd-9
        Command to run if mpv exits with code 9
  --cmd-10
        Command to run if mpv exits with code 10
  --cmd-11
        Command to run if mpv exits with code 11
  --cmd-12
        Command to run if mpv exits with code 12
  --cmd-13
        Command to run if mpv exits with code 13
  --cmd-14
        Command to run if mpv exits with code 14
  --cmd-15
        Command to run if mpv exits with code 15
  --cmd-20
        Command to run if mpv exits with code 20
  --cmd-127
        Command to run if mpv exits with code 127
  -I, --interactive
        Interactive decision making after playback
  --trash
        Trash files after action
  --post-action
        Post-action: none, delete, mark-deleted, move, copy
  --delete-files
        Delete files after action
  --delete-rows
        Delete rows from database
  --mark-deleted
        Mark as deleted in database
  --move-to
        Move files to directory
  --copy-to
        Copy files to directory
  --action-limit
        Stop after N files
  --action-size
        Stop after N bytes (e.g., 10GB)
  --track-history
        Track playback history
  --hash-gap
        Gap between segments (0.0-1.0 as percentage of file size, or absolute bytes if >1)
  --hash-chunk-size
        Size of each segment to hash
  --hash-threads
        Number of threads to use for hashing a single file
  --databases
        Specific database paths to query (must be in server's allowed list). Can be specified multiple times.
```

</details>

### explode

Create symlinks for all subcommands (busybox-style)

<details><summary>All Options</summary>

```bash
$ disco explode --help
```

</details>

### update

Check for and install updates from GitHub

<details><summary>All Options</summary>

```bash
$ disco update --help
```

</details>

### version

Show version and build information

<details><summary>All Options</summary>

```bash
$ disco version --help

Flags:
  -v, --verbose
        Show verbose output including dependencies
```

</details>


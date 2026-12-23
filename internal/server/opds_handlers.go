package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	database "github.com/chapmanjacobd/discoteca/internal/db"
	"github.com/chapmanjacobd/discoteca/internal/logging"
	"github.com/chapmanjacobd/discoteca/internal/models"
	"github.com/chapmanjacobd/discoteca/internal/query"
	"github.com/chapmanjacobd/discoteca/internal/textutil"
)

const (
	opdsDefaultLimit  = 50
	opdsMaxLimit      = 200
	opdsAtomType      = "application/atom+xml;profile=opds-catalog;kind=navigation"
	opdsAcquisitionTy = "application/atom+xml;profile=opds-catalog;kind=acquisition"
)

type opdsLink struct {
	Rel   string
	Href  string
	Type  string
	Title string
}

type opdsEntry struct {
	ID         string
	Title      string
	Updated    string
	Authors    []string
	Content    string
	Links      []opdsLink
	Details    *models.MetadataDetails
	Categories []string
}

type opdsFeed struct {
	ID      string
	Title   string
	Updated string
	Links   []opdsLink
	Entries []opdsEntry
	Total   int
	Limit   int
	Offset  int
	Kind    string
}

// HandleOPDS serves the read-only OPDS 1.2 catalog under /opds.
func (c *Server) HandleOPDS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	route := strings.TrimPrefix(r.URL.Path, "/opds")
	route = strings.TrimPrefix(route, "/")
	switch route {
	case "":
		c.handleOPDSRoot(w, r)
	case "search.xml":
		c.handleOPDSSearchDescription(w, r)
	case "search":
		c.handleOPDSSearch(w, r)
	case "folders":
		c.handleOPDSFolders(w, r)
	case "categories":
		c.handleOPDSCategories(w, r)
	case "item":
		c.handleOPDSItem(w, r)
	default:
		http.NotFound(w, r)
	}
}

func opdsBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	forwarded := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
	if forwarded == "http" || forwarded == "https" {
		scheme = forwarded
	}
	host := r.Host
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host + BasePathFromContext(r.Context())
}

func opdsNow() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func opdsURL(base, path string, values url.Values) string {
	href := base + path
	if len(values) > 0 {
		href += "?" + values.Encode()
	}
	return href
}

func opdsRawURL(base, dbPath, mediaPath string) string {
	values := url.Values{}
	values.Set("path", mediaPath)
	if dbPath != "" {
		values.Set("db", dbPath)
	}
	return opdsURL(base, "/api/raw", values)
}

func opdsThumbnailURL(base, dbPath, mediaPath string) string {
	values := url.Values{}
	values.Set("path", mediaPath)
	if dbPath != "" {
		values.Set("db", dbPath)
	}
	return opdsURL(base, "/api/thumbnail", values)
}

func opdsItemURL(base, dbPath, mediaPath string) string {
	values := url.Values{}
	values.Set("path", mediaPath)
	if dbPath != "" {
		values.Set("db", dbPath)
	}
	return opdsURL(base, "/opds/item", values)
}

func opdsMimeType(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".epub":
		return "application/epub+zip"
	case ".pdf":
		return "application/pdf"
	case ".mobi", ".prc":
		return "application/x-mobipocket-ebook"
	case ".azw", ".azw3":
		return "application/vnd.amazon.ebook"
	case ".fb2":
		return "application/x-fictionbook+xml"
	case ".djvu", ".djv":
		return "image/vnd.djvu"
	case ".cbz":
		return "application/vnd.comicbook+zip"
	case ".cbr":
		return "application/vnd.comicbook-rar"
	case ".txt":
		return "text/plain"
	case ".md", ".markdown":
		return "text/markdown"
	case ".html", ".htm", ".xhtml":
		return "text/html"
	case ".rtf":
		return "application/rtf"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".odt":
		return "application/vnd.oasis.opendocument.text"
	}
	if detected := mime.TypeByExtension(ext); detected != "" {
		if idx := strings.Index(detected, ";"); idx >= 0 {
			detected = detected[:idx]
		}
		return strings.TrimSpace(detected)
	}
	return "application/octet-stream"
}

func parseOPDSPagination(r *http.Request) (limit, offset int, err error) {
	limit = opdsDefaultLimit
	q := r.URL.Query()
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed < 1 {
			return 0, 0, errors.New("invalid limit")
		}
		limit = min(parsed, opdsMaxLimit)
	}
	if raw := strings.TrimSpace(q.Get("page")); raw != "" {
		page, parseErr := strconv.Atoi(raw)
		if parseErr != nil || page < 1 {
			return 0, 0, errors.New("invalid page")
		}
		offset = (page - 1) * limit
		return limit, offset, nil
	}
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed < 0 {
			return 0, 0, errors.New("invalid offset")
		}
		offset = parsed
	}
	return limit, offset, nil
}

type opdsPagination struct {
	request *http.Request
	base    string
	total   int
	limit   int
	offset  int
}

func (p opdsPagination) links(linkType string) []opdsLink {
	selfURL := opdsURL(p.base, p.request.URL.Path, p.request.URL.Query())
	links := []opdsLink{{Rel: "self", Href: selfURL, Type: linkType}}
	links = append(links, p.pageLink("first", 0, linkType))
	if p.offset > 0 {
		prev := max(0, p.offset-p.limit)
		links = append(links, p.pageLink("previous", prev, linkType))
	}
	if p.offset+p.limit < p.total {
		next := p.offset + p.limit
		links = append(links, p.pageLink("next", next, linkType))
	}
	lastOffset := 0
	if p.total > 0 {
		lastOffset = ((p.total - 1) / p.limit) * p.limit
	}
	links = append(links, p.pageLink("last", lastOffset, linkType))
	return links
}

func (p opdsPagination) pageLink(rel string, offset int, linkType string) opdsLink {
	values := p.request.URL.Query()
	values.Del("page")
	if offset == 0 {
		values.Del("offset")
	} else {
		values.Set("offset", strconv.Itoa(offset))
	}
	values.Set("limit", strconv.Itoa(p.limit))
	return opdsLink{
		Rel:  rel,
		Href: opdsURL(p.base, p.request.URL.Path, values),
		Type: linkType,
	}
}

func writeOPDSFeed(w http.ResponseWriter, feed opdsFeed) {
	if feed.Updated == "" {
		feed.Updated = opdsNow()
	}
	if feed.Kind == "" {
		feed.Kind = opdsAtomType
	}

	w.Header().Set("Content-Type", "application/atom+xml;charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(
		`<feed xmlns="http://www.w3.org/2005/Atom" xmlns:opds="http://opds-spec.org/2010/catalog" ` +
			`xmlns:dc="http://purl.org/dc/terms/" xmlns:opensearch="http://a9.com/-/spec/opensearch/1.1/">` + "\n",
	)
	fmt.Fprintf(&b, "  <id>%s</id>\n", textutil.EscapeXML(feed.ID))
	fmt.Fprintf(&b, "  <title>%s</title>\n", textutil.EscapeXML(feed.Title))
	fmt.Fprintf(&b, "  <updated>%s</updated>\n", textutil.EscapeXML(feed.Updated))
	b.WriteString("  <author><name>Discoteca</name></author>\n")

	if feed.Limit > 0 {
		fmt.Fprintf(&b, "  <opensearch:totalResults>%d</opensearch:totalResults>\n", feed.Total)
		fmt.Fprintf(&b, "  <opensearch:itemsPerPage>%d</opensearch:itemsPerPage>\n", feed.Limit)
		fmt.Fprintf(&b, "  <opensearch:startIndex>%d</opensearch:startIndex>\n", feed.Offset+1)
	}
	for _, link := range feed.Links {
		linkType := link.Type
		if linkType == "" {
			linkType = feed.Kind
		}
		writeOPDSLink(&b, "  ", opdsLink{
			Rel:   link.Rel,
			Href:  link.Href,
			Type:  linkType,
			Title: link.Title,
		})
	}
	for _, entry := range feed.Entries {
		writeOPDSEntry(&b, feed.Kind, entry)
	}
	b.WriteString("</feed>\n")
	_, _ = w.Write([]byte(b.String()))
}

func writeOPDSLink(b *strings.Builder, indent string, link opdsLink) {
	fmt.Fprintf(
		b,
		`%s<link rel="%s" href="%s"`,
		indent,
		textutil.EscapeXML(link.Rel),
		textutil.EscapeXML(link.Href),
	)
	if link.Type != "" {
		fmt.Fprintf(b, ` type="%s"`, textutil.EscapeXML(link.Type))
	}
	if link.Title != "" {
		fmt.Fprintf(b, ` title="%s"`, textutil.EscapeXML(link.Title))
	}
	b.WriteString("/>\n")
}

func writeOPDSEntry(b *strings.Builder, feedKind string, entry opdsEntry) {
	b.WriteString("  <entry>\n")
	fmt.Fprintf(b, "    <title>%s</title>\n", textutil.EscapeXML(entry.Title))
	fmt.Fprintf(b, "    <id>%s</id>\n", textutil.EscapeXML(entry.ID))
	updated := entry.Updated
	if updated == "" {
		updated = opdsNow()
	}
	fmt.Fprintf(b, "    <updated>%s</updated>\n", textutil.EscapeXML(updated))

	authors := entry.Authors
	if len(authors) == 0 {
		authors = []string{"Unknown"}
	}
	for _, author := range authors {
		fmt.Fprintf(b, "    <author><name>%s</name></author>\n", textutil.EscapeXML(author))
	}

	if entry.Details != nil {
		writeOPDSDetailsElements(b, entry.Details)
	} else {
		for _, tag := range entry.Categories {
			writeOPDSCategory(b, tag)
		}
	}

	if entry.Content != "" {
		fmt.Fprintf(b, "    <content type=\"text\">%s</content>\n", textutil.EscapeXML(entry.Content))
	}

	for _, link := range entry.Links {
		linkType := link.Type
		if linkType == "" && len(entry.Links) > 0 && link.Rel != "subsection" && link.Rel != "alternate" {
			linkType = opdsAcquisitionTy
		}
		if link.Rel == "subsection" && linkType == "" {
			linkType = opdsAtomType
		}
		link.Type = linkType
		writeOPDSLink(b, "    ", link)
	}
	if feedKind == "" {
		_ = feedKind
	}
	b.WriteString("  </entry>\n")
}

func writeOPDSCategory(b *strings.Builder, tag string) {
	escaped := textutil.EscapeXML(tag)
	fmt.Fprintf(b, "    <category term=\"%s\" label=\"%s\"/>\n", escaped, escaped)
}

func writeOPDSDetailsElements(b *strings.Builder, details *models.MetadataDetails) {
	for _, tag := range details.Tags {
		writeOPDSCategory(b, tag)
	}
	if details.Publisher != "" {
		fmt.Fprintf(b, "    <dc:publisher>%s</dc:publisher>\n", textutil.EscapeXML(details.Publisher))
	}
	if details.Language != "" {
		fmt.Fprintf(b, "    <dc:language>%s</dc:language>\n", textutil.EscapeXML(details.Language))
	}
	if details.Series != "" {
		fmt.Fprintf(b, "    <meta name=\"series\" content=\"%s\"/>\n", textutil.EscapeXML(details.Series))
	}
	if details.SeriesIndex != nil {
		fmt.Fprintf(
			b,
			"    <meta name=\"series_index\" content=\"%s\"/>\n",
			textutil.EscapeXML(strconv.FormatFloat(*details.SeriesIndex, 'g', -1, 64)),
		)
	}
	if details.Rating != nil {
		fmt.Fprintf(
			b,
			"    <meta name=\"rating\" content=\"%s\"/>\n",
			textutil.EscapeXML(strconv.FormatFloat(*details.Rating, 'g', -1, 64)),
		)
	}
	if details.Publication != nil {
		if details.Publication.PubDate != "" {
			fmt.Fprintf(b, "    <dc:issued>%s</dc:issued>\n", textutil.EscapeXML(details.Publication.PubDate))
		}
		if details.Publication.Added != "" {
			fmt.Fprintf(b, "    <meta name=\"added\" content=\"%s\"/>\n", textutil.EscapeXML(details.Publication.Added))
		}
		if details.Publication.UUID != "" {
			uuid := textutil.EscapeXML(details.Publication.UUID)
			fmt.Fprintf(b, "    <dc:identifier scheme=\"uuid\">%s</dc:identifier>\n", uuid)
		}
	}
	identifierKeys := make([]string, 0, len(details.Identifiers))
	for key := range details.Identifiers {
		identifierKeys = append(identifierKeys, key)
	}
	slices.Sort(identifierKeys)
	for _, key := range identifierKeys {
		fmt.Fprintf(
			b,
			"    <dc:identifier scheme=\"%s\">%s</dc:identifier>\n",
			textutil.EscapeXML(key),
			textutil.EscapeXML(details.Identifiers[key]),
		)
	}
}

func (c *Server) handleOPDSRoot(w http.ResponseWriter, r *http.Request) {
	base := opdsBaseURL(r)
	rootURL := base + "/opds"
	updated := opdsNow()

	feed := opdsFeed{
		ID:      rootURL,
		Title:   "Discoteca Catalog",
		Updated: updated,
		Kind:    opdsAtomType,
		Links: []opdsLink{
			{Rel: "self", Href: rootURL, Type: opdsAtomType},
			{Rel: "start", Href: rootURL, Type: opdsAtomType},
			{
				Rel:  "search",
				Href: base + "/opds/search.xml",
				Type: "application/opensearchdescription+xml",
			},
		},
		Entries: []opdsEntry{
			{
				ID:      rootURL + "/folders",
				Title:   "Folders",
				Updated: updated,
				Content: "Browse the library by folder",
				Links: []opdsLink{{
					Rel:  "subsection",
					Href: opdsURL(base, "/opds/folders", url.Values{"path": {"/"}}),
					Type: opdsAtomType,
				}},
			},
			{
				ID:      rootURL + "/categories",
				Title:   "Categories",
				Updated: updated,
				Content: "Browse by category or language",
				Links: []opdsLink{{
					Rel:  "subsection",
					Href: base + "/opds/categories",
					Type: opdsAtomType,
				}},
			},
			{
				ID:      rootURL + "/search",
				Title:   "Search",
				Updated: updated,
				Content: "Search the library",
				Links: []opdsLink{{
					Rel:  "subsection",
					Href: base + "/opds/search",
					Type: opdsAcquisitionTy,
				}},
			},
		},
	}
	writeOPDSFeed(w, feed)
}

func (c *Server) handleOPDSSearchDescription(w http.ResponseWriter, r *http.Request) {
	base := opdsBaseURL(r)
	template := base + "/opds/search?q={searchTerms}"
	w.Header().Set("Content-Type", "application/opensearchdescription+xml;charset=utf-8")
	_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<OpenSearchDescription xmlns="http://a9.com/-/spec/opensearch/1.1/">
  <ShortName>Discoteca</ShortName>
  <Description>Search the Discoteca library</Description>
  <InputEncoding>UTF-8</InputEncoding>
  <OutputEncoding>UTF-8</OutputEncoding>
  <Url type="application/atom+xml" template="%s"/>
</OpenSearchDescription>
`, textutil.EscapeXML(template))
}

func (c *Server) opdsRequestFlags(r *http.Request) (models.GlobalFlags, []string, bool) {
	flags := c.ParseFlags(r)
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" && len(flags.Search) == 0 {
		flags.Search = splitSearchTerms(q)
	}
	if flags.ValidationError != "" {
		return flags, nil, false
	}
	flags.HideDeleted = true
	flags.OnlyDeleted = false
	flags.HideSubtitles = true
	dbs, err := c.getDBs(flags)
	if err != nil {
		return flags, nil, false
	}
	return flags, dbs, true
}

func (c *Server) handleOPDSSearch(w http.ResponseWriter, r *http.Request) {
	flags, dbs, ok := c.opdsRequestFlags(r)
	if !ok {
		if flags.ValidationError != "" {
			http.Error(w, flags.ValidationError, http.StatusBadRequest)
			return
		}
		http.Error(w, "Invalid database filter", http.StatusBadRequest)
		return
	}
	limit, offset, err := parseOPDSPagination(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	flags.All = false
	flags.Limit = limit
	flags.Offset = offset
	if strings.TrimSpace(r.URL.Query().Get("sort")) == "" {
		flags.SortBy = "path"
		flags.PlayInOrder = ""
	}
	c.applySearchMode(r.Context(), &flags, dbs)

	media, err := query.MediaQuery(r.Context(), dbs, flags)
	if err != nil {
		logging.Log.Error("OPDS search query failed", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	total, err := query.MediaQueryCount(r.Context(), dbs, flags)
	if err != nil {
		logging.Log.Error("OPDS search count failed", "error", err)
		total = int64(offset + len(media))
	}

	base := opdsBaseURL(r)
	entries := make([]opdsEntry, 0, len(media))
	for i := range media {
		details := c.opdsDetailsForMedia(r.Context(), &media[i])
		entries = append(entries, opdsAcquisitionEntry(base, details, &media[i]))
	}
	searchTerm := strings.Join(flags.Search, " ")
	title := "Search"
	if searchTerm != "" {
		title = "Search: " + searchTerm
	}
	writeOPDSFeed(w, opdsFeed{
		ID:      opdsURL(base, r.URL.Path, r.URL.Query()),
		Title:   title,
		Updated: opdsNow(),
		Kind:    opdsAcquisitionTy,
		Links: opdsPagination{
			request: r,
			base:    base,
			total:   int(total),
			limit:   limit,
			offset:  offset,
		}.links(opdsAcquisitionTy),
		Entries: entries,
		Total:   int(total),
		Limit:   limit,
		Offset:  offset,
	})
}

func (c *Server) opdsDetailsForMedia(ctx context.Context, m *models.MediaWithDB) *models.MetadataDetails {
	dbs := c.Databases
	if m.DB != "" {
		dbs = []string{m.DB}
	}
	details, found, err := c.lookupMetadataDetails(ctx, dbs, m.Path)
	if err == nil && found && details != nil {
		return details
	}
	if err != nil {
		logging.Log.Warn("OPDS metadata lookup failed", "path", m.Path, "error", err)
	}
	return opdsDetailsFallback(m)
}

func opdsDetailsFallback(m *models.MediaWithDB) *models.MetadataDetails {
	details := &models.MetadataDetails{
		Path:     m.Path,
		DB:       m.DB,
		ReadOnly: true,
	}
	if m.Title != nil {
		details.Title = *m.Title
	}
	if details.Title == "" {
		details.Title = m.Stem()
	}
	if m.Description != nil {
		details.Description = *m.Description
	}
	if m.Language != nil {
		details.Language = *m.Language
	}
	if m.Artist != nil {
		artist := strings.TrimSpace(*m.Artist)
		if artist != "" && !strings.EqualFold(artist, "Unknown") {
			for author := range strings.SplitSeq(artist, " & ") {
				if author = strings.TrimSpace(author); author != "" {
					details.Authors = append(details.Authors, author)
				}
			}
		}
	}
	if m.Categories != nil {
		details.Tags = parseCategoryTags(*m.Categories)
	}
	if m.Score != nil && *m.Score > 0 {
		rating := *m.Score * 2
		details.Rating = &rating
	}
	if ext := strings.TrimPrefix(strings.ToUpper(m.Extension()), "."); ext != "" {
		details.Format = ext
		var size *int64
		if m.Size != nil {
			value := *m.Size
			size = &value
		}
		details.Formats = []models.FormatDetails{{
			Format: ext,
			Path:   m.Path,
			Size:   size,
		}}
	}
	return details
}

func opdsAcquisitionEntry(base string, details *models.MetadataDetails, m *models.MediaWithDB) opdsEntry {
	if details == nil {
		details = &models.MetadataDetails{ReadOnly: true}
	}
	title := strings.TrimSpace(details.Title)
	if title == "" {
		title = filepath.Base(details.Path)
	}
	if title == "" || title == "." {
		title = details.Path
	}

	dbPath := details.DB
	if dbPath == "" && m != nil {
		dbPath = m.DB
	}
	updated := opdsNow()
	if m != nil && m.TimeModified != nil && *m.TimeModified > 0 {
		updated = time.Unix(*m.TimeModified, 0).UTC().Format(time.RFC3339)
	} else if details.Publication != nil && details.Publication.PubDate != "" {
		if parsed, err := time.Parse(time.RFC3339, details.Publication.PubDate); err == nil {
			updated = parsed.UTC().Format(time.RFC3339)
		}
	} else if details.UpdatedAt > 0 {
		updated = time.Unix(details.UpdatedAt, 0).UTC().Format(time.RFC3339)
	}

	links := []opdsLink{
		{
			Rel:  "alternate",
			Href: opdsItemURL(base, dbPath, details.Path),
			Type: opdsAcquisitionTy,
		},
		{
			Rel:  "http://opds-spec.org/image",
			Href: opdsThumbnailURL(base, dbPath, details.Path),
			Type: "image/jpeg",
		},
		{
			Rel:  "http://opds-spec.org/image/thumbnail",
			Href: opdsThumbnailURL(base, dbPath, details.Path),
			Type: "image/jpeg",
		},
	}

	formats := details.Formats
	if len(formats) == 0 && details.Path != "" {
		format := strings.TrimPrefix(strings.ToUpper(filepath.Ext(details.Path)), ".")
		formats = []models.FormatDetails{{Format: format, Path: details.Path}}
	}
	seenFormats := make(map[string]bool)
	for _, format := range formats {
		formatPath := format.Path
		if formatPath == "" {
			formatPath = details.Path
		}
		if formatPath == "" || seenFormats[formatPath] {
			continue
		}
		seenFormats[formatPath] = true
		formatName := strings.ToUpper(strings.TrimSpace(format.Format))
		if formatName == "" {
			formatName = strings.TrimPrefix(strings.ToUpper(filepath.Ext(formatPath)), ".")
		}
		links = append(links, opdsLink{
			Rel:   "http://opds-spec.org/acquisition",
			Href:  opdsRawURL(base, dbPath, formatPath),
			Type:  opdsMimeType(formatPath),
			Title: formatName,
		})
	}

	return opdsEntry{
		ID:         opdsItemURL(base, dbPath, details.Path),
		Title:      title,
		Updated:    updated,
		Authors:    details.Authors,
		Content:    details.Description,
		Links:      links,
		Details:    details,
		Categories: details.Tags,
	}
}

type opdsFolderEntry struct {
	Name      string
	Path      string
	IsDir     bool
	Media     *models.MediaWithDB
	UpdatedAt int64
}

func (c *Server) handleOPDSFolders(w http.ResponseWriter, r *http.Request) {
	flags, dbs, ok := c.opdsRequestFlags(r)
	if !ok {
		if flags.ValidationError != "" {
			http.Error(w, flags.ValidationError, http.StatusBadRequest)
			return
		}
		http.Error(w, "Invalid database filter", http.StatusBadRequest)
		return
	}
	limit, offset, err := parseOPDSPagination(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	folderPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if folderPath == "" {
		folderPath = "/"
	}
	folderPath = filepath.ToSlash(folderPath)
	if !strings.HasPrefix(folderPath, "/") && !strings.Contains(folderPath, ":") {
		folderPath = "/" + folderPath
	}
	if !strings.HasSuffix(folderPath, "/") {
		folderPath += "/"
	}

	// Reuse the normal media filters (db, media_type, search, ...) and scope
	// the query to the requested folder prefix.
	flags.All = true
	flags.Limit = 0
	flags.Offset = 0
	flags.SortBy = "path"
	flags.PlayInOrder = ""
	flags.Paths = append(append([]string{}, flags.Paths...), folderPath+"%")

	media, err := query.MediaQuery(r.Context(), dbs, flags)
	if err != nil {
		logging.Log.Error("OPDS folder query failed", "path", folderPath, "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	entries := buildOPDSFolderEntries(folderPath, media)
	total := len(entries)
	pageEntries := paginateOPDSFolderEntries(entries, offset, limit)

	base := opdsBaseURL(r)
	feedEntries := make([]opdsEntry, 0, len(pageEntries))
	for _, entry := range pageEntries {
		if entry.IsDir {
			values := url.Values{}
			values.Set("path", entry.Path)
			feedEntries = append(feedEntries, opdsEntry{
				ID:      opdsURL(base, "/opds/folders", values),
				Title:   entry.Name,
				Updated: opdsNow(),
				Content: "Folder",
				Links: []opdsLink{{
					Rel:  "subsection",
					Href: opdsURL(base, "/opds/folders", values),
					Type: opdsAtomType,
				}},
			})
			continue
		}
		details := c.opdsDetailsForMedia(r.Context(), entry.Media)
		feedEntries = append(feedEntries, opdsAcquisitionEntry(base, details, entry.Media))
	}

	title := "Folders"
	if folderPath != "/" {
		title = "Folder: " + strings.TrimSuffix(folderPath, "/")
	}
	writeOPDSFeed(w, opdsFeed{
		ID:      opdsURL(base, r.URL.Path, r.URL.Query()),
		Title:   title,
		Updated: opdsNow(),
		Kind:    opdsAtomType,
		Links: opdsPagination{
			request: r,
			base:    base,
			total:   total,
			limit:   limit,
			offset:  offset,
		}.links(opdsAtomType),
		Entries: feedEntries,
		Total:   total,
		Limit:   limit,
		Offset:  offset,
	})
}

func buildOPDSFolderEntries(folderPath string, media []models.MediaWithDB) []opdsFolderEntry {
	folders := make(map[string]opdsFolderEntry)
	files := make(map[string]opdsFolderEntry)
	for i := range media {
		m := &media[i]
		suffix := strings.TrimPrefix(m.Path, folderPath)
		if suffix == "" || suffix == m.Path {
			continue
		}
		if dirName, _, hasChild := strings.Cut(suffix, "/"); hasChild {
			if dirName == "" {
				continue
			}
			childPath := folderPath + dirName + "/"
			if existing, ok := folders[childPath]; !ok {
				updated := int64(0)
				if m.TimeModified != nil {
					updated = *m.TimeModified
				}
				folders[childPath] = opdsFolderEntry{
					Name:      dirName,
					Path:      childPath,
					IsDir:     true,
					UpdatedAt: updated,
				}
			} else if m.TimeModified != nil && *m.TimeModified > existing.UpdatedAt {
				existing.UpdatedAt = *m.TimeModified
				folders[childPath] = existing
			}
			continue
		}
		if _, ok := files[m.Path]; ok {
			continue
		}
		files[m.Path] = opdsFolderEntry{
			Name:  suffix,
			Path:  m.Path,
			IsDir: false,
			Media: m,
		}
	}

	entries := make([]opdsFolderEntry, 0, len(folders)+len(files))
	for _, entry := range folders {
		entries = append(entries, entry)
	}
	for _, entry := range files {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		left := strings.ToLower(entries[i].Name)
		right := strings.ToLower(entries[j].Name)
		if left != right {
			return left < right
		}
		return entries[i].Path < entries[j].Path
	})
	return entries
}

func paginateOPDSFolderEntries(entries []opdsFolderEntry, offset, limit int) []opdsFolderEntry {
	if offset >= len(entries) {
		return []opdsFolderEntry{}
	}
	entries = entries[offset:]
	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	return entries
}

type opdsCategoryOption struct {
	Title  string
	Kind   string
	Value  string
	Count  int64
	Params url.Values
}

func (c *Server) handleOPDSCategories(w http.ResponseWriter, r *http.Request) {
	flags := c.ParseFlags(r)
	if flags.ValidationError != "" {
		http.Error(w, flags.ValidationError, http.StatusBadRequest)
		return
	}
	dbs, err := c.getDBs(flags)
	if err != nil {
		http.Error(w, fmt.Sprintf("Invalid database filter: %v", err), http.StatusBadRequest)
		return
	}
	limit, offset, err := parseOPDSPagination(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	counts := make(map[string]int64)
	isCustom := make(map[string]bool)
	c.fetchCategoryCounts(r.Context(), dbs, counts, isCustom)
	uncategorized := c.fetchUncategorizedCount(r.Context(), dbs)
	if uncategorized > 0 {
		counts["Uncategorized"] = uncategorized
	}
	languages := c.opdsLanguageCounts(r.Context(), dbs)
	entries := buildOPDSCategoryOptions(counts, languages)
	total := len(entries)
	if offset >= len(entries) {
		entries = []opdsCategoryOption{}
	} else {
		entries = entries[offset:]
		if len(entries) > limit {
			entries = entries[:limit]
		}
	}

	base := opdsBaseURL(r)
	updated := opdsNow()
	feedEntries := make([]opdsEntry, 0, len(entries))
	for _, entry := range entries {
		feedEntries = append(feedEntries, opdsEntry{
			ID:      base + "/opds/categories#" + url.QueryEscape(entry.Kind+":"+entry.Value),
			Title:   entry.Title,
			Updated: updated,
			Content: fmt.Sprintf("%d items", entry.Count),
			Links: []opdsLink{{
				Rel:  "subsection",
				Href: opdsURL(base, "/opds/search", entry.Params),
				Type: opdsAcquisitionTy,
			}},
		})
	}

	links := opdsPagination{
		request: r,
		base:    base,
		total:   total,
		limit:   limit,
		offset:  offset,
	}.links(opdsAtomType)
	links = append(links, opdsLink{Rel: "start", Href: base + "/opds", Type: opdsAtomType})

	feed := opdsFeed{
		ID:      opdsURL(base, r.URL.Path, r.URL.Query()),
		Title:   "Categories",
		Updated: updated,
		Kind:    opdsAtomType,
		Links:   links,
		Entries: feedEntries,
		Total:   total,
		Limit:   limit,
		Offset:  offset,
	}
	writeOPDSFeed(w, feed)
}

func (c *Server) opdsLanguageCounts(ctx context.Context, dbs []string) map[string]int64 {
	languages := make(map[string]int64)
	for _, dbPath := range dbs {
		_ = c.execDB(ctx, dbPath, func(ctx context.Context, sqlDB *sql.DB) error {
			stats, statsErr := database.New(sqlDB).GetLanguageStats(ctx)
			if statsErr != nil {
				return statsErr
			}
			for _, stat := range stats {
				if stat.Language.Valid && stat.Language.String != "" {
					languages[stat.Language.String] += stat.Count
				}
			}
			return nil
		})
	}
	return languages
}

func buildOPDSCategoryOptions(counts, languages map[string]int64) []opdsCategoryOption {
	entries := make([]opdsCategoryOption, 0, len(counts)+len(languages))
	for category, count := range counts {
		if category == "" {
			continue
		}
		entries = append(entries, opdsCategoryOption{
			Title:  "Category: " + category,
			Kind:   "category",
			Value:  category,
			Count:  count,
			Params: url.Values{"category": {category}},
		})
	}
	for language, count := range languages {
		entries = append(entries, opdsCategoryOption{
			Title:  "Language: " + language,
			Kind:   "language",
			Value:  language,
			Count:  count,
			Params: url.Values{"language": {language}},
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Kind != entries[j].Kind {
			return entries[i].Kind < entries[j].Kind
		}
		left := strings.ToLower(entries[i].Value)
		right := strings.ToLower(entries[j].Value)
		if left != right {
			return left < right
		}
		return entries[i].Value < entries[j].Value
	})
	return entries
}

func (c *Server) handleOPDSItem(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		http.Error(w, "Path required", http.StatusBadRequest)
		return
	}
	dbs, ok := c.metadataDetailsDatabases(w, r.URL.Query().Get("db"))
	if !ok {
		return
	}
	details, found, err := c.lookupMetadataDetails(r.Context(), dbs, path)
	if err != nil {
		logging.Log.Error("OPDS item query failed", "path", path, "error", err)
		http.Error(w, "Failed to load item", http.StatusInternalServerError)
		return
	}
	if !found || details == nil {
		http.Error(w, "Media not found", http.StatusNotFound)
		return
	}

	base := opdsBaseURL(r)
	entry := opdsAcquisitionEntry(base, details, nil)
	title := entry.Title
	writeOPDSFeed(w, opdsFeed{
		ID:      entry.ID,
		Title:   title,
		Updated: entry.Updated,
		Kind:    opdsAcquisitionTy,
		Links: []opdsLink{
			{Rel: "self", Href: entry.ID, Type: opdsAcquisitionTy},
			{Rel: "start", Href: base + "/opds", Type: opdsAtomType},
		},
		Entries: []opdsEntry{entry},
	})
}

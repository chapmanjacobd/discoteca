package server_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/chapmanjacobd/discoteca/internal/db"
	"github.com/chapmanjacobd/discoteca/internal/models"
	"github.com/chapmanjacobd/discoteca/internal/server"
)

type opdsTestFeed struct {
	XMLName xml.Name        `xml:"feed"`
	ID      string          `xml:"id"`
	Title   string          `xml:"title"`
	Total   int             `xml:"totalResults"`
	Links   []opdsTestLink  `xml:"link"`
	Entries []opdsTestEntry `xml:"entry"`
}

type opdsTestLink struct {
	Rel   string `xml:"rel,attr"`
	Href  string `xml:"href,attr"`
	Type  string `xml:"type,attr"`
	Title string `xml:"title,attr"`
}

type opdsTestEntry struct {
	Title   string `xml:"title"`
	ID      string `xml:"id"`
	Content string `xml:"content"`
	Authors []struct {
		Name string `xml:"name"`
	} `xml:"author"`
	Categories []struct {
		Term string `xml:"term,attr"`
	} `xml:"category"`
	Publisher   string `xml:"publisher"`
	Language    string `xml:"language"`
	Issued      string `xml:"issued"`
	Identifiers []struct {
		Scheme string `xml:"scheme,attr"`
		Value  string `xml:",chardata"`
	} `xml:"identifier"`
	Links []opdsTestLink `xml:"link"`
}

func seedOPDSMedia(t *testing.T, sqlDB *sql.DB, path, title, mediaType string) {
	t.Helper()
	_, err := sqlDB.Exec(`
		INSERT INTO media (path, title, media_type, artist, categories, language, score, description, size, time_modified)
		VALUES (?, ?, ?, 'Author & Co', ';Fantasy;Adventure;', 'eng', 4, 'Fallback description', 1024, 1700000000)
	`, path, title, mediaType)
	if err != nil {
		t.Fatalf("seed media %s: %v", path, err)
	}
}

func cacheOPDSDetails(t *testing.T, sqlDB *sql.DB, libraryDir string, details models.MetadataDetails) {
	t.Helper()
	payload, err := json.Marshal(details)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.New(sqlDB).ReplaceCalibreMetadata(
		context.Background(),
		libraryDir,
		[]db.UpsertCalibreMetadataParams{{
			MediaPath:     details.Path,
			SourceLibrary: libraryDir,
			CalibreBookID: details.CalibreBookID,
			Details:       string(payload),
			UpdatedAt:     details.UpdatedAt,
		}},
	); err != nil {
		t.Fatal(err)
	}
}

func getOPDS(t *testing.T, srv *server.Server, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	w := httptest.NewRecorder()
	srv.Mux().ServeHTTP(w, req)
	return w
}

func decodeOPDSFeed(t *testing.T, w *httptest.ResponseRecorder) opdsTestFeed {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "application/atom+xml") {
		t.Errorf("Content-Type = %q", ct)
	}
	var feed opdsTestFeed
	if err := xml.Unmarshal(w.Body.Bytes(), &feed); err != nil {
		t.Fatalf("invalid OPDS XML: %v\n%s", err, w.Body.String())
	}
	return feed
}

func findOPDSLink(links []opdsTestLink, rel string) (opdsTestLink, bool) {
	for _, link := range links {
		if link.Rel == rel {
			return link, true
		}
	}
	return opdsTestLink{}, false
}

func TestOPDSNavigationRootAndSearchDescription(t *testing.T) {
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	seedOPDSMedia(t, sqlDB, "/library/Alice/Book.epub", "Book", "text")
	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()

	feed := decodeOPDSFeed(t, getOPDS(t, srv, "/opds"))
	if feed.Title != "Discoteca Catalog" {
		t.Errorf("root title = %q", feed.Title)
	}
	if _, ok := findOPDSLink(feed.Links, "self"); !ok {
		t.Error("root feed missing self link")
	}
	search, ok := findOPDSLink(feed.Links, "search")
	if !ok || !strings.HasSuffix(search.Href, "/opds/search.xml") {
		t.Errorf("search link = %#v", search)
	}
	hrefs := make(map[string]bool)
	for _, entry := range feed.Entries {
		for _, link := range entry.Links {
			hrefs[link.Href] = true
		}
	}
	for _, fragment := range []string{"/opds/folders", "/opds/categories", "/opds/search"} {
		found := false
		for href := range hrefs {
			if strings.Contains(href, fragment) {
				found = true
			}
		}
		if !found {
			t.Errorf("root feed missing navigation to %s: %#v", fragment, hrefs)
		}
	}

	w := getOPDS(t, srv, "/opds/search.xml")
	if w.Code != http.StatusOK {
		t.Fatalf("search.xml status = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "/opds/search?q=") {
		t.Errorf("search template missing: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "q={searchTerms}") {
		t.Errorf("search template placeholder missing: %s", w.Body.String())
	}
}

func TestOPDSFoldersAndAcquisitionLinks(t *testing.T) {
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	libraryDir := "/library"
	epubPath := "/library/Alice/Test & <Book> (1)/Test & <Book> - Alice.epub"
	pdfPath := "/library/Alice/Test & <Book> (1)/Test & <Book> - Alice.pdf"
	seedOPDSMedia(t, sqlDB, epubPath, "Test & <Book>", "text")
	seedOPDSMedia(t, sqlDB, pdfPath, "Test & <Book>", "text")
	seriesIndex := 2.5
	rating := 8.0
	size := int64(100)
	cacheOPDSDetails(t, sqlDB, libraryDir, models.MetadataDetails{
		Path:          epubPath,
		ReadOnly:      true,
		Title:         "Test & <Book>",
		Format:        "EPUB",
		Authors:       []string{"Alice", "Bob"},
		Series:        "The Series",
		SeriesIndex:   &seriesIndex,
		Publisher:     "Example Press",
		Tags:          []string{"Fantasy", "Adventure"},
		Language:      "eng",
		Rating:        &rating,
		Description:   "A <dangerous> & fun read",
		Identifiers:   map[string]string{"isbn": "9780000000001"},
		Publication:   &models.PublicationMetadata{PubDate: "2020-01-02", Added: "2021-02-03", UUID: "test-uuid"},
		SourceLibrary: libraryDir,
		CalibreBookID: 1,
		UpdatedAt:     1700000000,
		Formats: []models.FormatDetails{
			{Format: "EPUB", Path: epubPath, Size: &size},
			{Format: "PDF", Path: pdfPath, Size: &size},
		},
	})
	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()

	libraryFeed := decodeOPDSFeed(t, getOPDS(t, srv, "/opds/folders?path=/library"))
	if len(libraryFeed.Entries) != 1 {
		t.Fatalf("library entries = %d, want 1", len(libraryFeed.Entries))
	}
	alice := libraryFeed.Entries[0]
	if alice.Title != "Alice" {
		t.Errorf("folder title = %q", alice.Title)
	}
	subsection, ok := findOPDSLink(alice.Links, "subsection")
	if !ok || !strings.Contains(subsection.Href, "path=%2Flibrary%2FAlice%2F") {
		t.Errorf("folder link = %#v", subsection)
	}

	folderTarget := "/opds/folders?path=" + url.QueryEscape("/library/Alice/Test & <Book> (1)")
	folderResp := getOPDS(t, srv, folderTarget)
	folderFeed := decodeOPDSFeed(t, folderResp)
	if len(folderFeed.Entries) != 2 {
		t.Fatalf("alice entries = %d, want 2 (EPUB and PDF)", len(folderFeed.Entries))
	}
	entry := folderFeed.Entries[0]
	if entry.Title != "Test & <Book>" {
		t.Errorf("entry title = %q", entry.Title)
	}
	if entry.Content != "A <dangerous> & fun read" {
		t.Errorf("entry content = %q", entry.Content)
	}
	if entry.Publisher != "Example Press" || entry.Language != "eng" || entry.Issued != "2020-01-02" {
		t.Errorf("entry metadata = %#v", entry)
	}
	if len(entry.Authors) != 2 || entry.Authors[0].Name != "Alice" || entry.Authors[1].Name != "Bob" {
		t.Errorf("authors = %#v", entry.Authors)
	}
	acquisitions := make([]opdsTestLink, 0)
	for _, link := range entry.Links {
		if link.Rel == "http://opds-spec.org/acquisition" {
			acquisitions = append(acquisitions, link)
		}
	}
	if len(acquisitions) != 2 {
		t.Fatalf("acquisition links = %#v", acquisitions)
	}
	if acquisitions[0].Type != "application/epub+zip" || acquisitions[1].Type != "application/pdf" {
		t.Errorf("acquisition types = %q / %q", acquisitions[0].Type, acquisitions[1].Type)
	}
	if !strings.Contains(acquisitions[0].Href, "/api/raw?") || !strings.Contains(acquisitions[0].Href, "path=") {
		t.Errorf("acquisition href = %q", acquisitions[0].Href)
	}
	if _, ok := findOPDSLink(entry.Links, "http://opds-spec.org/image"); !ok {
		t.Error("entry missing image link")
	}
	if !strings.Contains(folderResp.Body.String(), `name="series" content="The Series"`) {
		t.Error("folder feed missing series metadata")
	}
	if strings.Contains(folderResp.Body.String(), "<title>Test & <Book>") {
		t.Error("title was not XML escaped")
	}
	if !strings.Contains(folderResp.Body.String(), "&lt;dangerous&gt;") {
		t.Error("description was not XML escaped")
	}

	// The EPUB and PDF endpoints can be requested through acquisition links.
	for _, entry := range folderFeed.Entries {
		acq, ok := findOPDSLink(entry.Links, "http://opds-spec.org/acquisition")
		if !ok {
			t.Fatalf("entry %s missing acquisition", entry.ID)
		}
		if !strings.HasPrefix(acq.Href, "http://example.com/api/raw?") {
			t.Errorf("unexpected acquisition URL %q", acq.Href)
		}
	}
}

func TestOPDSItemDetailAndMissingMetadata(t *testing.T) {
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	libraryDir := "/library"
	bookPath := "/library/Book.epub"
	barePath := "/library/Bare.epub"
	seedOPDSMedia(t, sqlDB, bookPath, "Rich Book", "text")
	seedOPDSMedia(t, sqlDB, barePath, "Bare Book", "text")
	cacheOPDSDetails(t, sqlDB, libraryDir, models.MetadataDetails{
		Path:        bookPath,
		ReadOnly:    true,
		Title:       "Rich Book",
		Authors:     []string{"Alice"},
		Series:      "Saga",
		Publisher:   "Press",
		Tags:        []string{"Sci-Fi"},
		Language:    "fra",
		Description: "Description",
		Identifiers: map[string]string{"isbn": "123"},
		Publication: &models.PublicationMetadata{PubDate: "2022-05-06"},
		Formats: []models.FormatDetails{
			{Format: "EPUB", Path: bookPath},
			{Format: "PDF", Path: "/library/Book.pdf"},
		},
	})
	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()

	w := getOPDS(t, srv, "/opds/item?path="+url.QueryEscape(bookPath))
	feed := decodeOPDSFeed(t, w)
	if len(feed.Entries) != 1 {
		t.Fatalf("item entries = %d", len(feed.Entries))
	}
	entry := feed.Entries[0]
	if entry.Title != "Rich Book" || entry.Publisher != "Press" || entry.Language != "fra" {
		t.Errorf("item entry = %#v", entry)
	}
	raw := w.Body.String()
	for _, fragment := range []string{"Saga", "123", "2022-05-06", "Sci-Fi"} {
		if !strings.Contains(raw, fragment) {
			t.Errorf("item XML missing %q: %s", fragment, raw)
		}
	}
	acqCount := 0
	for _, link := range entry.Links {
		if link.Rel == "http://opds-spec.org/acquisition" {
			acqCount++
		}
	}
	if acqCount != 2 {
		t.Errorf("item acquisition links = %d, want 2", acqCount)
	}

	bareFeed := decodeOPDSFeed(t, getOPDS(t, srv, "/opds/item?path="+url.QueryEscape(barePath)))
	if len(bareFeed.Entries) != 1 || bareFeed.Entries[0].Title != "Bare Book" {
		t.Errorf("bare item feed = %#v", bareFeed)
	}
	bareRaw := getOPDS(t, srv, "/opds/item?path="+url.QueryEscape(barePath)).Body.String()
	if strings.Contains(bareRaw, "<dc:publisher>") || strings.Contains(bareRaw, "<dc:identifier") {
		t.Errorf("bare item should omit missing metadata: %s", bareRaw)
	}

	missing := getOPDS(t, srv, "/opds/item?path=/missing.epub")
	if missing.Code != http.StatusNotFound {
		t.Errorf("missing item status = %d", missing.Code)
	}
}

func TestOPDSPaginationAndStableContinuation(t *testing.T) {
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	for i := range 5 {
		path := "/library/Book " + string(rune('A'+i)) + ".epub"
		seedOPDSMedia(t, sqlDB, path, "Book "+string(rune('A'+i)), "text")
	}
	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()

	first := decodeOPDSFeed(t, getOPDS(t, srv, "/opds/search?limit=2"))
	if first.Total != 5 || len(first.Entries) != 2 {
		t.Fatalf("first page total=%d entries=%d", first.Total, len(first.Entries))
	}
	next, ok := findOPDSLink(first.Links, "next")
	if !ok {
		t.Fatal("first page missing next link")
	}
	if !strings.Contains(next.Href, "offset=2") || !strings.Contains(next.Href, "limit=2") {
		t.Errorf("next link = %q", next.Href)
	}
	if _, found := findOPDSLink(first.Links, "previous"); found {
		t.Error("first page should not have previous link")
	}

	second := decodeOPDSFeed(t, getOPDS(t, srv, next.Href))
	if len(second.Entries) != 2 {
		t.Fatalf("second page entries = %d", len(second.Entries))
	}
	if previous, found := findOPDSLink(second.Links, "previous"); !found || strings.Contains(previous.Href, "offset=") {
		// offset=0 is omitted; the previous link targets the first page.
		t.Errorf("previous link = %#v", previous)
	}
	secondNext, found := findOPDSLink(second.Links, "next")
	if !found || !strings.Contains(secondNext.Href, "offset=4") {
		t.Fatalf("second next link = %#v", secondNext)
	}
	last := decodeOPDSFeed(t, getOPDS(t, srv, secondNext.Href))
	if len(last.Entries) != 1 || last.Total != 5 {
		t.Fatalf("last page entries=%d total=%d", len(last.Entries), last.Total)
	}
	if _, found := findOPDSLink(last.Links, "next"); found {
		t.Error("last page should not have next link")
	}

	seen := make(map[string]bool)
	for _, page := range [][]opdsTestEntry{first.Entries, second.Entries, last.Entries} {
		for _, entry := range page {
			if seen[entry.ID] {
				t.Errorf("duplicate entry across pages: %s", entry.ID)
			}
			seen[entry.ID] = true
		}
	}
	if len(seen) != 5 {
		t.Errorf("continuation saw %d unique entries, want 5", len(seen))
	}

	page2 := decodeOPDSFeed(t, getOPDS(t, srv, "/opds/search?limit=2&page=2"))
	if len(page2.Entries) != 2 || page2.Entries[0].ID != second.Entries[0].ID {
		t.Errorf("page=2 did not match offset continuation")
	}

	folderFirst := decodeOPDSFeed(t, getOPDS(t, srv, "/opds/folders?path=/library&limit=2"))
	if folderFirst.Total != 5 || len(folderFirst.Entries) != 2 {
		t.Errorf("folder pagination total=%d entries=%d", folderFirst.Total, len(folderFirst.Entries))
	}
	if _, ok := findOPDSLink(folderFirst.Links, "next"); !ok {
		t.Error("folder feed missing next link")
	}
}

func TestOPDSCategoriesAndFilteredSearch(t *testing.T) {
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	seedOPDSMedia(t, sqlDB, "/library/A.epub", "Alpha", "text")
	seedOPDSMedia(t, sqlDB, "/library/B.epub", "Beta", "text")
	if _, err := sqlDB.Exec(`
		UPDATE media SET categories = ';Fantasy;' WHERE path = '/library/A.epub';
		UPDATE media SET categories = ';History;', language = 'fra' WHERE path = '/library/B.epub';
	`); err != nil {
		t.Fatal(err)
	}
	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()

	categories := decodeOPDSFeed(t, getOPDS(t, srv, "/opds/categories"))
	if len(categories.Entries) < 3 {
		t.Fatalf("categories entries = %d, want at least 3", len(categories.Entries))
	}
	var fantasyLink string
	for _, entry := range categories.Entries {
		if entry.Title == "Category: Fantasy" {
			link, ok := findOPDSLink(entry.Links, "subsection")
			if !ok {
				t.Fatal("category entry missing link")
			}
			fantasyLink = link.Href
		}
	}
	if fantasyLink == "" {
		t.Fatalf("Fantasy category not found: %#v", categories.Entries)
	}
	filtered := decodeOPDSFeed(t, getOPDS(t, srv, fantasyLink))
	if len(filtered.Entries) != 1 || filtered.Entries[0].Title != "Alpha" {
		t.Errorf("category search entries = %#v", filtered.Entries)
	}

	search := decodeOPDSFeed(t, getOPDS(t, srv, "/opds/search?q=Beta"))
	if len(search.Entries) != 1 || search.Entries[0].Title != "Beta" {
		t.Errorf("search q results = %#v", search.Entries)
	}
}

func TestOPDSCategoriesPagination(t *testing.T) {
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	for i := range 5 {
		path := "/library/Book " + string(rune('A'+i)) + ".epub"
		seedOPDSMedia(t, sqlDB, path, "Book", "text")
		if _, err := sqlDB.Exec(
			`UPDATE media SET categories = ? WHERE path = ?`,
			";Category "+string(rune('A'+i))+";",
			path,
		); err != nil {
			t.Fatal(err)
		}
	}
	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()

	first := decodeOPDSFeed(t, getOPDS(t, srv, "/opds/categories?limit=2"))
	if first.Total != 6 || len(first.Entries) != 2 {
		t.Fatalf("first categories page total=%d entries=%d", first.Total, len(first.Entries))
	}
	next, ok := findOPDSLink(first.Links, "next")
	if !ok || !strings.Contains(next.Href, "offset=2") {
		t.Fatalf("categories next link = %#v", next)
	}
	seen := map[string]bool{}
	pages := []opdsTestFeed{first}
	for nextHref := next.Href; nextHref != ""; {
		page := decodeOPDSFeed(t, getOPDS(t, srv, nextHref))
		pages = append(pages, page)
		link, ok := findOPDSLink(page.Links, "next")
		if !ok {
			break
		}
		nextHref = link.Href
	}
	for _, page := range pages {
		for _, entry := range page.Entries {
			seen[entry.ID] = true
		}
	}
	if len(seen) != 6 {
		t.Errorf("categories pagination saw %d unique entries, want 6", len(seen))
	}
}

func TestOPDSIsReadOnly(t *testing.T) {
	dbPath, sqlDB := setupMetadataDetailsDB(t)
	seedOPDSMedia(t, sqlDB, "/library/A.epub", "Alpha", "text")
	srv := &server.Server{Databases: []string{dbPath}, ReadOnly: true}
	defer srv.Close()

	req := httptest.NewRequest(http.MethodPost, "/opds", nil)
	w := httptest.NewRecorder()
	srv.Mux().ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /opds status = %d, want 405", w.Code)
	}
}

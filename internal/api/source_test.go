package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"booktorr/internal/db"
	"booktorr/internal/events"
)

func insertSourceTestBook(t *testing.T, database *db.DB, torrentID int64, dedupHash, title, ext, fileName string) int64 {
	t.Helper()
	tx, err := database.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck
	res, err := tx.Exec(
		`INSERT INTO books(dedup_hash,title,authors,series,lang,year) VALUES(?,?,?,?,?,?)`,
		dedupHash, title, "Автор", "Серия", "ru", 2020)
	if err != nil {
		t.Fatal(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(
		`INSERT INTO book_sources(book_id,torrent_id,file_name,ext,file_size) VALUES(?,?,?,?,?)`,
		id, torrentID, fileName, ext, 1024); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return id
}

func sourceTestServer(t *testing.T) (*httptest.Server, *db.DB) {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	srv := httptest.NewServer(NewServer(database, nil, nil, events.New(), nil, t.TempDir()).Handler())
	t.Cleanup(func() { srv.Close() })
	return srv, database
}

func TestDownloadBookSourceNotFoundOtherBook(t *testing.T) {
	srv, database := sourceTestServer(t)
	torrentID, err := database.InsertTorrent("dddddddddddddddddddddddddddddddddddddddd", "src-test", 0)
	if err != nil {
		t.Fatal(err)
	}
	bookA := insertSourceTestBook(t, database, torrentID, "hash-a", "Книга A", "fb2", "a.fb2")
	bookB := insertSourceTestBook(t, database, torrentID, "hash-b", "Книга B", "pdf", "b.pdf")

	var sourceB int64
	if err := database.QueryRow(`SELECT id FROM book_sources WHERE book_id=?`, bookB).Scan(&sourceB); err != nil {
		t.Fatal(err)
	}

	resp, err := http.Get(fmt.Sprintf("%s/api/books/%d/download?source_id=%d", srv.URL, bookA, sourceB))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for a source that belongs to another book", resp.StatusCode)
	}
	var body struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Error != "book source not found" {
		t.Fatalf("error = %q, want %q", body.Error, "book source not found")
	}
}

func TestResolveBookSourceOtherBookIs404(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	srv := NewServer(database, nil, nil, events.New(), nil, t.TempDir())

	torrentID, err := database.InsertTorrent("dddddddddddddddddddddddddddddddddddddddd", "src-test", 0)
	if err != nil {
		t.Fatal(err)
	}
	bookA := insertSourceTestBook(t, database, torrentID, "hash-a", "Книга A", "fb2", "a.fb2")
	bookB := insertSourceTestBook(t, database, torrentID, "hash-b", "Книга B", "pdf", "b.pdf")
	var sourceB int64
	if err := database.QueryRow(`SELECT id FROM book_sources WHERE book_id=?`, bookB).Scan(&sourceB); err != nil {
		t.Fatal(err)
	}

	src, otherBook, err := srv.resolveBookSource(bookA, sourceB)
	if err != nil {
		t.Fatalf("resolveBookSource: %v", err)
	}
	if !otherBook {
		t.Fatalf("source of book B used on book A must be reported as otherBook=true")
	}
	if src == nil || src.BookID != bookB {
		t.Fatalf("src = %+v, want the source row to be returned with BookID=%d", src, bookB)
	}
}

func TestResolveBookSourceStaleFallsBackToExt(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	srv := NewServer(database, nil, nil, events.New(), nil, t.TempDir())

	torrentID, err := database.InsertTorrent("dddddddddddddddddddddddddddddddddddddddd", "src-test", 0)
	if err != nil {
		t.Fatal(err)
	}
	_ = insertSourceTestBook(t, database, torrentID, "hash-a", "Книга A", "fb2", "a.fb2")

	// A source id that no longer exists (stale after reindex) must not be
	// treated as "belongs to another book": resolveBookSource returns nil,nil
	// so callers fall back to the extension-based default behaviour.
	src, otherBook, err := srv.resolveBookSource(1, 99999)
	if err != nil {
		t.Fatalf("resolveBookSource: %v", err)
	}
	if otherBook {
		t.Fatalf("stale source_id must not be reported as otherBook=true")
	}
	if src != nil {
		t.Fatalf("src = %+v, want nil for a stale source id", src)
	}
}

func TestResolveBookSourceOwnSourceIsReturned(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	srv := NewServer(database, nil, nil, events.New(), nil, t.TempDir())

	torrentID, err := database.InsertTorrent("dddddddddddddddddddddddddddddddddddddddd", "src-test", 0)
	if err != nil {
		t.Fatal(err)
	}
	bookA := insertSourceTestBook(t, database, torrentID, "hash-a", "Книга A", "fb2", "a.fb2")
	var sourceA int64
	if err := database.QueryRow(`SELECT id FROM book_sources WHERE book_id=?`, bookA).Scan(&sourceA); err != nil {
		t.Fatal(err)
	}

	src, otherBook, err := srv.resolveBookSource(bookA, sourceA)
	if err != nil {
		t.Fatalf("resolveBookSource: %v", err)
	}
	if otherBook {
		t.Fatalf("own source must not be reported as otherBook=true")
	}
	if src == nil || src.ID != sourceA || src.BookID != bookA {
		t.Fatalf("src = %+v, want the book's own source %d", src, sourceA)
	}
}

func TestOpenLocalSourceNotFoundOtherBook(t *testing.T) {
	srv, database := sourceTestServer(t)
	torrentID, err := database.InsertTorrent("dddddddddddddddddddddddddddddddddddddddd", "src-test", 0)
	if err != nil {
		t.Fatal(err)
	}
	bookA := insertSourceTestBook(t, database, torrentID, "hash-a", "Книга A", "fb2", "a.fb2")
	bookB := insertSourceTestBook(t, database, torrentID, "hash-b", "Книга B", "pdf", "b.pdf")

	var sourceB int64
	if err := database.QueryRow(`SELECT id FROM book_sources WHERE book_id=?`, bookB).Scan(&sourceB); err != nil {
		t.Fatal(err)
	}

	resp, err := http.PostForm(fmt.Sprintf("%s/api/books/%d/open-local?source_id=%d", srv.URL, bookA, sourceB), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("open status = %d, want 404 for a source that belongs to another book", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "book source not found") {
		t.Fatalf("open body = %q, want %q", string(body), "book source not found")
	}
}

func TestPlaylistSourceNotFoundOtherBook(t *testing.T) {
	srv, database := sourceTestServer(t)
	torrentID, err := database.InsertTorrent("dddddddddddddddddddddddddddddddddddddddd", "src-test", 0)
	if err != nil {
		t.Fatal(err)
	}
	bookA := insertSourceTestBook(t, database, torrentID, "hash-a", "Книга A", "fb2", "a.fb2")
	bookB := insertSourceTestBook(t, database, torrentID, "hash-b", "Книга B", "pdf", "b.pdf")

	var sourceB int64
	if err := database.QueryRow(`SELECT id FROM book_sources WHERE book_id=?`, bookB).Scan(&sourceB); err != nil {
		t.Fatal(err)
	}

	resp, err := http.Get(fmt.Sprintf("%s/api/books/%d/playlist.m3u8?source_id=%d", srv.URL, bookA, sourceB))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("playlist status = %d, want 404 for a source that belongs to another book", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "book source not found") {
		t.Fatalf("playlist body = %q, want %q", string(body), "book source not found")
	}
}

func TestDownloadBookEPUBSourceNotFB2(t *testing.T) {
	srv, database := sourceTestServer(t)
	torrentID, err := database.InsertTorrent("dddddddddddddddddddddddddddddddddddddddd", "src-test", 0)
	if err != nil {
		t.Fatal(err)
	}
	bookA := insertSourceTestBook(t, database, torrentID, "hash-a", "Книга A", "fb2", "a.fb2")

	// Add a second (pdf) source to the SAME book so format=epub can be pinned
	// to a non-fb2 source.
	if _, err := database.Exec(`INSERT INTO book_sources(book_id,torrent_id,file_name,ext,file_size) VALUES(?,?,?,?,?)`, bookA, torrentID, "a.pdf", "pdf", 1024); err != nil {
		t.Fatal(err)
	}
	var pdfSource int64
	if err := database.QueryRow(`SELECT id FROM book_sources WHERE book_id=? AND ext='pdf'`, bookA).Scan(&pdfSource); err != nil {
		t.Fatal(err)
	}

	resp, err := http.Get(fmt.Sprintf("%s/api/books/%d/download?format=epub&source_id=%d", srv.URL, bookA, pdfSource))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for a non-fb2 source pinned with format=epub", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "Конвертация в EPUB поддерживается только для формата FB2") {
		t.Fatalf("body = %q, want the FB2-only EPUB message", string(body))
	}
}

func TestOPDSBookEntryMultiAcquisition(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	srv := NewServer(database, nil, nil, events.New(), nil, t.TempDir())
	book := db.Book{
		ID:    42,
		Title: "Мультиформат",
		Ext:   "fb2",
		Sources: []db.BookSource{
			{ID: 101, BookID: 42, Ext: "fb2", FileName: "book.fb2"},
			{ID: 102, BookID: 42, Ext: "pdf", FileName: "book.pdf"},
			{ID: 103, BookID: 42, Ext: "audio", FileName: "book.mp3"},
		},
	}
	entry := srv.bookOPDSEntry(book, "http://example.com")
	var acq []opdsLink
	for _, l := range entry.Links {
		if l.Rel == opdsRelAcq {
			acq = append(acq, l)
		}
	}
	if len(acq) < 2 {
		t.Fatalf("expected >=2 acquisition links for a multi-format card, got %d: %+v", len(acq), acq)
	}
	seen := map[string]bool{}
	for _, l := range acq {
		seen[l.Type] = true
		if !strings.Contains(l.Href, "source_id=") {
			t.Errorf("acquisition href must pin source_id: %s", l.Href)
		}
	}
	if !seen["application/epub+zip"] {
		t.Errorf("fb2 card must keep an EPUB acquisition link; types seen: %v", seen)
	}
	if !seen["audio/x-mpegurl"] {
		t.Errorf("audio source must collapse to a single audio acquisition link; types seen: %v", seen)
	}
}

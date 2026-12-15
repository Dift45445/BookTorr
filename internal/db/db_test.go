package db_test

import (
	"path/filepath"
	"testing"

	"booktorr/internal/db"
)

func TestOpenDB(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	// Verify schema tables exist
	tables := []string{"torrents", "books", "my_shelf"}
	for _, table := range tables {
		var name string
		err := database.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name)
		if err != nil {
			t.Errorf("Table %q not found: %v", table, err)
		}
	}

	// Verify FTS5 virtual table
	var ftsName string
	err = database.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='books_fts'`).Scan(&ftsName)
	if err != nil {
		t.Errorf("books_fts FTS5 table not found: %v", err)
	}
}

func TestTorrentCRUD(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	hash := "deadbeefdeadbeef01234567"
	_, err = database.InsertTorrent(hash, "magnet:?xt=urn:btih:deadbeef", 0)
	if err != nil {
		t.Fatalf("InsertTorrent: %v", err)
	}

	torrent, err := database.GetTorrentByHash(hash)
	if err != nil {
		t.Fatalf("GetTorrentByHash: %v", err)
	}
	if torrent.Status != db.StatusPending {
		t.Errorf("Expected PENDING, got %s", torrent.Status)
	}

	if err := database.UpdateTorrentStatus(hash, db.StatusIndexed, 42); err != nil {
		t.Fatalf("UpdateTorrentStatus: %v", err)
	}

	torrent, err = database.GetTorrentByHash(hash)
	if err != nil {
		t.Fatalf("GetTorrentByHash after update: %v", err)
	}
	if torrent.Status != db.StatusIndexed {
		t.Errorf("Expected INDEXED, got %s", torrent.Status)
	}
	if torrent.BookCount != 42 {
		t.Errorf("Expected 42 books, got %d", torrent.BookCount)
	}
	if torrent.IndexedAt == nil {
		t.Error("indexed_at should be set after INDEXED status")
	}

	list, err := database.ListTorrents()
	if err != nil {
		t.Fatalf("ListTorrents: %v", err)
	}
	if len(list) != 1 {
		t.Errorf("Expected 1 torrent, got %d", len(list))
	}

	if err := database.DeleteTorrent(hash); err != nil {
		t.Fatalf("DeleteTorrent: %v", err)
	}
	list, _ = database.ListTorrents()
	if len(list) != 0 {
		t.Error("Expected 0 torrents after delete")
	}
}

func TestSearchEmptyDB(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	books, total, err := database.SearchBooks("test", "", "", 1, 10)
	if err != nil {
		t.Fatalf("SearchBooks: %v", err)
	}
	if total != 0 || len(books) != 0 {
		t.Errorf("Expected 0 results in empty DB, got %d/%d", len(books), total)
	}
}

func TestSearchByTorrentID(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	hashA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hashB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	torrentA, err := database.InsertTorrent(hashA, "magnet:?xt=urn:btih:"+hashA, 0)
	if err != nil {
		t.Fatalf("InsertTorrent A: %v", err)
	}
	torrentB, err := database.InsertTorrent(hashB, "magnet:?xt=urn:btih:"+hashB, 0)
	if err != nil {
		t.Fatalf("InsertTorrent B: %v", err)
	}
	if err := database.BatchInsertBooks(torrentA, []db.BookInsert{{
		DedupHash: "book-a", ArchiveName: "a.zip", FileName: "a.fb2",
		Ext: "fb2", Title: "Alpha", Authors: "Author A",
	}}); err != nil {
		t.Fatalf("BatchInsertBooks A: %v", err)
	}
	if err := database.BatchInsertBooks(torrentB, []db.BookInsert{{
		DedupHash: "book-b", ArchiveName: "b.zip", FileName: "b.fb2",
		Ext: "fb2", Title: "Beta", Authors: "Author B",
	}}); err != nil {
		t.Fatalf("BatchInsertBooks B: %v", err)
	}

	books, total, err := database.SearchBooksAdvanced(db.SearchParams{
		TorrentID: torrentB, Page: 1, PageSize: 10,
	})
	if err != nil {
		t.Fatalf("SearchBooksAdvanced: %v", err)
	}
	if total != 1 || len(books) != 1 {
		t.Fatalf("filtered search: total=%d books=%d", total, len(books))
	}
	if books[0].Title != "Beta" || books[0].TorrentID != torrentB {
		t.Fatalf("filtered search returned %q from torrent %d", books[0].Title, books[0].TorrentID)
	}
}

func TestDeleteTorrentKeepsShelfAndHidesOrphans(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	hash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	torrentID, err := database.InsertTorrent(hash, "magnet:?xt=urn:btih:"+hash, 0)
	if err != nil {
		t.Fatalf("InsertTorrent: %v", err)
	}
	if err := database.BatchInsertBooks(torrentID, []db.BookInsert{
		{
			DedupHash: "keep-book", ArchiveName: "keep.zip", FileName: "keep.fb2",
			Ext: "fb2", Title: "Keep", Authors: "Alice", Series: "Keep Series",
			SeriesNo: 1, Genre: "sf",
		},
		{
			DedupHash: "drop-book", ArchiveName: "drop.zip", FileName: "drop.fb2",
			Ext: "fb2", Title: "Drop", Authors: "Bob", Series: "Drop Series",
			SeriesNo: 1, Genre: "det",
		},
	}); err != nil {
		t.Fatalf("BatchInsertBooks: %v", err)
	}

	var keepID, dropID int64
	if err := database.QueryRow(`SELECT id FROM books WHERE title='Keep'`).Scan(&keepID); err != nil {
		t.Fatalf("keep book id: %v", err)
	}
	if err := database.QueryRow(`SELECT id FROM books WHERE title='Drop'`).Scan(&dropID); err != nil {
		t.Fatalf("drop book id: %v", err)
	}
	if err := database.AddToShelf(keepID, "/shelf/keep.fb2", nil, ""); err != nil {
		t.Fatalf("AddToShelf: %v", err)
	}

	if _, err := database.DeleteTorrentWithShelf(hash, true); err != nil {
		t.Fatalf("DeleteTorrentWithShelf: %v", err)
	}

	list, err := database.ListTorrents()
	if err != nil {
		t.Fatalf("ListTorrents: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("expected no torrents after delete, got %d", len(list))
	}

	if _, total, err := database.SearchBooks("Drop", "", "", 1, 10); err != nil {
		t.Fatalf("SearchBooks Drop: %v", err)
	} else if total != 0 {
		t.Errorf("orphan book must not be searchable, got %d", total)
	}
	if _, total, err := database.SearchBooks("Keep", "", "", 1, 10); err != nil {
		t.Fatalf("SearchBooks Keep: %v", err)
	} else if total != 1 {
		t.Errorf("shelf book must stay searchable, got %d", total)
	}

	series, err := database.ListSeries("", 100)
	if err != nil {
		t.Fatalf("ListSeries: %v", err)
	}
	for _, s := range series {
		if s.Name == "Drop Series" {
			t.Errorf("orphan series %q must be hidden", s.Name)
		}
	}
	genres, err := database.ListGenres("", 100)
	if err != nil {
		t.Fatalf("ListGenres: %v", err)
	}
	for _, g := range genres {
		if g.Name == "det" {
			t.Errorf("orphan genre %q must be hidden", g.Name)
		}
	}

	if err := database.CleanupOrphans(); err != nil {
		t.Fatalf("CleanupOrphans: %v", err)
	}

	var books, sources, shelves, archives, seriesCount, genreCount int
	for _, q := range []struct {
		name string
		dest *int
	}{
		{"books", &books},
		{"book_sources", &sources},
		{"my_shelf", &shelves},
		{"archives", &archives},
		{"series_dict", &seriesCount},
		{"genres_dict", &genreCount},
	} {
		if err := database.QueryRow(`SELECT COUNT(*) FROM ` + q.name).Scan(q.dest); err != nil {
			t.Fatalf("count %s: %v", q.name, err)
		}
	}
	if books != 1 || shelves != 1 {
		t.Errorf("expected one shelf book, got books=%d shelves=%d", books, shelves)
	}
	if sources != 0 || archives != 0 {
		t.Errorf("expected cascaded sources/archives removed, got sources=%d archives=%d", sources, archives)
	}
	if seriesCount != 1 || genreCount != 1 {
		t.Errorf("expected only shelf dictionary entries, got series=%d genres=%d", seriesCount, genreCount)
	}
	var exists int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books WHERE id=?`, dropID).Scan(&exists); err != nil {
		t.Fatalf("check dropped book: %v", err)
	}
	if exists != 0 {
		t.Error("orphan book was not cleaned")
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM books WHERE id=?`, keepID).Scan(&exists); err != nil {
		t.Fatalf("check kept book: %v", err)
	}
	if exists != 1 {
		t.Error("shelf book was removed by cleanup")
	}
}

func TestDeleteTorrentDoesNotReturnAfterReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "booktorr.db")
	database, err := db.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	hash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if _, err := database.InsertTorrent(hash, "magnet:?xt=urn:btih:"+hash, 0); err != nil {
		t.Fatalf("InsertTorrent: %v", err)
	}
	if err := database.DeleteTorrent(hash); err != nil {
		t.Fatalf("DeleteTorrent: %v", err)
	}
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := db.Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	list, err := reopened.ListTorrents()
	if err != nil {
		t.Fatalf("ListTorrents after reopen: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("deleted torrent returned after reopen: %+v", list)
	}
}

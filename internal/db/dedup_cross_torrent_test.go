package db_test

import (
	"testing"

	"booktorr/internal/db"
)

// TestSameBookInTwoTorrentsIsOneCard covers the main dedup promise: the same
// work delivered by two different torrents (and even in two different file
// formats) is a single catalog card with two sources.
func TestSameBookInTwoTorrentsIsOneCard(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	first, err := database.InsertTorrent("1111111111111111111111111111111111111111", "first.torrent", 0)
	if err != nil {
		t.Fatalf("first torrent: %v", err)
	}
	second, err := database.InsertTorrent("2222222222222222222222222222222222222222", "second.torrent", 0)
	if err != nil {
		t.Fatalf("second torrent: %v", err)
	}

	book := db.BookInsert{
		Title: "Пикник на обочине", Authors: "Стругацкий, Аркадий", Lang: "ru", Year: 1972,
	}
	firstBook := book
	firstBook.ArchiveName = "a.zip"
	firstBook.FileName = "a.fb2"
	firstBook.Ext = "fb2"
	firstBook.FileSize = 100

	secondBook := book
	secondBook.ArchiveName = "b.zip"
	secondBook.FileName = "b.epub"
	secondBook.Ext = "epub"
	secondBook.FileSize = 200

	for _, step := range []struct {
		torrentID int64
		book      db.BookInsert
	}{
		{first, firstBook},
		{second, secondBook},
	} {
		imp, err := database.NewBookImporter(step.torrentID)
		if err != nil {
			t.Fatalf("importer: %v", err)
		}
		if err := imp.Add([]db.BookInsert{step.book}); err != nil {
			t.Fatalf("add: %v", err)
		}
		if err := imp.Finalize(); err != nil {
			t.Fatalf("finalize: %v", err)
		}
	}

	var bookRows, sourceRows int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&bookRows); err != nil {
		t.Fatalf("count books: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM book_sources`).Scan(&sourceRows); err != nil {
		t.Fatalf("count sources: %v", err)
	}
	if bookRows != 1 || sourceRows != 2 {
		t.Fatalf("got %d book card(s) and %d source(s), want 1 card and 2 sources", bookRows, sourceRows)
	}

	books, total, err := database.SearchBooksAdvanced(db.SearchParams{Page: 1, PageSize: 20})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if total != 1 || len(books) != 1 {
		t.Fatalf("search returned total=%d len=%d, want a single card", total, len(books))
	}
	if len(books[0].Sources) != 2 {
		t.Fatalf("card has %d sources, want 2 (one per torrent)", len(books[0].Sources))
	}
	if books[0].Ext != "fb2" {
		t.Fatalf("card ext = %q, want fb2 (preferred text format)", books[0].Ext)
	}
}

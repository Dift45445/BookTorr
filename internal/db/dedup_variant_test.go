package db_test

import (
	"testing"

	"booktorr/internal/db"
)

// TestDedupHashVariantMatrix pins which metadata variants are treated as the
// same work. Identity is the normalized title plus an order-insensitive set of
// normalized author words; series, series number and language are deliberately
// not part of the key (they differ between INPX catalogs and plain torrents).
//
// A missing author is the one case that still splits: matching on title alone
// would merge unrelated books that happen to share a title, so it is left as a
// documented limitation instead of guessed.
func TestDedupHashVariantMatrix(t *testing.T) {
	base := db.BookInsert{
		Title: "Пикник на обочине", Authors: "Стругацкий, Аркадий", Lang: "ru",
		FileName: "a.fb2", Ext: "fb2", FileSize: 100,
	}
	cases := []struct {
		name      string
		mutate    func(b *db.BookInsert)
		wantCards int
	}{
		{"identical", func(b *db.BookInsert) {}, 1},
		{"different file/ext/size", func(b *db.BookInsert) {
			b.FileName, b.Ext, b.FileSize = "b.epub", "epub", 900
		}, 1},
		{"extra spaces in title", func(b *db.BookInsert) {
			b.Title = "Пикник  на  обочине"
		}, 1},
		{"trailing punctuation", func(b *db.BookInsert) {
			b.Title = "Пикник на обочине!"
		}, 1},
		{"yo instead of e", func(b *db.BookInsert) {
			b.Title = "Пикник на обочинё"
		}, 1},
		{"author without comma", func(b *db.BookInsert) {
			b.Authors = "Стругацкий Аркадий"
		}, 1},
		{"author missing", func(b *db.BookInsert) {
			b.Authors = ""
		}, 2},
		{"author reversed order", func(b *db.BookInsert) {
			b.Authors = "Аркадий Стругацкий"
		}, 1},
		{"upper case", func(b *db.BookInsert) {
			b.Title = "ПИКНИК НА ОБОЧИНЕ"
		}, 1},
		{"lang missing", func(b *db.BookInsert) {
			b.Lang = ""
		}, 1},
		{"different series", func(b *db.BookInsert) {
			b.Series, b.SeriesNo = "Другая серия", 7
		}, 1},
		{"different title, same author", func(b *db.BookInsert) {
			b.Title = "Улитка на склоне"
		}, 2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			database, err := db.Open(":memory:")
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer database.Close()

			torrentID, err := database.InsertTorrent(
				"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "x.torrent", 0)
			if err != nil {
				t.Fatalf("torrent: %v", err)
			}
			second := base
			tc.mutate(&second)

			imp, err := database.NewBookImporter(torrentID)
			if err != nil {
				t.Fatalf("importer: %v", err)
			}
			if err := imp.Add([]db.BookInsert{base, second}); err != nil {
				t.Fatalf("add: %v", err)
			}
			if err := imp.Finalize(); err != nil {
				t.Fatalf("finalize: %v", err)
			}

			var cards int
			if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&cards); err != nil {
				t.Fatalf("count: %v", err)
			}
			if cards != tc.wantCards {
				t.Fatalf("%s: %d card(s), want %d (title=%q authors=%q series=%q lang=%q)",
					tc.name, cards, tc.wantCards, second.Title, second.Authors, second.Series, second.Lang)
			}
			t.Logf("%-28s -> %d card(s) (want %d)", tc.name, cards, tc.wantCards)
		})
	}
}

// TestSameBookInpxVersusPlainTorrent is the realistic case: the same work
// arrives once from an INPX catalog (series + lang filled in) and once from a
// plain folder torrent where the manager can only parse the file name.
func TestSameBookInpxVersusPlainTorrent(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	inpxTorrent, err := database.InsertTorrent("4444444444444444444444444444444444444444", "flibusta.torrent", 0)
	if err != nil {
		t.Fatalf("inpx torrent: %v", err)
	}
	plainTorrent, err := database.InsertTorrent("5555555555555555555555555555555555555555", "my-books.torrent", 0)
	if err != nil {
		t.Fatalf("plain torrent: %v", err)
	}

	inpxBook := db.BookInsert{
		Title: "Пикник на обочине", Authors: "Стругацкий, Аркадий", Series: "Сталкер",
		SeriesNo: 1, Lang: "ru", Year: 1972,
		ArchiveName: "f.zip", FileName: "f.fb2", Ext: "fb2", FileSize: 100,
	}
	plainBook := db.BookInsert{
		Title: "Пикник на обочине", Authors: "Стругацкий, Аркадий",
		FileName: "Стругацкий - Пикник на обочине.fb2", Ext: "fb2", FileSize: 100,
	}
	plainBook.DedupHash = db.DedupHash(plainBook.Title, plainBook.Authors, "", 0, "")

	for _, step := range []struct {
		torrentID int64
		book      db.BookInsert
	}{
		{inpxTorrent, inpxBook},
		{plainTorrent, plainBook},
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

	var cards int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&cards); err != nil {
		t.Fatalf("count: %v", err)
	}
	if cards != 1 {
		t.Fatalf("same book from INPX and from a plain torrent produced %d cards, want 1", cards)
	}
	var sources int
	if err := database.QueryRow(`SELECT COUNT(*) FROM book_sources`).Scan(&sources); err != nil {
		t.Fatalf("sources: %v", err)
	}
	if sources != 2 {
		t.Fatalf("merged card has %d sources, want 2", sources)
	}
	t.Logf("hash(inpx)=%s hash(plain)=%s",
		db.DedupHash(inpxBook.Title, inpxBook.Authors, inpxBook.Series, inpxBook.SeriesNo, inpxBook.Lang),
		plainBook.DedupHash)
}

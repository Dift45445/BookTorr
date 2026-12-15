package db

import "testing"

func seedTranslationsDB(t *testing.T) *DB {
	t.Helper()
	database, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })

	mustExec := func(query string, args ...any) {
		t.Helper()
		if _, err := database.Exec(query, args...); err != nil {
			t.Fatalf("exec %q: %v", query, err)
		}
	}

	mustExec(`INSERT INTO torrents(id,info_hash,source,status) VALUES
		(1,'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','a.torrent','INDEXED')`)
	mustExec(`INSERT INTO series_dict(id,name) VALUES
		(1,'Гарри Поттер (перевод Росмэн)'),
		(2,'Гарри Поттер (народный перевод)')`)
	// Canonical series (the work's primary record) is deliberately different
	// from the opened collection for merged works, as in the real catalog.
	mustExec(`INSERT INTO books(id,dedup_hash,title,authors,series,lang,year) VALUES
		(1,'h1','Книга 1','Автор','Гарри Поттер (перевод Росмэн)','ru',2000),
		(2,'h2','Книга 2','Автор','Гарри Поттер (народный перевод)','ru',2001),
		(3,'h3','Книга 3','Автор','Гарри Поттер (народный перевод)','ru',2002),
		(4,'h4','Книга 4','Автор','Гарри Поттер (народный перевод)','ru',2003)`)
	mustExec(`INSERT INTO book_sources(book_id,torrent_id,file_name,ext,file_size) VALUES
		(1,1,'one.fb2','fb2',100),
		(2,1,'two.fb2','fb2',200),
		(3,1,'three.fb2','fb2',300),
		(4,1,'four.fb2','fb2',400)`)
	// Book 2 is a legacy merged work linked to both translations.
	mustExec(`INSERT INTO book_series(book_id,series_id,ser_no) VALUES
		(1,1,1),(2,1,2),(2,2,2),(3,2,1),(4,2,3)`)
	return database
}

func TestSeriesTagDoesNotMixTranslations(t *testing.T) {
	database := seedTranslationsDB(t)

	const rosman = "Гарри Поттер (перевод Росмэн)"
	const folk = "Гарри Поттер (народный перевод)"

	collections, err := database.SearchCollections(SearchParams{Series: rosman}, 0, 6)
	if err != nil {
		t.Fatalf("SearchCollections: %v", err)
	}
	if len(collections) != 1 || collections[0].Name != rosman {
		t.Fatalf("series tag collections = %+v, want only %q", collections, rosman)
	}

	books, total, err := database.SearchBooksAdvanced(SearchParams{
		Series: rosman, Sort: "series_asc", Page: 1, PageSize: 10,
	})
	if err != nil {
		t.Fatalf("SearchBooksAdvanced: %v", err)
	}
	if total != 2 || len(books) != 2 {
		t.Fatalf("series tag books: total=%d len=%d, want 2", total, len(books))
	}
	if books[0].ID != 1 || books[0].Series != rosman || books[0].SeriesNo != 1 {
		t.Fatalf("book[0] = %+v", books[0])
	}
	// The merged work is shown in the opened translation's context, while the
	// original primary series stays available for attribution.
	if books[1].ID != 2 || books[1].Series != rosman || books[1].SeriesNo != 2 {
		t.Fatalf("book[1] series context = %+v", books[1])
	}
	if books[1].PrimarySeries != folk || books[1].PrimarySeriesNo != 2 {
		t.Fatalf("book[1] primary series = %q #%d, want %q #2",
			books[1].PrimarySeries, books[1].PrimarySeriesNo, folk)
	}

	// The folk collection still resolves its own books and must not include
	// the Rosman-only book.
	folkBooks, folkTotal, err := database.SearchBooksAdvanced(SearchParams{
		Series: folk, Sort: "series_asc", Page: 1, PageSize: 10,
	})
	if err != nil {
		t.Fatalf("SearchBooksAdvanced(folk): %v", err)
	}
	if folkTotal != 3 || len(folkBooks) != 3 {
		t.Fatalf("folk books: total=%d len=%d, want 3", folkTotal, len(folkBooks))
	}
	for _, book := range folkBooks {
		if book.ID == 1 {
			t.Fatalf("Rosman-only book leaked into folk collection: %+v", book)
		}
	}
}

func TestCollectionBookTranslations(t *testing.T) {
	database := seedTranslationsDB(t)
	mustExec := func(query string, args ...any) {
		t.Helper()
		if _, err := database.Exec(query, args...); err != nil {
			t.Fatalf("exec %q: %v", query, err)
		}
	}
	// Book 1 gets a mapped Rosman edition with a source (exact).
	mustExec(`INSERT INTO editions(id,book_id,series_id,ser_no,lang,title,edition_key)
		VALUES (10,1,1,1,'ru','Книга 1','e10')`)
	mustExec(`UPDATE book_sources SET edition_id=10 WHERE book_id=1`)
	// Book 3 has a mapped Folk edition, but no Rosman source (missing).
	mustExec(`INSERT INTO editions(id,book_id,series_id,ser_no,lang,title,edition_key)
		VALUES (11,3,2,1,'ru','Книга 3','e11')`)
	mustExec(`UPDATE book_sources SET edition_id=11 WHERE book_id=3`)
	// Book 4 is a simple legacy work whose primary record is Rosman (primary).
	mustExec(`INSERT INTO book_series(book_id,series_id,ser_no) VALUES (4,1,4)`)
	mustExec(`UPDATE books SET series='Гарри Поттер (перевод Росмэн)' WHERE id=4`)
	mustExec(`DELETE FROM book_series WHERE book_id=4 AND series_id=2`)

	got, err := database.CollectionBookTranslations(1, []int64{1, 2, 3, 4})
	if err != nil {
		t.Fatalf("CollectionBookTranslations: %v", err)
	}
	want := map[int64]string{
		1: TranslationExact,
		2: TranslationUnverified,
		3: TranslationMissing,
		4: TranslationPrimary,
	}
	for id, status := range want {
		if got[id] != status {
			t.Fatalf("book %d status = %q, want %q (all: %+v)", id, got[id], status, got)
		}
	}
}

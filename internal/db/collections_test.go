package db

import (
	"testing"
)

func TestCollectionsKeepWorkAndSourceAggregation(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	mustExec := func(query string, args ...any) {
		t.Helper()
		if _, err := database.Exec(query, args...); err != nil {
			t.Fatalf("exec %q: %v", query, err)
		}
	}

	mustExec(`INSERT INTO torrents(id,info_hash,source,status) VALUES
		(1,'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','a.torrent','INDEXED'),
		(2,'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','b.torrent','INDEXED')`)
	mustExec(`INSERT INTO series_dict(id,name) VALUES (1,'Series A'),(2,'Other Series')`)
	mustExec(`INSERT INTO books(id,dedup_hash,title,authors,series,lang,year) VALUES
		(1,'h1','Book One','Author A','Series A','ru',2020),
		(2,'h2','Book Two','Author A','Series A','ru',2021),
		(3,'h3','Book Three','Other Author','Other Series','ru',2022)`)
	mustExec(`INSERT INTO book_sources(book_id,torrent_id,file_name,ext,file_size) VALUES
		(1,1,'one.fb2','fb2',100),
		(1,2,'one.epub','epub',120),
		(2,1,'two.fb2','fb2',100),
		(3,1,'three.fb2','fb2',100)`)
	mustExec(`INSERT INTO book_series(book_id,series_id,ser_no) VALUES
		(1,1,1),(2,1,2),(3,2,1)`)

	collections, err := database.SearchCollections(SearchParams{Query: "Book One"}, 0, 6)
	if err != nil {
		t.Fatalf("SearchCollections: %v", err)
	}
	if len(collections) != 1 {
		t.Fatalf("collections: %+v", collections)
	}
	collection := collections[0]
	if collection.ID != 1 || collection.Name != "Series A" ||
		collection.Count != 2 || collection.Matched != 1 || collection.Author != "Author A" {
		t.Fatalf("unexpected collection: %+v", collection)
	}

	books, total, err := database.SearchBooksAdvanced(SearchParams{
		SeriesID: 1, Sort: "collection", Page: 1, PageSize: 10,
	})
	if err != nil {
		t.Fatalf("SearchBooksAdvanced: %v", err)
	}
	if total != 2 || len(books) != 2 {
		t.Fatalf("collection books: total=%d len=%d", total, len(books))
	}
	if books[0].Title != "Book One" || books[0].Series != "Series A" || books[0].SeriesNo != 1 {
		t.Fatalf("first collection book: %+v", books[0])
	}
	if books[1].Title != "Book Two" || books[1].Series != "Series A" || books[1].SeriesNo != 2 {
		t.Fatalf("second collection book: %+v", books[1])
	}

	// The same work has two physical sources from two torrents. It must remain
	// one card inside the collection and at the work level.
	book, err := database.GetBook(1)
	if err != nil {
		t.Fatalf("GetBook: %v", err)
	}
	if len(book.Sources) != 2 {
		t.Fatalf("sources on merged work: %+v", book.Sources)
	}
	counts, err := database.BookSeriesCounts([]int64{1, 2, 3})
	if err != nil {
		t.Fatalf("BookSeriesCounts: %v", err)
	}
	if counts[1] != 1 || counts[2] != 1 || counts[3] != 1 {
		t.Fatalf("series counts: %+v", counts)
	}

	// A work merged across two series is the ambiguous case the bulk fetch
	// safety guard relies on.
	mustExec(`INSERT INTO book_series(book_id,series_id,ser_no) VALUES (1,2,0)`)
	count, err := database.BookSeriesCount(1)
	if err != nil {
		t.Fatalf("BookSeriesCount: %v", err)
	}
	if count != 2 {
		t.Fatalf("ambiguous series count = %d, want 2", count)
	}
}

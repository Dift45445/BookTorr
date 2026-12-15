package db

import "testing"

func TestImporterCreatesEditionsPerTranslation(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Exec(`INSERT INTO torrents(id,info_hash,source,status) VALUES
		(1,'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','lib.torrent','INDEXED')`); err != nil {
		t.Fatal(err)
	}

	imp, err := database.NewBookImporter(1)
	if err != nil {
		t.Fatal(err)
	}
	rows := []BookInsert{
		{
			Title: "Book One", Authors: "Author A", Series: "Rosman", SeriesNo: 1,
			Lang: "ru", ArchiveName: "a.zip", FileName: "a.fb2", Ext: "fb2",
			FileSize: 100, LibID: "lib-a",
		},
		{
			Title: "Book One", Authors: "Author A", Series: "Folk", SeriesNo: 1,
			Lang: "ru", ArchiveName: "b.zip", FileName: "b.fb2", Ext: "fb2",
			FileSize: 200, LibID: "lib-b",
		},
	}
	if err := imp.Add(rows); err != nil {
		t.Fatal(err)
	}
	if err := imp.Finalize(); err != nil {
		t.Fatal(err)
	}

	var books, sources, editions int
	for query, target := range map[string]*int{
		`SELECT COUNT(*) FROM books`:       &books,
		`SELECT COUNT(*) FROM book_sources`: &sources,
		`SELECT COUNT(*) FROM editions`:     &editions,
	} {
		if err := database.QueryRow(query).Scan(target); err != nil {
			t.Fatal(err)
		}
	}
	if books != 1 || sources != 2 || editions != 2 {
		t.Fatalf("books=%d sources=%d editions=%d", books, sources, editions)
	}

	var bookID int64
	if err := database.QueryRow(`SELECT id FROM books WHERE title='Book One'`).Scan(&bookID); err != nil {
		t.Fatal(err)
	}
	byBook, err := database.ListBookEditionsBatch([]int64{bookID})
	if err != nil {
		t.Fatal(err)
	}
	got := byBook[bookID]
	if len(got) != 2 {
		t.Fatalf("editions for book: %+v", got)
	}
	if got[0].SourceCount != 1 || got[1].SourceCount != 1 {
		t.Fatalf("edition source counts: %+v", got)
	}

	var rosmanID int64
	if err := database.QueryRow(`SELECT id FROM series_dict WHERE name='Rosman'`).Scan(&rosmanID); err != nil {
		t.Fatal(err)
	}
	editionID, err := database.EditionIDForSeries(bookID, rosmanID)
	if err != nil {
		t.Fatal(err)
	}
	if editionID == 0 {
		t.Fatal("Rosman edition was not resolved")
	}
	source, err := database.EditionSource(editionID)
	if err != nil {
		t.Fatal(err)
	}
	if source.FileName != "a.fb2" || source.EditionID != editionID {
		t.Fatalf("wrong edition source: %+v", source)
	}

	// The work must stay one card with two physical sources.
	book, err := database.GetBook(bookID)
	if err != nil {
		t.Fatal(err)
	}
	if len(book.Sources) != 2 {
		t.Fatalf("sources on merged work: %+v", book.Sources)
	}
	if book.Sources[0].EditionID == 0 || book.Sources[1].EditionID == 0 {
		t.Fatalf("source edition ids were not populated: %+v", book.Sources)
	}
}

package db_test

import (
	"path/filepath"
	"testing"

	"booktorr/internal/db"
)

func seedSearchBooks(t *testing.T, database *db.DB) []int64 {
	t.Helper()
	torrentID, err := database.InsertTorrent("cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd", "magnet:?xt=urn:btih:cdcd", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.BatchInsertBooks(torrentID, []db.BookInsert{
		{DedupHash: "pushkin", ArchiveName: "a.zip", FileName: "p.fb2", Ext: "fb2", Title: "Евгений Онегин", Authors: "Пушкин Александр", Series: "Классика", Year: 1833, FileSize: 100},
		{DedupHash: "pushkin-author", ArchiveName: "a.zip", FileName: "p2.fb2", Ext: "fb2", Title: "Повести Белкина", Authors: "Пушкин Александр", Series: "Классика", Year: 1831, FileSize: 110},
		{DedupHash: "iron", ArchiveName: "a.zip", FileName: "i.fb2", Ext: "fb2", Title: "Железное пламя", Authors: "Яррос Ребекка", Series: "Эмпирей", Year: 2024, FileSize: 200},
		{DedupHash: "other", ArchiveName: "a.zip", FileName: "o.fb2", Ext: "epub", Title: "Пушкин в воспоминаниях", Authors: "Другой Автор", Series: "Воспоминания", Year: 1999, FileSize: 120},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := database.Query(`SELECT id FROM books ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 4 {
		t.Fatalf("book ids = %v, want 4", ids)
	}
	return ids
}

func TestCatalogSearchCyrillicCaseAndSubstringFallback(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	ids := seedSearchBooks(t, database)

	// FTS prefix search works for a different case of a Cyrillic author.
	books, total, err := database.SearchBooksAdvanced(db.SearchParams{Query: "пушкин", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total < 2 {
		t.Fatalf("lowercase Cyrillic query total = %d, want >= 2 (%v)", total, ids)
	}
	_ = books

	// Substring inside a word is not an FTS prefix; the fallback must match
	// Cyrillic regardless of case and include the series field.
	books, total, err = database.SearchBooksAdvanced(db.SearchParams{Query: "негин", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || books[0].Title != "Евгений Онегин" {
		t.Fatalf("substring fallback = %d %+v, want Евгений Онегин", total, books)
	}
	books, total, err = database.SearchBooksAdvanced(db.SearchParams{Query: "мпирей", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || books[0].Title != "Железное пламя" {
		t.Fatalf("series fallback = %d %+v, want Железное пламя", total, books)
	}

	// Fallback relevance ranks title matches above author-only matches.
	books, total, err = database.SearchBooksAdvanced(db.SearchParams{Query: "пушкин", Sort: "relevance", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Fatalf("relevance total = %d, want 3", total)
	}
	if books[0].Title != "Пушкин в воспоминаниях" {
		t.Fatalf("relevance first = %q, want title match «Пушкин в воспоминаниях»", books[0].Title)
	}
}

func TestCatalogFiltersCyrillicCaseInsensitive(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	ids := seedSearchBooks(t, database)

	// Author filter written in lowercase must find «Пушкин Александр».
	books, total, err := database.SearchBooksAdvanced(db.SearchParams{Author: "пушкин", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Fatalf("author filter total = %d, want 2 (%v)", total, ids)
	}
	if books[0].Authors != "Пушкин Александр" {
		t.Fatalf("author filter first = %+v", books[0])
	}

	// Series filter written in lowercase must find «Эмпирей».
	books, total, err = database.SearchBooksAdvanced(db.SearchParams{Series: "эмпирей", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || books[0].Title != "Железное пламя" {
		t.Fatalf("series filter = %d %+v, want Железное пламя", total, books)
	}

	// Year / format / rating filters supported by the backend still work.
	books, total, err = database.SearchBooksAdvanced(db.SearchParams{Year: 1833, Ext: "fb2", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || books[0].Title != "Евгений Онегин" {
		t.Fatalf("year+ext filter = %d %+v, want Евгений Онегин", total, books)
	}
}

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

func TestSearchAllContentTypeIncludesYoBooks(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	torrentID, err := database.InsertTorrent("efefefefefefefefefefefefefefefefefefefef", "yo.torrent", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.BatchInsertBooks(torrentID, []db.BookInsert{
		{DedupHash: "text-alena", FileName: "alena.fb2", Ext: "fb2", Title: "Алена и лес", Authors: "Иванов", FileSize: 10},
		{DedupHash: "audio-alena", FileName: "alena.mp3", Ext: "mp3", Title: "Алёна и море", Authors: "Сидоров", FileSize: 20},
		{DedupHash: "text-petr", FileName: "petr.fb2", Ext: "fb2", Title: "Быль", Authors: "Петр Сидоров", FileSize: 10},
		{DedupHash: "audio-petr", FileName: "petr.mp3", Ext: "mp3", Title: "Сказка", Authors: "Пётр Сидоров", FileSize: 20},
		{DedupHash: "text-elki", FileName: "elki.fb2", Ext: "fb2", Title: "Елки в лесу", Authors: "Иванов", FileSize: 10},
		{DedupHash: "audio-elki", FileName: "elki.mp3", Ext: "mp3", Title: "Ёлки-палки", Authors: "Сидоров", FileSize: 20},
	}); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		query      string
		allTitles  []string
		textTitle  string
		audioTitle string
	}{
		{"алена", []string{"Алёна и море", "Алена и лес"}, "Алена и лес", "Алёна и море"},
		{"алёна", []string{"Алёна и море", "Алена и лес"}, "Алена и лес", "Алёна и море"},
		{"петр", []string{"Быль", "Сказка"}, "Быль", "Сказка"},
		{"елки", []string{"Ёлки-палки", "Елки в лесу"}, "Елки в лесу", "Ёлки-палки"},
	}
	for _, tc := range cases {
		all, total, err := database.SearchBooksAdvanced(db.SearchParams{Query: tc.query, ContentType: "all", Page: 1, PageSize: 20})
		if err != nil {
			t.Fatal(err)
		}
		if total != len(tc.allTitles) || len(all) != len(tc.allTitles) {
			t.Fatalf("query %q type=all: total=%d books=%d, want %v", tc.query, total, len(all), tc.allTitles)
		}
		for _, want := range tc.allTitles {
			found := false
			for _, b := range all {
				if b.Title == want {
					found = true
				}
			}
			if !found {
				t.Fatalf("query %q type=all missing %q: %+v", tc.query, want, all)
			}
		}
		text, textTotal, err := database.SearchBooksAdvanced(db.SearchParams{Query: tc.query, ContentType: "text", Page: 1, PageSize: 20})
		if err != nil {
			t.Fatal(err)
		}
		if textTotal != 1 || len(text) != 1 || text[0].Title != tc.textTitle {
			t.Fatalf("query %q type=text = %d %+v, want %q", tc.query, textTotal, text, tc.textTitle)
		}
		audio, audioTotal, err := database.SearchBooksAdvanced(db.SearchParams{Query: tc.query, ContentType: "audio", Page: 1, PageSize: 20})
		if err != nil {
			t.Fatal(err)
		}
		if audioTotal != 1 || len(audio) != 1 || audio[0].Title != tc.audioTitle {
			t.Fatalf("query %q type=audio = %d %+v, want %q", tc.query, audioTotal, audio, tc.audioTitle)
		}
	}

	// Inserts that bypass the importer go through the schema trigger, which
	// must fold ё into the FTS index as well.
	if _, err := database.Exec(`INSERT INTO books(dedup_hash,title,authors) VALUES('trigger-alena','Алёна и поле','Автор')`); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO book_sources(book_id,torrent_id,file_name,ext,file_size)
		VALUES((SELECT id FROM books WHERE dedup_hash='trigger-alena'),?,'pole.mp3','mp3',10)`, torrentID); err != nil {
		t.Fatal(err)
	}
	all, total, err := database.SearchBooksAdvanced(db.SearchParams{Query: "алена", ContentType: "all", Page: 1, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(all) != 3 {
		t.Fatalf("trigger-inserted ё book: total=%d books=%+v, want 3", total, all)
	}
}

func TestSearchContentTypeViewsStayConsistent(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	torrentID, err := database.InsertTorrent("fbfbfbfbfbfbfbfbfbfbfbfbfbfbfbfbfbfbfbfb", "views.torrent", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.BatchInsertBooks(torrentID, []db.BookInsert{
		{DedupHash: "text-world", FileName: "world.fb2", Ext: "fb2", Title: "Мир и война", Authors: "Иванов", FileSize: 10},
		{DedupHash: "audio-vladimir", FileName: "vladimir.mp3", Ext: "mp3", Title: "Повести", Authors: "Владимир Сорокин", FileSize: 20},
	}); err != nil {
		t.Fatal(err)
	}

	// "мир" is an FTS prefix for the text title, while the audio book only
	// contains it inside the author's first name. «Аудио» must not fabricate a
	// fallback match that the unfiltered «Все» view does not show.
	all, total, err := database.SearchBooksAdvanced(db.SearchParams{Query: "мир", ContentType: "all", Page: 1, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(all) != 1 || all[0].Title != "Мир и война" {
		t.Fatalf("query мир type=all = %d %+v, want only text «Мир и война»", total, all)
	}
	audio, total, err := database.SearchBooksAdvanced(db.SearchParams{Query: "мир", ContentType: "audio", Page: 1, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 || len(audio) != 0 {
		t.Fatalf("query мир type=audio = %d %+v, want empty like type=all", total, audio)
	}

	// A query with no FTS hits at all still uses the substring fallback in
	// every view, so «Все» and «Аудио» agree on the audio book.
	all, total, err = database.SearchBooksAdvanced(db.SearchParams{Query: "ладимир", ContentType: "all", Page: 1, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(all) != 1 || all[0].Title != "Повести" {
		t.Fatalf("query ладимир type=all = %d %+v, want «Повести»", total, all)
	}
	audio, total, err = database.SearchBooksAdvanced(db.SearchParams{Query: "ладимир", ContentType: "audio", Page: 1, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(audio) != 1 || audio[0].Title != "Повести" {
		t.Fatalf("query ладимир type=audio = %d %+v, want «Повести»", total, audio)
	}
}

func TestOpenMigratesLegacyFTSYo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "booktorr.db")
	database, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	torrentID, err := database.InsertTorrent("fafafafafafafafafafafafafafafafafafafafa", "yo-legacy.torrent", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.BatchInsertBooks(torrentID, []db.BookInsert{
		{DedupHash: "text-alena", FileName: "alena.fb2", Ext: "fb2", Title: "Алена и лес", Authors: "Иванов", FileSize: 10},
		{DedupHash: "audio-alena", FileName: "alena.mp3", Ext: "mp3", Title: "Алёна и море", Authors: "Петров", FileSize: 20},
	}); err != nil {
		t.Fatal(err)
	}
	// Recreate the legacy state: raw ё tokens in FTS, old triggers and no
	// fts_yo_version marker.
	for _, q := range []string{
		`DROP TRIGGER books_fts_insert`,
		`DROP TRIGGER books_fts_update`,
		`CREATE TRIGGER books_fts_insert AFTER INSERT ON books BEGIN
			INSERT INTO books_fts(rowid,title,authors,series)
			VALUES (new.id,new.title,new.authors,COALESCE(new.series,'')); END`,
		`CREATE TRIGGER books_fts_update AFTER UPDATE ON books BEGIN
			DELETE FROM books_fts WHERE rowid=old.id;
			INSERT INTO books_fts(rowid,title,authors,series)
			VALUES (new.id,new.title,new.authors,COALESCE(new.series,'')); END`,
		`DELETE FROM books_fts WHERE rowid IN (SELECT id FROM books)`,
		`INSERT INTO books_fts(rowid,title,authors,series)
			SELECT id,title,authors,COALESCE(series,'') FROM books`,
		`DELETE FROM settings WHERE key='fts_yo_version'`,
	} {
		if _, err := database.Exec(q); err != nil {
			t.Fatalf("simulate legacy FTS: %v", err)
		}
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	all, total, err := reopened.SearchBooksAdvanced(db.SearchParams{Query: "алена", ContentType: "all", Page: 1, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(all) != 2 {
		t.Fatalf("migrated FTS: query type=all total=%d books=%+v, want both text and audio", total, all)
	}
	// The insert trigger recreated by the migration must fold ё as well.
	if _, err := reopened.Exec(`INSERT INTO books(dedup_hash,title,authors) VALUES('trigger-yo','Алёна и поле','Автор')`); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Exec(`INSERT INTO book_sources(book_id,torrent_id,file_name,ext,file_size)
		VALUES((SELECT id FROM books WHERE dedup_hash='trigger-yo'),?,'pole.mp3','mp3',10)`, torrentID); err != nil {
		t.Fatal(err)
	}
	all, total, err = reopened.SearchBooksAdvanced(db.SearchParams{Query: "алена", ContentType: "all", Page: 1, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(all) != 3 {
		t.Fatalf("trigger FTS after migration: total=%d books=%+v, want 3", total, all)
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

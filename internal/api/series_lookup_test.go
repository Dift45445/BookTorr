package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"testing"

	"booktorr/internal/db"
	"booktorr/internal/events"
)

func TestSeriesLookupAndCollectionBooks(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	torrentID, err := database.InsertTorrent("abababababababababababababababababababab", "magnet:?xt=urn:btih:abab", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.BatchInsertBooks(torrentID, []db.BookInsert{
		{DedupHash: "s1", ArchiveName: "a.zip", FileName: "s1.fb2", Ext: "fb2", Title: "Первая книга цикла", Authors: "Автор Цикла", Series: "Цикл Испытаний", FileSize: 100},
		{DedupHash: "s2", ArchiveName: "a.zip", FileName: "s2.fb2", Ext: "fb2", Title: "Вторая книга цикла", Authors: "Автор Цикла", FileSize: 200},
		{DedupHash: "s3", ArchiveName: "a.zip", FileName: "s3.fb2", Ext: "fb2", Title: "Третья книга цикла", Authors: "Автор Цикла", FileSize: 300},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := database.Query(`SELECT id FROM books ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 3 {
		t.Fatalf("book ids = %v, want 3", ids)
	}
	// BatchInsertBooks already created the series dictionary entry for the
	// first book; reuse it and attach books with explicit numbers.
	var seriesID int64
	if err := database.QueryRow(`SELECT id FROM series_dict WHERE name=?`, "Цикл Испытаний").Scan(&seriesID); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT OR REPLACE INTO book_series(book_id,series_id,ser_no) VALUES(?,?,1),(?,?,3),(?,?,2)`,
		ids[0], seriesID, ids[2], seriesID, ids[1], seriesID); err != nil {
		t.Fatal(err)
	}
	// Only the third book is on the shelf; it has no remaining source.
	if err := database.AddToShelf(ids[1], "s2.fb2", nil, ""); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(NewServer(database, nil, nil, events.New(), nil, t.TempDir()).Handler())
	defer srv.Close()

	var collection db.Collection
	if status := doJSONRequest(t, http.MethodGet, srv.URL+"/api/series?name="+url.QueryEscape("Цикл Испытаний"), nil, &collection); status != http.StatusOK {
		t.Fatalf("GET /api/series status = %d", status)
	}
	if collection.ID != seriesID || collection.Name != "Цикл Испытаний" || collection.Kind != "series" || collection.Count != 3 {
		t.Fatalf("series collection = %+v", collection)
	}

	// Empty and unknown series names are rejected explicitly.
	if status := doJSONRequest(t, http.MethodGet, srv.URL+"/api/series", nil, nil); status != http.StatusBadRequest {
		t.Fatalf("GET /api/series without name status = %d, want 400", status)
	}
	if status := doJSONRequest(t, http.MethodGet, srv.URL+"/api/series?name="+url.QueryEscape("Нет такого цикла"), nil, nil); status != http.StatusNotFound {
		t.Fatalf("GET /api/series unknown status = %d, want 404", status)
	}

	// The collection books endpoint returns the cycle ordered by series number
	// with the requested series context applied.
	var booksResp struct {
		Books []struct {
			ID       int64  `json:"id"`
			Title    string `json:"title"`
			Series   string `json:"series"`
			SeriesNo int    `json:"series_no"`
			OnShelf  bool   `json:"on_shelf"`
		} `json:"books"`
		Total int `json:"total"`
	}
	if status := doJSONRequest(t, http.MethodGet, srv.URL+"/api/collections/"+strconv.FormatInt(seriesID, 10)+"/books?sort=series_asc&page_size=50", nil, &booksResp); status != http.StatusOK {
		t.Fatalf("GET collection books status = %d", status)
	}
	if booksResp.Total != 3 || len(booksResp.Books) != 3 {
		t.Fatalf("collection books total = %d, len = %d, want 3", booksResp.Total, len(booksResp.Books))
	}
	wantNumbers := []int{1, 2, 3}
	wantIDs := []int64{ids[0], ids[1], ids[2]}
	for i := range wantIDs {
		book := booksResp.Books[i]
		if book.ID != wantIDs[i] || book.SeriesNo != wantNumbers[i] || book.Series != "Цикл Испытаний" {
			t.Fatalf("book[%d] = %+v, want id %d series_no %d", i, book, wantIDs[i], wantNumbers[i])
		}
	}
	if !booksResp.Books[1].OnShelf {
		t.Fatalf("book[1] should be marked on_shelf: %+v", booksResp.Books[1])
	}
	if booksResp.Books[0].OnShelf || booksResp.Books[2].OnShelf {
		t.Fatalf("other books should not be marked on_shelf: %+v", booksResp.Books)
	}
}

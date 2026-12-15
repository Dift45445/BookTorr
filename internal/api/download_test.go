package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"booktorr/internal/db"
	"booktorr/internal/events"
)

func TestDownloadRejectsEPUBForNonFB2(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	torrentID, err := database.InsertTorrent("dddddddddddddddddddddddddddddddddddddddd", "magnet:?xt=urn:btih:dddd", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.BatchInsertBooks(torrentID, []db.BookInsert{{
		DedupHash:   "pdf-book",
		ArchiveName: "books.zip",
		FileName:    "book.pdf",
		Ext:         "pdf",
		Title:       "PDF book",
		Authors:     "Author",
		FileSize:    1024,
	}}); err != nil {
		t.Fatal(err)
	}

	var bookID int64
	if err := database.QueryRow(`SELECT id FROM books WHERE title='PDF book'`).Scan(&bookID); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(NewServer(database, nil, nil, events.New(), nil, t.TempDir()).Handler())
	defer srv.Close()

	resp, err := http.Get(fmt.Sprintf("%s/api/books/%d/download?format=epub", srv.URL, bookID))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %s, want 400", resp.Status)
	}
	var body struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	const want = "Конвертация в EPUB поддерживается только для формата FB2. Скачайте файл в оригинальном формате"
	if body.Error != want {
		t.Fatalf("error = %q, want %q", body.Error, want)
	}
}

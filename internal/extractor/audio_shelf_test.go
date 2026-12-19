package extractor

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"booktorr/internal/db"
)

func TestFetchAudioOnlyBookAddsShelfCardWithoutDownload(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	torrentID, err := database.InsertTorrent("acacacacacacacacacacacacacacacacacacacac", "audio.torrent", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.BatchInsertBooks(torrentID, []db.BookInsert{
		{DedupHash: "audio-only", FileName: "audio/01.mp3", Ext: "mp3", Title: "Аудиокнига", Authors: "Автор", FileSize: 10},
		{DedupHash: "audio-only", FileName: "audio/02.mp3", Ext: "mp3", Title: "Аудиокнига", Authors: "Автор", FileSize: 20},
	}); err != nil {
		t.Fatal(err)
	}
	var bookID int64
	if err := database.QueryRow(`SELECT id FROM books WHERE dedup_hash='audio-only'`).Scan(&bookID); err != nil {
		t.Fatal(err)
	}

	booksDir := filepath.Join(t.TempDir(), "my_books")
	service, err := NewService(database, nil, booksDir)
	if err != nil {
		t.Fatal(err)
	}
	item, err := service.Fetch(context.Background(), bookID)
	if err != nil {
		t.Fatalf("Fetch audio-only: %v", err)
	}
	wantPath := filepath.Join(booksDir, fmt.Sprintf("audio_%d", bookID))
	if item.BookID != bookID || item.LocalPath != wantPath {
		t.Fatalf("shelf item = %+v, want book %d at %q", item, bookID, wantPath)
	}
	again, err := service.Fetch(context.Background(), bookID)
	if err != nil {
		t.Fatalf("Fetch audio-only again: %v", err)
	}
	if again.ID != item.ID {
		t.Fatalf("second fetch created another shelf entry: %d != %d", again.ID, item.ID)
	}
	items, err := database.ListShelf()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].BookID != bookID {
		t.Fatalf("shelf = %+v, want one entry for book %d", items, bookID)
	}
}

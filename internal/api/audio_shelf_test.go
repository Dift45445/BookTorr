package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"booktorr/internal/db"
)

func TestAudioPlaylistCanStartFromChapter(t *testing.T) {
	srv, database := sourceTestServer(t)
	torrentID, err := database.InsertTorrent("aeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeae", "audio.torrent", 0)
	if err != nil {
		t.Fatal(err)
	}
	hash := db.DedupHash("Три главы", "Автор", "", 0, "")
	var inserts []db.BookInsert
	for i := 1; i <= 3; i++ {
		inserts = append(inserts, db.BookInsert{
			DedupHash: hash, FileName: fmt.Sprintf("audio/0%d.mp3", i), Ext: "mp3",
			Title: "Три главы", Authors: "Автор", FileSize: 10,
		})
	}
	if err := database.BatchInsertBooks(torrentID, inserts); err != nil {
		t.Fatal(err)
	}
	var bookID int64
	if err := database.QueryRow(`SELECT id FROM books WHERE dedup_hash=?`, hash).Scan(&bookID); err != nil {
		t.Fatal(err)
	}
	playlist := func(query string) string {
		t.Helper()
		resp, err := http.Get(fmt.Sprintf("%s/api/books/%d/playlist.m3u8%s", srv.URL, bookID, query))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("playlist%s: %s: %s", query, resp.Status, body)
		}
		return string(body)
	}
	full := playlist("")
	for i := 0; i < 3; i++ {
		if !strings.Contains(full, fmt.Sprintf("/api/books/%d/audio/%d/stream.mp3", bookID, i)) {
			t.Fatalf("full playlist missing track %d: %q", i, full)
		}
	}
	fromChapter2 := playlist("?start=1")
	if strings.Contains(fromChapter2, fmt.Sprintf("/api/books/%d/audio/0/stream.mp3", bookID)) {
		t.Fatalf("start=1 playlist still contains chapter 1: %q", fromChapter2)
	}
	if !strings.Contains(fromChapter2, fmt.Sprintf("/api/books/%d/audio/1/stream.mp3", bookID)) ||
		!strings.Contains(fromChapter2, fmt.Sprintf("/api/books/%d/audio/2/stream.mp3", bookID)) {
		t.Fatalf("start=1 playlist has wrong tracks: %q", fromChapter2)
	}
	if !strings.Contains(fromChapter2, "Глава 2") || !strings.Contains(fromChapter2, "Глава 3") ||
		strings.Contains(fromChapter2, "Глава 1 ") {
		t.Fatalf("start=1 playlist numbering = %q", fromChapter2)
	}
	// Out-of-range start falls back to the full playlist.
	fallback := playlist("?start=99")
	if !strings.Contains(fallback, fmt.Sprintf("/api/books/%d/audio/0/stream.mp3", bookID)) {
		t.Fatalf("start=99 fallback playlist = %q", fallback)
	}
}

func TestDeleteAudioShelfItemRemovesAudioDirectory(t *testing.T) {
	srv, database := sourceTestServer(t)
	torrentID, err := database.InsertTorrent("adadadadadadadadadadadadadadadadadadadad", "audio.torrent", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.BatchInsertBooks(torrentID, []db.BookInsert{
		{DedupHash: "audio-only-delete", FileName: "audio/01.mp3", Ext: "mp3", Title: "Аудиокнига", Authors: "Автор", FileSize: 10},
	}); err != nil {
		t.Fatal(err)
	}
	var bookID int64
	if err := database.QueryRow(`SELECT id FROM books WHERE dedup_hash='audio-only-delete'`).Scan(&bookID); err != nil {
		t.Fatal(err)
	}
	audioDir := filepath.Join(t.TempDir(), "audio_1")
	if err := os.MkdirAll(audioDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(audioDir, "01.mp3"), []byte("track"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := database.AddToShelf(bookID, audioDir, nil, ""); err != nil {
		t.Fatal(err)
	}
	item, err := database.GetShelfItemByBookID(bookID)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodDelete, srv.URL+"/api/shelf/"+strconv.FormatInt(item.ID, 10)+"?delete_file=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		t.Fatalf("delete shelf status = %d: %v", resp.StatusCode, out)
	}
	if _, err := os.Stat(audioDir); !os.IsNotExist(err) {
		t.Fatalf("audio directory still exists after shelf delete: %v", err)
	}
	if _, err := database.GetShelfItemByBookID(bookID); err == nil {
		t.Fatal("shelf entry still exists after delete")
	}
}

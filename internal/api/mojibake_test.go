package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"booktorr/internal/db"
	"booktorr/internal/torrent"
)

func TestSourceErrorMessageUTF8(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{torrent.ErrSourceStalled, "нет доступных пиров"},
		{torrent.ErrTorrentNotFound, "раздача не загружена"},
		{torrent.ErrFileNotFound, "файл книги не найден"},
	}
	for _, tc := range cases {
		got := sourceErrorMessage(tc.err)
		if !utf8.ValidString(got) || !strings.Contains(got, tc.want) {
			t.Errorf("sourceErrorMessage(%v) = %q, want substring %q", tc.err, got, tc.want)
		}
	}
}

func TestPlaylistChapterLabelsUTF8(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	srv := &Server{DB: database}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "http://example.test/api/books/1/playlist", nil)
	srv.writePlaylist(rec, req, 1, []db.AudioTrack{{
		Index: 0, Title: "", FileName: "chapter.mp3", Ext: "mp3", Size: 10,
	}}, 0)
	body := rec.Body.String()
	if !utf8.ValidString(body) {
		t.Fatalf("playlist is not valid UTF-8: %q", body)
	}
	if !strings.Contains(body, "Глава") {
		t.Fatalf("playlist chapter label is not Russian: %q", body)
	}
}

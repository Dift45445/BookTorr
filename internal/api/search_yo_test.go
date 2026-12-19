package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"booktorr/internal/db"
)

// The catalog filter «Все» must return text and audio cards together, while
// «Текст» and «Аудио» return their own halves. Titles/authors written with ё
// used to be dropped from «Все» because the FTS index kept raw ё tokens.
func TestSearchContentTypeAllIncludesYoAudioBooks(t *testing.T) {
	srv, database := sourceTestServer(t)
	torrentID, err := database.InsertTorrent("abababababababababababababababababababab", "yo.torrent", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.BatchInsertBooks(torrentID, []db.BookInsert{
		{DedupHash: "yo-text", FileName: "alena.fb2", Ext: "fb2", Title: "Алена и лес", Authors: "Иванов", FileSize: 10},
		{DedupHash: "yo-audio", FileName: "alena.mp3", Ext: "mp3", Title: "Алёна и море", Authors: "Сидоров", FileSize: 20},
	}); err != nil {
		t.Fatal(err)
	}

	type bookResult struct {
		Title string `json:"title"`
		Ext   string `json:"ext"`
	}
	type searchResult struct {
		Books []bookResult `json:"books"`
		Total int          `json:"total"`
	}
	search := func(values url.Values) searchResult {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/books?" + values.Encode())
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/books?%s: %s", values.Encode(), resp.Status)
		}
		var out searchResult
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	all := search(url.Values{"q": {"алена"}, "type": {"all"}, "page_size": {"10"}})
	if all.Total != 2 || len(all.Books) != 2 {
		t.Fatalf("type=all: total=%d books=%+v, want text and audio together", all.Total, all.Books)
	}
	byDefault := search(url.Values{"q": {"алена"}, "page_size": {"10"}})
	if byDefault.Total != 2 || len(byDefault.Books) != 2 {
		t.Fatalf("type omitted: total=%d books=%+v, want text and audio together", byDefault.Total, byDefault.Books)
	}
	text := search(url.Values{"q": {"алена"}, "type": {"text"}, "page_size": {"10"}})
	if text.Total != 1 || len(text.Books) != 1 || text.Books[0].Title != "Алена и лес" || text.Books[0].Ext != "fb2" {
		t.Fatalf("type=text: total=%d books=%+v, want only «Алена и лес»", text.Total, text.Books)
	}
	audio := search(url.Values{"q": {"алена"}, "type": {"audio"}, "page_size": {"10"}})
	if audio.Total != 1 || len(audio.Books) != 1 || audio.Books[0].Title != "Алёна и море" || audio.Books[0].Ext != "audio" {
		t.Fatalf("type=audio: total=%d books=%+v, want only «Алёна и море»", audio.Total, audio.Books)
	}
}

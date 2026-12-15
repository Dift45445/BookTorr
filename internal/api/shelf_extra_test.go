package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"booktorr/internal/db"
	"booktorr/internal/events"
)

func shelfSearchFixture() []db.ShelfItem {
	return []db.ShelfItem{
		{
			ID:         1,
			BookID:     101,
			Annotation: "Дракон пробуждается, и юная волшебница отправляется в опасный путь.",
			Publisher:  "Эксмо",
			ISBN:       "978-5-00-100000",
			Book: db.Book{
				ID:      101,
				Title:   "Железное пламя",
				Authors: "Яррос Ребекка",
				Series:  "Эмпирей",
				Genre:   "sf",
				Review:  "Очень понравилась история про дракона.",
				CustomTags: "драконы, магия",
				Year:    2024,
			},
		},
		{
			ID:         2,
			BookID:     102,
			Annotation: "Героиня поступает в военную академию, где драконы выбирают всадников.",
			Publisher:  "АСТ",
			Book: db.Book{
				ID:      102,
				Title:   "Четвертое крыло",
				Authors: "Яррос Ребекка",
				Series:  "Эмпирей",
				Year:    2023,
			},
		},
		{
			ID:         3,
			BookID:     103,
			Annotation: "Красавица и чудовище в мире фейри.",
			Book: db.Book{
				ID:      103,
				Title:   "Королевство шипов и роз",
				Authors: "Маас Сара Джане",
				Series:  "Королевство шипов и роз",
				Year:    2018,
			},
		},
	}
}

func TestShelfSearchTermsNormalize(t *testing.T) {
	got := shelfSearchTerms("  Ёжик, <b>ТУМАН</b> — ёжик!  ")
	want := []string{"ежик", "туман"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("shelfSearchTerms = %v, want %v", got, want)
	}
	if terms := shelfSearchTerms("   ...  "); len(terms) != 0 {
		t.Fatalf("punctuation-only query produced terms: %v", terms)
	}
}

func TestShelfSearchMatchesAnnotationAndReview(t *testing.T) {
	items := shelfSearchFixture()

	matches := searchShelfItems(items, "волшеб")
	if len(matches) != 1 || matches[0].item.BookID != 101 {
		t.Fatalf("annotation search = %+v, want book 101", matches)
	}
	if matches[0].field != "annotation" {
		t.Fatalf("field = %q, want annotation", matches[0].field)
	}
	if !strings.Contains(matches[0].snippet, "волшеб") || !strings.HasPrefix(matches[0].snippet, "…") {
		t.Fatalf("snippet = %q, want contextual snippet with match", matches[0].snippet)
	}
	if len(matches[0].snippet) > 140 {
		t.Fatalf("snippet too long (%d runes): %q", len(matches[0].snippet), matches[0].snippet)
	}

	// Review matches only book 101 (title/annotation of other books do not contain it).
	matches = searchShelfItems(items, "понравилась")
	if len(matches) != 1 || matches[0].item.BookID != 101 || matches[0].field != "review" {
		t.Fatalf("review search = %+v, want book 101 via review", matches)
	}
}

func TestShelfSearchMultipleTermsAndFields(t *testing.T) {
	items := shelfSearchFixture()

	// AND across fields: title term + annotation term.
	matches := searchShelfItems(items, "крыло драконы")
	if len(matches) != 1 || matches[0].item.BookID != 102 {
		t.Fatalf("multi-term search = %+v, want book 102", matches)
	}
	if matches[0].snippet == "" {
		t.Fatalf("expected annotation snippet for book 102, got %+v", matches[0])
	}

	// Author matches both books by the same author.
	matches = searchShelfItems(items, "яррос")
	if len(matches) != 2 {
		t.Fatalf("author search returned %d matches, want 2", len(matches))
	}

	// Metadata (publisher, year, ISBN) is searchable.
	for _, query := range []string{"эксмо", "2024", "978-5-00-100000"} {
		matches = searchShelfItems(items, query)
		if len(matches) != 1 || matches[0].item.BookID != 101 {
			t.Fatalf("metadata search %q = %+v, want book 101", query, matches)
		}
	}
	// Series is shared by two books in the fixture.
	if matches = searchShelfItems(items, "эмпирей"); len(matches) != 2 {
		t.Fatalf("series search returned %d matches, want 2", len(matches))
	}

	if matches := searchShelfItems(items, "несуществующее"); len(matches) != 0 {
		t.Fatalf("unexpected matches: %+v", matches)
	}
	// Every term must match.
	if matches := searchShelfItems(items, "крыло фейри"); len(matches) != 0 {
		t.Fatalf("AND semantics broken, got matches: %+v", matches)
	}
}

func TestShelfSearchEmptyQueryReturnsAllInOrder(t *testing.T) {
	items := shelfSearchFixture()
	matches := searchShelfItems(items, "  ")
	if len(matches) != len(items) {
		t.Fatalf("empty query returned %d items, want %d", len(matches), len(items))
	}
	for i := range items {
		if matches[i].item.BookID != items[i].BookID {
			t.Fatalf("order changed at %d: got book %d, want %d", i, matches[i].item.BookID, items[i].BookID)
		}
		if matches[i].snippet != "" {
			t.Fatalf("empty query should not produce snippet: %+v", matches[i])
		}
	}
}

func TestShelfSearchScoresTitleAboveAnnotation(t *testing.T) {
	items := []db.ShelfItem{
		{BookID: 1, Annotation: "Здесь упоминается слово туман.", Book: db.Book{ID: 1, Title: "Другая книга"}},
		{BookID: 2, Book: db.Book{ID: 2, Title: "Туман"}},
	}
	matches := searchShelfItems(items, "туман")
	if len(matches) != 2 {
		t.Fatalf("matches = %d, want 2", len(matches))
	}
	if matches[0].item.BookID != 2 {
		t.Fatalf("title match should rank first, got book %d", matches[0].item.BookID)
	}
}

func newShelfAPIServer(t *testing.T) (*httptest.Server, *db.DB) {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	torrentID, err := database.InsertTorrent("eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", "magnet:?xt=urn:btih:eeee", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.BatchInsertBooks(torrentID, []db.BookInsert{
		{DedupHash: "h1", ArchiveName: "a.zip", FileName: "1.fb2", Ext: "fb2", Title: "Железное пламя", Authors: "Яррос Ребекка", Series: "Эмпирей", FileSize: 100},
		{DedupHash: "h2", ArchiveName: "a.zip", FileName: "2.fb2", Ext: "fb2", Title: "Четвертое крыло", Authors: "Яррос Ребекка", Series: "Эмпирей", FileSize: 200},
		{DedupHash: "h3", ArchiveName: "a.zip", FileName: "3.fb2", Ext: "fb2", Title: "Королевство шипов и роз", Authors: "Маас Сара Джане", FileSize: 300},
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
	if err := database.AddToShelf(ids[0], "1.fb2", nil, "Дракон пробуждается, и юная волшебница отправляется в путь."); err != nil {
		t.Fatal(err)
	}
	if err := database.AddToShelf(ids[1], "2.fb2", nil, "Героиня поступает в академию, где драконы выбирают всадников."); err != nil {
		t.Fatal(err)
	}
	if err := database.AddToShelf(ids[2], "3.fb2", nil, "Красавица и чудовище в мире фейри."); err != nil {
		t.Fatal(err)
	}
	if err := database.SaveShelfMetadata(ids[0], "Эксмо", "Москва", "2024", "978-5-00-100000", "Иванова А."); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(NewServer(database, nil, nil, events.New(), nil, t.TempDir()).Handler())
	t.Cleanup(srv.Close)
	return srv, database
}

type shelfAPIShelfResponse struct {
	Items []struct {
		BookID        int64  `json:"book_id"`
		SearchSnippet string `json:"search_snippet"`
		SearchField   string `json:"search_field"`
		Annotation    string `json:"annotation"`
		Book          struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
		} `json:"book"`
	} `json:"items"`
	Query string `json:"query"`
}

func doJSONRequest(t *testing.T, method, rawURL string, body any, out any) int {
	t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, rawURL, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			raw, _ := io.ReadAll(resp.Body)
			t.Fatalf("decode response %s %s: %v (body %s)", method, rawURL, err, raw)
		}
	}
	return resp.StatusCode
}

func TestShelfAPIOrderSearchAndCollections(t *testing.T) {
	srv, _ := newShelfAPIServer(t)

	var shelf shelfAPIShelfResponse
	if status := doJSONRequest(t, http.MethodGet, srv.URL+"/api/shelf", nil, &shelf); status != http.StatusOK {
		t.Fatalf("GET /api/shelf status = %d", status)
	}
	if len(shelf.Items) != 3 {
		t.Fatalf("shelf items = %d, want 3", len(shelf.Items))
	}
	firstID, secondID, thirdID := shelf.Items[0].BookID, shelf.Items[1].BookID, shelf.Items[2].BookID

	// Search by annotation returns snippet and field.
	searchURL := srv.URL + "/api/shelf?q=" + url.QueryEscape("волшеб")
	if status := doJSONRequest(t, http.MethodGet, searchURL, nil, &shelf); status != http.StatusOK {
		t.Fatalf("GET search status = %d", status)
	}
	if len(shelf.Items) != 1 || shelf.Items[0].BookID != firstID {
		t.Fatalf("search items = %+v, want only book %d", shelf.Items, firstID)
	}
	if shelf.Items[0].SearchField != "annotation" || !strings.Contains(shelf.Items[0].SearchSnippet, "волшеб") {
		t.Fatalf("search metadata = field %q snippet %q", shelf.Items[0].SearchField, shelf.Items[0].SearchSnippet)
	}

	// Search by ISBN metadata.
	if status := doJSONRequest(t, http.MethodGet, srv.URL+"/api/shelf?q=978-5-00-100000", nil, &shelf); status != http.StatusOK {
		t.Fatalf("GET isbn search status = %d", status)
	}
	if len(shelf.Items) != 1 || shelf.Items[0].BookID != firstID {
		t.Fatalf("isbn search items = %+v, want book %d", shelf.Items, firstID)
	}

	// Manual order: partial update moves chosen books to front, omitted keep order.
	if status := doJSONRequest(t, http.MethodPut, srv.URL+"/api/shelf/order", map[string]any{
		"book_ids": []int64{thirdID, 999999, firstID, thirdID},
	}, nil); status != http.StatusOK {
		t.Fatalf("PUT order status = %d", status)
	}
	if status := doJSONRequest(t, http.MethodGet, srv.URL+"/api/shelf", nil, &shelf); status != http.StatusOK {
		t.Fatalf("GET shelf after order status = %d", status)
	}
	gotOrder := []int64{shelf.Items[0].BookID, shelf.Items[1].BookID, shelf.Items[2].BookID}
	wantOrder := []int64{thirdID, firstID, secondID}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("order = %v, want %v", gotOrder, wantOrder)
		}
	}

	// Invalid order requests.
	if status := doJSONRequest(t, http.MethodPut, srv.URL+"/api/shelf/order", map[string]any{"book_ids": []int64{}}, nil); status != http.StatusBadRequest {
		t.Fatalf("empty order status = %d, want 400", status)
	}

	// Collections CRUD.
	var created db.ShelfCollection
	if status := doJSONRequest(t, http.MethodPost, srv.URL+"/api/shelf-collections", map[string]any{
		"name":     "На отпуск",
		"kind":     "static",
		"rules":    "{}",
		"book_ids": []int64{firstID, secondID, firstID, 424242},
	}, &created); status != http.StatusCreated {
		t.Fatalf("POST collection status = %d", status)
	}
	if created.ID <= 0 || created.Name != "На отпуск" || len(created.BookIDs) != 2 {
		t.Fatalf("created collection = %+v", created)
	}

	// Smart collection with JSON rules object.
	var smart db.ShelfCollection
	if status := doJSONRequest(t, http.MethodPost, srv.URL+"/api/shelf-collections", map[string]any{
		"name":     "Избранное",
		"kind":     "smart",
		"rules":    map[string]any{"favorite": true, "min_rating": 4},
		"book_ids": []int64{firstID},
	}, &smart); status != http.StatusCreated {
		t.Fatalf("POST smart collection status = %d", status)
	}
	if smart.Kind != "smart" || len(smart.BookIDs) != 0 || !strings.Contains(smart.Rules, `"favorite":true`) {
		t.Fatalf("smart collection = %+v", smart)
	}

	var listed struct {
		Collections []db.ShelfCollection `json:"collections"`
	}
	if status := doJSONRequest(t, http.MethodGet, srv.URL+"/api/shelf-collections", nil, &listed); status != http.StatusOK {
		t.Fatalf("GET collections status = %d", status)
	}
	if len(listed.Collections) != 2 {
		t.Fatalf("collections = %d, want 2", len(listed.Collections))
	}

	// Update static collection membership.
	var updated db.ShelfCollection
	if status := doJSONRequest(t, http.MethodPut, fmt.Sprintf("%s/api/shelf-collections/%d", srv.URL, created.ID), map[string]any{
		"name":     "На выходные",
		"kind":     "static",
		"rules":    "{}",
		"book_ids": []int64{thirdID},
	}, &updated); status != http.StatusOK {
		t.Fatalf("PUT collection status = %d", status)
	}
	if updated.Name != "На выходные" || len(updated.BookIDs) != 1 || updated.BookIDs[0] != thirdID {
		t.Fatalf("updated collection = %+v", updated)
	}

	// Validation and missing collection errors.
	if status := doJSONRequest(t, http.MethodPost, srv.URL+"/api/shelf-collections", map[string]any{"name": "", "kind": "static"}, nil); status != http.StatusBadRequest {
		t.Fatalf("empty collection name status = %d, want 400", status)
	}
	if status := doJSONRequest(t, http.MethodPost, srv.URL+"/api/shelf-collections", map[string]any{"name": "X", "kind": "weird"}, nil); status != http.StatusBadRequest {
		t.Fatalf("invalid collection kind status = %d, want 400", status)
	}
	if status := doJSONRequest(t, http.MethodPost, srv.URL+"/api/shelf-collections", map[string]any{"name": "X", "kind": "smart", "rules": "{bad"}, nil); status != http.StatusBadRequest {
		t.Fatalf("invalid rules status = %d, want 400", status)
	}
	if status := doJSONRequest(t, http.MethodPut, srv.URL+"/api/shelf-collections/999999", map[string]any{"name": "X", "kind": "static"}, nil); status != http.StatusNotFound {
		t.Fatalf("missing collection update status = %d, want 404", status)
	}
	if status := doJSONRequest(t, http.MethodDelete, srv.URL+"/api/shelf-collections/999999", nil, nil); status != http.StatusNotFound {
		t.Fatalf("missing collection delete status = %d, want 404", status)
	}

	// Delete both collections.
	if status := doJSONRequest(t, http.MethodDelete, fmt.Sprintf("%s/api/shelf-collections/%d", srv.URL, created.ID), nil, nil); status != http.StatusOK {
		t.Fatalf("DELETE collection status = %d", status)
	}
	if status := doJSONRequest(t, http.MethodDelete, fmt.Sprintf("%s/api/shelf-collections/%d", srv.URL, smart.ID), nil, nil); status != http.StatusOK {
		t.Fatalf("DELETE smart collection status = %d", status)
	}
	if status := doJSONRequest(t, http.MethodGet, srv.URL+"/api/shelf-collections", nil, &listed); status != http.StatusOK {
		t.Fatalf("GET collections after delete status = %d", status)
	}
	if len(listed.Collections) != 0 {
		t.Fatalf("collections after delete = %d, want 0", len(listed.Collections))
	}
}

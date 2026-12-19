package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"booktorr/internal/db"
	"booktorr/internal/events"
	"booktorr/internal/extractor"
)

type storageTestEnv struct {
	base    string
	dataDir string
	books   string
	covers  string
	db      *db.DB
	srv     *Server
	http    *httptest.Server
}

func newStorageTestEnv(t *testing.T) *storageTestEnv {
	t.Helper()
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(filepath.Join(dataDir, "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	booksDir := filepath.Join(dataDir, "my_books")
	shelf, err := extractor.NewService(database, nil, booksDir)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(database, nil, shelf, events.New(), nil, dataDir)
	ts := httptest.NewServer(srv.Handler())
	env := &storageTestEnv{
		base: base, dataDir: dataDir, books: booksDir,
		covers: filepath.Join(dataDir, "covers"), db: database, srv: srv, http: ts,
	}
	t.Cleanup(func() {
		ts.Close()
		database.Close()
	})
	return env
}

func (e *storageTestEnv) getSettings(t *testing.T) settingsResponse {
	t.Helper()
	resp, err := http.Get(e.http.URL + "/api/settings")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET settings: %d %s", resp.StatusCode, body)
	}
	var out settingsResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (e *storageTestEnv) putSettings(t *testing.T, payload map[string]any) (int, settingsResponse, string) {
	t.Helper()
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPut, e.http.URL+"/api/settings", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out settingsResponse
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
	}
	return resp.StatusCode, out, string(body)
}

func TestStorageDirectorySettingsAndMigration(t *testing.T) {
	env := newStorageTestEnv(t)
	settings := env.getSettings(t)
	if settings.BooksDir != env.books || settings.DefaultBooksDir != env.books {
		t.Fatalf("books dir = %q default = %q want %q", settings.BooksDir, settings.DefaultBooksDir, env.books)
	}
	if settings.CoversDir != env.covers || settings.DefaultCoversDir != env.covers {
		t.Fatalf("covers dir = %q default = %q want %q", settings.CoversDir, settings.DefaultCoversDir, env.covers)
	}
	for _, dir := range []string{env.books, env.covers} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Fatalf("storage dir %q not created at startup: %v", dir, err)
		}
	}

	// Seed a book on the shelf with a local file and a cached cover.
	if _, err := env.db.Exec(`INSERT INTO books(id,dedup_hash,title) VALUES (1,'storage-h1','Storage Book')`); err != nil {
		t.Fatal(err)
	}
	bookPath := filepath.Join(env.books, "1_Storage Book.fb2")
	if err := os.WriteFile(bookPath, []byte("book-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := env.db.AddToShelf(1, bookPath, nil, ""); err != nil {
		t.Fatal(err)
	}
	coverData := []byte("cover-bytes")
	oldCoverPath := filepath.Join(env.covers, "1.img")
	if err := os.WriteFile(oldCoverPath, coverData, 0o644); err != nil {
		t.Fatal(err)
	}

	newBooks := filepath.Join(env.base, "custom-books")
	newCovers := filepath.Join(env.base, "custom-covers")
	code, updated, body := env.putSettings(t, map[string]any{
		"books_dir":  newBooks,
		"covers_dir": newCovers,
	})
	if code != http.StatusOK {
		t.Fatalf("PUT dirs: code=%d body=%s", code, body)
	}
	if updated.BooksDir != newBooks || updated.CoversDir != newCovers {
		t.Fatalf("updated dirs = %q / %q", updated.BooksDir, updated.CoversDir)
	}
	movedBook := filepath.Join(newBooks, "1_Storage Book.fb2")
	if data, err := os.ReadFile(movedBook); err != nil || string(data) != "book-data" {
		t.Fatalf("book not moved to %q: %v data=%q", movedBook, err, data)
	}
	if _, err := os.Stat(bookPath); !os.IsNotExist(err) {
		t.Fatalf("old book file still exists: %v", err)
	}
	movedCover := filepath.Join(newCovers, "1.img")
	if data, err := os.ReadFile(movedCover); err != nil || !bytes.Equal(data, coverData) {
		t.Fatalf("cover not moved to %q: %v data=%q", movedCover, err, data)
	}
	if _, err := os.Stat(oldCoverPath); !os.IsNotExist(err) {
		t.Fatalf("old cover file still exists: %v", err)
	}
	item, err := env.db.GetShelfItemByBookID(1)
	if err != nil || item.LocalPath != movedBook {
		t.Fatalf("shelf local_path = %q err=%v want %q", item.LocalPath, err, movedBook)
	}
	if stored, err := env.db.GetSetting(settingBooksDir); err != nil || stored != newBooks {
		t.Fatalf("stored books_dir = %q err=%v", stored, err)
	}
	if stored, err := env.db.GetSetting(settingCoversDir); err != nil || stored != newCovers {
		t.Fatalf("stored covers_dir = %q err=%v", stored, err)
	}
	if got := env.srv.booksDir(); got != newBooks {
		t.Fatalf("runtime booksDir = %q want %q", got, newBooks)
	}
	if got := env.srv.coverCachePath(1); got != movedCover {
		t.Fatalf("cover path = %q want %q", got, movedCover)
	}

	// A freshly constructed server (restart) must pick up saved directories.
	freshShelf, err := extractor.NewService(env.db, nil, env.books)
	if err != nil {
		t.Fatal(err)
	}
	fresh := NewServer(env.db, nil, freshShelf, events.New(), nil, env.dataDir)
	if fresh.booksDir() != newBooks || fresh.coversDir() != newCovers {
		t.Fatalf("restart dirs = %q / %q", fresh.booksDir(), fresh.coversDir())
	}
	if freshShelf.BooksDir != newBooks {
		t.Fatalf("restart shelf BooksDir = %q want %q", freshShelf.BooksDir, newBooks)
	}

	// Reset back to the default directories; files must move back.
	code, reset, body := env.putSettings(t, map[string]any{"books_dir": "", "covers_dir": ""})
	if code != http.StatusOK {
		t.Fatalf("reset dirs: code=%d body=%s", code, body)
	}
	if reset.BooksDir != env.books || reset.CoversDir != env.covers {
		t.Fatalf("reset dirs = %q / %q", reset.BooksDir, reset.CoversDir)
	}
	if data, err := os.ReadFile(bookPath); err != nil || string(data) != "book-data" {
		t.Fatalf("book not moved back: %v data=%q", err, data)
	}
	if data, err := os.ReadFile(oldCoverPath); err != nil || !bytes.Equal(data, coverData) {
		t.Fatalf("cover not moved back: %v data=%q", err, data)
	}
	item, err = env.db.GetShelfItemByBookID(1)
	if err != nil || item.LocalPath != bookPath {
		t.Fatalf("shelf local_path after reset = %q err=%v want %q", item.LocalPath, err, bookPath)
	}
	if stored, _ := env.db.GetSetting(settingBooksDir); stored != "" {
		t.Fatalf("stored books_dir after reset = %q", stored)
	}

	// Validation: relative path, nested target and identical dirs are rejected.
	for _, payload := range []map[string]any{
		{"books_dir": "relative/books"},
		{"books_dir": filepath.Join(env.books, "nested")},
		{"books_dir": newBooks, "covers_dir": newBooks},
	} {
		if code, _, body := env.putSettings(t, payload); code != http.StatusBadRequest {
			t.Fatalf("payload %v: code=%d body=%s want 400", payload, code, body)
		}
	}
	if got := env.getSettings(t); got.BooksDir != env.books || got.CoversDir != env.covers {
		t.Fatalf("settings changed after rejected update: %+v", got)
	}
}

func TestUploadBookCover(t *testing.T) {
	env := newStorageTestEnv(t)
	if _, err := env.db.Exec(`INSERT INTO books(id,dedup_hash,title) VALUES (1,'upload-h1','Upload Book')`); err != nil {
		t.Fatal(err)
	}
	audioDir := filepath.Join(env.books, "audio_1")
	if err := os.MkdirAll(audioDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := env.db.AddToShelf(1, audioDir, nil, ""); err != nil {
		t.Fatal(err)
	}

	png, err := base64.StdEncoding.DecodeString(coverTestPNGBase64)
	if err != nil {
		t.Fatal(err)
	}
	upload := func(bookID int, contentType string, data []byte) (int, map[string]any, string) {
		t.Helper()
		var body bytes.Buffer
		var req *http.Request
		if contentType == "multipart" {
			writer := multipart.NewWriter(&body)
			part, err := writer.CreateFormFile("cover", "cover.png")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write(data); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			req, err = http.NewRequest(http.MethodPost, env.http.URL+"/api/books/"+strconv.Itoa(bookID)+"/cover", &body)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", writer.FormDataContentType())
		} else {
			var err error
			req, err = http.NewRequest(http.MethodPost, env.http.URL+"/api/books/"+strconv.Itoa(bookID)+"/cover", bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out, string(raw)
	}

	code, out, raw := upload(1, "multipart", png)
	if code != http.StatusOK {
		t.Fatalf("upload cover: code=%d body=%s", code, raw)
	}
	if ok, _ := out["ok"].(bool); !ok {
		t.Fatalf("upload response = %s", raw)
	}
	version, _ := out["cover_version"].(float64)
	if version <= 0 {
		t.Fatalf("cover_version = %v, want > 0 (%s)", out["cover_version"], raw)
	}
	coverPath := filepath.Join(env.covers, "1.img")
	if data, err := os.ReadFile(coverPath); err != nil || !bytes.Equal(data, png) {
		t.Fatalf("stored cover mismatch at %q: err=%v len=%d", coverPath, err, len(data))
	}
	item, err := env.db.GetShelfItemByBookID(1)
	if err != nil || item.CoverState != "has" {
		t.Fatalf("cover state = %q err=%v", item.CoverState, err)
	}
	if data, err := env.db.ShelfCover(item.ID); err != nil || !bytes.Equal(data, png) {
		t.Fatalf("db cover mismatch: err=%v", err)
	}

	resp, err := http.Get(env.http.URL + "/api/books/1/cover")
	if err != nil {
		t.Fatal(err)
	}
	served, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Equal(served, png) {
		t.Fatalf("GET cover: status=%d bytes=%d", resp.StatusCode, len(served))
	}

	// Shelf JSON exposes the new cover version so clients bust their cache.
	resp, err = http.Get(env.http.URL + "/api/shelf")
	if err != nil {
		t.Fatal(err)
	}
	var shelf struct {
		Items []struct {
			HasCover     bool  `json:"has_cover"`
			CoverVersion int64 `json:"cover_version"`
		} `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&shelf); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(shelf.Items) != 1 || !shelf.Items[0].HasCover || shelf.Items[0].CoverVersion != int64(version) {
		t.Fatalf("shelf cover metadata = %+v", shelf.Items)
	}

	// Invalid image is rejected and keeps the previous cover.
	code, _, raw = upload(1, "multipart", []byte("not an image at all"))
	if code != http.StatusBadRequest {
		t.Fatalf("invalid cover: code=%d body=%s", code, raw)
	}
	if data, _ := os.ReadFile(coverPath); !bytes.Equal(data, png) {
		t.Fatalf("cover was overwritten by invalid upload")
	}
	// Book that is not on the shelf gets 404.
	code, _, raw = upload(999, "multipart", png)
	if code != http.StatusNotFound {
		t.Fatalf("missing shelf book: code=%d body=%s", code, raw)
	}

	// Uploaded covers follow a changed covers directory.
	newCovers := filepath.Join(env.base, "new-covers")
	code, _, body := env.putSettings(t, map[string]any{"covers_dir": newCovers})
	if code != http.StatusOK {
		t.Fatalf("change covers dir: code=%d body=%s", code, body)
	}
	// Raw image body is accepted as a convenience (same validation rules).
	code, _, raw = upload(1, "image/png", png)
	if code != http.StatusOK {
		t.Fatalf("raw upload cover: code=%d body=%s", code, raw)
	}
	if data, err := os.ReadFile(filepath.Join(newCovers, "1.img")); err != nil || !bytes.Equal(data, png) {
		t.Fatalf("cover not stored in new covers dir: err=%v", err)
	}
}

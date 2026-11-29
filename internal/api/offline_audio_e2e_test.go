package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	at "github.com/anacrolix/torrent"

	"booktorr/internal/api"
	"booktorr/internal/db"
	"booktorr/internal/events"
	"booktorr/internal/extractor"
	"booktorr/internal/torrent"
	"booktorr/web"
)

// TestHybridAndOfflineAudio covers the hybrid card (text + audio in one folder)
// and the offline audiobook copy used by the shelf player.
func TestHybridAndOfflineAudio(t *testing.T) {
	base, err := os.MkdirTemp("", "booktorr-offline-audio-*")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupDir(base)

	dataDir := filepath.Join(base, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	seedRoot := filepath.Join(base, "seed")
	libRoot := filepath.Join(seedRoot, "lib")
	bookDir := filepath.Join(libRoot, "Иванов - Гибридная аудиокнига")
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		t.Fatal(err)
	}

	fb2 := fb2Book("Гибридная аудиокнига", "Аннотация гибрида", false)
	trackOne := bytes.Repeat([]byte("A"), 4096)
	trackTwo := bytes.Repeat([]byte("B"), 8192)
	for name, data := range map[string][]byte{
		"book.fb2": []byte(fb2),
		"01.mp3":   trackOne,
		"02.mp3":   trackTwo,
	} {
		if err := os.WriteFile(filepath.Join(bookDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	torrentData, hash := buildTorrent(t, libRoot)
	seeder := startSeeder(t, seedRoot, [][]byte{torrentData})
	defer seeder.Close()

	database, err := db.Open(filepath.Join(dataDir, "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	broker := events.New()
	clientCfg := at.TestingConfig(t)
	clientCfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	mgr, err := torrent.New(torrent.Config{
		DataDir:      dataDir,
		CacheDir:     filepath.Join(base, "cache"),
		Broker:       broker,
		ClientConfig: clientCfg,
	}, database)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	shelfSvc, err := extractor.NewService(database, mgr, filepath.Join(dataDir, "my_books"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.NewServer(database, mgr, shelfSvc, broker, web.FS(), dataDir).Handler())
	defer srv.Close()

	if got := postTorrent(t, srv.URL, torrentData); got != hash {
		t.Fatalf("hash mismatch: %s != %s", got, hash)
	}
	waitFor(t, 30*time.Second, "hybrid metadata", func() bool {
		info, ok := mgr.Get(hash)
		return ok && info.Length > 0
	})
	if n := mgr.AddPeerClient(hash, seeder); n == 0 {
		t.Fatal("failed to connect seeder")
	}
	waitFor(t, 60*time.Second, "hybrid torrent INDEXED", func() bool {
		info, ok := mgr.Get(hash)
		if ok && info.Status == db.StatusError {
			t.Fatalf("indexing failed: %s", info.IndexMessage)
		}
		return ok && info.Status == db.StatusIndexed
	})

	var list struct {
		Books []struct {
			ID       int64  `json:"id"`
			Title    string `json:"title"`
			Ext      string `json:"ext"`
			HasAudio bool   `json:"has_audio"`
			Files    []struct {
				SourceID int64  `json:"source_id"`
				FileName string `json:"file_name"`
				Ext      string `json:"ext"`
			} `json:"files"`
			Tracks []struct {
				Index    int    `json:"index"`
				FileName string `json:"file_name"`
				Ext      string `json:"ext"`
			} `json:"tracks"`
		} `json:"books"`
		Total int `json:"total"`
	}
	getJSON(t, srv.URL+"/api/books?"+url.Values{"torrent": {hash}, "page_size": {"10"}}.Encode(), &list)
	if list.Total != 1 || len(list.Books) != 1 {
		t.Fatalf("hybrid books: total=%d books=%d", list.Total, len(list.Books))
	}
	book := list.Books[0]
	if book.Ext != "fb2" || !book.HasAudio {
		t.Fatalf("hybrid card ext=%q has_audio=%v", book.Ext, book.HasAudio)
	}
	if len(book.Files) != 1 || len(book.Tracks) != 2 {
		t.Fatalf("hybrid sources: files=%d tracks=%d", len(book.Files), len(book.Tracks))
	}
	if filepath.Base(book.Tracks[0].FileName) != "01.mp3" || filepath.Base(book.Tracks[1].FileName) != "02.mp3" {
		t.Fatalf("tracks are not natural sorted: %+v", book.Tracks)
	}

	resp, err := http.Post(fmt.Sprintf("%s/api/books/%d/fetch", srv.URL, book.ID), "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fetch hybrid book: %s", resp.Status)
	}

	resp, err = http.Post(fmt.Sprintf("%s/api/shelf/%d/download-audio", srv.URL, book.ID), "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("start offline audio: %s", resp.Status)
	}

	var audioStatus struct {
		Status      string  `json:"status"`
		Progress    float64 `json:"progress"`
		TotalTracks int     `json:"total_tracks"`
		Error       string  `json:"error"`
	}
	waitFor(t, 90*time.Second, "offline audio ready", func() bool {
		getJSON(t, fmt.Sprintf("%s/api/shelf/%d/audio-status", srv.URL, book.ID), &audioStatus)
		if audioStatus.Status == "error" {
			t.Fatalf("offline audio failed: %s", audioStatus.Error)
		}
		return audioStatus.Status == "ready"
	})
	if audioStatus.TotalTracks != 2 || audioStatus.Progress < 0.99 {
		t.Fatalf("offline audio status: %+v", audioStatus)
	}

	audioDir := filepath.Join(dataDir, "my_books", fmt.Sprintf("audio_%d", book.ID))
	entries, err := os.ReadDir(audioDir)
	if err != nil {
		t.Fatalf("read offline audio dir: %v", err)
	}
	audioFiles := 0
	hasManifest := false
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if entry.Name() == "manifest.json" {
			hasManifest = true
		}
		if strings.HasSuffix(strings.ToLower(entry.Name()), ".mp3") {
			audioFiles++
		}
	}
	if audioFiles != 2 || !hasManifest {
		t.Fatalf("offline audio files: mp3=%d manifest=%v entries=%v", audioFiles, hasManifest, entries)
	}

	var shelfList struct {
		Items []struct {
			BookID        int64   `json:"book_id"`
			AudioStatus   string  `json:"audio_status"`
			AudioProgress float64 `json:"audio_progress"`
			OfflineAudio  bool    `json:"offline_audio"`
		} `json:"items"`
	}
	getJSON(t, srv.URL+"/api/shelf", &shelfList)
	foundShelf := false
	for _, item := range shelfList.Items {
		if item.BookID != book.ID {
			continue
		}
		foundShelf = true
		if item.AudioStatus != "ready" || !item.OfflineAudio || item.AudioProgress < 0.99 {
			t.Fatalf("shelf offline audio status: %+v", item)
		}
	}
	if !foundShelf {
		t.Fatalf("hybrid book is not on the shelf: %+v", shelfList.Items)
	}

	statusCode, body, _ := downloadResponse(t, fmt.Sprintf("%s/api/books/%d/audio/0", srv.URL, book.ID))
	if statusCode != http.StatusOK || !bytes.Equal(body, trackOne) {
		t.Fatalf("offline audio stream: status=%d len=%d", statusCode, len(body))
	}
	statusCode, body, _ = downloadResponse(t, fmt.Sprintf("%s/api/books/%d/playlist.m3u8", srv.URL, book.ID))
	if statusCode != http.StatusOK || strings.Count(string(body), "#EXTINF") != 2 {
		t.Fatalf("playlist: status=%d body=%q", statusCode, body)
	}

	req, err := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/shelf/%d/download-audio", srv.URL, book.ID), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete offline audio: %s", resp.Status)
	}
	getJSON(t, fmt.Sprintf("%s/api/shelf/%d/audio-status", srv.URL, book.ID), &audioStatus)
	if audioStatus.Status != "absent" {
		t.Fatalf("audio status after delete: %+v", audioStatus)
	}
	if _, err := os.Stat(audioDir); !os.IsNotExist(err) {
		t.Fatalf("offline audio dir still exists: %v", err)
	}
}

// TestOPDSAndHeadlessMode checks the OPDS 1.2 navigation/acquisition feeds,
// settings API, Basic Auth and the OPDS-only handler.
func TestOPDSAndHeadlessMode(t *testing.T) {
	base, err := os.MkdirTemp("", "booktorr-opds-*")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupDir(base)

	dataDir := filepath.Join(base, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(filepath.Join(dataDir, "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	torrentID, err := database.InsertTorrent("0123456789abcdef0123456789abcdef01234567", "opds-test")
	if err != nil {
		t.Fatal(err)
	}
	imp, err := database.NewBookImporter(torrentID)
	if err != nil {
		t.Fatal(err)
	}
	if err := imp.Add([]db.BookInsert{{
		FileName: "book.fb2", Ext: "fb2", Title: "ОПДС книга",
		Authors: "Иванов,Иван", Series: "Серия ОПДС", SeriesNo: 1,
		Genre: "sf", Lang: "ru", FileSize: 1234,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := imp.Finalize(); err != nil {
		t.Fatal(err)
	}
	books, total, err := database.SearchBooksAdvanced(db.SearchParams{Query: "ОПДС", Page: 1, PageSize: 10})
	if err != nil || total != 1 || len(books) != 1 {
		t.Fatalf("seed book: total=%d err=%v", total, err)
	}
	bookID := books[0].ID

	srv := httptest.NewServer(api.NewServer(database, nil, nil, events.New(), web.FS(), dataDir).Handler())
	defer srv.Close()

	statusCode, body, ctype := downloadResponse(t, srv.URL+"/opds")
	if statusCode != http.StatusOK || !strings.Contains(ctype, "opds-catalog") {
		t.Fatalf("OPDS root: status=%d type=%s", statusCode, ctype)
	}
	for _, want := range []string{"Моя полка", "Все книги", "Аудиокниги", "По раздачам", "Жанры", "Авторы", "Серии", "opensearch.xml"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("OPDS root is missing %q", want)
		}
	}
	statusCode, body, _ = downloadResponse(t, srv.URL+"/opds/opensearch.xml")
	if statusCode != http.StatusOK || !strings.Contains(string(body), "{searchTerms}") {
		t.Fatalf("OpenSearch: status=%d body=%s", statusCode, body)
	}
	statusCode, body, _ = downloadResponse(t, srv.URL+"/opds/books")
	if statusCode != http.StatusOK || !strings.Contains(string(body), "ОПДС книга") ||
		!strings.Contains(string(body), fmt.Sprintf("/api/books/%d/download", bookID)) {
		t.Fatalf("OPDS books: status=%d body=%s", statusCode, body)
	}
	statusCode, body, _ = downloadResponse(t, srv.URL+"/opds/search?q="+url.QueryEscape("ОПДС"))
	if statusCode != http.StatusOK || !strings.Contains(string(body), "ОПДС книга") {
		t.Fatalf("OPDS search: status=%d body=%s", statusCode, body)
	}
	for _, path := range []string{"/opds/shelf", "/opds/audio", "/opds/torrents", "/opds/torrents/0123456789abcdef0123456789abcdef01234567", "/opds/genres", "/opds/genres/sf", "/opds/authors", "/opds/series"} {
		statusCode, body, _ = downloadResponse(t, srv.URL+path)
		if statusCode != http.StatusOK {
			t.Fatalf("OPDS %s: status=%d body=%s", path, statusCode, body)
		}
	}

	var settings struct {
		CacheLimitMB   int64    `json:"cache_limit_mb"`
		AuthEnabled    bool     `json:"auth_enabled"`
		ListenPort     int      `json:"listen_port"`
		LanIPs         []string `json:"lan_ips"`
		AppURLs        []string `json:"app_urls"`
		OPDSURLs       []string `json:"opds_urls"`
		DBBytes        int64    `json:"db_bytes"`
		CacheBytes     int64    `json:"cache_bytes"`
		ShelfBytes     int64    `json:"shelf_bytes"`
		ConnectionMode string   `json:"connection_mode"`
	}
	getJSON(t, srv.URL+"/api/settings", &settings)
	if settings.CacheLimitMB != 512 || settings.ListenPort != 8090 || len(settings.AppURLs) == 0 ||
		len(settings.OPDSURLs) == 0 || settings.DBBytes == 0 || settings.ConnectionMode != "local" {
		t.Fatalf("default settings: %+v", settings)
	}

	putSettings := func(payload map[string]any, user, pass string) *http.Response {
		t.Helper()
		data, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPut, srv.URL+"/api/settings", bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if user != "" {
			req.SetBasicAuth(user, pass)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}

	if resp := putSettings(map[string]any{
		"cache_limit_mb": 64, "auth_enabled": true, "auth_user": "reader",
		"auth_pass": "secret", "connection_mode": "remote",
		"remote_url": "http://example.com:8090",
	}, "", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("enable auth: %s", resp.Status)
	}
	if resp, err := http.Get(srv.URL + "/api/settings"); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("settings without auth: %s", resp.Status)
		}
	}
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/opds", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("reader", "secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "Моя полка") {
		t.Fatalf("OPDS with auth: status=%d body=%s", resp.StatusCode, body)
	}
	req, err = http.NewRequest(http.MethodGet, srv.URL+"/api/settings", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("reader", "secret")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewDecoder(resp.Body).Decode(&settings); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !settings.AuthEnabled || settings.CacheLimitMB != 64 || settings.ConnectionMode != "remote" {
		t.Fatalf("updated settings: %+v", settings)
	}
	if resp := putSettings(map[string]any{"auth_enabled": false}, "reader", "secret"); resp.StatusCode != http.StatusOK {
		t.Fatalf("disable auth: %s", resp.Status)
	}

	headless := api.NewServer(database, nil, nil, events.New(), web.FS(), dataDir)
	headless.OPDSOnly = true
	headless.ListenPort = 8091
	headlessSrv := httptest.NewServer(headless.Handler())
	defer headlessSrv.Close()
	noRedirect := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err = noRedirect.Get(headlessSrv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/opds" {
		t.Fatalf("headless root: status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	statusCode, body, _ = downloadResponse(t, headlessSrv.URL+"/opds")
	if statusCode != http.StatusOK || !strings.Contains(string(body), "Все книги") {
		t.Fatalf("headless OPDS: status=%d body=%s", statusCode, body)
	}
}

// TestDeduplicationMerge verifies the sha1 identity migration: duplicate cards
// are merged into MIN(id), sources/shelf/meta are re-linked and FTS stays sane.
func TestDeduplicationMerge(t *testing.T) {
	base, err := os.MkdirTemp("", "booktorr-dedup-*")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupDir(base)

	database, err := db.Open(filepath.Join(base, "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	torrentID, err := database.InsertTorrent("abcdefabcdefabcdefabcdefabcdefabcdefabcd", "dedup-test")
	if err != nil {
		t.Fatal(err)
	}
	insertBook := func(oldHash, title, authors, lang, ext, fileName string, size int64) int64 {
		t.Helper()
		res, err := database.Exec(
			`INSERT INTO books(dedup_hash,title,authors,series,lang,year) VALUES(?,?,?,?,?,?)`,
			oldHash, title, authors, "Серия", lang, 2020)
		if err != nil {
			t.Fatal(err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := database.Exec(
			`INSERT INTO book_sources(book_id,torrent_id,file_name,ext,file_size) VALUES(?,?,?,?,?)`,
			id, torrentID, fileName, ext, size); err != nil {
			t.Fatal(err)
		}
		return id
	}

	firstID := insertBook("old-first", "Дубликат", "Иванов, Иван", "ru", "fb2", "first.fb2", 100)
	secondID := insertBook("old-second", "ДУБЛИКАТ", "Иванов, Пётр", "RU", "FB2", "second.fb2", 200)
	if firstID >= secondID {
		t.Fatalf("expected first id < second id, got %d/%d", firstID, secondID)
	}

	res, err := database.Exec(`INSERT INTO series_dict(name) VALUES('Серия')`)
	if err != nil {
		t.Fatal(err)
	}
	seriesID, _ := res.LastInsertId()
	for _, id := range []int64{firstID, secondID} {
		if _, err := database.Exec(`INSERT INTO book_series(book_id,series_id,ser_no) VALUES(?,?,1)`, id, seriesID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := database.Exec(
		`INSERT INTO my_shelf(book_id,local_path,annotation) VALUES(?,?,?)`,
		secondID, filepath.Join(base, "second.fb2"), "аннотация дубля"); err != nil {
		t.Fatal(err)
	}
	metaRows := []struct {
		hash                       string
		favorite, rating, progress int
		review                     string
	}{
		{"old-first", 1, 5, 0, "первая"},
		{"old-second", 0, 3, 50, "вторая"},
	}
	for _, row := range metaRows {
		if _, err := database.Exec(
			`INSERT INTO user_book_meta(dedup_hash,is_favorite,user_rating,reading_progress,review)
			 VALUES(?,?,?,?,?)`, row.hash, row.favorite, row.rating, row.progress, row.review); err != nil {
			t.Fatal(err)
		}
	}

	wantHash := db.DedupHash("Дубликат", "Иванов, Иван", "Серия", 1, "ru", "fb2")
	if err := database.Vacuum(); err != nil {
		t.Fatalf("vacuum: %v", err)
	}

	var count int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("books after merge: %d", count)
	}
	var survivorID int64
	var survivorHash string
	if err := database.QueryRow(`SELECT id,dedup_hash FROM books`).Scan(&survivorID, &survivorHash); err != nil {
		t.Fatal(err)
	}
	if survivorID != firstID || survivorHash != wantHash {
		t.Fatalf("survivor: id=%d hash=%s want id=%d hash=%s", survivorID, survivorHash, firstID, wantHash)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM book_sources WHERE book_id=?`, survivorID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("sources after merge: %d", count)
	}
	var shelfBookID int64
	var shelfAnnotation string
	if err := database.QueryRow(`SELECT book_id,annotation FROM my_shelf`).Scan(&shelfBookID, &shelfAnnotation); err != nil {
		t.Fatal(err)
	}
	if shelfBookID != survivorID || shelfAnnotation != "аннотация дубля" {
		t.Fatalf("shelf after merge: book=%d annotation=%q", shelfBookID, shelfAnnotation)
	}
	var favorite, rating, progress int
	if err := database.QueryRow(
		`SELECT is_favorite,user_rating,reading_progress FROM user_book_meta WHERE dedup_hash=?`,
		wantHash).Scan(&favorite, &rating, &progress); err != nil {
		t.Fatal(err)
	}
	if favorite != 1 || rating != 5 || progress != 50 {
		t.Fatalf("merged meta: favorite=%d rating=%d progress=%d", favorite, rating, progress)
	}
	var bookCount int
	if err := database.QueryRow(`SELECT book_count FROM torrents WHERE id=?`, torrentID).Scan(&bookCount); err != nil {
		t.Fatal(err)
	}
	if bookCount != 1 {
		t.Fatalf("torrent book_count: %d", bookCount)
	}
	if version, err := database.GetSetting("dedup_version"); err != nil || version != "2" {
		t.Fatalf("dedup marker: %q err=%v", version, err)
	}

	found, total, err := database.SearchBooksAdvanced(db.SearchParams{Query: "Дубликат", Page: 1, PageSize: 10})
	if err != nil || total != 1 || len(found) != 1 || found[0].ID != firstID {
		t.Fatalf("FTS after merge: total=%d books=%d err=%v", total, len(found), err)
	}

	// The migration is idempotent: a second vacuum must not create or delete rows.
	if err := database.Vacuum(); err != nil {
		t.Fatalf("second vacuum: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("books after second vacuum: %d", count)
	}
}

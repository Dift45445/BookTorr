package api_test

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	at "github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"booktorr/internal/api"
	"booktorr/internal/db"
	"booktorr/internal/events"
	"booktorr/internal/extractor"
	"booktorr/internal/torrent"
	"booktorr/web"
)

const coverPNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

func fb2Book(title, annotation string, withCover bool) string {
	cover := ""
	if withCover {
		cover = `
    <coverpage><image l:href="#cover.png"/></coverpage>`
	}
	annotationXML := ""
	if annotation != "" {
		annotationXML = "<annotation><p>" + annotation + "</p></annotation>"
	}
	binary := ""
	if withCover {
		binary = `
  <binary id="cover.png" content-type="image/png">` + coverPNGBase64 + `</binary>`
	}
	return `<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0" xmlns:l="http://www.w3.org/1999/xlink">
  <description>
    <title-info>
      <genre>sf</genre>
      <author><first-name>Иван</first-name><last-name>Иванов</last-name></author>
      <book-title>` + title + `</book-title>` + annotationXML + cover + `
      <lang>ru</lang>
    </title-info>
  </description>
  <body><section><p>Текст книги.</p></section></body>` + binary + `
</FictionBook>`
}

func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func inpxData(t *testing.T, archive string, books map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	si, err := zw.Create("structure.info")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(si, "AUTHOR;GENRE;TITLE;SERIES;SERNO;FILE;SIZE;LIBID;DEL;EXT;DATE;LANG;LIBRATE;KEYWORDS;")
	sep := string([]byte{0x04})
	w, err := zw.Create(archive + ".inp")
	if err != nil {
		t.Fatal(err)
	}
	i := 0
	for file, title := range books {
		line := strings.Join([]string{
			"Иванов,Иван,Иванович", "sf", title, "Серия", fmt.Sprintf("%d", i+1),
			file, "2048", fmt.Sprintf("LIB%d", i+1), "0", "fb2", "2024", "ru", "", "",
		}, sep)
		fmt.Fprintln(w, line)
		i++
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildTorrent(t *testing.T, dir string) ([]byte, string) {
	t.Helper()
	info := metainfo.Info{PieceLength: 16 * 1024}
	if err := info.BuildFromFilePath(dir); err != nil {
		t.Fatal(err)
	}
	infoBytes, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{InfoBytes: infoBytes}
	var buf bytes.Buffer
	if err := mi.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), mi.HashInfoBytes().HexString()
}

func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func cleanupDir(path string) {
	for i := 0; i < 30; i++ {
		if err := os.RemoveAll(path); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func getJSON(t *testing.T, rawURL string, v any) {
	t.Helper()
	resp, err := http.Get(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET %s: %s: %s", rawURL, resp.Status, body)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("GET %s: decode: %v", rawURL, err)
	}
}

func postTorrent(t *testing.T, baseURL string, data []byte) string {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "test.torrent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(baseURL+"/api/torrents", mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST /api/torrents: %s: %s", resp.Status, raw)
	}
	var out struct {
		InfoHash string `json:"info_hash"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out.InfoHash
}

type searchResponse struct {
	Books []struct {
		ID      int64  `json:"id"`
		Title   string `json:"title"`
		Authors string `json:"authors"`
		Ext     string `json:"ext"`
		OnShelf bool   `json:"on_shelf"`
		Sources []struct {
			SourceID    int64  `json:"source_id"`
			TorrentName string `json:"torrent_name"`
			Ext         string `json:"ext"`
		} `json:"sources"`
	} `json:"books"`
	Total int `json:"total"`
}

type catalogFacetResponse struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type shelfItemResponse struct {
	ID         int64  `json:"id"`
	BookID     int64  `json:"book_id"`
	LocalPath  string `json:"local_path"`
	Annotation string `json:"annotation"`
	HasCover   bool   `json:"has_cover"`
	CoverURL   string `json:"cover_url"`
	Book       struct {
		ID      int64  `json:"id"`
		Title   string `json:"title"`
		Authors string `json:"authors"`
		OnShelf bool   `json:"on_shelf"`
	} `json:"book"`
}

func TestHTTPEndToEnd(t *testing.T) {
	base, err := os.MkdirTemp("", "booktorr-e2e-*")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupDir(base)

	seedRoot := filepath.Join(base, "seed")
	libDir := filepath.Join(seedRoot, "lib")
	extraDir := filepath.Join(seedRoot, "extra")
	for _, dir := range []string{libDir, extraDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	fb2One := fb2Book("Тестовая книга", "Аннотация для полки.", true)
	fb2Two := fb2Book("Вторая книга", "", false)
	writeZip(t, filepath.Join(libDir, "archive_1.zip"), map[string]string{
		"0.fb2": fb2One,
		"1.fb2": fb2Two,
	})
	inpxOne := inpxData(t, "archive_1", map[string]string{"0": "Тестовая книга", "1": "Другая книга"})
	if err := os.WriteFile(filepath.Join(libDir, "library.inpx"), inpxOne, 0o644); err != nil {
		t.Fatal(err)
	}
	torrentOne, hashOne := buildTorrent(t, libDir)

	writeZip(t, filepath.Join(extraDir, "archive_2.zip"), map[string]string{"0.fb2": fb2Two})
	inpxTwo := inpxData(t, "archive_2", map[string]string{"0": "Вторая книга"})
	torrentTwo, hashTwo := buildTorrent(t, extraDir)

	seedCfg := at.TestingConfig(t)
	seedCfg.DataDir = seedRoot
	seedCfg.Seed = true
	seedCfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	seeder, err := at.NewClient(seedCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.Close()

	for _, tb := range [][]byte{torrentOne, torrentTwo} {
		mi, err := metainfo.Load(bytes.NewReader(tb))
		if err != nil {
			t.Fatal(err)
		}
		st, _, err := seeder.AddTorrentSpec(at.TorrentSpecFromMetaInfo(mi))
		if err != nil {
			t.Fatal(err)
		}
		<-st.GotInfo()
		st.DownloadAll()
		waitFor(t, 30*time.Second, "seeder verification", func() bool { return st.Complete().Bool() })
	}

	database, err := db.Open(filepath.Join(base, "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	broker := events.New()
	clientCfg := at.TestingConfig(t)
	clientCfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	mgr, err := torrent.New(torrent.Config{
		DataDir:         filepath.Join(base, "data"),
		CacheDir:        filepath.Join(base, "cache"),
		Broker:          broker,
		ClientConfig:    clientCfg,
		FailoverTimeout: 120 * time.Second,
	}, database)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	shelfSvc, err := extractor.NewService(database, mgr, filepath.Join(base, "my_books"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.NewServer(database, mgr, shelfSvc, broker, web.FS(), filepath.Join(base, "data")).Handler())
	defer srv.Close()

	webSrv := httptest.NewServer(http.FileServer(http.Dir(seedRoot)))
	defer webSrv.Close()

	if got := postTorrent(t, srv.URL, torrentOne); got != hashOne {
		t.Fatalf("hash mismatch: %s != %s", got, hashOne)
	}
	waitFor(t, 30*time.Second, "torrent metadata", func() bool {
		info, ok := mgr.Get(hashOne)
		return ok && info.Length > 0
	})
	if n := mgr.AddPeerClient(hashOne, seeder); n == 0 {
		t.Fatal("failed to connect seeder for first torrent")
	}
	if err := mgr.AddWebSeed(hashOne, webSrv.URL+"/"); err != nil {
		t.Fatalf("add webseed for first torrent: %v", err)
	}
	waitFor(t, 60*time.Second, "first torrent INDEXED", func() bool {
		info, ok := mgr.Get(hashOne)
		if ok && info.Status == db.StatusError {
			t.Fatalf("indexing failed: %s", info.IndexMessage)
		}
		return ok && info.Status == db.StatusIndexed
	})

	if got := postTorrent(t, srv.URL, torrentTwo); got != hashTwo {
		t.Fatalf("hash mismatch: %s != %s", got, hashTwo)
	}
	waitFor(t, 30*time.Second, "second torrent metadata", func() bool {
		info, ok := mgr.Get(hashTwo)
		return ok && info.Length > 0
	})
	if n := mgr.AddPeerClient(hashTwo, seeder); n == 0 {
		t.Fatal("failed to connect seeder for second torrent")
	}
	if err := mgr.AddWebSeed(hashTwo, webSrv.URL+"/"); err != nil {
		t.Fatalf("add webseed for second torrent: %v", err)
	}
	waitFor(t, 60*time.Second, "second torrent NEEDS_EXTERNAL_INPX", func() bool {
		info, ok := mgr.Get(hashTwo)
		return ok && info.Status == db.StatusNeedsExternalINPX
	})

	resp, err := http.Post(srv.URL+"/api/torrents/"+hashTwo+"/inpx", "application/octet-stream", bytes.NewReader(inpxTwo))
	if err != nil {
		t.Fatal(err)
	}
	var attachOut struct {
		Books int `json:"books"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&attachOut); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || attachOut.Books != 1 {
		t.Fatalf("attach inpx: %s, books=%d", resp.Status, attachOut.Books)
	}

	torrentOneRow, err := database.GetTorrentByHash(hashOne)
	if err != nil {
		t.Fatal(err)
	}
	torrentTwoRow, err := database.GetTorrentByHash(hashTwo)
	if err != nil {
		t.Fatal(err)
	}
	common := db.BookInsert{
		Title: "Общая книга", Authors: "Иванов Иван Иванович", Ext: "fb2", FileSize: 2048,
	}
	if err := database.BatchInsertBooks(torrentOneRow.ID, []db.BookInsert{common}); err != nil {
		t.Fatal(err)
	}
	if err := database.BatchInsertBooks(torrentTwoRow.ID, []db.BookInsert{common}); err != nil {
		t.Fatal(err)
	}

	// Malformed info hashes must not be used as file names.
	resp, err = http.Post(srv.URL+"/api/torrents/not-a-hash/inpx", "application/octet-stream", bytes.NewReader(inpxTwo))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid hash attach: %s", resp.Status)
	}

	// Web UI is embedded and served from the root.
	resp, err = http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(page), "BookTorr") {
		t.Fatalf("GET /: %s, body=%q", resp.Status, page)
	}

	// SSE sends an initial torrent snapshot.
	sseCtx, sseCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer sseCancel()
	req, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, srv.URL+"/api/events", nil)
	sseResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(sseResp.Body)
	var eventName string
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "event: ") {
			eventName = strings.TrimPrefix(line, "event: ")
		}
		if strings.HasPrefix(line, "data: ") {
			break
		}
	}
	sseResp.Body.Close()
	if eventName != "torrents" {
		t.Fatalf("SSE first event = %q, want torrents", eventName)
	}

	// Search returns books from the embedded INPX.
	var search searchResponse
	getJSON(t, srv.URL+"/api/books/search?"+url.Values{"q": {"Тестовая"}}.Encode(), &search)
	if search.Total != 1 || len(search.Books) != 1 {
		t.Fatalf("search: total=%d books=%d", search.Total, len(search.Books))
	}
	bookID := search.Books[0].ID

	var shelf shelfItemResponse
	resp, err = http.Post(srv.URL+fmt.Sprintf("/api/books/%d/fetch", bookID), "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("fetch book: %s: %s", resp.Status, raw)
	}
	if err := json.NewDecoder(resp.Body).Decode(&shelf); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if shelf.Annotation != "Аннотация для полки." {
		t.Errorf("annotation = %q", shelf.Annotation)
	}
	if !shelf.HasCover || shelf.CoverURL == "" {
		t.Errorf("cover missing: %+v", shelf)
	}
	if st, err := os.Stat(shelf.LocalPath); err != nil || st.Size() == 0 {
		t.Fatalf("local book missing: %v", err)
	}

	// Cover endpoint returns the embedded PNG.
	resp, err = http.Get(srv.URL + shelf.CoverURL)
	if err != nil {
		t.Fatal(err)
	}
	cover, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(http.DetectContentType(cover), "image/png") {
		t.Fatalf("cover: %s type=%s", resp.Status, http.DetectContentType(cover))
	}

	// Download endpoint streams the exact FB2 file.
	resp, err = http.Get(srv.URL + fmt.Sprintf("/api/books/%d/download", bookID))
	if err != nil {
		t.Fatal(err)
	}
	downloaded, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("download: %s", resp.Status)
	}
	if !bytes.Equal(downloaded, []byte(fb2One)) {
		t.Errorf("downloaded content differs: %d bytes", len(downloaded))
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/x-fictionbook+xml" {
		t.Errorf("download content-type = %q", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Errorf("content-disposition = %q", cd)
	}

	// FB2 is converted to a valid EPUB on the fly.
	resp, err = http.Get(srv.URL + fmt.Sprintf("/api/books/%d/download?format=epub", bookID))
	if err != nil {
		t.Fatal(err)
	}
	epub, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("epub download: %s", resp.Status)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/epub+zip" {
		t.Errorf("epub content-type = %q", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, ".epub") {
		t.Errorf("epub content-disposition = %q", cd)
	}
	zr, err := zip.NewReader(bytes.NewReader(epub), int64(len(epub)))
	if err != nil {
		t.Fatalf("epub zip: %v", err)
	}
	if len(zr.File) == 0 {
		t.Fatal("epub is empty")
	}
	if zr.File[0].Name != "mimetype" || zr.File[0].Method != zip.Store {
		t.Fatalf("epub mimetype entry: %+v", zr.File[0])
	}
	entries := map[string]*zip.File{}
	for _, f := range zr.File {
		entries[f.Name] = f
	}
	if entries["OEBPS/content.opf"] == nil || entries["OEBPS/toc.ncx"] == nil ||
		entries["OEBPS/cover.png"] == nil || entries["OEBPS/chap1.xhtml"] == nil {
		t.Fatalf("epub entries: %v", entries)
	}

	// Shelf lists the fetched book and marks it on shelf.
	var shelfList struct {
		Items []shelfItemResponse `json:"items"`
	}
	getJSON(t, srv.URL+"/api/shelf", &shelfList)
	if len(shelfList.Items) != 1 || !shelfList.Items[0].Book.OnShelf {
		t.Fatalf("shelf: %+v", shelfList)
	}

	// Search for the book from the externally attached INPX.
	var searchTwo searchResponse
	getJSON(t, srv.URL+"/api/books/search?"+url.Values{"q": {"Вторая"}}.Encode(), &searchTwo)
	if searchTwo.Total != 1 {
		t.Fatalf("second search total = %d", searchTwo.Total)
	}

	// One card groups both physical sources of the same work.
	var grouped searchResponse
	getJSON(t, srv.URL+"/api/books/search?"+url.Values{"q": {"Общая"}}.Encode(), &grouped)
	if grouped.Total != 1 || len(grouped.Books) != 1 {
		t.Fatalf("grouped search: total=%d books=%d", grouped.Total, len(grouped.Books))
	}
	if len(grouped.Books[0].Sources) != 2 {
		t.Fatalf("grouped sources = %d, want 2", len(grouped.Books[0].Sources))
	}
	for _, src := range grouped.Books[0].Sources {
		if src.TorrentName == "" || src.Ext != "fb2" {
			t.Errorf("bad source: %+v", src)
		}
	}

	// Catalog navigation facets are derived from the indexed books.
	var catalog struct {
		Items []db.CatalogFacet `json:"items"`
	}
	getJSON(t, srv.URL+"/api/catalog/authors", &catalog)
	if len(catalog.Items) == 0 {
		t.Fatal("catalog authors are empty")
	}
	getJSON(t, srv.URL+"/api/catalog/series", &catalog)
	if len(catalog.Items) == 0 {
		t.Fatal("catalog series are empty")
	}
	getJSON(t, srv.URL+"/api/catalog/genres", &catalog)
	if len(catalog.Items) == 0 || catalog.Items[0].Name != "sf" {
		t.Fatalf("catalog genres: %+v", catalog.Items)
	}

	// Torrent priority can be changed from the UI.
	req, err = http.NewRequest(http.MethodPut, srv.URL+"/api/torrents/"+hashTwo+"/priority",
		strings.NewReader(`{"priority":10}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set priority: %s", resp.Status)
	}
	if info, ok := mgr.Get(hashTwo); !ok || info.Priority != 10 {
		t.Fatalf("torrent priority = %+v", info)
	}

	// MCP is available over the HTTP JSON-RPC endpoint.
	resp, err = http.Post(srv.URL+"/api/mcp", "application/json",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	if err != nil {
		t.Fatal(err)
	}
	mcpResp, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Contains(mcpResp, []byte(`"result"`)) {
		t.Fatalf("mcp ping: %s %s", resp.Status, mcpResp)
	}

	// Vacuum compacts the database without breaking the catalog.
	resp, err = http.Post(srv.URL+"/api/maintenance/vacuum", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	var vacuumOut struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&vacuumOut); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !vacuumOut.OK {
		t.Fatalf("vacuum: %s %+v", resp.Status, vacuumOut)
	}

	// User metadata, favorites, presets, favorite authors and JSON backup.
	req, _ = http.NewRequest(http.MethodPut,
		srv.URL+fmt.Sprintf("/api/books/%d/meta", bookID),
		strings.NewReader(`{"is_favorite":true,"user_rating":5,"reading_progress":42,"review":"отлично","custom_tags":"тест"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update meta: %s", resp.Status)
	}
	var favorites searchResponse
	getJSON(t, srv.URL+"/api/favorites", &favorites)
	if favorites.Total != 1 || !favorites.Books[0].OnShelf {
		t.Fatalf("favorites: %+v", favorites)
	}

	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/search-presets",
		strings.NewReader(`{"name":"Избранное","query":"Тестовая","filters":{"favorite":true}}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("save preset: %s", resp.Status)
	}

	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/authors",
		strings.NewReader(`{"author_name":"Иванов"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("add author: %s", resp.Status)
	}
	var releases searchResponse
	getJSON(t, srv.URL+"/api/authors/new-releases", &releases)
	if len(releases.Books) == 0 {
		t.Fatal("new releases are empty")
	}

	resp, err = http.Get(srv.URL + "/api/user/export")
	if err != nil {
		t.Fatal(err)
	}
	exported, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("export: %s", resp.Status)
	}
	var backup db.UserDataExport
	if err := json.Unmarshal(exported, &backup); err != nil {
		t.Fatal(err)
	}
	if len(backup.Books) != 1 || backup.Books[0].UserRating != 5 ||
		len(backup.Presets) != 1 || len(backup.FavoriteAuthors) != 1 {
		t.Fatalf("export content: %+v", backup)
	}

	req, _ = http.NewRequest(http.MethodPut,
		srv.URL+fmt.Sprintf("/api/books/%d/meta", bookID),
		strings.NewReader(`{"user_rating":1}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("downgrade meta: %s", resp.Status)
	}

	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/api/user/import", bytes.NewReader(exported))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("import: %s", resp.Status)
	}
	var restored struct {
		Book struct {
			UserRating int `json:"user_rating"`
		} `json:"book"`
	}
	getJSON(t, srv.URL+fmt.Sprintf("/api/books/%d", bookID), &restored)
	if restored.Book.UserRating != 5 {
		t.Fatalf("rating after import = %d", restored.Book.UserRating)
	}

	// Deleting the source torrent keeps the shelf book and its file.
	req, _ = http.NewRequest(http.MethodDelete, srv.URL+"/api/torrents/"+hashOne+"?keep_shelf=1", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete torrent: %s", resp.Status)
	}
	getJSON(t, srv.URL+"/api/shelf", &shelfList)
	if len(shelfList.Items) != 1 {
		t.Fatalf("shelf after torrent delete: %d items", len(shelfList.Items))
	}
	if _, err := os.Stat(shelf.LocalPath); err != nil {
		t.Fatalf("shelf file removed with torrent: %v", err)
	}
	var torrentsOut struct {
		Torrents []struct {
			InfoHash string `json:"info_hash"`
		} `json:"torrents"`
	}
	getJSON(t, srv.URL+"/api/torrents", &torrentsOut)
	for _, tr := range torrentsOut.Torrents {
		if tr.InfoHash == hashOne || strings.HasPrefix(tr.InfoHash, "shelf:") {
			t.Fatalf("unexpected torrent in list: %s", tr.InfoHash)
		}
	}

	// Removing the shelf entry cleans up the detached catalog row and file.
	req, _ = http.NewRequest(http.MethodDelete, srv.URL+fmt.Sprintf("/api/shelf/%d?delete_file=1", shelf.ID), nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete shelf: %s", resp.Status)
	}
	getJSON(t, srv.URL+"/api/shelf", &shelfList)
	if len(shelfList.Items) != 0 {
		t.Fatalf("shelf not empty: %d", len(shelfList.Items))
	}
	if _, err := os.Stat(shelf.LocalPath); !os.IsNotExist(err) {
		t.Fatalf("shelf file still exists: %v", err)
	}
	getJSON(t, srv.URL+"/api/books/search?"+url.Values{"q": {"Тестовая"}}.Encode(), &search)
	if search.Total != 0 {
		t.Fatalf("detached book still searchable: %d", search.Total)
	}
}

func TestAudiobookStreamingAndPlaylist(t *testing.T) {
	base, err := os.MkdirTemp("", "booktorr-audio-*")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupDir(base)

	seedRoot := filepath.Join(base, "seed")
	audioRoot := filepath.Join(seedRoot, "audio")
	bookDir := filepath.Join(audioRoot, "Стругацкие - Пикник на обочине")
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		t.Fatal(err)
	}
	trackOne := bytes.Repeat([]byte("A"), 1024)
	trackTwo := bytes.Repeat([]byte("B"), 1024)
	if err := os.WriteFile(filepath.Join(bookDir, "02_Глава.mp3"), trackTwo, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bookDir, "01_Глава.mp3"), trackOne, 0o644); err != nil {
		t.Fatal(err)
	}
	torrentData, hash := buildTorrent(t, audioRoot)
	seeder := startSeeder(t, seedRoot, [][]byte{torrentData})
	defer seeder.Close()

	database, err := db.Open(filepath.Join(base, "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	broker := events.New()
	clientCfg := at.TestingConfig(t)
	clientCfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	mgr, err := torrent.New(torrent.Config{
		DataDir:      filepath.Join(base, "data"),
		CacheDir:     filepath.Join(base, "cache"),
		Broker:       broker,
		ClientConfig: clientCfg,
	}, database)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	shelfSvc, err := extractor.NewService(database, mgr, filepath.Join(base, "my_books"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.NewServer(database, mgr, shelfSvc, broker, web.FS(), filepath.Join(base, "data")).Handler())
	defer srv.Close()

	if got := postTorrent(t, srv.URL, torrentData); got != hash {
		t.Fatalf("hash mismatch: %s != %s", got, hash)
	}
	waitFor(t, 30*time.Second, "audio metadata", func() bool {
		info, ok := mgr.Get(hash)
		return ok && info.Length > 0
	})
	if n := mgr.AddPeerClient(hash, seeder); n == 0 {
		t.Fatal("failed to connect seeder")
	}
	waitFor(t, 60*time.Second, "audio torrent INDEXED", func() bool {
		info, ok := mgr.Get(hash)
		if ok && info.Status == db.StatusError {
			t.Fatalf("indexing failed: %s", info.IndexMessage)
		}
		return ok && info.Status == db.StatusIndexed
	})

	books, total, err := database.SearchBooksAdvanced(db.SearchParams{Ext: "audio", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(books) != 1 {
		t.Fatalf("audio books = %d, total = %d", len(books), total)
	}
	book := books[0]
	if book.Ext != "audio" || book.FileSize != int64(len(trackOne)+len(trackTwo)) {
		t.Fatalf("book ext=%q size=%d", book.Ext, book.FileSize)
	}
	tracks, err := database.GetBookAudioTracks(book.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 2 {
		t.Fatalf("tracks = %d", len(tracks))
	}
	if filepath.Base(tracks[0].FileName) != "01_Глава.mp3" || filepath.Base(tracks[1].FileName) != "02_Глава.mp3" {
		t.Fatalf("track order = %q, %q", tracks[0].FileName, tracks[1].FileName)
	}
	if tracks[0].Ext != "mp3" || tracks[0].Size != int64(len(trackOne)) {
		t.Fatalf("first track = %+v", tracks[0])
	}

	var meta struct {
		Book struct {
			Ext    string `json:"ext"`
			Tracks []struct {
				Index int    `json:"index"`
				Title string `json:"title"`
				Ext   string `json:"ext"`
				Size  int64  `json:"size"`
			} `json:"tracks"`
		} `json:"book"`
	}
	getJSON(t, fmt.Sprintf("%s/api/books/%d", srv.URL, book.ID), &meta)
	if meta.Book.Ext != "audio" || len(meta.Book.Tracks) != 2 || meta.Book.Tracks[0].Index != 0 || meta.Book.Tracks[1].Index != 1 {
		t.Fatalf("metadata tracks = %+v", meta.Book)
	}

	resp, err := http.Get(fmt.Sprintf("%s/api/books/%d/playlist.m3u8", srv.URL, book.ID))
	if err != nil {
		t.Fatal(err)
	}
	playlist, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("playlist: %s: %s", resp.Status, playlist)
	}
	body := string(playlist)
	firstURL := fmt.Sprintf("/api/books/%d/audio/0/stream.mp3", book.ID)
	secondURL := fmt.Sprintf("/api/books/%d/audio/1/stream.mp3", book.ID)
	if !strings.HasPrefix(body, "#EXTM3U") || !strings.Contains(body, firstURL) || !strings.Contains(body, secondURL) {
		t.Fatalf("playlist body = %q", body)
	}
	if strings.Index(body, firstURL) > strings.Index(body, secondURL) {
		t.Fatalf("playlist track order = %q", body)
	}

	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s%s", srv.URL, firstURL), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=10-59")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	chunk, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("range status = %s", resp.Status)
	}
	if got := resp.Header.Get("Content-Range"); got != "bytes 10-59/1024" {
		t.Fatalf("Content-Range = %q", got)
	}
	if len(chunk) != 50 || !bytes.Equal(chunk, trackOne[10:60]) {
		t.Fatalf("range body len=%d", len(chunk))
	}
	if ct := resp.Header.Get("Content-Type"); ct != "audio/mpeg" {
		t.Fatalf("Content-Type = %q", ct)
	}

	resp, err = http.Get(fmt.Sprintf("%s/api/books/%d/download?format=epub", srv.URL, book.ID))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("epub conversion status = %s", resp.Status)
	}
}

func facetNames(items []catalogFacetResponse) map[string]int {
	out := make(map[string]int, len(items))
	for _, item := range items {
		out[item.Name] = item.Count
	}
	return out
}

func requireFacet(t *testing.T, items []catalogFacetResponse, name string, want bool) {
	t.Helper()
	_, ok := facetNames(items)[name]
	if ok != want {
		t.Fatalf("facet %q present=%v, want %v (items=%+v)", name, ok, want, items)
	}
}

func mcpItems(t *testing.T, result map[string]any) []catalogFacetResponse {
	t.Helper()
	raw, err := json.Marshal(result["items"])
	if err != nil {
		t.Fatal(err)
	}
	var items []catalogFacetResponse
	if err := json.Unmarshal(raw, &items); err != nil {
		t.Fatal(err)
	}
	return items
}

func callMCPTool(t *testing.T, srv *api.Server, name string, args map[string]any) map[string]any {
	t.Helper()
	argBytes, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": json.RawMessage(argBytes),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rawResp := srv.MCP.Handle(context.Background(), raw)
	var rpc struct {
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rawResp, &rpc); err != nil {
		t.Fatalf("mcp %s: decode response: %v (%s)", name, err, rawResp)
	}
	if rpc.Error != nil {
		t.Fatalf("mcp %s: rpc error: %s", name, rpc.Error.Message)
	}
	if rpc.Result.IsError || len(rpc.Result.Content) == 0 {
		t.Fatalf("mcp %s: tool error: %+v", name, rpc.Result.Content)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(rpc.Result.Content[0].Text), &out); err != nil {
		t.Fatalf("mcp %s: decode tool result: %v (%s)", name, err, rpc.Result.Content[0].Text)
	}
	return out
}

func TestReactiveCatalogAndScopedSearch(t *testing.T) {
	base, err := os.MkdirTemp("", "booktorr-reactive-*")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupDir(base)

	database, err := db.Open(filepath.Join(base, "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	const hashA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const hashB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	torrentA, err := database.InsertTorrent(hashA, "magnet:a", 0)
	if err != nil {
		t.Fatal(err)
	}
	torrentB, err := database.InsertTorrent(hashB, "magnet:b", 0)
	if err != nil {
		t.Fatal(err)
	}

	insert := func(torrentID int64, books []db.BookInsert) {
		t.Helper()
		if err := database.BatchInsertBooks(torrentID, books); err != nil {
			t.Fatal(err)
		}
	}
	insert(torrentA, []db.BookInsert{
		{
			DedupHash: "alpha", ArchiveName: "a.zip", FileName: "alpha.fb2", Ext: "fb2",
			Title: "Альфа", Authors: "Иванов Иван", Series: "Серия А", SeriesNo: 1,
			Genre: "sf_history", Lang: "ru", Year: 2001, FileSize: 100,
		},
		{
			DedupHash: "beta", ArchiveName: "a.zip", FileName: "beta.fb2", Ext: "fb2",
			Title: "Бета", Authors: "Петров Петр", Series: "Серия А", SeriesNo: 2,
			Genre: "det_classic", Lang: "ru", Year: 2010, FileSize: 200,
		},
		{
			DedupHash: "audio-a", ArchiveName: "a.zip", FileName: "audio.mp3", Ext: "mp3",
			Title: "Аудио", Authors: "Иванов Иван", Genre: "sf", Lang: "ru",
			Year: 2020, FileSize: 300,
		},
	})
	insert(torrentB, []db.BookInsert{
		{
			DedupHash: "gamma", ArchiveName: "b.zip", FileName: "gamma.fb2", Ext: "fb2",
			Title: "Гамма", Authors: "Сидоров", Series: "Серия Б", SeriesNo: 1,
			Genre: "prose_classic", Lang: "en", Year: 1999, FileSize: 400,
		},
		{
			DedupHash: "delta", ArchiveName: "b.zip", FileName: "delta.pdf", Ext: "pdf",
			Title: "Дельта", Authors: "Сидоров", Series: "Серия Б", SeriesNo: 2,
			Genre: "comp_programming", Lang: "en", Year: 2022, FileSize: 500,
		},
	})

	apiSrv := api.NewServer(database, nil, nil, events.New(), web.FS(), filepath.Join(base, "data"))
	srv := httptest.NewServer(apiSrv.Handler())
	defer srv.Close()

	var cat struct {
		Genres  []catalogFacetResponse `json:"genres"`
		Authors []catalogFacetResponse `json:"authors"`
		Series  []catalogFacetResponse `json:"series"`
		Langs   []catalogFacetResponse `json:"langs"`
		Exts    []catalogFacetResponse `json:"exts"`
	}
	getJSON(t, srv.URL+"/api/catalog?"+url.Values{"torrent": {hashA}}.Encode(), &cat)
	requireFacet(t, cat.Genres, "sf_history", true)
	requireFacet(t, cat.Genres, "det_classic", true)
	requireFacet(t, cat.Genres, "sf", true)
	requireFacet(t, cat.Genres, "prose_classic", false)
	requireFacet(t, cat.Genres, "comp_programming", false)
	requireFacet(t, cat.Authors, "Иванов Иван", true)
	requireFacet(t, cat.Authors, "Петров Петр", true)
	requireFacet(t, cat.Authors, "Сидоров", false)
	requireFacet(t, cat.Series, "Серия А", true)
	requireFacet(t, cat.Series, "Серия Б", false)
	requireFacet(t, cat.Langs, "ru", true)
	requireFacet(t, cat.Langs, "en", false)
	requireFacet(t, cat.Exts, "fb2", true)
	requireFacet(t, cat.Exts, "mp3", true)
	requireFacet(t, cat.Exts, "pdf", false)
	if got := facetNames(cat.Authors)["Иванов Иван"]; got != 2 {
		t.Fatalf("author count = %d, want 2", got)
	}

	getJSON(t, srv.URL+"/api/catalog?"+url.Values{
		"torrent": {hashA}, "tab": {"authors"}, "prefix": {"П"},
	}.Encode(), &cat)
	requireFacet(t, cat.Authors, "Петров Петр", true)
	requireFacet(t, cat.Authors, "Иванов Иван", false)
	requireFacet(t, cat.Series, "Серия А", false)

	getJSON(t, srv.URL+"/api/catalog?"+url.Values{
		"torrent": {hashA}, "tab": {"authors"}, "q": {"ива"},
	}.Encode(), &cat)
	requireFacet(t, cat.Authors, "Иванов Иван", true)
	requireFacet(t, cat.Authors, "Петров Петр", false)

	getJSON(t, srv.URL+"/api/catalog?"+url.Values{"torrent": {hashB}}.Encode(), &cat)
	requireFacet(t, cat.Genres, "prose_classic", true)
	requireFacet(t, cat.Genres, "sf_history", false)
	requireFacet(t, cat.Langs, "en", true)
	requireFacet(t, cat.Langs, "ru", false)

	var scoped searchResponse
	getJSON(t, srv.URL+"/api/books?"+url.Values{
		"torrent": {hashA}, "lang": {"ru"}, "series": {"Серия А"},
		"sort": {"series_asc"}, "page_size": {"10"},
	}.Encode(), &scoped)
	if scoped.Total != 2 || len(scoped.Books) != 2 {
		t.Fatalf("scoped search: total=%d books=%d", scoped.Total, len(scoped.Books))
	}
	if scoped.Books[0].Title != "Альфа" || scoped.Books[1].Title != "Бета" {
		t.Fatalf("series order = %q, %q", scoped.Books[0].Title, scoped.Books[1].Title)
	}

	var none searchResponse
	getJSON(t, srv.URL+"/api/books?"+url.Values{"torrent": {hashA}, "lang": {"en"}}.Encode(), &none)
	if none.Total != 0 {
		t.Fatalf("language scope leaked %d books", none.Total)
	}

	var audioOnly searchResponse
	getJSON(t, srv.URL+"/api/books?"+url.Values{
		"torrent": {hashA}, "type": {"audio"}, "page_size": {"10"},
	}.Encode(), &audioOnly)
	if audioOnly.Total != 1 || len(audioOnly.Books) != 1 || audioOnly.Books[0].Ext != "audio" {
		t.Fatalf("audio scope: total=%d ext=%q", audioOnly.Total, audioOnly.Books[0].Ext)
	}

	var textOnly searchResponse
	getJSON(t, srv.URL+"/api/books?"+url.Values{
		"torrent": {hashA}, "type": {"text"}, "page_size": {"10"},
	}.Encode(), &textOnly)
	if textOnly.Total != 2 || len(textOnly.Books) != 2 {
		t.Fatalf("text scope: total=%d books=%d", textOnly.Total, len(textOnly.Books))
	}

	var byYear searchResponse
	getJSON(t, srv.URL+"/api/books?"+url.Values{
		"torrent": {hashA}, "sort": {"year_desc"}, "page_size": {"10"},
	}.Encode(), &byYear)
	if len(byYear.Books) != 3 || byYear.Books[0].Title != "Аудио" || byYear.Books[2].Title != "Альфа" {
		t.Fatalf("year order = %+v", byYear.Books)
	}

	insert(torrentA, []db.BookInsert{{
		DedupHash: "epsilon", ArchiveName: "a.zip", FileName: "epsilon.fb2", Ext: "fb2",
		Title: "Эпсилон", Authors: "Иванов Иван", Series: "Серия В", SeriesNo: 1,
		Genre: "sci_tech", Lang: "ru", Year: 2024, FileSize: 600,
	}})
	getJSON(t, srv.URL+"/api/catalog?"+url.Values{"torrent": {hashA}}.Encode(), &cat)
	requireFacet(t, cat.Genres, "sci_tech", true)
	requireFacet(t, cat.Series, "Серия В", true)

	genres := mcpItems(t, callMCPTool(t, apiSrv, "browse_catalog", map[string]any{
		"torrent_hash": hashA, "section": "genres",
	}))
	requireFacet(t, genres, "sci_tech", true)
	requireFacet(t, genres, "prose_classic", false)

	authors := mcpItems(t, callMCPTool(t, apiSrv, "browse_catalog", map[string]any{
		"torrent_hash": hashA, "section": "authors",
	}))
	requireFacet(t, authors, "Иванов Иван", true)
	requireFacet(t, authors, "Сидоров", false)

	found := callMCPTool(t, apiSrv, "search_books", map[string]any{
		"torrent_hash": hashA, "genre": "sf_history",
	})
	if total, _ := found["total"].(float64); int(total) != 1 {
		t.Fatalf("mcp genre search total = %v", found["total"])
	}
	found = callMCPTool(t, apiSrv, "search_books", map[string]any{
		"torrent_hash": hashA, "content_type": "audio",
	})
	if total, _ := found["total"].(float64); int(total) != 1 {
		t.Fatalf("mcp audio search total = %v", found["total"])
	}
	found = callMCPTool(t, apiSrv, "search_books", map[string]any{
		"torrent_hash": hashB, "lang": "en", "series": "Серия Б",
	})
	if total, _ := found["total"].(float64); int(total) != 2 {
		t.Fatalf("mcp series search total = %v", found["total"])
	}
}

func downloadResponse(t *testing.T, rawURL string) (int, []byte, string) {
	t.Helper()
	resp, err := http.Get(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body, resp.Header.Get("Content-Type")
}

func TestHybridBookAndCacheEviction(t *testing.T) {
	base, err := os.MkdirTemp("", "booktorr-hybrid-*")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupDir(base)

	seedRoot := filepath.Join(base, "seed")
	libRoot := filepath.Join(seedRoot, "lib")
	bookDir := filepath.Join(libRoot, "Гибрид", "Иванов - Гибридная книга")
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fb2 := fb2Book("Гибридная книга", "Аннотация", false)
	pdf := []byte("%PDF-1.4 bonus map")
	audioOne := bytes.Repeat([]byte("A"), 1024)
	audioTwo := bytes.Repeat([]byte("B"), 2048)
	files := map[string][]byte{
		"book.fb2":  []byte(fb2),
		"bonus.pdf": pdf,
		"01.mp3":    audioOne,
		"02.mp3":    audioTwo,
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(bookDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	torrentData, hash := buildTorrent(t, libRoot)
	seeder := startSeeder(t, seedRoot, [][]byte{torrentData})
	defer seeder.Close()

	database, err := db.Open(filepath.Join(base, "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	broker := events.New()
	clientCfg := at.TestingConfig(t)
	clientCfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	mgr, err := torrent.New(torrent.Config{
		DataDir:      filepath.Join(base, "data"),
		CacheDir:     filepath.Join(base, "cache"),
		Broker:       broker,
		ClientConfig: clientCfg,
	}, database)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	shelfSvc, err := extractor.NewService(database, mgr, filepath.Join(base, "my_books"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.NewServer(database, mgr, shelfSvc, broker, web.FS(), filepath.Join(base, "data")).Handler())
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
				Index int `json:"index"`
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
	if len(book.Files) != 2 || len(book.Tracks) != 2 {
		t.Fatalf("hybrid sources: files=%d tracks=%d", len(book.Files), len(book.Tracks))
	}
	var pdfID, fb2ID int64
	for _, f := range book.Files {
		switch f.Ext {
		case "pdf":
			pdfID = f.SourceID
		case "fb2":
			fb2ID = f.SourceID
		}
	}
	if pdfID == 0 || fb2ID == 0 {
		t.Fatalf("missing text sources: %+v", book.Files)
	}

	status, body, ctype := downloadResponse(t, fmt.Sprintf("%s/api/books/%d/download", srv.URL, book.ID))
	if status != http.StatusOK || !bytes.Equal(body, []byte(fb2)) {
		t.Fatalf("download fb2: status=%d len=%d type=%s body=%s", status, len(body), ctype, body)
	}

	status, body, ctype = downloadResponse(t, fmt.Sprintf("%s/api/books/%d/download?format=epub", srv.URL, book.ID))
	if status != http.StatusOK || len(body) == 0 || !strings.Contains(ctype, "epub") {
		t.Fatalf("download epub: status=%d len=%d type=%s body=%s", status, len(body), ctype, body)
	}

	status, body, _ = downloadResponse(t, fmt.Sprintf("%s/api/books/%d/download?source_id=%d", srv.URL, book.ID, pdfID))
	if status != http.StatusOK || !bytes.Equal(body, pdf) {
		t.Fatalf("download pdf source: status=%d len=%d", status, len(body))
	}
	status, _, _ = downloadResponse(t, fmt.Sprintf("%s/api/books/%d/download?source_id=%d&format=epub", srv.URL, book.ID, pdfID))
	if status != http.StatusBadRequest {
		t.Fatalf("pdf->epub status=%d, want 400", status)
	}

	status, body, _ = downloadResponse(t, fmt.Sprintf("%s/api/books/%d/playlist.m3u8", srv.URL, book.ID))
	if status != http.StatusOK || strings.Count(string(body), "#EXTINF") != 2 {
		t.Fatalf("playlist: status=%d body=%q", status, body)
	}

	resp, err := http.Post(srv.URL+"/api/maintenance/clear-cache", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("clear-cache status=%d", resp.StatusCode)
	}
	if mgr.CacheSizeOnDisk() > 1<<20 {
		t.Fatalf("cache not cleared: %d bytes", mgr.CacheSizeOnDisk())
	}
	// Reconnect the seeder: anacrolix may drop an idle peer connection after
	// the first downloads, and the re-download must not hang without it.
	if n := mgr.AddPeerClient(hash, seeder); n == 0 {
		t.Fatal("failed to reconnect seeder")
	}

	// The direct source path bypasses My Shelf, so this forces a real
	// re-download after the piece completion flags were cleared.
	client := &http.Client{Timeout: 90 * time.Second}
	resp, err = client.Get(fmt.Sprintf("%s/api/books/%d/download?source_id=%d", srv.URL, book.ID, fb2ID))
	if err != nil {
		t.Fatalf("re-download request: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, []byte(fb2)) {
		t.Fatalf("re-download after eviction: status=%d len=%d body=%s", resp.StatusCode, len(body), body)
	}
}

// remoteAddrServer wraps a handler so tests can override the client address
// with an X-Test-Remote-Addr header. This simulates a non-loopback caller
// without opening a real network connection.
func remoteAddrServer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if v := r.Header.Get("X-Test-Remote-Addr"); v != "" {
			r.RemoteAddr = v
		}
		next.ServeHTTP(w, r)
	})
}

func doJSON(t *testing.T, method, rawURL string, body any, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, rawURL, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, data
}

func newAuditServer(t *testing.T) (*httptest.Server, *db.DB, *torrent.Manager, func()) {
	base, err := os.MkdirTemp("", "booktorr-audit-*")
	if err != nil {
		t.Fatal(err)
	}
	cleanup := func() {
		cleanupDir(base)
	}
	database, err := db.Open(filepath.Join(base, "booktorr.db"))
	if err != nil {
		cleanup()
		t.Fatal(err)
	}
	broker := events.New()
	clientCfg := at.TestingConfig(t)
	clientCfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	mgr, err := torrent.New(torrent.Config{
		DataDir:      filepath.Join(base, "data"),
		CacheDir:     filepath.Join(base, "cache"),
		Broker:       broker,
		ClientConfig: clientCfg,
	}, database)
	if err != nil {
		database.Close()
		cleanup()
		t.Fatal(err)
	}
	shelfSvc, err := extractor.NewService(database, mgr, filepath.Join(base, "my_books"))
	if err != nil {
		mgr.Close()
		database.Close()
		cleanup()
		t.Fatal(err)
	}
	srv := httptest.NewServer(remoteAddrServer(api.NewServer(database, mgr, shelfSvc, broker, web.FS(), filepath.Join(base, "data")).Handler()))
	return srv, database, mgr, func() {
		srv.Close()
		mgr.Close()
		database.Close()
		cleanup()
	}
}

func enableAuth(t *testing.T, srv *httptest.Server, user, pass string) string {
	t.Helper()
	resp, body := doJSON(t, "PUT", srv.URL+"/api/settings", map[string]any{
		"auth_enabled": true,
		"auth_user":    user,
		"auth_pass":    pass,
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("enable auth: status=%d body=%s", resp.StatusCode, body)
	}
	var out struct {
		AuthToken string `json:"auth_token"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.AuthToken == "" {
		t.Fatal("auth token not generated")
	}
	return out.AuthToken
}

func TestCORSPreflightAndTokenAuth(t *testing.T) {
	srv, _, _, done := newAuditServer(t)
	defer done()

	token := enableAuth(t, srv, "tester", "s3cr3t")

	// Unauthenticated settings request must be rejected.
	resp, _ := doJSON(t, "GET", srv.URL+"/api/settings", nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated settings: status=%d, want 401", resp.StatusCode)
	}

	// CORS preflight must succeed even without credentials and carry the
	// expected headers.
	resp, body := doJSON(t, "OPTIONS", srv.URL+"/api/settings", nil, map[string]string{
		"Origin":                         "http://example.com",
		"Access-Control-Request-Method":  "PUT",
		"Access-Control-Request-Headers": "Content-Type, Authorization",
	})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("CORS preflight: status=%d body=%s", resp.StatusCode, body)
	}
	for _, want := range []string{"Access-Control-Allow-Origin", "Access-Control-Allow-Methods", "Access-Control-Allow-Headers"} {
		if resp.Header.Get(want) == "" {
			t.Fatalf("missing CORS header %s", want)
		}
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("CORS origin=%q, want *", got)
	}

	// Basic auth must work for settings.
	req, err := http.NewRequest("GET", srv.URL+"/api/settings", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("tester", "s3cr3t")
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("basic auth settings: status=%d body=%s", resp.StatusCode, body)
	}

	// A query token is accepted on media/event paths...
	resp, _ = doJSON(t, "GET", srv.URL+"/api/events?token="+url.QueryEscape(token), nil, nil)
	if resp.StatusCode == http.StatusUnauthorized {
		t.Fatalf("token on /api/events: status=%d, want 200", resp.StatusCode)
	}
	resp, _ = doJSON(t, "GET", srv.URL+"/api/books/1/cover?token="+url.QueryEscape(token), nil, nil)
	if resp.StatusCode == http.StatusUnauthorized {
		t.Fatalf("token on media cover: status=%d, want not 401", resp.StatusCode)
	}
	// ...but never on settings.
	resp, _ = doJSON(t, "GET", srv.URL+"/api/settings?token="+url.QueryEscape(token), nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("token on settings: status=%d, want 401", resp.StatusCode)
	}

	// Wrong token must be rejected everywhere.
	resp, _ = doJSON(t, "GET", srv.URL+"/api/events?token=wrong", nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token on events: status=%d, want 401", resp.StatusCode)
	}
}

func TestSpeedtestEndpoint(t *testing.T) {
	srv, _, _, done := newAuditServer(t)
	defer done()

	resp, body := doJSON(t, "GET", srv.URL+"/api/speedtest?bytes=1048576", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("speedtest: status=%d body=%s", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Content-Length"); got != "1048576" {
		t.Fatalf("speedtest Content-Length=%q, want 1048576", got)
	}
	if len(body) != 1048576 {
		t.Fatalf("speedtest body=%d, want 1048576", len(body))
	}

	resp, body = doJSON(t, "GET", srv.URL+"/api/speedtest", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("speedtest default: status=%d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Length"); got != "8388608" {
		t.Fatalf("speedtest default Content-Length=%q, want 8388608", got)
	}
	if len(body) != 8388608 {
		t.Fatalf("speedtest default body=%d, want 8388608", len(body))
	}

	resp, body = doJSON(t, "GET", srv.URL+"/api/speedtest?bytes=999999999", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("speedtest clamp: status=%d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Length"); got != "33554432" {
		t.Fatalf("speedtest clamp Content-Length=%q, want 33554432", got)
	}
}

func TestNetworkPauseLoopbackAuth(t *testing.T) {
	srv, database, _, done := newAuditServer(t)
	defer done()

	_ = enableAuth(t, srv, "tester", "s3cr3t")
	// Simulate a LAN host: non-loopback requests are gated by host_mode.
	if err := database.SetSetting("host_mode", "true"); err != nil {
		t.Fatal(err)
	}

	// Loopback callers are allowed through auth for this single control
	// endpoint (Android foreground service).
	resp, body := doJSON(t, "POST", srv.URL+"/api/torrents/network-pause", map[string]any{"paused": true}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("loopback network-pause: status=%d body=%s", resp.StatusCode, body)
	}

	// Non-loopback callers still need credentials.
	resp, body = doJSON(t, "POST", srv.URL+"/api/torrents/network-pause", map[string]any{"paused": false}, map[string]string{"X-Test-Remote-Addr": "203.0.113.7:54321"})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("remote network-pause without auth: status=%d, want 401", resp.StatusCode)
	}

	req, err := http.NewRequest("POST", srv.URL+"/api/torrents/network-pause", bytes.NewReader([]byte(`{"paused":false}`)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Remote-Addr", "203.0.113.7:54321")
	req.SetBasicAuth("tester", "s3cr3t")
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("remote network-pause with auth: status=%d body=%s", resp.StatusCode, body)
	}
}

func seedShelfBook(t *testing.T, database *db.DB, title, authors, dedupHash string) int64 {
	t.Helper()
	tid, err := database.InsertTorrent("deadbeefdeadbeefdeadbeefdeadbeef", "seed.torrent", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.BatchInsertBooks(tid, []db.BookInsert{{
		DedupHash:   dedupHash,
		ArchiveName: "seed.zip",
		FileName:    "0.fb2",
		Ext:         "fb2",
		Title:       title,
		Authors:     authors,
		Series:      "",
		Lang:        "ru",
		Year:        2024,
		FileSize:    1024,
		LibID:       "1",
	}}); err != nil {
		t.Fatal(err)
	}
	book, err := database.GetBookByDedupHash(dedupHash)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.AddToShelf(book.ID, filepath.Join("my_books", "seed.fb2"), nil, "аннотация"); err != nil {
		t.Fatal(err)
	}
	if err := database.UpsertUserBookMeta(db.UserBookMeta{
		DedupHash: dedupHash, IsFavorite: true, UserRating: 3,
	}); err != nil {
		t.Fatal(err)
	}
	return book.ID
}

func TestShelfExportImport(t *testing.T) {
	srv, database, _, done := newAuditServer(t)
	defer done()

	seedShelfBook(t, database, "Тест полки", "Автор", "shelfhash1")

	resp, body := doJSON(t, "GET", srv.URL+"/api/shelf/export", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("export shelf: status=%d body=%s", resp.StatusCode, body)
	}
	var backup struct {
		Version int              `json:"version"`
		Items   []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(body, &backup); err != nil {
		t.Fatal(err)
	}
	if backup.Version != 1 || len(backup.Items) != 1 {
		t.Fatalf("export: version=%d items=%d", backup.Version, len(backup.Items))
	}

	// Importing an unknown book must be skipped, not fail.
	resp, body = doJSON(t, "POST", srv.URL+"/api/shelf/import", map[string]any{
		"version": 1,
		"items": []map[string]any{{
			"title":   "Нет такой книги",
			"authors": "Никто",
		}},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("import unknown: status=%d body=%s", resp.StatusCode, body)
	}
	var out struct {
		Imported int `json:"imported"`
		Skipped  int `json:"skipped"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.Imported != 0 || out.Skipped != 1 {
		t.Fatalf("import unknown: imported=%d skipped=%d", out.Imported, out.Skipped)
	}

	// Importing the same work with a changed rating must update it.
	resp, body = doJSON(t, "POST", srv.URL+"/api/shelf/import", map[string]any{
		"version": 1,
		"items": []map[string]any{{
			"dedup_hash":  "shelfhash1",
			"title":       "Тест полки",
			"authors":     "Автор",
			"user_rating": 5,
			"is_favorite": true,
			"custom_tags": "новое",
		}},
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("import known: status=%d body=%s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.Imported != 1 || out.Skipped != 0 {
		t.Fatalf("import known: imported=%d skipped=%d", out.Imported, out.Skipped)
	}

	resp, body = doJSON(t, "GET", srv.URL+"/api/shelf/export", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("re-export shelf: status=%d", resp.StatusCode)
	}
	var second struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(body, &second); err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 1 {
		t.Fatalf("re-export items=%d", len(second.Items))
	}
	if got, ok := second.Items[0]["user_rating"].(float64); !ok || got != 5 {
		t.Fatalf("re-export user_rating=%v", second.Items[0]["user_rating"])
	}
	if got, ok := second.Items[0]["custom_tags"].(string); !ok || got != "новое" {
		t.Fatalf("re-export custom_tags=%v", second.Items[0]["custom_tags"])
	}
}

func TestOpenFolderLoopback(t *testing.T) {
	srv, _, _, done := newAuditServer(t)
	defer done()

	resp, body := doJSON(t, "POST", srv.URL+"/api/shelf/open-folder", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("loopback open-folder: status=%d body=%s", resp.StatusCode, body)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out["ok"] != true || out["opened"] != true {
		t.Fatalf("loopback open-folder: %+v", out)
	}
	if path, ok := out["path"].(string); !ok || !strings.Contains(path, "my_books") {
		t.Fatalf("loopback open-folder path=%v", out["path"])
	}

	resp, body = doJSON(t, "POST", srv.URL+"/api/shelf/open-folder", nil, map[string]string{"X-Test-Remote-Addr": "203.0.113.7:54321"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("remote open-folder: status=%d body=%s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out["ok"] != true || out["opened"] != false {
		t.Fatalf("remote open-folder must return opened=false: %+v", out)
	}
}

package api_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	at "github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"

	"booktorr/internal/api"
	"booktorr/internal/db"
	"booktorr/internal/events"
	"booktorr/internal/extractor"
	"booktorr/internal/torrent"
	"booktorr/web"
)

type replaceResponse struct {
	OldInfoHash string `json:"old_info_hash"`
	InfoHash    string `json:"info_hash"`
	Reindexed   bool   `json:"reindexed"`
	Books       int    `json:"books"`
	Status      string `json:"status"`
}

func postReplace(t *testing.T, baseURL, oldHash string, data []byte) replaceResponse {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "replace.torrent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(baseURL+"/api/torrents/"+oldHash+"/replace", mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST replace: %s: %s", resp.Status, raw)
	}
	var out replaceResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func startSeeder(t *testing.T, dataDir string, torrents [][]byte) *at.Client {
	t.Helper()
	cfg := at.TestingConfig(t)
	cfg.DataDir = dataDir
	cfg.Seed = true
	cfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	seeder, err := at.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range torrents {
		mi, err := metainfo.Load(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		st, _, err := seeder.AddTorrentSpec(at.TorrentSpecFromMetaInfo(mi))
		if err != nil {
			t.Fatal(err)
		}
		<-st.GotInfo()
		waitFor(t, 30*time.Second, "seeder verification", func() bool { return st.Complete().Bool() })
	}
	return seeder
}

func addAndIndex(t *testing.T, baseURL string, mgr *torrent.Manager, seeder *at.Client, data []byte, hash string) {
	t.Helper()
	if got := postTorrent(t, baseURL, data); got != hash {
		t.Fatalf("hash mismatch: %s != %s", got, hash)
	}
	waitFor(t, 30*time.Second, "torrent metadata", func() bool {
		info, ok := mgr.Get(hash)
		return ok && info.Length > 0
	})
	if n := mgr.AddPeerClient(hash, seeder); n == 0 {
		t.Fatal("failed to connect seeder")
	}
	waitFor(t, 60*time.Second, "torrent INDEXED", func() bool {
		info, ok := mgr.Get(hash)
		if ok && info.Status == db.StatusError {
			t.Fatalf("indexing failed: %s", info.IndexMessage)
		}
		return ok && info.Status == db.StatusIndexed
	})
}

func requireBook(t *testing.T, database *db.DB, title string) db.Book {
	t.Helper()
	books, total, err := database.SearchBooksAdvanced(db.SearchParams{Title: title, Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total == 0 || len(books) == 0 {
		t.Fatalf("book %q not found", title)
	}
	return books[0]
}

func waitNoBook(t *testing.T, database *db.DB, title string) {
	t.Helper()
	waitFor(t, 30*time.Second, "book "+title+" cleanup", func() bool {
		_, total, err := database.SearchBooksAdvanced(db.SearchParams{Title: title, Page: 1, PageSize: 10})
		return err == nil && total == 0
	})
}

func waitReplace(t *testing.T, ch <-chan map[string]any, status, oldHash, newHash string) map[string]any {
	t.Helper()
	deadline := time.After(90 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev["status"] == status && ev["old_info_hash"] == oldHash && ev["info_hash"] == newHash {
				return ev
			}
		case <-deadline:
			t.Fatalf("timeout waiting for replace %s %s -> %s", status, oldHash, newHash)
		}
	}
}

func TestReplaceTorrentEndToEnd(t *testing.T) {
	base, err := os.MkdirTemp("", "booktorr-replace-*")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupDir(base)

	oldSeed := filepath.Join(base, "old-seed")
	oldLib := filepath.Join(oldSeed, "lib")
	otherLib := filepath.Join(oldSeed, "otherlib")
	newSeed := filepath.Join(base, "new-seed")
	newLib := filepath.Join(newSeed, "lib")
	badLib := filepath.Join(base, "bad-seed", "lib")
	for _, dir := range []string{oldLib, otherLib, newLib, badLib} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	sharedFB2 := fb2Book("Shared Book", "", false)
	oldOnlyFB2 := fb2Book("Old Shelf", "", false)
	oldRemovedFB2 := fb2Book("Old Removed", "", false)
	newOnlyFB2 := fb2Book("New Only", "", false)
	otherFB2 := fb2Book("Other Book", "", false)

	writeZip(t, filepath.Join(oldLib, "archive.zip"), map[string]string{
		"0.fb2": sharedFB2, "1.fb2": oldOnlyFB2, "2.fb2": oldRemovedFB2,
	})
	if err := os.WriteFile(filepath.Join(oldLib, "library.inpx"), inpxData(t, "archive", map[string]string{
		"0": "Shared Book", "1": "Old Shelf", "2": "Old Removed",
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTorrent, oldHash := buildTorrent(t, oldLib)

	writeZip(t, filepath.Join(otherLib, "archive.zip"), map[string]string{"0.fb2": otherFB2})
	if err := os.WriteFile(filepath.Join(otherLib, "library.inpx"), inpxData(t, "archive", map[string]string{
		"0": "Other Book",
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	otherTorrent, otherHash := buildTorrent(t, otherLib)

	writeZip(t, filepath.Join(newLib, "archive.zip"), map[string]string{
		"0.fb2": sharedFB2, "1.fb2": newOnlyFB2,
	})
	if err := os.WriteFile(filepath.Join(newLib, "library.inpx"), inpxData(t, "archive", map[string]string{
		"0": "Shared Book", "1": "New Only",
	}), 0o644); err != nil {
		t.Fatal(err)
	}
	newTorrent, newHash := buildTorrent(t, newLib)

	writeZip(t, filepath.Join(badLib, "archive.zip"), map[string]string{"0.fb2": sharedFB2})
	badTorrent, badHash := buildTorrent(t, badLib)

	oldSeeder := startSeeder(t, oldSeed, [][]byte{oldTorrent, otherTorrent})
	defer oldSeeder.Close()
	newSeeder := startSeeder(t, newSeed, [][]byte{newTorrent})
	defer newSeeder.Close()

	database, err := db.Open(filepath.Join(base, "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	broker := events.New()
	clientCfg := at.TestingConfig(t)
	clientCfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	cacheDir := filepath.Join(base, "cache")
	mgr, err := torrent.New(torrent.Config{
		DataDir:      filepath.Join(base, "data"),
		CacheDir:     cacheDir,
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

	eventsCh, unsubscribe := broker.Subscribe()
	defer unsubscribe()
	replaceCh := make(chan map[string]any, 8)
	go func() {
		for ev := range eventsCh {
			if ev.Type != "replace" {
				continue
			}
			if data, ok := ev.Data.(map[string]any); ok {
				replaceCh <- data
			}
		}
	}()

	addAndIndex(t, srv.URL, mgr, oldSeeder, oldTorrent, oldHash)
	addAndIndex(t, srv.URL, mgr, oldSeeder, otherTorrent, otherHash)

	oldShelf := requireBook(t, database, "Old Shelf")
	shelfPath := filepath.Join(base, "shelf", "old-shelf.fb2")
	if err := os.MkdirAll(filepath.Dir(shelfPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shelfPath, []byte(oldOnlyFB2), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := database.AddToShelf(oldShelf.ID, shelfPath, nil, ""); err != nil {
		t.Fatal(err)
	}

	resp := postReplace(t, srv.URL, oldHash, newTorrent)
	if resp.InfoHash != newHash || resp.OldInfoHash != oldHash || resp.Status != "accepted" {
		t.Fatalf("unexpected replace response: %+v", resp)
	}
	waitFor(t, 30*time.Second, "replacement metadata", func() bool {
		info, ok := mgr.Get(newHash)
		return ok && info.Length > 0
	})
	if n := mgr.AddPeerClient(newHash, newSeeder); n == 0 {
		t.Fatal("failed to connect replacement seeder")
	}
	waitReplace(t, replaceCh, "done", oldHash, newHash)

	if _, err := database.GetTorrentByHash(oldHash); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("old torrent still in database: %v", err)
	}
	if _, ok := mgr.Get(oldHash); ok {
		t.Fatal("old torrent still loaded")
	}
	if info, ok := mgr.Get(newHash); !ok || info.Status != db.StatusIndexed {
		t.Fatalf("new torrent is not indexed: %+v", info)
	}
	if info, ok := mgr.Get(otherHash); !ok || info.Status != db.StatusIndexed {
		t.Fatalf("other torrent was affected: %+v", info)
	}

	shared := requireBook(t, database, "Shared Book")
	sharedSources, err := database.ListSources(shared.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sharedSources) != 1 || sharedSources[0].TorrentHash != newHash {
		t.Fatalf("shared book sources = %+v", sharedSources)
	}
	newOnly := requireBook(t, database, "New Only")
	newSources, err := database.ListSources(newOnly.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(newSources) != 1 || newSources[0].TorrentHash != newHash {
		t.Fatalf("new book sources = %+v", newSources)
	}
	waitNoBook(t, database, "Old Removed")
	shelved := requireBook(t, database, "Old Shelf")
	if !shelved.OnShelf {
		t.Fatal("shelf flag lost")
	}
	shelvedSources, err := database.ListSources(shelved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(shelvedSources) != 0 {
		t.Fatalf("old shelf book kept old sources: %+v", shelvedSources)
	}
	if _, err := database.GetShelfItemByBookID(shelved.ID); err != nil {
		t.Fatalf("shelf item lost: %v", err)
	}
	otherBook := requireBook(t, database, "Other Book")
	otherSources, err := database.ListSources(otherBook.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(otherSources) != 1 || otherSources[0].TorrentHash != otherHash {
		t.Fatalf("other book sources = %+v", otherSources)
	}

	if _, err := os.Stat(filepath.Join(cacheDir, "lib")); !os.IsNotExist(err) {
		t.Fatalf("old per-name cache still exists: %v", err)
	}
	newCache := filepath.Join(cacheDir, ".replace", newHash, "lib", "library.inpx")
	if _, err := os.Stat(newCache); err != nil {
		t.Fatalf("replacement cache missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "otherlib")); err != nil {
		t.Fatalf("other cache missing: %v", err)
	}

	reindexResp := postReplace(t, srv.URL, newHash, newTorrent)
	if !reindexResp.Reindexed || reindexResp.InfoHash != newHash {
		t.Fatalf("unexpected reindex response: %+v", reindexResp)
	}
	waitReplace(t, replaceCh, "done", newHash, newHash)
	if info, ok := mgr.Get(newHash); !ok || info.Status != db.StatusIndexed {
		t.Fatalf("same-hash reindex failed: %+v", info)
	}

	failResp := postReplace(t, srv.URL, newHash, badTorrent)
	if failResp.InfoHash != badHash {
		t.Fatalf("unexpected failed replace response: %+v", failResp)
	}
	waitReplace(t, replaceCh, "failed", newHash, badHash)
	if _, err := database.GetTorrentByHash(badHash); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("failed replacement was not cleaned up: %v", err)
	}
	if info, ok := mgr.Get(newHash); !ok || info.Status != db.StatusIndexed {
		t.Fatalf("old torrent was changed by failed replacement: %+v", info)
	}
}

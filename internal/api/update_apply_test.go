package api_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	at "github.com/anacrolix/torrent"

	"booktorr/internal/api"
	"booktorr/internal/db"
	"booktorr/internal/events"
	"booktorr/internal/torrent"
	"booktorr/web"
)

type updateApplyEnv struct {
	srv      *httptest.Server
	database *db.DB
	mgr      *torrent.Manager
	broker   *events.Broker
	dataDir  string
	cacheDir string
}

func newUpdateApplyEnv(t *testing.T) *updateApplyEnv {
	return newUpdateApplyEnvWithClient(t, nil)
}

func newUpdateApplyEnvWithClient(t *testing.T, clientCfg *at.ClientConfig) *updateApplyEnv {
	return newUpdateApplyEnvAt(t, t.TempDir(), clientCfg)
}

func newUpdateApplyEnvAt(t *testing.T, base string, clientCfg *at.ClientConfig) *updateApplyEnv {
	t.Helper()
	dataDir := filepath.Join(base, "data")
	cacheDir := filepath.Join(base, "cache")
	for _, dir := range []string{dataDir, cacheDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	database, err := db.Open(filepath.Join(base, "booktorr.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	broker := events.New()
	mgr, err := torrent.New(torrent.Config{
		DataDir:      dataDir,
		CacheDir:     cacheDir,
		Broker:       broker,
		ClientConfig: clientCfg,
	}, database)
	if err != nil {
		database.Close()
		t.Fatalf("torrent.New: %v", err)
	}
	srv := httptest.NewServer(api.NewServer(database, mgr, nil, broker, web.FS(), dataDir).Handler())

	t.Cleanup(srv.Close)
	t.Cleanup(mgr.Close)
	t.Cleanup(func() { database.Close() })

	return &updateApplyEnv{
		srv:      srv,
		database: database,
		mgr:      mgr,
		broker:   broker,
		dataDir:  dataDir,
		cacheDir: cacheDir,
	}
}

// makeLibraryTorrent builds a .torrent for a directory with a single direct
// book file. Such torrents index from metadata alone, so tests do not need a
// seeder or a real download.
func makeLibraryTorrent(t *testing.T, folder, fileName string) ([]byte, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, folder)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	content := make([]byte, 4096)
	for i := range content {
		content[i] = byte(i % 251)
	}
	if err := os.WriteFile(filepath.Join(root, fileName), content, 0o644); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{PieceLength: 64 * 1024}
	if err := info.BuildFromFilePath(root); err != nil {
		t.Fatalf("build info: %v", err)
	}
	infoBytes, err := bencode.Marshal(info)
	if err != nil {
		t.Fatalf("marshal info: %v", err)
	}
	mi := metainfo.MetaInfo{InfoBytes: infoBytes}
	var buf bytes.Buffer
	if err := mi.Write(&buf); err != nil {
		t.Fatalf("write metainfo: %v", err)
	}
	return buf.Bytes(), mi.HashInfoBytes().HexString()
}

func postUpdateApply(t *testing.T, baseURL, oldHash, action string, data []byte, fields map[string]string) (int, []byte) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "update.torrent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if action != "" {
		if err := mw.WriteField("action", action); err != nil {
			t.Fatal(err)
		}
	}
	for key, value := range fields {
		if err := mw.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest("POST", baseURL+"/api/torrents/"+oldHash+"/update-apply", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func attachChild(t *testing.T, env *updateApplyEnv, rootHash string, data []byte, childHash string) {
	t.Helper()
	code, raw := postUpdateApply(t, env.srv.URL, rootHash, "attach", data, nil)
	if code != http.StatusAccepted {
		t.Fatalf("attach %s: expected 202, got %d: %s", childHash, code, raw)
	}
	var attached struct {
		InfoHash string `json:"info_hash"`
	}
	if err := json.Unmarshal(raw, &attached); err != nil {
		t.Fatalf("attach response decode: %v: %s", err, raw)
	}
	if attached.InfoHash != childHash {
		t.Fatalf("attach returned hash %s, want %s", attached.InfoHash, childHash)
	}
	waitFor(t, 60*time.Second, "attached branch "+childHash+" INDEXED", func() bool {
		row, err := env.database.GetTorrentByHash(childHash)
		if err != nil {
			return false
		}
		if row.Status == db.StatusError {
			t.Fatalf("attached branch indexing failed")
		}
		return row.Status == db.StatusIndexed
	})
}

func waitReplaceEvent(t *testing.T, eventsCh <-chan events.Event, oldHash, newHash string) map[string]any {
	t.Helper()
	deadline := time.After(90 * time.Second)
	for {
		select {
		case ev, ok := <-eventsCh:
			if !ok {
				t.Fatalf("replace event channel closed while waiting for %s -> %s", oldHash, newHash)
			}
			if ev.Type != "replace" {
				continue
			}
			data, ok := ev.Data.(map[string]any)
			if !ok {
				continue
			}
			if data["status"] == "failed" && data["old_info_hash"] == oldHash {
				t.Fatalf("replace failed: %v", data)
			}
			if data["status"] == "done" && data["old_info_hash"] == oldHash && data["info_hash"] == newHash {
				return data
			}
		case <-deadline:
			t.Fatalf("timeout waiting for replace done %s -> %s", oldHash, newHash)
		}
	}
}

func insertBookWithSource(t *testing.T, database *db.DB, id, torrentID int64, title, fileName string) {
	t.Helper()
	dedup := db.DedupHash(title, "", "", 0, "")
	// One transaction prevents the background startup orphan cleanup from
	// deleting the book between the two inserts.
	tx, err := database.Begin()
	if err != nil {
		t.Fatalf("begin book insert: %v", err)
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.Exec(
		`INSERT INTO books (id, dedup_hash, title, authors) VALUES (?, ?, ?, '')`,
		id, dedup, title,
	); err != nil {
		t.Fatalf("insert book %q: %v", title, err)
	}
	if _, err := tx.Exec(
		`INSERT INTO book_sources (book_id, torrent_id, file_name, ext, file_size, lib_id, lib_rate) VALUES (?, ?, ?, 'fb2', 100, 'lib', 0)`,
		id, torrentID, fileName,
	); err != nil {
		t.Fatalf("insert source for %q: %v", title, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit book insert %q: %v", title, err)
	}
}

func requireSourceOnly(t *testing.T, database *db.DB, bookID int64, hash string) {
	t.Helper()
	sources, err := database.ListSources(bookID)
	if err != nil {
		t.Fatalf("list sources for book %d: %v", bookID, err)
	}
	if len(sources) != 1 || sources[0].TorrentHash != hash {
		t.Fatalf("book %d sources = %+v, want exactly one source in %s", bookID, sources, hash)
	}
}

func waitBookRowGone(t *testing.T, database *db.DB, bookID int64) {
	t.Helper()
	waitFor(t, 30*time.Second, "orphan book cleanup", func() bool {
		var count int
		if err := database.QueryRow(`SELECT COUNT(*) FROM books WHERE id=?`, bookID).Scan(&count); err != nil {
			return false
		}
		return count == 0
	})
}

func runKeepAbsorbedBranchTest(t *testing.T, fields map[string]string) {
	t.Helper()
	env := newUpdateApplyEnv(t)
	eventsCh, unsubscribe := env.broker.Subscribe()
	defer unsubscribe()

	rootData, rootHash := makeLibraryTorrent(t, "oldroot", "root.fb2")
	childData, childHash := makeLibraryTorrent(t, "childlib", "child.fb2")
	newData, newHash := makeLibraryTorrent(t, "newroot", "new.fb2")

	if got := postTorrent(t, env.srv.URL, rootData); got != rootHash {
		t.Fatalf("add old root: hash %s, want %s", got, rootHash)
	}
	waitFor(t, 60*time.Second, "old root INDEXED", func() bool {
		info, ok := env.mgr.Get(rootHash)
		return ok && info.Status == db.StatusIndexed
	})
	attachChild(t, env, rootHash, childData, childHash)

	childRow, err := env.database.GetTorrentByHash(childHash)
	if err != nil {
		t.Fatalf("child row: %v", err)
	}
	insertBookWithSource(t, env.database, 100, childRow.ID, "Child Book", "child.fb2")
	childTorrentPath := filepath.Join(env.dataDir, "torrents", childHash+".torrent")
	childINPXPath := filepath.Join(env.dataDir, "inpx", childHash+".inpx")
	if err := os.MkdirAll(filepath.Dir(childINPXPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(childINPXPath, []byte("dummy inpx"), 0o644); err != nil {
		t.Fatal(err)
	}

	merge := map[string]string{"absorbed_children": `["` + childHash + `"]`}
	for key, value := range fields {
		merge[key] = value
	}
	code, raw := postUpdateApply(t, env.srv.URL, rootHash, "replace", newData, merge)
	if code != http.StatusAccepted {
		t.Fatalf("update-apply replace: expected 202, got %d: %s", code, raw)
	}
	waitReplaceEvent(t, eventsCh, rootHash, newHash)

	childRow, err = env.database.GetTorrentByHash(childHash)
	if err != nil {
		t.Fatalf("absorbed branch row was deleted although delete was not requested: %v", err)
	}
	newRow, err := env.database.GetTorrentByHash(newHash)
	if err != nil {
		t.Fatalf("new root row: %v", err)
	}
	if childRow.ParentID != newRow.ID {
		t.Errorf("branch parent_id=%d, want new root id %d", childRow.ParentID, newRow.ID)
	}
	if _, err := env.mgr.TorrentFiles(childHash); err != nil {
		t.Errorf("branch runtime object was dropped although delete was not requested: %v", err)
	}
	if _, err := os.Stat(childTorrentPath); err != nil {
		t.Errorf("branch .torrent file was removed although delete was not requested: %v", err)
	}
	if _, err := os.Stat(childINPXPath); err != nil {
		t.Errorf("branch inpx was removed although delete was not requested: %v", err)
	}
	requireSourceOnly(t, env.database, 100, childHash)
	if _, err := env.database.GetTorrentByHash(rootHash); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("old root row still exists after replace: %v", err)
	}
}

func TestUpdateApplyKeepsAbsorbedBranchWhenDeleteFlagAbsent(t *testing.T) {
	runKeepAbsorbedBranchTest(t, nil)
}

func TestUpdateApplyKeepsAbsorbedBranchWhenDeleteFlagFalse(t *testing.T) {
	runKeepAbsorbedBranchTest(t, map[string]string{"delete_absorbed": "false"})
}

func TestUpdateApplyDeletesOnlyMarkedAbsorbedBranch(t *testing.T) {
	env := newUpdateApplyEnv(t)
	eventsCh, unsubscribe := env.broker.Subscribe()
	defer unsubscribe()

	rootData, rootHash := makeLibraryTorrent(t, "oldroot", "root.fb2")
	absorbedData, absorbedHash := makeLibraryTorrent(t, "absorbedlib", "absorbed.fb2")
	keptData, keptHash := makeLibraryTorrent(t, "keptlib", "kept.fb2")
	newData, newHash := makeLibraryTorrent(t, "newroot", "new.fb2")

	if got := postTorrent(t, env.srv.URL, rootData); got != rootHash {
		t.Fatalf("add old root: hash %s, want %s", got, rootHash)
	}
	waitFor(t, 60*time.Second, "old root INDEXED", func() bool {
		info, ok := env.mgr.Get(rootHash)
		return ok && info.Status == db.StatusIndexed
	})
	attachChild(t, env, rootHash, absorbedData, absorbedHash)
	attachChild(t, env, rootHash, keptData, keptHash)

	absorbedRow, err := env.database.GetTorrentByHash(absorbedHash)
	if err != nil {
		t.Fatalf("absorbed row: %v", err)
	}
	insertBookWithSource(t, env.database, 200, absorbedRow.ID, "Absorbed Book", "absorbed.fb2")
	absorbedTorrentPath := filepath.Join(env.dataDir, "torrents", absorbedHash+".torrent")
	absorbedINPXPath := filepath.Join(env.dataDir, "inpx", absorbedHash+".inpx")
	if err := os.MkdirAll(filepath.Dir(absorbedINPXPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(absorbedINPXPath, []byte("dummy inpx"), 0o644); err != nil {
		t.Fatal(err)
	}
	absorbedCache := filepath.Join(env.cacheDir, "absorbedlib")
	if err := os.MkdirAll(absorbedCache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(absorbedCache, "piece.bin"), []byte("cached"), 0o644); err != nil {
		t.Fatal(err)
	}

	code, raw := postUpdateApply(t, env.srv.URL, rootHash, "replace", newData, map[string]string{
		"delete_absorbed":   "true",
		"absorbed_children": `["` + absorbedHash + `"]`,
	})
	if code != http.StatusAccepted {
		t.Fatalf("update-apply replace: expected 202, got %d: %s", code, raw)
	}
	waitReplaceEvent(t, eventsCh, rootHash, newHash)

	if _, err := env.database.GetTorrentByHash(absorbedHash); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("absorbed branch row still exists: %v", err)
	}
	sources, err := env.database.ListSources(200)
	if err != nil {
		t.Fatalf("list absorbed sources: %v", err)
	}
	if len(sources) != 0 {
		t.Errorf("absorbed branch sources were not removed: %+v", sources)
	}
	waitBookRowGone(t, env.database, 200)
	if _, err := os.Stat(absorbedTorrentPath); !os.IsNotExist(err) {
		t.Errorf("absorbed .torrent file still exists: %v", err)
	}
	if _, err := os.Stat(absorbedINPXPath); !os.IsNotExist(err) {
		t.Errorf("absorbed inpx still exists: %v", err)
	}
	if _, err := os.Stat(absorbedCache); !os.IsNotExist(err) {
		t.Errorf("absorbed cache directory still exists: %v", err)
	}
	if _, err := env.mgr.TorrentFiles(absorbedHash); err == nil {
		t.Errorf("absorbed branch runtime object still loaded")
	}

	keptRow, err := env.database.GetTorrentByHash(keptHash)
	if err != nil {
		t.Fatalf("unmarked branch row was deleted: %v", err)
	}
	newRow, err := env.database.GetTorrentByHash(newHash)
	if err != nil {
		t.Fatalf("new root row: %v", err)
	}
	if keptRow.ParentID != newRow.ID {
		t.Errorf("unmarked branch parent_id=%d, want new root id %d", keptRow.ParentID, newRow.ID)
	}
	if _, err := env.mgr.TorrentFiles(keptHash); err != nil {
		t.Errorf("unmarked branch runtime object was dropped: %v", err)
	}
	if _, err := env.database.GetTorrentByHash(rootHash); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("old root row still exists after replace: %v", err)
	}
}

func TestUpdateApplyRejectsForeignAbsorbedChild(t *testing.T) {
	env := newUpdateApplyEnv(t)

	rootAHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	rootBHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	foreignHash := "cccccccccccccccccccccccccccccccccccccccc"

	if _, err := env.database.InsertTorrent(rootAHash, "torrents/"+rootAHash+".torrent", 0); err != nil {
		t.Fatalf("insert root A: %v", err)
	}
	if err := env.database.UpdateTorrentStatus(rootAHash, db.StatusIndexed, 0); err != nil {
		t.Fatalf("mark root A indexed: %v", err)
	}
	rootBID, err := env.database.InsertTorrent(rootBHash, "torrents/"+rootBHash+".torrent", 0)
	if err != nil {
		t.Fatalf("insert root B: %v", err)
	}
	foreignID, err := env.database.InsertTorrent(foreignHash, "torrents/"+foreignHash+".torrent", rootBID)
	if err != nil {
		t.Fatalf("insert foreign branch: %v", err)
	}
	insertBookWithSource(t, env.database, 400, foreignID, "Foreign Book", "foreign.fb2")

	newData, _ := makeLibraryTorrent(t, "newroot", "new.fb2")
	code, raw := postUpdateApply(t, env.srv.URL, rootAHash, "replace", newData, map[string]string{
		"delete_absorbed":   "true",
		"absorbed_children": `["` + foreignHash + `"]`,
	})
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a foreign absorbed child, got %d: %s", code, raw)
	}
	if !strings.Contains(string(raw), "absorbed_children") {
		t.Errorf("expected absorbed_children error message, got %s", raw)
	}
	if _, err := env.database.GetTorrentByHash(rootAHash); err != nil {
		t.Errorf("root A row was changed by a rejected request: %v", err)
	}
	if _, err := env.database.GetTorrentByHash(foreignHash); err != nil {
		t.Errorf("foreign branch row was deleted by a rejected request: %v", err)
	}
	requireSourceOnly(t, env.database, 400, foreignHash)
}

func TestReplaceRootKeepsShelfBookAndCardsWithNewSources(t *testing.T) {
	env := newUpdateApplyEnv(t)
	eventsCh, unsubscribe := env.broker.Subscribe()
	defer unsubscribe()

	oldHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	oldRootID, err := env.database.InsertTorrent(oldHash, "magnet:?xt=urn:btih:"+oldHash, 0)
	if err != nil {
		t.Fatalf("insert old root: %v", err)
	}
	var oldRootRows int
	if err := env.database.QueryRow(`SELECT COUNT(*) FROM torrents WHERE id=?`, oldRootID).Scan(&oldRootRows); err != nil {
		t.Fatalf("count old root: %v", err)
	}
	if oldRootRows != 1 {
		t.Fatalf("old root id %d does not exist in torrents", oldRootID)
	}
	if err := env.database.UpdateTorrentStatus(oldHash, db.StatusIndexed, 0); err != nil {
		t.Fatalf("mark old root indexed: %v", err)
	}

	// 701: old source only, but the replacement contains the same work, so
	// the card must receive a new source and survive cleanup.
	insertBookWithSource(t, env.database, 701, oldRootID, "Shared Book", "Shared Book.fb2")

	// 702: old source only, on the shelf: the card and the file must survive.
	shelfPath := filepath.Join(env.dataDir, "shelf", "shelf-only.fb2")
	if err := os.MkdirAll(filepath.Dir(shelfPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shelfPath, []byte("shelf payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	insertBookWithSource(t, env.database, 702, oldRootID, "Shelf Only", "Shelf Only.fb2")
	if err := env.database.AddToShelf(702, shelfPath, nil, ""); err != nil {
		t.Fatalf("add to shelf: %v", err)
	}

	// 703: old source only, not on the shelf and not in the replacement: it
	// must be cleaned up, which also proves cleanupCatalog ran.
	insertBookWithSource(t, env.database, 703, oldRootID, "Old Only", "Old Only.fb2")

	newData, newHash := makeLibraryTorrent(t, "newlib", "Shared Book.fb2")
	code, raw := postUpdateApply(t, env.srv.URL, oldHash, "replace", newData, nil)
	if code != http.StatusAccepted {
		t.Fatalf("update-apply replace: expected 202, got %d: %s", code, raw)
	}
	waitReplaceEvent(t, eventsCh, oldHash, newHash)

	waitBookRowGone(t, env.database, 703)
	var sharedCount int
	if err := env.database.QueryRow(`SELECT COUNT(*) FROM books WHERE id=701`).Scan(&sharedCount); err != nil {
		t.Fatalf("shared book count: %v", err)
	}
	if sharedCount != 1 {
		t.Fatalf("card with a source from the new torrent was deleted by cleanup")
	}
	requireSourceOnly(t, env.database, 701, newHash)

	var shelfCount int
	if err := env.database.QueryRow(`SELECT COUNT(*) FROM books WHERE id=702`).Scan(&shelfCount); err != nil {
		t.Fatalf("shelf book count: %v", err)
	}
	if shelfCount != 1 {
		t.Fatalf("book on the shelf was deleted by cleanup")
	}
	if _, err := env.database.GetShelfItemByBookID(702); err != nil {
		t.Errorf("shelf item lost: %v", err)
	}
	if _, err := os.Stat(shelfPath); err != nil {
		t.Errorf("shelf file was removed: %v", err)
	}
	sources, err := env.database.ListSources(702)
	if err != nil {
		t.Fatalf("list shelf sources: %v", err)
	}
	if len(sources) != 0 {
		t.Errorf("shelf book kept sources from the removed old root: %+v", sources)
	}
}

func readAudioRange(t *testing.T, baseURL string, bookID int64, track int) []byte {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/books/%d/audio/%d/stream.mp3", baseURL, bookID, track), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=10-59")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("range read status = %s: %s", resp.Status, raw)
	}
	if len(raw) != 50 {
		t.Fatalf("range read returned %d bytes, want 50", len(raw))
	}
	return raw
}

func writeCacheMarker(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("marker:"+path), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestReplaceRootSameTorrentNameKeepsNewCacheReadable pins down the name
// collision case: the old and the replacement root both have info.Name "lib".
// The replacement must keep its own hash-scoped cache, the range read must
// return real replacement bytes, and the cache budget must not count the old
// root's completed bytes after it is deleted.
func TestReplaceRootSameTorrentNameKeepsNewCacheReadable(t *testing.T) {
	// Seed data lives outside t.TempDir: Windows can hold seeder file handles
	// briefly after Close, and that must not fail the test at cleanup.
	base, err := os.MkdirTemp("", "booktorr-replace-same-name-*")
	if err != nil {
		t.Fatal(err)
	}
	oldSeed := filepath.Join(base, "old-seed")
	newSeed := filepath.Join(base, "new-seed")
	oldLib := filepath.Join(oldSeed, "lib")
	newLib := filepath.Join(newSeed, "lib")
	oldDir := filepath.Join(oldLib, "Old Author - Old Book")
	newDir := filepath.Join(newLib, "New Author - New Book")
	for _, dir := range []string{oldDir, newDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldTrack := bytes.Repeat([]byte("O"), 1024)
	newTrack := bytes.Repeat([]byte("N"), 1024)
	if err := os.WriteFile(filepath.Join(oldDir, "01.mp3"), oldTrack, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newDir, "01.mp3"), newTrack, 0o644); err != nil {
		t.Fatal(err)
	}

	oldTorrent, oldHash := buildTorrent(t, oldLib)
	newTorrent, newHash := buildTorrent(t, newLib)
	oldMI, err := metainfo.Load(bytes.NewReader(oldTorrent))
	if err != nil {
		t.Fatal(err)
	}
	oldInfo, err := oldMI.UnmarshalInfo()
	if err != nil {
		t.Fatal(err)
	}
	newMI, err := metainfo.Load(bytes.NewReader(newTorrent))
	if err != nil {
		t.Fatal(err)
	}
	newInfo, err := newMI.UnmarshalInfo()
	if err != nil {
		t.Fatal(err)
	}
	if oldInfo.Name != "lib" || newInfo.Name != "lib" {
		t.Fatalf("torrent names = %q, %q; want both %q", oldInfo.Name, newInfo.Name, "lib")
	}
	if oldHash == newHash {
		t.Fatal("old and replacement torrents unexpectedly have the same info hash")
	}

	oldSeeder := startSeeder(t, oldSeed, [][]byte{oldTorrent})
	newSeeder := startSeeder(t, newSeed, [][]byte{newTorrent})
	t.Cleanup(func() {
		_ = oldSeeder.Close()
		_ = newSeeder.Close()
		for i := 0; i < 100; i++ {
			if err := os.RemoveAll(base); err == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	})

	clientCfg := at.TestingConfig(t)
	clientCfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	env := newUpdateApplyEnvAt(t, base, clientCfg)
	// This test pins down the disk-backed cache files, so it opts out of the
	// default RAM streaming cache.
	env.mgr.SetStreamCacheMode(torrent.StreamCacheModeDisk)
	eventsCh, unsubscribe := env.broker.Subscribe()
	defer unsubscribe()

	if got := postTorrent(t, env.srv.URL, oldTorrent); got != oldHash {
		t.Fatalf("add old root: hash %s, want %s", got, oldHash)
	}
	waitFor(t, 30*time.Second, "old root metadata", func() bool {
		info, ok := env.mgr.Get(oldHash)
		return ok && info.Length > 0
	})
	if n := env.mgr.AddPeerClient(oldHash, oldSeeder); n == 0 {
		t.Fatal("failed to connect the old root seeder")
	}
	waitFor(t, 60*time.Second, "old root INDEXED", func() bool {
		row, err := env.database.GetTorrentByHash(oldHash)
		if err != nil {
			return false
		}
		if row.Status == db.StatusError {
			t.Fatalf("old root indexing failed")
		}
		return row.Status == db.StatusIndexed
	})

	oldBook := requireBook(t, env.database, "Old Book")
	oldChunk := readAudioRange(t, env.srv.URL, oldBook.ID, 0)
	if !bytes.Equal(oldChunk, oldTrack[10:60]) {
		t.Fatalf("old root range read = %q, want %q", oldChunk, oldTrack[10:60])
	}
	oldFile := filepath.Join(env.cacheDir, "lib", "Old Author - Old Book", "01.mp3")
	waitFor(t, 30*time.Second, "old per-name cache file", func() bool {
		_, err := os.Stat(oldFile)
		return err == nil
	})
	oldState, ok := env.mgr.Get(oldHash)
	if !ok || oldState.Completed <= 0 {
		t.Fatalf("old root completed bytes = %+v, want > 0", oldState)
	}

	// A marker inside the replacement's hash-scoped storage proves the old
	// root deletion does not wipe paths that belong to the new torrent.
	newMarker := filepath.Join(env.cacheDir, ".replace", newHash, "lib", "marker.bin")
	writeCacheMarker(t, newMarker)

	code, raw := postUpdateApply(t, env.srv.URL, oldHash, "replace", newTorrent, nil)
	if code != http.StatusAccepted {
		t.Fatalf("update-apply replace: expected 202, got %d: %s", code, raw)
	}
	waitFor(t, 30*time.Second, "replacement metadata", func() bool {
		info, ok := env.mgr.Get(newHash)
		return ok && info.Length > 0
	})
	if n := env.mgr.AddPeerClient(newHash, newSeeder); n == 0 {
		t.Fatal("failed to connect the replacement seeder")
	}
	waitReplaceEvent(t, eventsCh, oldHash, newHash)

	if _, err := os.Stat(filepath.Join(env.cacheDir, "lib")); !os.IsNotExist(err) {
		t.Errorf("old per-name cache directory survived the replace: %v", err)
	}
	if _, err := os.Stat(newMarker); err != nil {
		t.Errorf("replacement hash-scoped cache was removed: %v", err)
	}

	newBook := requireBook(t, env.database, "New Book")
	newChunk := readAudioRange(t, env.srv.URL, newBook.ID, 0)
	if !bytes.Equal(newChunk, newTrack[10:60]) {
		t.Fatalf("replacement range read = %q, want %q", newChunk, newTrack[10:60])
	}
	newFile := filepath.Join(env.cacheDir, ".replace", newHash, "lib", "New Author - New Book", "01.mp3")
	waitFor(t, 30*time.Second, "replacement cache file intact", func() bool {
		data, err := os.ReadFile(newFile)
		return err == nil && bytes.Equal(data, newTrack)
	})
	// A completed file lives under its final name; opening the stream again
	// must not shadow it with a freshly created empty sparse .part.
	again := readAudioRange(t, env.srv.URL, newBook.ID, 0)
	if !bytes.Equal(again, newTrack[10:60]) {
		t.Fatalf("replacement range read from completed cache = %q, want %q", again, newTrack[10:60])
	}
	waitFor(t, 30*time.Second, "replacement completed bytes", func() bool {
		info, ok := env.mgr.Get(newHash)
		return ok && info.Completed >= int64(len(newTrack))
	})
	current, ok := env.mgr.Get(newHash)
	if !ok {
		t.Fatal("replacement root disappeared")
	}
	if got := env.mgr.CacheSize(); got != current.Completed {
		t.Errorf("cache budget contains phantom bytes: total=%d, replacement completed=%d (old root completed=%d before replace)",
			got, current.Completed, oldState.Completed)
	}
	if got := env.mgr.CacheSizeOnDisk(); got < current.Completed {
		t.Errorf("cache on disk is smaller than the completed replacement: disk=%d completed=%d", got, current.Completed)
	}
}

type branchReplaceFixture struct {
	env       *updateApplyEnv
	eventsCh  <-chan events.Event
	oldHash   string
	childHash string
	newHash   string
	oldRootID int64
	childID   int64
}

func newBranchReplaceFixture(t *testing.T, prepare func(*branchReplaceFixture)) *branchReplaceFixture {
	t.Helper()
	env := newUpdateApplyEnv(t)
	eventsCh, unsubscribe := env.broker.Subscribe()
	t.Cleanup(unsubscribe)

	rootData, oldHash := makeLibraryTorrent(t, "oldroot", "root.fb2")
	childData, childHash := makeLibraryTorrent(t, "childlib", "child.fb2")
	newData, newHash := makeLibraryTorrent(t, "newroot", "new.fb2")

	if got := postTorrent(t, env.srv.URL, rootData); got != oldHash {
		t.Fatalf("add old root: hash %s, want %s", got, oldHash)
	}
	waitFor(t, 60*time.Second, "old root INDEXED", func() bool {
		row, err := env.database.GetTorrentByHash(oldHash)
		return err == nil && row.Status == db.StatusIndexed
	})
	attachChild(t, env, oldHash, childData, childHash)

	oldRow, err := env.database.GetTorrentByHash(oldHash)
	if err != nil {
		t.Fatalf("old root row: %v", err)
	}
	childRow, err := env.database.GetTorrentByHash(childHash)
	if err != nil {
		t.Fatalf("child row: %v", err)
	}

	fixture := &branchReplaceFixture{
		env:       env,
		eventsCh:  eventsCh,
		oldHash:   oldHash,
		childHash: childHash,
		newHash:   newHash,
		oldRootID: oldRow.ID,
		childID:   childRow.ID,
	}
	if prepare != nil {
		prepare(fixture)
	}

	code, raw := postUpdateApply(t, env.srv.URL, oldHash, "replace", newData, nil)
	if code != http.StatusAccepted {
		t.Fatalf("update-apply replace: expected 202, got %d: %s", code, raw)
	}
	waitReplaceEvent(t, eventsCh, oldHash, newHash)
	return fixture
}

func insertBookWithSources(t *testing.T, database *db.DB, id, oldTorrentID, childTorrentID int64, title string) {
	t.Helper()
	tx, err := database.Begin()
	if err != nil {
		t.Fatalf("begin book insert: %v", err)
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.Exec(
		`INSERT INTO books (id, dedup_hash, title, authors) VALUES (?, ?, ?, '')`,
		id, db.DedupHash(title, "", "", 0, ""), title,
	); err != nil {
		t.Fatalf("insert book %q: %v", title, err)
	}
	for _, source := range []struct {
		torrentID int64
		fileName  string
	}{
		{oldTorrentID, "root.fb2"},
		{childTorrentID, "child.fb2"},
	} {
		if _, err := tx.Exec(
			`INSERT INTO book_sources (book_id, torrent_id, file_name, ext, file_size, lib_id, lib_rate) VALUES (?, ?, ?, 'fb2', 100, 'lib', 0)`,
			id, source.torrentID, source.fileName,
		); err != nil {
			t.Fatalf("insert source %q for book %q: %v", source.fileName, title, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit book insert %q: %v", title, err)
	}
}

// TestReplaceRootKeepsBookWithOldAndBranchSources checks that a card with
// sources in both the removed old root and a reattached child survives, keeps
// its FTS entry, and keeps exactly the child source.
func TestReplaceRootKeepsBookWithOldAndBranchSources(t *testing.T) {
	const bookID int64 = 801
	fixture := newBranchReplaceFixture(t, func(f *branchReplaceFixture) {
		insertBookWithSources(t, f.env.database, bookID, f.oldRootID, f.childID, "Branch Shared Book")
	})

	var count int
	if err := fixture.env.database.QueryRow(`SELECT COUNT(*) FROM books WHERE id=?`, bookID).Scan(&count); err != nil {
		t.Fatalf("book count: %v", err)
	}
	if count != 1 {
		t.Fatalf("book card was deleted by replace")
	}
	books, total, err := fixture.env.database.SearchBooksAdvanced(db.SearchParams{Title: "Branch Shared Book", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("search book: %v", err)
	}
	if total != 1 || len(books) != 1 || books[0].ID != bookID {
		t.Fatalf("book FTS entry lost: total=%d books=%+v", total, books)
	}

	sources, err := fixture.env.database.ListSources(bookID)
	if err != nil {
		t.Fatalf("list sources: %v", err)
	}
	if len(sources) != 1 || sources[0].TorrentHash != fixture.childHash {
		t.Fatalf("book sources = %+v, want exactly the reattached branch %s", sources, fixture.childHash)
	}

	newRow, err := fixture.env.database.GetTorrentByHash(fixture.newHash)
	if err != nil {
		t.Fatalf("new root row: %v", err)
	}
	childRow, err := fixture.env.database.GetTorrentByHash(fixture.childHash)
	if err != nil {
		t.Fatalf("child row: %v", err)
	}
	if childRow.ParentID != newRow.ID {
		t.Fatalf("child parent_id=%d, want reattached new root id %d", childRow.ParentID, newRow.ID)
	}
	if _, err := fixture.env.database.GetTorrentByHash(fixture.oldHash); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("old root row still exists after replace: %v", err)
	}
}

// TestReplaceRootKeepsNewRootAndChildCaches is the safety net against deleting
// too much: the old root's legacy cache goes away, while the replacement's
// hash-scoped cache and the reattached child's cache stay intact.
func TestReplaceRootKeepsNewRootAndChildCaches(t *testing.T) {
	fixture := newBranchReplaceFixture(t, func(f *branchReplaceFixture) {
		writeCacheMarker(t, filepath.Join(f.env.cacheDir, "oldroot", "marker.bin"))
		writeCacheMarker(t, filepath.Join(f.env.cacheDir, "childlib", "marker.bin"))
		writeCacheMarker(t, filepath.Join(f.env.cacheDir, ".replace", f.newHash, "newroot", "marker.bin"))
	})

	oldMarker := filepath.Join(fixture.env.cacheDir, "oldroot", "marker.bin")
	childMarker := filepath.Join(fixture.env.cacheDir, "childlib", "marker.bin")
	newMarker := filepath.Join(fixture.env.cacheDir, ".replace", fixture.newHash, "newroot", "marker.bin")

	if _, err := os.Stat(oldMarker); !os.IsNotExist(err) {
		t.Errorf("old root legacy cache survived the replace: %v", err)
	}
	if _, err := os.Stat(childMarker); err != nil {
		t.Errorf("reattached child cache was removed: %v", err)
	}
	if _, err := os.Stat(newMarker); err != nil {
		t.Errorf("replacement root cache was removed: %v", err)
	}

	if _, err := fixture.env.mgr.TorrentFiles(fixture.newHash); err != nil {
		t.Errorf("replacement root runtime was dropped: %v", err)
	}
	if _, err := fixture.env.mgr.TorrentFiles(fixture.childHash); err != nil {
		t.Errorf("reattached child runtime was dropped: %v", err)
	}
	newPath, err := fixture.env.mgr.FileLocalPath(fixture.newHash, "newroot/new.fb2")
	if err != nil {
		t.Fatalf("replacement local path: %v", err)
	}
	wantNewDir := filepath.Join(fixture.env.cacheDir, ".replace", fixture.newHash, "newroot")
	if filepath.Dir(newPath) != wantNewDir {
		t.Errorf("replacement cache path = %q, want directory %q", newPath, wantNewDir)
	}
	childPath, err := fixture.env.mgr.FileLocalPath(fixture.childHash, "childlib/child.fb2")
	if err != nil {
		t.Fatalf("child local path: %v", err)
	}
	wantChildDir := filepath.Join(fixture.env.cacheDir, "childlib")
	if filepath.Dir(childPath) != wantChildDir {
		t.Errorf("child cache path = %q, want directory %q", childPath, wantChildDir)
	}
}

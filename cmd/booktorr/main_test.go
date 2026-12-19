package main

import (
	"bytes"
	"context"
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

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"booktorr/internal/api"
	"booktorr/internal/db"
	"booktorr/internal/events"
	"booktorr/internal/torrent"
	"booktorr/web"
)

type autoImportEnv struct {
	srv      *httptest.Server
	database *db.DB
	mgr      *torrent.Manager
	broker   *events.Broker
	dataDir  string
	cacheDir string
}

func newAutoImportEnv(t *testing.T) *autoImportEnv {
	return newAutoImportEnvWithHook(t, nil)
}

func newAutoImportEnvWithHook(t *testing.T, hook func(string)) *autoImportEnv {
	t.Helper()
	base := t.TempDir()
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
		DataDir:           dataDir,
		CacheDir:          cacheDir,
		Broker:            broker,
		AfterReattachHook: hook,
	}, database)
	if err != nil {
		database.Close()
		t.Fatalf("torrent.New: %v", err)
	}
	srv := httptest.NewServer(api.NewServer(database, mgr, nil, broker, web.FS(), dataDir).Handler())
	t.Cleanup(srv.Close)
	t.Cleanup(mgr.Close)
	t.Cleanup(func() { database.Close() })
	return &autoImportEnv{
		srv:      srv,
		database: database,
		mgr:      mgr,
		broker:   broker,
		dataDir:  dataDir,
		cacheDir: cacheDir,
	}
}

func makeAutoImportTorrent(t *testing.T, folder, fileName string) ([]byte, string) {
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

func postTorrentData(t *testing.T, baseURL string, data []byte) string {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "add.torrent")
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

func postAttachChild(t *testing.T, baseURL, rootHash string, data []byte) (int, []byte) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "child.torrent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.WriteField("action", "attach"); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(baseURL+"/api/torrents/"+rootHash+"/update-apply", mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func postReplaceRoot(t *testing.T, baseURL, oldHash string, data []byte) (int, []byte) {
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
	if err := mw.WriteField("action", "replace"); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(baseURL+"/api/torrents/"+oldHash+"/update-apply", mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func waitForCondition(t *testing.T, timeout time.Duration, what string, cond func() bool) {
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

func waitIndexed(t *testing.T, env *autoImportEnv, hash string) {
	t.Helper()
	waitForCondition(t, 60*time.Second, "torrent "+hash+" INDEXED", func() bool {
		row, err := env.database.GetTorrentByHash(hash)
		if err != nil {
			return false
		}
		if row.Status == db.StatusError {
			t.Fatalf("indexing failed for %s", hash)
		}
		return row.Status == db.StatusIndexed
	})
}

func waitReplaceFinished(t *testing.T, eventsCh <-chan events.Event, oldHash, newHash string) {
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
				return
			}
		case <-deadline:
			t.Fatalf("timeout waiting for replace done %s -> %s", oldHash, newHash)
		}
	}
}

// runAutoImportOnce executes exactly one autoImportTorrents scan. The scan runs
// before the context is first checked, so cancelling immediately still performs
// a full pass and then stops the loop.
func runAutoImportOnce(t *testing.T, database *db.DB, mgr *torrent.Manager, dir string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		autoImportTorrents(ctx, database, mgr, dir)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatalf("autoImportTorrents did not finish its scan")
	}
}

func requireNoTorrent(t *testing.T, database *db.DB, hash string) {
	t.Helper()
	if row, err := database.GetTorrentByHash(hash); err == nil {
		t.Errorf("torrent %s is back in the database as id %d", hash, row.ID)
	} else if !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("lookup %s: %v", hash, err)
	}
}

func TestApplyHostModeBinding(t *testing.T) {
	base := t.TempDir()
	database, err := db.Open(filepath.Join(base, "booktorr.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	// No flags and no saved setting: host mode is on by default.
	opts := runOptions{Port: 8090}
	if err := applyHostModeBinding(database, &opts); err != nil {
		t.Fatal(err)
	}
	if opts.Host != "0.0.0.0" {
		t.Fatalf("default host = %q, want 0.0.0.0", opts.Host)
	}

	// Saved host_mode=false binds loopback only.
	if err := database.SetSetting("host_mode", "false"); err != nil {
		t.Fatal(err)
	}
	opts = runOptions{Port: 8090}
	if err := applyHostModeBinding(database, &opts); err != nil {
		t.Fatal(err)
	}
	if opts.Host != "127.0.0.1" {
		t.Fatalf("saved host mode off host = %q, want 127.0.0.1", opts.Host)
	}

	// Explicit -host 0.0.0.0 enables and persists host mode.
	opts = runOptions{Host: "0.0.0.0", HostSet: true}
	if err := applyHostModeBinding(database, &opts); err != nil {
		t.Fatal(err)
	}
	if raw, _ := database.GetSetting("host_mode"); !truthy(raw) {
		t.Fatalf("explicit 0.0.0.0 host_mode = %q, want true", raw)
	}

	// Explicit loopback -addr disables and persists host mode.
	opts = runOptions{Addr: "127.0.0.1:18095", AddrSet: true}
	if err := applyHostModeBinding(database, &opts); err != nil {
		t.Fatal(err)
	}
	if raw, _ := database.GetSetting("host_mode"); truthy(raw) {
		t.Fatalf("explicit loopback host_mode = %q, want false", raw)
	}
}

func TestReplaceRootDoesNotResurrectOldTorrentOnAutoImport(t *testing.T) {
	env := newAutoImportEnv(t)
	eventsCh, unsubscribe := env.broker.Subscribe()
	defer unsubscribe()

	oldData, oldHash := makeAutoImportTorrent(t, "oldlib", "old.fb2")
	newData, newHash := makeAutoImportTorrent(t, "newlib", "new.fb2")

	if got := postTorrentData(t, env.srv.URL, oldData); got != oldHash {
		t.Fatalf("add old root: hash %s, want %s", got, oldHash)
	}
	waitIndexed(t, env, oldHash)

	oldInfo, ok := env.mgr.Get(oldHash)
	if !ok || oldInfo.Name == "" {
		t.Fatalf("old root runtime info is incomplete: %+v", oldInfo)
	}
	oldTorrentPath := filepath.Join(env.dataDir, "torrents", oldHash+".torrent")
	oldINPXPath := filepath.Join(env.dataDir, "inpx", oldHash+".inpx")
	if err := os.MkdirAll(filepath.Dir(oldINPXPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldINPXPath, []byte("dummy inpx"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldCacheDir := filepath.Join(env.cacheDir, "oldlib")
	if err := os.MkdirAll(oldCacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldCacheDir, "piece.bin"), []byte("cached"), 0o644); err != nil {
		t.Fatal(err)
	}

	code, raw := postReplaceRoot(t, env.srv.URL, oldHash, newData)
	if code != http.StatusAccepted {
		t.Fatalf("update-apply replace: expected 202, got %d: %s", code, raw)
	}
	waitReplaceFinished(t, eventsCh, oldHash, newHash)

	if _, err := os.Stat(oldTorrentPath); !os.IsNotExist(err) {
		t.Errorf("old .torrent file still exists after replace: %v", err)
	}
	if _, err := os.Stat(oldINPXPath); !os.IsNotExist(err) {
		t.Errorf("old inpx file still exists after replace: %v", err)
	}
	if _, err := os.Stat(oldCacheDir); !os.IsNotExist(err) {
		t.Errorf("old cache directory still exists after replace: %v", err)
	}
	if _, ok := env.mgr.Get(oldHash); ok {
		t.Errorf("old torrent runtime object still loaded after replace")
	}
	requireNoTorrent(t, env.database, oldHash)

	if err := env.mgr.Delete(oldHash, true); err != nil {
		t.Errorf("Delete must be idempotent for an already removed torrent, got: %v", err)
	}

	runAutoImportOnce(t, env.database, env.mgr, filepath.Join(env.dataDir, "torrents"))

	requireNoTorrent(t, env.database, oldHash)
	if _, ok := env.mgr.Get(oldHash); ok {
		t.Errorf("autoImportTorrents loaded the removed old torrent again")
	}
	if info, ok := env.mgr.Get(newHash); !ok || info.Status != db.StatusIndexed {
		t.Errorf("replacement root was disturbed by auto-import: %+v", info)
	}
}

func TestReplaceRootWindowAutoImportSkipsOldHash(t *testing.T) {
	hookEntered := make(chan string, 1)
	release := make(chan struct{})
	env := newAutoImportEnvWithHook(t, func(oldHash string) {
		hookEntered <- oldHash
		<-release
	})
	eventsCh, unsubscribe := env.broker.Subscribe()
	defer unsubscribe()

	oldData, oldHash := makeAutoImportTorrent(t, "oldlib", "old.fb2")
	newData, newHash := makeAutoImportTorrent(t, "newlib", "new.fb2")
	if got := postTorrentData(t, env.srv.URL, oldData); got != oldHash {
		t.Fatalf("add old root: hash %s, want %s", got, oldHash)
	}
	waitIndexed(t, env, oldHash)

	oldTorrentPath := filepath.Join(env.dataDir, "torrents", oldHash+".torrent")
	if _, err := os.Stat(oldTorrentPath); err != nil {
		t.Fatalf("old .torrent must exist before replace: %v", err)
	}

	started, err := env.mgr.ReplaceRoot(oldHash, newData, nil)
	if err != nil {
		t.Fatalf("ReplaceRoot: %v", err)
	}
	if started.NewHash != newHash {
		t.Fatalf("ReplaceRoot hash = %s, want %s", started.NewHash, newHash)
	}

	select {
	case got := <-hookEntered:
		if got != oldHash {
			t.Fatalf("hook hash = %s, want %s", got, oldHash)
		}
	case <-time.After(90 * time.Second):
		close(release)
		t.Fatalf("timeout waiting for the replace window")
	}

	// The reattach -> Delete window is real: the database row is already gone
	// while the manager's .torrent copy is still on disk.
	if _, err := env.database.GetTorrentByHash(oldHash); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("replace window precondition: old row still exists: %v", err)
	}
	if _, err := os.Stat(oldTorrentPath); err != nil {
		t.Errorf("replace window precondition: old .torrent is already gone: %v", err)
	}

	runAutoImportOnce(t, env.database, env.mgr, filepath.Join(env.dataDir, "torrents"))
	requireNoTorrent(t, env.database, oldHash)

	close(release)
	waitReplaceFinished(t, eventsCh, oldHash, newHash)

	if _, err := os.Stat(oldTorrentPath); !os.IsNotExist(err) {
		t.Errorf("old .torrent file survived the finished replace: %v", err)
	}
	runAutoImportOnce(t, env.database, env.mgr, filepath.Join(env.dataDir, "torrents"))
	requireNoTorrent(t, env.database, oldHash)
	row, err := env.database.GetTorrentByHash(newHash)
	if err != nil || row.Status != db.StatusIndexed {
		t.Errorf("replacement root was disturbed by auto-import: %+v, %v", row, err)
	}
}

func TestDeletedTorrentsDoNotResurrectOnAutoImport(t *testing.T) {
	t.Run("DeleteRoot", func(t *testing.T) {
		env := newAutoImportEnv(t)
		rootData, rootHash := makeAutoImportTorrent(t, "rootlib", "root.fb2")
		childData, childHash := makeAutoImportTorrent(t, "childlib", "child.fb2")

		if got := postTorrentData(t, env.srv.URL, rootData); got != rootHash {
			t.Fatalf("add root: hash %s, want %s", got, rootHash)
		}
		waitIndexed(t, env, rootHash)
		code, raw := postAttachChild(t, env.srv.URL, rootHash, childData)
		if code != http.StatusAccepted {
			t.Fatalf("attach child: expected 202, got %d: %s", code, raw)
		}
		waitIndexed(t, env, childHash)
		for _, hash := range []string{rootHash, childHash} {
			inpx := filepath.Join(env.dataDir, "inpx", hash+".inpx")
			if err := os.MkdirAll(filepath.Dir(inpx), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(inpx, []byte("dummy inpx"), 0o644); err != nil {
				t.Fatal(err)
			}
		}

		resp, err := http.NewRequest("DELETE", env.srv.URL+"/api/torrents/"+rootHash+"?keep_shelf=1", nil)
		if err != nil {
			t.Fatal(err)
		}
		delResp, err := http.DefaultClient.Do(resp)
		if err != nil {
			t.Fatal(err)
		}
		delRaw, _ := io.ReadAll(delResp.Body)
		delResp.Body.Close()
		if delResp.StatusCode != http.StatusOK {
			t.Fatalf("delete root: expected 200, got %d: %s", delResp.StatusCode, delRaw)
		}
		for _, hash := range []string{rootHash, childHash} {
			requireNoTorrent(t, env.database, hash)
			if _, err := env.mgr.TorrentFiles(hash); err == nil {
				t.Errorf("runtime object for %s survived DeleteRoot", hash)
			}
			if _, err := os.Stat(filepath.Join(env.dataDir, "torrents", hash+".torrent")); !os.IsNotExist(err) {
				t.Errorf(".torrent for %s survived DeleteRoot: %v", hash, err)
			}
			if _, err := os.Stat(filepath.Join(env.dataDir, "inpx", hash+".inpx")); !os.IsNotExist(err) {
				t.Errorf("inpx for %s survived DeleteRoot: %v", hash, err)
			}
		}

		runAutoImportOnce(t, env.database, env.mgr, filepath.Join(env.dataDir, "torrents"))
		for _, hash := range []string{rootHash, childHash} {
			requireNoTorrent(t, env.database, hash)
			if _, err := env.mgr.TorrentFiles(hash); err == nil {
				t.Errorf("autoImportTorrents resurrected %s after DeleteRoot", hash)
			}
		}
	})

	t.Run("DeleteBranch", func(t *testing.T) {
		env := newAutoImportEnv(t)
		rootData, rootHash := makeAutoImportTorrent(t, "rootlib", "root.fb2")
		childData, childHash := makeAutoImportTorrent(t, "childlib", "child.fb2")

		if got := postTorrentData(t, env.srv.URL, rootData); got != rootHash {
			t.Fatalf("add root: hash %s, want %s", got, rootHash)
		}
		waitIndexed(t, env, rootHash)
		code, raw := postAttachChild(t, env.srv.URL, rootHash, childData)
		if code != http.StatusAccepted {
			t.Fatalf("attach child: expected 202, got %d: %s", code, raw)
		}
		waitIndexed(t, env, childHash)
		childINPX := filepath.Join(env.dataDir, "inpx", childHash+".inpx")
		if err := os.MkdirAll(filepath.Dir(childINPX), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(childINPX, []byte("dummy inpx"), 0o644); err != nil {
			t.Fatal(err)
		}

		req, err := http.NewRequest("DELETE", env.srv.URL+"/api/torrents/"+childHash+"?keep_shelf=1", nil)
		if err != nil {
			t.Fatal(err)
		}
		delResp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		delRaw, _ := io.ReadAll(delResp.Body)
		delResp.Body.Close()
		if delResp.StatusCode != http.StatusOK {
			t.Fatalf("delete branch: expected 200, got %d: %s", delResp.StatusCode, delRaw)
		}
		requireNoTorrent(t, env.database, childHash)
		if _, err := env.mgr.TorrentFiles(childHash); err == nil {
			t.Errorf("runtime object for the deleted branch survived")
		}
		if _, err := os.Stat(filepath.Join(env.dataDir, "torrents", childHash+".torrent")); !os.IsNotExist(err) {
			t.Errorf("branch .torrent survived DeleteBranch: %v", err)
		}
		if _, err := os.Stat(childINPX); !os.IsNotExist(err) {
			t.Errorf("branch inpx survived DeleteBranch: %v", err)
		}

		runAutoImportOnce(t, env.database, env.mgr, filepath.Join(env.dataDir, "torrents"))
		requireNoTorrent(t, env.database, childHash)
		if _, err := env.mgr.TorrentFiles(childHash); err == nil {
			t.Errorf("autoImportTorrents resurrected the deleted branch")
		}
		if _, err := env.database.GetTorrentByHash(rootHash); err != nil {
			t.Errorf("root row disappeared after deleting a branch: %v", err)
		}
		if info, ok := env.mgr.Get(rootHash); !ok || info.Status != db.StatusIndexed {
			t.Errorf("root torrent was disturbed: %+v", info)
		}
	})
}

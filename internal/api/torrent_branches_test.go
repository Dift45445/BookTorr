package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"booktorr/internal/api"
	"booktorr/internal/db"
	"booktorr/internal/events"
	"booktorr/internal/torrent"
	"booktorr/web"
)

func newBranchTestServer(t *testing.T) (*httptest.Server, *db.DB, *torrent.Manager, string) {
	t.Helper()
	base, err := os.MkdirTemp("", "booktorr-branches-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })

	dataDir := filepath.Join(base, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}

	database, err := db.Open(filepath.Join(dataDir, "booktorr.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	mgr, err := torrent.New(torrent.Config{
		DataDir:  dataDir,
		CacheDir: filepath.Join(dataDir, "cache"),
		Broker:   events.New(),
	}, database)
	if err != nil {
		t.Fatalf("torrent.New: %v", err)
	}
	t.Cleanup(func() { mgr.Close() })

	srv := httptest.NewServer(api.NewServer(database, mgr, nil, events.New(), web.FS(), dataDir).Handler())
	t.Cleanup(func() { srv.Close() })
	return srv, database, mgr, dataDir
}

func makeTestTorrentBytes(t *testing.T, name string, size int) ([]byte, string) {
	t.Helper()
	dir := t.TempDir()
	torrentDir := filepath.Join(dir, "testlib")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i % 251)
	}
	if err := os.WriteFile(filepath.Join(torrentDir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{PieceLength: 64 * 1024}
	if err := info.BuildFromFilePath(torrentDir); err != nil {
		t.Fatalf("build info: %v", err)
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

func insertBranchBook(t *testing.T, database *db.DB, id int64, torrentID int64, title, fileName string) {
	t.Helper()
	dedup := "dedup-" + strconv.FormatInt(id, 10)
	tx, err := database.Begin()
	if err != nil {
		t.Fatalf("begin book %s: %v", title, err)
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.Exec(`INSERT INTO books (id, dedup_hash, title, authors) VALUES (?, ?, ?, '')`, id, dedup, title); err != nil {
		t.Fatalf("insert book %s: %v", title, err)
	}
	if _, err := tx.Exec(`INSERT INTO book_sources (book_id, torrent_id, file_name, ext, file_size, lib_id, lib_rate) VALUES (?, ?, ?, 'fb2', 100, 'lib', 0)`, id, torrentID, fileName); err != nil {
		t.Fatalf("insert book_source for %s: %v", title, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit book %s: %v", title, err)
	}
}

func postMultipart(t *testing.T, url string, fieldName, fileName string, data []byte) (int, []byte) {
	t.Helper()
	var body strings.Builder
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile(fieldName, fileName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest("POST", url, strings.NewReader(body.String()))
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

func TestUpdatePreviewRejectsMagnet(t *testing.T) {
	srv, _, _, _ := newBranchTestServer(t)
	rootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	code, raw := postMultipart(t, srv.URL+"/api/torrents/"+rootHash+"/update-preview", "file", "magnet.txt", []byte("magnet:?xt=urn:btih:bbbb"))
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for magnet on update-preview, got %d: %s", code, raw)
	}
	if !strings.Contains(string(raw), ".torrent") {
		t.Errorf("expected '.torrent' error message, got %s", raw)
	}
}

func TestUpdateApplyRejectsMagnet(t *testing.T) {
	srv, _, _, _ := newBranchTestServer(t)
	rootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	code, raw := postMultipart(t, srv.URL+"/api/torrents/"+rootHash+"/update-apply", "file", "magnet.txt", []byte("magnet:?xt=urn:btih:bbbb"))
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for magnet on update-apply, got %d: %s", code, raw)
	}
	if !strings.Contains(string(raw), ".torrent") {
		t.Errorf("expected '.torrent' error message, got %s", raw)
	}
}

func TestUpdatePreviewRefusesChildTorrent(t *testing.T) {
	srv, database, _, _ := newBranchTestServer(t)
	rootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	childHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	rootID, err := database.InsertTorrent(rootHash, "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(childHash, "child.torrent", rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}

	data := []byte("dummy .torrent content")
	code, raw := postMultipart(t, srv.URL+"/api/torrents/"+childHash+"/update-preview", "file", "update.torrent", data)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for child update-preview, got %d: %s", code, raw)
	}
	if !strings.Contains(string(raw), "root") {
		t.Errorf("expected 'root' error message, got %s", raw)
	}
}

func TestUpdateApplyRefusesChildTorrent(t *testing.T) {
	srv, database, _, _ := newBranchTestServer(t)
	rootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	childHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	rootID, err := database.InsertTorrent(rootHash, "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(childHash, "child.torrent", rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}

	torrentData, _ := makeTestTorrentBytes(t, "update.fb2", 4096)
	var body strings.Builder
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "update.torrent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(torrentData); err != nil {
		t.Fatal(err)
	}
	if err := mw.WriteField("action", "replace"); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest("POST", srv.URL+"/api/torrents/"+childHash+"/update-apply", strings.NewReader(body.String()))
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
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for child update-apply, got %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "root") {
		t.Errorf("expected 'root' error message, got %s", raw)
	}
}

func TestDeleteRootReturnsDeletedChildren(t *testing.T) {
	srv, database, _, _ := newBranchTestServer(t)
	rootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	childHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	rootID, err := database.InsertTorrent(rootHash, "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(childHash, "child.torrent", rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}

	req, err := http.NewRequest("DELETE", srv.URL+"/api/torrents/"+rootHash+"?keep_shelf=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, raw)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out["ok"] != true {
		t.Errorf("ok=%v, want true", out["ok"])
	}
	deleted, _ := out["deleted_children"].(float64)
	if deleted != 1 {
		t.Errorf("deleted_children=%v, want 1", deleted)
	}
	if _, err := database.GetTorrentByHash(rootHash); err == nil {
		t.Errorf("root row still exists after DeleteRoot")
	}
	if _, err := database.GetTorrentByHash(childHash); err == nil {
		t.Errorf("child row still exists after DeleteRoot")
	}
}

func TestOldReplaceRefusesRootWithChildren(t *testing.T) {
	srv, database, _, _ := newBranchTestServer(t)
	rootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	childHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	rootID, err := database.InsertTorrent(rootHash, "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(childHash, "child.torrent", rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}

	torrentData, _ := makeTestTorrentBytes(t, "replace.fb2", 4096)
	var body strings.Builder
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "replace.torrent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(torrentData); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest("POST", srv.URL+"/api/torrents/"+rootHash+"/replace", strings.NewReader(body.String()))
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
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 for root with children on old /replace, got %d: %s", resp.StatusCode, raw)
	}
	if _, err := database.GetTorrentByHash(childHash); err != nil {
		t.Errorf("child row disappeared after refused /replace: %v", err)
	}
	if _, err := database.GetTorrentByHash(rootHash); err != nil {
		t.Errorf("root row disappeared after refused /replace: %v", err)
	}
}

func TestOPDSTorrentBooksIncludeChildren(t *testing.T) {
	srv, database, _, _ := newBranchTestServer(t)
	rootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	childHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	rootID, err := database.InsertTorrent(rootHash, "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	childID, err := database.InsertTorrent(childHash, "child.torrent", rootID)
	if err != nil {
		t.Fatalf("insert child: %v", err)
	}
	insertBranchBook(t, database, 1, rootID, "Root Book", "a.fb2")
	insertBranchBook(t, database, 2, childID, "Child Book", "b.fb2")

	resp, err := http.Get(srv.URL + "/opds/torrents/" + rootHash)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for OPDS torrent feed, got %d: %s", resp.StatusCode, raw)
	}
	body := string(raw)
	if !strings.Contains(body, "Root Book") {
		t.Errorf("OPDS root feed missing root book: %s", body)
	}
	if !strings.Contains(body, "Child Book") {
		t.Errorf("OPDS root feed missing child book: %s", body)
	}
}

func TestCatalogTorrentFilterIncludesChildren(t *testing.T) {
	srv, database, _, _ := newBranchTestServer(t)
	rootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	childHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	rootID, err := database.InsertTorrent(rootHash, "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	childID, err := database.InsertTorrent(childHash, "child.torrent", rootID)
	if err != nil {
		t.Fatalf("insert child: %v", err)
	}
	insertBranchBook(t, database, 1, rootID, "Root Book", "a.fb2")
	insertBranchBook(t, database, 2, childID, "Child Book", "b.fb2")

	resp, err := http.Get(srv.URL + "/api/catalog?torrent=" + rootHash)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for catalog torrent filter, got %d: %s", resp.StatusCode, raw)
	}
	body := string(raw)
	if !strings.Contains(body, `"count":2`) && !strings.Contains(body, `"count": 2`) {
		t.Errorf("catalog root filter expected 2 fb2 books (root+child), got: %s", body)
	}
}

func TestSearchTorrentFilterIncludesChildren(t *testing.T) {
	srv, database, _, _ := newBranchTestServer(t)
	rootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	childHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	rootID, err := database.InsertTorrent(rootHash, "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	childID, err := database.InsertTorrent(childHash, "child.torrent", rootID)
	if err != nil {
		t.Fatalf("insert child: %v", err)
	}
	insertBranchBook(t, database, 1, rootID, "Root Book", "a.fb2")
	insertBranchBook(t, database, 2, childID, "Child Book", "b.fb2")

	resp, err := http.Get(srv.URL + "/api/books/search?q=Book&torrent=" + rootHash)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for search torrent filter, got %d: %s", resp.StatusCode, raw)
	}
	body := string(raw)
	if !strings.Contains(body, "Root Book") {
		t.Errorf("search root filter missing root book: %s", body)
	}
	if !strings.Contains(body, "Child Book") {
		t.Errorf("search root filter missing child book: %s", body)
	}
}

// TestTorrentListCollapsesBranches verifies that GET /api/torrents returns one
// row per root and nests branch rows under it, so a root with many children
// does not turn the torrent list into dozens of top-level rows.
func TestTorrentListCollapsesBranches(t *testing.T) {
	srv, database, _, _ := newBranchTestServer(t)
	rootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	rootID, err := database.InsertTorrent(rootHash, "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	const childCount = 12
	for i := 0; i < childCount; i++ {
		hash := fmt.Sprintf("%040x", i+1)
		if _, err := database.InsertTorrent(hash, "child.torrent", rootID); err != nil {
			t.Fatalf("insert child %d: %v", i, err)
		}
	}

	resp, err := http.Get(srv.URL + "/api/torrents")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Torrents []struct {
			InfoHash  string `json:"info_hash"`
			ParentID  int64  `json:"parent_id"`
			BookCount int    `json:"book_count"`
			Children  []struct {
				InfoHash string `json:"info_hash"`
				ParentID int64  `json:"parent_id"`
			} `json:"children"`
		} `json:"torrents"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Torrents) != 1 {
		t.Fatalf("torrent list has %d top-level rows, want 1 root: %+v", len(out.Torrents), out.Torrents)
	}
	root := out.Torrents[0]
	if root.InfoHash != rootHash || root.ParentID != 0 {
		t.Fatalf("top-level row = %q parent=%d, want root %q parent=0", root.InfoHash, root.ParentID, rootHash)
	}
	if len(root.Children) != childCount {
		t.Fatalf("root children = %d, want %d", len(root.Children), childCount)
	}
	for _, child := range root.Children {
		if child.ParentID != rootID {
			t.Errorf("child %s parent_id=%d, want %d", child.InfoHash, child.ParentID, rootID)
		}
	}
}

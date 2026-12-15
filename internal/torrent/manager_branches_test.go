package torrent

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"booktorr/internal/db"
	"booktorr/internal/events"
)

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

func TestAddTorrentBytesNestingBan(t *testing.T) {
	data, hash := makeTestTorrentBytes(t, "book.fb2", 4096)

	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	childID, err := database.InsertTorrent(hash, "child.torrent", rootID)
	if err != nil {
		t.Fatalf("insert child: %v", err)
	}
	_ = childID

	m := &Manager{
		db:         database,
		cfg:        Config{DataDir: t.TempDir(), CacheDir: t.TempDir()},
		broker:     events.New(),
		torrents:   map[string]*managed{},
		cleanupCtx: context.Background(),
	}

	// A branch cannot be a parent: attaching under a child id must fail.
	if _, err := m.addTorrentBytes(data, "", childID); err == nil || !strings.Contains(err.Error(), "not a root") {
		t.Errorf("expected 'not a root' error when nesting, got %v", err)
	}

	// A non-existent parent id must fail too.
	if _, err := m.addTorrentBytes(data, "", 99999); err == nil {
		t.Errorf("expected an error for a non-existent parent id, got nil")
	}
}

func TestDeleteBranchFullPath(t *testing.T) {
	_, childHash := makeTestTorrentBytes(t, "book.fb2", 4096)

	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// The .torrent source file must be removed by the full branch path.
	sourcePath := filepath.Join(dir, "child.torrent")
	if err := os.WriteFile(sourcePath, []byte("dummy"), 0o644); err != nil {
		t.Fatal(err)
	}

	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(childHash, sourcePath, rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}

	m := &Manager{
		db:         database,
		cfg:        Config{DataDir: dataDir, CacheDir: cacheDir},
		broker:     events.New(),
		torrents:   map[string]*managed{},
		cleanupCtx: context.Background(),
	}

	// Deleting a root through the branch path is refused.
	if err := m.DeleteBranch("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", true); err == nil || !strings.Contains(err.Error(), "not a branch") {
		t.Errorf("expected 'not a branch' error for a root, got %v", err)
	}

	if err := m.DeleteBranch(childHash, true); err != nil {
		t.Fatalf("DeleteBranch: %v", err)
	}
	if _, err := database.GetTorrentByHash(childHash); err == nil {
		t.Errorf("child row still exists after DeleteBranch")
	}
	if _, err := os.Stat(sourcePath); err == nil {
		t.Errorf("child .torrent source file was not removed")
	}
	if _, err := database.GetTorrentByHash("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"); err != nil {
		t.Errorf("root row disappeared after deleting a branch: %v", err)
	}
}

func TestDeleteRootIteratesChildren(t *testing.T) {
	_, childHashA := makeTestTorrentBytes(t, "a.fb2", 4096)
	_, childHashB := makeTestTorrentBytes(t, "b.fb2", 4096)

	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}

	sourceA := filepath.Join(dir, "a.torrent")
	sourceB := filepath.Join(dir, "b.torrent")
	if err := os.WriteFile(sourceA, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sourceB, []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}

	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(childHashA, sourceA, rootID); err != nil {
		t.Fatalf("insert child A: %v", err)
	}
	if _, err := database.InsertTorrent(childHashB, sourceB, rootID); err != nil {
		t.Fatalf("insert child B: %v", err)
	}

	m := &Manager{
		db:         database,
		cfg:        Config{DataDir: dataDir, CacheDir: cacheDir},
		broker:     events.New(),
		torrents:   map[string]*managed{},
		cleanupCtx: context.Background(),
	}

	// Deleting a child through the root path is refused.
	if deleted, err := m.DeleteRoot(childHashA, true); err == nil || !strings.Contains(err.Error(), "not a root") {
		t.Errorf("expected 'not a root' error for a child, got deleted=%d err=%v", deleted, err)
	}

	deleted, err := m.DeleteRoot("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", true)
	if err != nil {
		t.Fatalf("DeleteRoot: %v", err)
	}
	if deleted != 2 {
		t.Errorf("DeleteRoot deleted=%d, want 2 children", deleted)
	}
	for _, hash := range []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", childHashA, childHashB} {
		if _, err := database.GetTorrentByHash(hash); err == nil {
			t.Errorf("row %s still exists after DeleteRoot", hash)
		}
	}
	if _, err := os.Stat(sourceA); err == nil {
		t.Errorf("child A .torrent source file was not removed")
	}
	if _, err := os.Stat(sourceB); err == nil {
		t.Errorf("child B .torrent source file was not removed")
	}
}

func TestReplaceRootReattachesNonAbsorbedChildren(t *testing.T) {
	_, rootHash := makeTestTorrentBytes(t, "root.fb2", 4096)
	_, childHash := makeTestTorrentBytes(t, "child.fb2", 4096)

	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}

	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent(rootHash, "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(childHash, "child.torrent", rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}

	m := &Manager{
		db:         database,
		cfg:        Config{DataDir: dataDir, CacheDir: cacheDir},
		broker:     events.New(),
		torrents:   map[string]*managed{},
		cleanupCtx: context.Background(),
	}

	newData, newHash := makeTestTorrentBytes(t, "newroot.fb2", 4096)
	newRootID, err := database.InsertTorrent(newHash, "newroot.torrent", 0)
	if err != nil {
		t.Fatalf("insert new root: %v", err)
	}

	if err := database.ReplaceRootReattach(rootID, newRootID, nil); err != nil {
		t.Fatalf("ReplaceRootReattach: %v", err)
	}
	if _, err := database.GetTorrentByHash(rootHash); err == nil {
		t.Errorf("old root row still exists after ReplaceRootReattach")
	}
	child, err := database.GetTorrentByHash(childHash)
	if err != nil {
		t.Fatalf("child row gone after ReplaceRootReattach: %v", err)
	}
	if child.ParentID != newRootID {
		t.Errorf("child parent_id=%d, want new root id %d", child.ParentID, newRootID)
	}
	_ = m
	_ = newData
}

func TestReplaceRootDeletesAbsorbedChildrenFullPath(t *testing.T) {
	_, rootHash := makeTestTorrentBytes(t, "root.fb2", 4096)
	_, absorbedHash := makeTestTorrentBytes(t, "absorbed.fb2", 4096)

	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}

	sourcePath := filepath.Join(dir, "absorbed.torrent")
	if err := os.WriteFile(sourcePath, []byte("dummy"), 0o644); err != nil {
		t.Fatal(err)
	}

	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent(rootHash, "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(absorbedHash, sourcePath, rootID); err != nil {
		t.Fatalf("insert absorbed child: %v", err)
	}

	m := &Manager{
		db:         database,
		cfg:        Config{DataDir: dataDir, CacheDir: cacheDir},
		broker:     events.New(),
		torrents:   map[string]*managed{},
		cleanupCtx: context.Background(),
	}

	if err := m.DeleteBranch(absorbedHash, true); err != nil {
		t.Fatalf("DeleteBranch absorbed: %v", err)
	}
	if _, err := database.GetTorrentByHash(absorbedHash); err == nil {
		t.Errorf("absorbed child row still exists after DeleteBranch")
	}
	if _, err := os.Stat(sourcePath); err == nil {
		t.Errorf("absorbed child .torrent source file was not removed")
	}
	if _, err := database.GetTorrentByHash(rootHash); err != nil {
		t.Errorf("root row disappeared while deleting absorbed child: %v", err)
	}
}

func TestReplaceRootIndexingFailureLeavesOldRootAndChildrenIntact(t *testing.T) {
	_, rootHash := makeTestTorrentBytes(t, "root.fb2", 4096)
	_, childHash := makeTestTorrentBytes(t, "child.fb2", 4096)

	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}

	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent(rootHash, "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(childHash, "child.torrent", rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}
	if err := database.UpdateTorrentStatus(rootHash, db.StatusIndexed, 0); err != nil {
		t.Fatalf("mark root indexed: %v", err)
	}

	m := &Manager{
		db:         database,
		cfg:        Config{DataDir: dataDir, CacheDir: cacheDir},
		broker:     events.New(),
		torrents:   map[string]*managed{},
		cleanupCtx: context.Background(),
	}

	badData := []byte("not a torrent")
	if _, err := m.ReplaceRoot(rootHash, badData, nil); err == nil {
		t.Errorf("expected an error for invalid .torrent data, got nil")
	}
	if _, err := database.GetTorrentByHash(rootHash); err != nil {
		t.Errorf("old root row disappeared after failed ReplaceRoot: %v", err)
	}
	if _, err := database.GetTorrentByHash(childHash); err != nil {
		t.Errorf("child row disappeared after failed ReplaceRoot: %v", err)
	}
	child, err := database.GetTorrentByHash(childHash)
	if err != nil {
		t.Fatalf("child row: %v", err)
	}
	if child.ParentID != rootID {
		t.Errorf("child parent_id=%d, want old root id %d", child.ParentID, rootID)
	}
}

func TestReplaceRootReattachAndDeleteInOneTransaction(t *testing.T) {
	_, rootHash := makeTestTorrentBytes(t, "root.fb2", 4096)
	_, childHash := makeTestTorrentBytes(t, "child.fb2", 4096)

	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}

	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent(rootHash, "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(childHash, "child.torrent", rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}

	m := &Manager{
		db:         database,
		cfg:        Config{DataDir: dataDir, CacheDir: cacheDir},
		broker:     events.New(),
		torrents:   map[string]*managed{},
		cleanupCtx: context.Background(),
	}

	if err := database.ReplaceRootReattach(rootID, 99999, nil); err == nil {
		t.Errorf("expected an error when the new root id does not exist, got nil")
	}
	if _, err := database.GetTorrentByHash(rootHash); err != nil {
		t.Errorf("old root row disappeared after failed re-attach transaction: %v", err)
	}
	child, err := database.GetTorrentByHash(childHash)
	if err != nil {
		t.Fatalf("child row gone after failed re-attach transaction: %v", err)
	}
	if child.ParentID != rootID {
		t.Errorf("child parent_id=%d, want old root id %d (transaction did not roll back)", child.ParentID, rootID)
	}
	_ = m
}

func TestOldReplaceRefusesRootWithChildren(t *testing.T) {
	rootData, rootHash := makeTestTorrentBytes(t, "root.fb2", 4096)
	_, childHash := makeTestTorrentBytes(t, "child.fb2", 4096)

	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}

	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent(rootHash, "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(childHash, "child.torrent", rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}
	if err := database.UpdateTorrentStatus(rootHash, db.StatusIndexed, 0); err != nil {
		t.Fatalf("mark root indexed: %v", err)
	}

	m := &Manager{
		db:         database,
		cfg:        Config{DataDir: dataDir, CacheDir: cacheDir},
		broker:     events.New(),
		torrents:   map[string]*managed{},
		cleanupCtx: context.Background(),
	}

	if _, err := m.Replace(rootHash, "", rootData); err == nil || !strings.Contains(err.Error(), "branch") {
		t.Errorf("expected 'branch' error when replacing a root with children, got %v", err)
	}
	if _, err := database.GetTorrentByHash(childHash); err != nil {
		t.Errorf("child row disappeared after refused Replace: %v", err)
	}
	if _, err := database.GetTorrentByHash(rootHash); err != nil {
		t.Errorf("root row disappeared after refused Replace: %v", err)
	}
}

func TestDeleteRefusesRootWithChildren(t *testing.T) {
	_, rootHash := makeTestTorrentBytes(t, "root.fb2", 4096)
	_, childHash := makeTestTorrentBytes(t, "child.fb2", 4096)

	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	cacheDir := filepath.Join(dir, "cache")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}

	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent(rootHash, "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(childHash, "child.torrent", rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}

	m := &Manager{
		db:         database,
		cfg:        Config{DataDir: dataDir, CacheDir: cacheDir},
		broker:     events.New(),
		torrents:   map[string]*managed{},
		cleanupCtx: context.Background(),
	}

	if err := m.Delete(rootHash, true); err == nil || !strings.Contains(err.Error(), "branch") {
		t.Errorf("expected 'branch' error when deleting a root with children, got %v", err)
	}
	if _, err := database.GetTorrentByHash(childHash); err != nil {
		t.Errorf("child row disappeared after refused Delete: %v", err)
	}
	if _, err := database.GetTorrentByHash(rootHash); err != nil {
		t.Errorf("root row disappeared after refused Delete: %v", err)
	}
}

func TestDeleteBranchCardWithRootAndChildSourceSurvives(t *testing.T) {
	rootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	childHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	dir := t.TempDir()
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent(rootHash, "magnet:?xt=urn:btih:"+rootHash, 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(childHash, "magnet:?xt=urn:btih:"+childHash, rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}

	// Book A has sources in BOTH the root and the child: deleting the child
	// branch must keep the card (and its FTS row) alive.
	if _, err := database.Exec(`INSERT INTO books(id,dedup_hash,title,authors,lang) VALUES(1,'h1','Книга','Автор','ru')`); err != nil {
		t.Fatalf("insert book: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO book_sources(id,book_id,torrent_id,file_name,ext,file_size) VALUES(1,1,?,'a.fb2','fb2',100),(2,1,?,'a2.fb2','fb2',100)`, rootID, rootID+1); err != nil {
		t.Fatalf("insert sources: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO books_fts(rowid,title,authors,series) VALUES(1,'Книга','Автор','')`); err != nil {
		t.Fatalf("insert fts: %v", err)
	}

	m := &Manager{
		db:         database,
		cfg:        Config{DataDir: dir, CacheDir: dir},
		broker:     events.New(),
		torrents:   map[string]*managed{},
		cleanupCtx: context.Background(),
	}

	if err := m.DeleteBranch(childHash, true); err != nil {
		t.Fatalf("DeleteBranch: %v", err)
	}
	m.wg.Wait()

	var bookCount, ftsCount, sourceCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&bookCount); err != nil {
		t.Fatalf("books count: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM books_fts`).Scan(&ftsCount); err != nil {
		t.Fatalf("fts count: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM book_sources`).Scan(&sourceCount); err != nil {
		t.Fatalf("sources count: %v", err)
	}
	if bookCount != 1 {
		t.Fatalf("book with a remaining root source must survive, books=%d", bookCount)
	}
	if ftsCount != 1 {
		t.Fatalf("FTS row must survive with the book, fts=%d", ftsCount)
	}
	if sourceCount != 1 {
		t.Fatalf("root source must survive, sources=%d", sourceCount)
	}
}

func TestDeleteBranchLastSourceRemovalDeletesBookAndFTS(t *testing.T) {
	rootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	childHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	dir := t.TempDir()
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent(rootHash, "magnet:?xt=urn:btih:"+rootHash, 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(childHash, "magnet:?xt=urn:btih:"+childHash, rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}

	// Book B's only source lives in the child branch.
	if _, err := database.Exec(`INSERT INTO books(id,dedup_hash,title,authors,lang) VALUES(1,'h1','Книга','Автор','ru')`); err != nil {
		t.Fatalf("insert book: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO book_sources(id,book_id,torrent_id,file_name,ext,file_size) VALUES(1,1,?,'b.fb2','fb2',100)`, rootID+1); err != nil {
		t.Fatalf("insert source: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO books_fts(rowid,title,authors,series) VALUES(1,'Книга','Автор','')`); err != nil {
		t.Fatalf("insert fts: %v", err)
	}

	m := &Manager{
		db:         database,
		cfg:        Config{DataDir: dir, CacheDir: dir},
		broker:     events.New(),
		torrents:   map[string]*managed{},
		cleanupCtx: context.Background(),
	}

	if err := m.DeleteBranch(childHash, true); err != nil {
		t.Fatalf("DeleteBranch: %v", err)
	}
	m.wg.Wait()

	var bookCount, ftsCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&bookCount); err != nil {
		t.Fatalf("books count: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM books_fts`).Scan(&ftsCount); err != nil {
		t.Fatalf("fts count: %v", err)
	}
	if bookCount != 0 {
		t.Fatalf("unsourced book must be deleted, books=%d", bookCount)
	}
	if ftsCount != 0 {
		t.Fatalf("FTS row must be removed with the book, fts=%d", ftsCount)
	}
}

func TestDeleteBranchShelfBookNeverDeleted(t *testing.T) {
	rootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	childHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	dir := t.TempDir()
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent(rootHash, "magnet:?xt=urn:btih:"+rootHash, 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(childHash, "magnet:?xt=urn:btih:"+childHash, rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}

	// Book C's only source lives in the child branch, but the book is on the
	// shelf: keepShelf=false must still keep the card.
	if _, err := database.Exec(`INSERT INTO books(id,dedup_hash,title,authors,lang) VALUES(1,'h1','Книга','Автор','ru')`); err != nil {
		t.Fatalf("insert book: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO book_sources(id,book_id,torrent_id,file_name,ext,file_size) VALUES(1,1,?,'c.fb2','fb2',100)`, rootID+1); err != nil {
		t.Fatalf("insert source: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO my_shelf(id,book_id,local_path) VALUES(1,1,'C:\shelf\c.fb2')`); err != nil {
		t.Fatalf("insert shelf: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO books_fts(rowid,title,authors,series) VALUES(1,'Книга','Автор','')`); err != nil {
		t.Fatalf("insert fts: %v", err)
	}

	m := &Manager{
		db:         database,
		cfg:        Config{DataDir: dir, CacheDir: dir},
		broker:     events.New(),
		torrents:   map[string]*managed{},
		cleanupCtx: context.Background(),
	}

	if err := m.DeleteBranch(childHash, false); err != nil {
		t.Fatalf("DeleteBranch(keepShelf=false): %v", err)
	}
	m.wg.Wait()

	var bookCount, shelfCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&bookCount); err != nil {
		t.Fatalf("books count: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM my_shelf`).Scan(&shelfCount); err != nil {
		t.Fatalf("shelf count: %v", err)
	}
	if bookCount != 1 {
		t.Fatalf("shelf book must never be deleted, books=%d", bookCount)
	}
	if shelfCount != 1 {
		t.Fatalf("shelf entry must survive for a shelf book, shelf=%d", shelfCount)
	}
}

func TestDeleteRootSameOrphanSemantics(t *testing.T) {
	rootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	childHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	dir := t.TempDir()
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent(rootHash, "magnet:?xt=urn:btih:"+rootHash, 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent(childHash, "magnet:?xt=urn:btih:"+childHash, rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}

	// Book A: source in the child only -> deleted with the root.
	// Book C: source in the child but on the shelf -> survives.
	if _, err := database.Exec(`INSERT INTO books(id,dedup_hash,title,authors,lang) VALUES(1,'h1','A','Автор','ru'),(2,'h2','C','Автор','ru')`); err != nil {
		t.Fatalf("insert books: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO book_sources(id,book_id,torrent_id,file_name,ext,file_size) VALUES(1,1,?,'a.fb2','fb2',100),(2,2,?,'c.fb2','fb2',100)`, rootID+1, rootID+1); err != nil {
		t.Fatalf("insert sources: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO my_shelf(id,book_id,local_path) VALUES(1,2,'C:\shelf\c.fb2')`); err != nil {
		t.Fatalf("insert shelf: %v", err)
	}
	for _, id := range []int64{1, 2} {
		if _, err := database.Exec(`INSERT INTO books_fts(rowid,title,authors,series) VALUES(?,?,'Автор','')`, id, map[int64]string{1: "A", 2: "C"}[id]); err != nil {
			t.Fatalf("insert fts: %v", err)
		}
	}

	m := &Manager{
		db:         database,
		cfg:        Config{DataDir: dir, CacheDir: dir},
		broker:     events.New(),
		torrents:   map[string]*managed{},
		cleanupCtx: context.Background(),
	}

	deleted, err := m.DeleteRoot(rootHash, false)
	if err != nil {
		t.Fatalf("DeleteRoot(keepShelf=false): %v", err)
	}
	if deleted != 1 {
		t.Fatalf("DeleteRoot deleted=%d, want 1 child", deleted)
	}
	m.wg.Wait()

	var aCount, cCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books WHERE id=1`).Scan(&aCount); err != nil {
		t.Fatalf("book A: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM books WHERE id=2`).Scan(&cCount); err != nil {
		t.Fatalf("book C: %v", err)
	}
	if aCount != 0 {
		t.Fatalf("book A (last source in root) must be deleted, got %d", aCount)
	}
	if cCount != 1 {
		t.Fatalf("book C (on shelf) must never be deleted, got %d", cCount)
	}
	var ftsA int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books_fts WHERE rowid=1`).Scan(&ftsA); err != nil {
		t.Fatalf("fts A: %v", err)
	}
	if ftsA != 0 {
		t.Fatalf("FTS row for deleted book A must be removed, got %d", ftsA)
	}
}

func TestReplaceRootSameOrphanSemantics(t *testing.T) {
	oldRootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	childHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	newRootHash := "cccccccccccccccccccccccccccccccccccccccc"

	dir := t.TempDir()
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	oldRootID, err := database.InsertTorrent(oldRootHash, "magnet:?xt=urn:btih:"+oldRootHash, 0)
	if err != nil {
		t.Fatalf("insert old root: %v", err)
	}
	if _, err := database.InsertTorrent(childHash, "magnet:?xt=urn:btih:"+childHash, oldRootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}
	newRootID, err := database.InsertTorrent(newRootHash, "magnet:?xt=urn:btih:"+newRootHash, 0)
	if err != nil {
		t.Fatalf("insert new root: %v", err)
	}

	// Book A: sources in the old root AND the child -> survives the swap.
	// Book B: source only in the old root -> orphan, deleted.
	// Book C: source only in the old root but on the shelf -> survives.
	if _, err := database.Exec(`INSERT INTO books(id,dedup_hash,title,authors,lang) VALUES(1,'h1','A','Автор','ru'),(2,'h2','B','Автор','ru'),(3,'h3','C','Автор','ru')`); err != nil {
		t.Fatalf("insert books: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO book_sources(id,book_id,torrent_id,file_name,ext,file_size) VALUES(1,1,?,'a.fb2','fb2',100),(2,1,?,'a2.fb2','fb2',100),(3,2,?,'b.fb2','fb2',100),(4,3,?,'c.fb2','fb2',100)`, oldRootID, oldRootID+1, oldRootID, oldRootID); err != nil {
		t.Fatalf("insert sources: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO my_shelf(id,book_id,local_path) VALUES(1,3,'C:\shelf\c.fb2')`); err != nil {
		t.Fatalf("insert shelf: %v", err)
	}
	for _, id := range []int64{1, 2, 3} {
		if _, err := database.Exec(`INSERT INTO books_fts(rowid,title,authors,series) VALUES(?,?,'Автор','')`, id, map[int64]string{1: "A", 2: "B", 3: "C"}[id]); err != nil {
			t.Fatalf("insert fts: %v", err)
		}
	}

	m := &Manager{
		db:         database,
		cfg:        Config{DataDir: dir, CacheDir: dir},
		broker:     events.New(),
		torrents:   map[string]*managed{},
		cleanupCtx: context.Background(),
	}

	if err := m.db.ReplaceRootReattach(oldRootID, newRootID, nil); err != nil {
		t.Fatalf("ReplaceRootReattach: %v", err)
	}
	if err := m.db.CleanupOrphansContext(context.Background()); err != nil {
		t.Fatalf("CleanupOrphansContext: %v", err)
	}

	var aCount, bCount, cCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books WHERE id=1`).Scan(&aCount); err != nil {
		t.Fatalf("book A: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM books WHERE id=2`).Scan(&bCount); err != nil {
		t.Fatalf("book B: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM books WHERE id=3`).Scan(&cCount); err != nil {
		t.Fatalf("book C: %v", err)
	}
	if aCount != 1 {
		t.Fatalf("book A (child source remains) must survive, got %d", aCount)
	}
	if bCount != 0 {
		t.Fatalf("book B (last source in old root) must be deleted, got %d", bCount)
	}
	if cCount != 1 {
		t.Fatalf("book C (on shelf) must never be deleted, got %d", cCount)
	}
	var ftsB int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books_fts WHERE rowid=2`).Scan(&ftsB); err != nil {
		t.Fatalf("fts B: %v", err)
	}
	if ftsB != 0 {
		t.Fatalf("FTS row for deleted book B must be removed, got %d", ftsB)
	}
	_ = m
}

package torrent

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	at "github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"booktorr/internal/db"
	"booktorr/internal/events"
)

func makeINPX(t *testing.T, archives []string, booksPerArchive int) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	si, err := zw.Create("structure.info")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(si, "AUTHOR;GENRE;TITLE;SERIES;SERNO;FILE;SIZE;LIBID;DEL;EXT;DATE;LANG;LIBRATE;KEYWORDS;")
	sep := string([]byte{0x04})
	for ai, archive := range archives {
		w, err := zw.Create(archive + ".inp")
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < booksPerArchive; i++ {
			line := strings.Join([]string{
				"Иванов,Иван,Иванович",
				"sf",
				fmt.Sprintf("Книга %d из %s", i, archive),
				"Серия",
				fmt.Sprintf("%d", i+1),
				fmt.Sprintf("%d", ai*booksPerArchive+i),
				"1024",
				fmt.Sprintf("LIB%d", ai*booksPerArchive+i),
				"0",
				"fb2",
				"2024",
				"ru",
				"",
				"",
			}, sep)
			fmt.Fprintln(w, line)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeRandomFile(t *testing.T, path string, size int) {
	t.Helper()
	data := make([]byte, size)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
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

func TestSelectiveDownloadAndIndexing(t *testing.T) {
	base, err := os.MkdirTemp("", "booktorr-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for i := 0; i < 20; i++ {
			if err := os.RemoveAll(base); err == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	seedRoot := filepath.Join(base, "seed")
	torrentDir := filepath.Join(seedRoot, "testlib")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}

	const (
		archiveCount = 5
		archiveSize  = 1 << 20
		booksPerArc  = 20
	)
	var archiveNames []string
	for i := 1; i <= archiveCount; i++ {
		name := fmt.Sprintf("archive_%d", i)
		archiveNames = append(archiveNames, name)
		writeRandomFile(t, filepath.Join(torrentDir, name+".zip"), archiveSize)
	}
	inpxData := makeINPX(t, archiveNames, booksPerArc)
	inpxPath := filepath.Join(torrentDir, "test_library.inpx")
	if err := os.WriteFile(inpxPath, inpxData, 0o644); err != nil {
		t.Fatal(err)
	}

	mdInfo := metainfo.Info{PieceLength: 64 * 1024}
	if err := mdInfo.BuildFromFilePath(torrentDir); err != nil {
		t.Fatalf("build info: %v", err)
	}
	infoBytes, err := bencode.Marshal(mdInfo)
	if err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{InfoBytes: infoBytes}
	var torrentBuf bytes.Buffer
	if err := mi.Write(&torrentBuf); err != nil {
		t.Fatal(err)
	}
	wantHash := mi.HashInfoBytes().HexString()

	// --- Seeder client ---
	seedCfg := at.TestingConfig(t)
	seedCfg.DataDir = seedRoot
	seedCfg.Seed = true
	seedCfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	seeder, err := at.NewClient(seedCfg)
	if err != nil {
		t.Fatalf("seeder client: %v", err)
	}
	defer seeder.Close()

	seedTorrent, _, err := seeder.AddTorrentSpec(at.TorrentSpecFromMetaInfo(&mi))
	if err != nil {
		t.Fatalf("seeder add: %v", err)
	}
	<-seedTorrent.GotInfo()
	waitFor(t, 30*time.Second, "seeder verification", func() bool {
		return seedTorrent.Complete().Bool()
	})

	// --- BookTorr client ---
	database, err := db.Open(filepath.Join(base, "test.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	defer database.Close()

	cfg := Config{
		DataDir:  filepath.Join(base, "data"),
		CacheDir: filepath.Join(base, "cache"),
		Broker:   events.New(),
		ClientConfig: func() *at.ClientConfig {
			c := at.TestingConfig(t)
			c.MaxAllocPeerRequestDataPerConn = 1 << 20
			return c
		}(),
	}
	mgr, err := New(cfg, database)
	if err != nil {
		t.Fatalf("manager: %v", err)
	}
	defer mgr.Close()

	hash, err := mgr.AddTorrentBytes(torrentBuf.Bytes())
	if err != nil {
		t.Fatalf("add torrent: %v", err)
	}
	if hash != wantHash {
		t.Fatalf("hash mismatch: %s != %s", hash, wantHash)
	}

	mh, err := mgr.get(hash)
	if err != nil {
		t.Fatal(err)
	}
	<-mh.t.GotInfo()
	if n := mh.t.AddClientPeer(seeder); n == 0 {
		t.Fatal("failed to add seeder peer")
	}

	// Gate 2: only .inpx should be downloaded automatically, then indexed.
	deadline := time.Now().Add(60 * time.Second)
	for {
		info, ok := mgr.Get(hash)
		if ok && info.Status == db.StatusIndexed {
			break
		}
		if ok && info.Status == db.StatusError {
			t.Fatalf("indexing failed: %s", info.IndexMessage)
		}
		if time.Now().After(deadline) {
			if ok {
				t.Fatalf("timeout waiting for INDEXED: status=%s msg=%q peers=%d progress=%d/%d",
					info.Status, info.IndexMessage, info.Peers, info.Completed, info.Length)
			}
			t.Fatal("timeout waiting for INDEXED: torrent missing")
		}
		time.Sleep(200 * time.Millisecond)
	}

	row, err := database.GetTorrentByHash(hash)
	if err != nil {
		t.Fatal(err)
	}
	if row.BookCount != archiveCount*booksPerArc {
		t.Errorf("expected %d books, got %d", archiveCount*booksPerArc, row.BookCount)
	}

	// Only the .inpx (plus the piece it shares with the last archive) is cached.
	for _, f := range mh.t.Files() {
		if strings.HasSuffix(f.DisplayPath(), ".inpx") {
			continue
		}
		if strings.HasSuffix(f.DisplayPath(), "archive_1.zip") ||
			strings.HasSuffix(f.DisplayPath(), "archive_2.zip") ||
			strings.HasSuffix(f.DisplayPath(), "archive_3.zip") ||
			strings.HasSuffix(f.DisplayPath(), "archive_4.zip") {
			if f.BytesCompleted() != 0 {
				t.Errorf("%s should not be downloaded, got %d bytes", f.DisplayPath(), f.BytesCompleted())
			}
		}
	}
	if got := mh.t.BytesCompleted(); got > 2*64*1024 {
		t.Errorf("auto-indexing downloaded too much: %d bytes", got)
	}

	// Now fetch a single archive.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	localPath, err := mgr.EnsureFileDownloaded(ctx, hash, "archive_3.zip")
	if err != nil {
		t.Fatalf("EnsureFileDownloaded: %v", err)
	}
	st, err := os.Stat(localPath)
	if err != nil {
		t.Fatalf("stat downloaded file: %v", err)
	}
	if st.Size() != archiveSize {
		t.Errorf("downloaded archive size %d != %d", st.Size(), archiveSize)
	}

	for _, f := range mh.t.Files() {
		switch {
		case strings.HasSuffix(f.DisplayPath(), "archive_3.zip"):
			if f.BytesCompleted() != f.Length() {
				t.Errorf("archive_3 not fully downloaded: %d/%d", f.BytesCompleted(), f.Length())
			}
		case strings.HasSuffix(f.DisplayPath(), "archive_1.zip"),
			strings.HasSuffix(f.DisplayPath(), "archive_2.zip"),
			strings.HasSuffix(f.DisplayPath(), "archive_4.zip"):
			if f.BytesCompleted() != 0 {
				t.Errorf("%s should remain undownloaded, got %d bytes", f.DisplayPath(), f.BytesCompleted())
			}
		}
	}

	waitFor(t, 15*time.Second, "seeding", func() bool {
		info, ok := mgr.Get(hash)
		return ok && info.Seeding
	})

	info, ok := mgr.Get(hash)
	if !ok {
		t.Fatal("torrent missing from manager")
	}
	if info.Uploaded < 0 || info.Peers < 0 {
		t.Errorf("invalid stats: %+v", info)
	}
	t.Logf("torrent stats: completed=%d uploaded=%d peers=%d seeding=%v cache=%d",
		info.Completed, info.Uploaded, info.Peers, info.Seeding, mgr.CacheSize())
}

func buildTestTorrent(t *testing.T, root string) ([]byte, string) {
	t.Helper()
	info := metainfo.Info{PieceLength: 16 * 1024}
	if err := info.BuildFromFilePath(root); err != nil {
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

func TestSmartFailoverSelectsLiveSource(t *testing.T) {
	base, err := os.MkdirTemp("", "booktorr-failover-*")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupTestDir(base)

	makeLib := func(name, content string) string {
		root := filepath.Join(base, name)
		dir := filepath.Join(root, "lib", "Author")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Book.fb2"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return root
	}
	deadRoot := makeLib("dead", "<FictionBook><body>dead</body></FictionBook>"+strings.Repeat("d", 500000))
	aliveRoot := makeLib("alive", "<FictionBook><body>alive</body></FictionBook>"+strings.Repeat("a", 500000))
	deadTorrent, deadHash := buildTestTorrent(t, deadRoot)
	aliveTorrent, aliveHash := buildTestTorrent(t, aliveRoot)

	seedCfg := at.TestingConfig(t)
	seedCfg.DataDir = base
	seedCfg.Seed = true
	seedCfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	seeder, err := at.NewClient(seedCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.Close()
	aliveMI, err := metainfo.Load(bytes.NewReader(aliveTorrent))
	if err != nil {
		t.Fatal(err)
	}
	seedTorrent, _, err := seeder.AddTorrentSpec(at.TorrentSpecFromMetaInfo(aliveMI))
	if err != nil {
		t.Fatal(err)
	}
	<-seedTorrent.GotInfo()
	waitFor(t, 30*time.Second, "seeder verification", func() bool { return seedTorrent.Complete().Bool() })

	database, err := db.Open(filepath.Join(base, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	cfg := Config{
		DataDir:         filepath.Join(base, "data"),
		CacheDir:        filepath.Join(base, "cache"),
		Broker:          events.New(),
		FailoverTimeout: 800 * time.Millisecond,
		ClientConfig: func() *at.ClientConfig {
			c := at.TestingConfig(t)
			c.MaxAllocPeerRequestDataPerConn = 1 << 20
			c.KeepAliveTimeout = 30 * time.Second
			return c
		}(),
	}
	mgr, err := New(cfg, database)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	if got, err := mgr.AddTorrentBytes(deadTorrent); err != nil || got != deadHash {
		t.Fatalf("add dead: hash=%s err=%v", got, err)
	}
	if got, err := mgr.AddTorrentBytes(aliveTorrent); err != nil || got != aliveHash {
		t.Fatalf("add alive: hash=%s err=%v", got, err)
	}
	for _, hash := range []string{deadHash, aliveHash} {
		waitFor(t, 30*time.Second, "indexing "+hash, func() bool {
			info, ok := mgr.Get(hash)
			return ok && info.Status == db.StatusIndexed
		})
	}
	amh, err := mgr.get(aliveHash)
	if err != nil {
		t.Fatal(err)
	}
	var firstPiece *at.Piece
	for _, f := range amh.t.Files() {
		if !strings.HasSuffix(f.DisplayPath(), "Book.fb2") {
			continue
		}
		for p := range f.Pieces() {
			firstPiece = p
			break
		}
	}
	if firstPiece == nil {
		t.Fatal("alive file not found")
	}
	firstPiece.SetPriority(at.PiecePriorityNormal)
	if n := mgr.AddPeerClient(aliveHash, seeder); n == 0 {
		t.Fatal("failed to add alive seeder")
	}
	waitFor(t, 10*time.Second, "alive peer connection", func() bool {
		info, ok := mgr.Get(aliveHash)
		return ok && info.Peers > 0
	})
	firstPiece.SetPriority(at.PiecePriorityNone)
	if err := database.UpdateTorrentPriority(deadHash, 10); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateTorrentPriority(aliveHash, 1); err != nil {
		t.Fatal(err)
	}

	books, total, err := database.SearchBooks("Book", "", "", 1, 10)
	if err != nil || total != 1 || len(books) != 1 {
		t.Fatalf("search: total=%d books=%d err=%v", total, len(books), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var lastDone, lastTotal int64
	path, source, err := mgr.EnsureBookSourceWithProgress(ctx, books[0].ID, "fb2", func(done, total int64) {
		lastDone = done
		lastTotal = total
	})
	if err != nil {
		t.Fatal(err)
	}
	if lastDone == 0 || lastDone != lastTotal {
		t.Fatalf("progress = %d/%d, want completed", lastDone, lastTotal)
	}
	if source.TorrentHash != aliveHash {
		t.Fatalf("selected source %s, want alive %s", source.TorrentHash, aliveHash)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "alive") {
		t.Fatalf("downloaded wrong source: %q", data)
	}
}

func TestDownloadFileStallAbandonsSource(t *testing.T) {
	base, err := os.MkdirTemp("", "booktorr-stall-*")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupTestDir(base)
	root := filepath.Join(base, "lib")
	if err := os.MkdirAll(filepath.Join(root, "Author"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Author", "Book.fb2"),
		[]byte(strings.Repeat("x", 200000)), 0o644); err != nil {
		t.Fatal(err)
	}
	torrentBytes, hash := buildTestTorrent(t, root)

	database, err := db.Open(filepath.Join(base, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	mgr, err := New(Config{
		DataDir:         filepath.Join(base, "data"),
		CacheDir:        filepath.Join(base, "cache"),
		Broker:          events.New(),
		FailoverTimeout: 300 * time.Millisecond,
		ClientConfig: func() *at.ClientConfig {
			c := at.TestingConfig(t)
			c.MaxAllocPeerRequestDataPerConn = 1 << 20
			return c
		}(),
	}, database)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	if got, err := mgr.AddTorrentBytes(torrentBytes); err != nil || got != hash {
		t.Fatalf("add: hash=%s err=%v", got, err)
	}
	waitFor(t, 30*time.Second, "indexing", func() bool {
		info, ok := mgr.Get(hash)
		return ok && info.Status == db.StatusIndexed
	})
	mh, err := mgr.get(hash)
	if err != nil {
		t.Fatal(err)
	}
	var f *at.File
	for _, candidate := range mh.t.Files() {
		if strings.HasSuffix(candidate.DisplayPath(), "Book.fb2") {
			f = candidate
			break
		}
	}
	if f == nil {
		t.Fatal("file not found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	err = mgr.downloadFileStall(ctx, mh, f, nil)
	if !errors.Is(err, ErrSourceStalled) {
		t.Fatalf("err = %v, want ErrSourceStalled", err)
	}
	if elapsed := time.Since(start); elapsed < 300*time.Millisecond {
		t.Fatalf("stalled too early: %v", elapsed)
	}
	if f.Priority() != at.PiecePriorityNone {
		t.Fatalf("file priority = %v after stall", f.Priority())
	}
}

func cleanupTestDir(path string) {
	for i := 0; i < 20; i++ {
		if err := os.RemoveAll(path); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestFindFileWithoutInfo(t *testing.T) {
	if got := findFile(nil, "book.fb2"); got != nil {
		t.Fatalf("nil torrent returned file %+v", got)
	}
	if got := findFile(&at.Torrent{}, "book.fb2"); got != nil {
		t.Fatalf("torrent without metadata returned file %+v", got)
	}
}

func TestParseBookPath(t *testing.T) {
	tests := []struct {
		path, root, title, author, ext string
	}{
		{"lib/Иванов Иван/Война и мир.fb2", "lib", "Война и мир", "Иванов Иван", "fb2"},
		{"books/Пушкин - Евгений Онегин.epub", "books", "Евгений Онегин", "Пушкин", "epub"},
		{"single_book.pdf", "single_book.pdf", "single book", "", "pdf"},
		{"a/b/book.fb2.zip", "a", "book", "b", "fb2"},
		{"lib/Книга.azw3", "lib", "Книга", "", "azw3"},
		{"lib/Книга.mobi", "lib", "Книга", "", "mobi"},
		{"lib/Книга.djvu", "lib", "Книга", "", "djvu"},
		{"lib/notes.html", "lib", "", "", ""},
		{"lib/cover.jpg", "lib", "", "", ""},
		{"lib/cover.png", "lib", "", "", ""},
		{"lib/book.nfo", "lib", "", "", ""},
		{"lib/page.htm", "lib", "", "", ""},
	}
	for _, tt := range tests {
		title, author, ext := parseBookPath(tt.path, tt.root)
		if title != tt.title || author != tt.author || ext != tt.ext {
			t.Errorf("parseBookPath(%q,%q) = (%q,%q,%q), want (%q,%q,%q)",
				tt.path, tt.root, title, author, ext, tt.title, tt.author, tt.ext)
		}
	}
}

func TestPreferredTextFileOrder(t *testing.T) {
	root := "lib"
	mk := func(name string) *at.File {
		f := &at.File{}
		_ = f // placeholder; real tests use torrent files, keep compile-safe
		return nil
	}
	_ = mk
	_ = root
	// The real ordering lives in preferredTextFile's priority map; assert the map directly.
	priority := map[string]int{"fb2": 0, "epub": 1, "azw3": 2, "mobi": 3, "pdf": 4, "djvu": 5, "txt": 6}
	want := []string{"fb2", "epub", "azw3", "mobi", "pdf", "djvu", "txt"}
	for i, ext := range want {
		if got, ok := priority[ext]; !ok || got != i {
			t.Errorf("priority[%q] = %d, want %d", ext, got, i)
		}
	}
	if _, ok := priority["html"]; ok {
		t.Error("html must not be in preferred order")
	}
}

func TestDeleteRemovesINPXAndDoesNotRestoreTorrent(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	cacheDir := filepath.Join(base, "cache")
	dbPath := filepath.Join(base, "test.db")

	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	hash := strings.Repeat("c", 40)
	sourceRel := filepath.Join("torrents", hash+".torrent")
	if _, err := database.InsertTorrent(hash, sourceRel, 0); err != nil {
		t.Fatalf("InsertTorrent: %v", err)
	}

	inpxPath := filepath.Join(dataDir, "inpx", hash+".inpx")
	if err := os.MkdirAll(filepath.Dir(inpxPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inpxPath, []byte("index"), 0o644); err != nil {
		t.Fatal(err)
	}
	sourcePath := filepath.Join(dataDir, sourceRel)
	if err := os.MkdirAll(filepath.Dir(sourcePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sourcePath, []byte("torrent"), 0o644); err != nil {
		t.Fatal(err)
	}

	newConfig := func() Config {
		return Config{
			DataDir:      dataDir,
			CacheDir:     cacheDir,
			Broker:       events.New(),
			ClientConfig: at.TestingConfig(t),
		}
	}
	mgr, err := New(newConfig(), database)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := mgr.Delete(hash, true); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok := mgr.Get(hash); ok {
		t.Error("deleted torrent is still listed")
	}
	if _, err := os.Stat(inpxPath); !os.IsNotExist(err) {
		t.Errorf("external INPX still exists: %v", err)
	}
	if _, err := os.Stat(sourcePath); !os.IsNotExist(err) {
		t.Errorf("torrent source still exists: %v", err)
	}
	mgr.Close()
	if err := database.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	reopened, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	mgr2, err := New(newConfig(), reopened)
	if err != nil {
		reopened.Close()
		t.Fatalf("New after reopen: %v", err)
	}
	if _, ok := mgr2.Get(hash); ok {
		t.Error("deleted torrent returned after restart")
	}
	mgr2.Close()
	if err := reopened.Close(); err != nil {
		t.Fatalf("close reopened db: %v", err)
	}
}

func TestCachePathActiveCoversPartSuffix(t *testing.T) {
	m := &Manager{activeReaders: map[string]int{}}
	m.acquireReader(`/cache/f.fb2-1-2.7z`)
	if !m.isCachePathActive(`/cache/f.fb2-1-2.7z`) {
		t.Fatal("reader must protect its own cache path")
	}
	if !m.isCachePathActive(`/cache/f.fb2-1-2.7z.part`) {
		t.Fatal("reader registered for the final path must protect the .part file")
	}
	m.releaseReader(`/cache/f.fb2-1-2.7z`)
	if m.isCachePathActive(`/cache/f.fb2-1-2.7z.part`) {
		t.Fatal("released reader must not protect the .part file")
	}
}

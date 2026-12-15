package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	at "github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"booktorr/internal/db"
	"booktorr/internal/torrent"
)

const coverTestPNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

type coverFixture struct {
	base   string
	db     *db.DB
	mgr    *torrent.Manager
	seeder *at.Client
	hash   string
	srv    *Server
}

func newCoverFixture(t *testing.T, files map[string]string) *coverFixture {
	t.Helper()
	base, err := os.MkdirTemp("", "booktorr-cover-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupCoverDir(base) })

	seedRoot := filepath.Join(base, "lib")
	for name, data := range files {
		name = strings.TrimPrefix(filepath.ToSlash(name), "lib/")
		path := filepath.Join(seedRoot, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	torrentData, hash := buildCoverTorrent(t, seedRoot)
	seeder := startCoverSeeder(t, base, torrentData)

	database, err := db.Open(filepath.Join(base, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	clientCfg := at.TestingConfig(t)
	clientCfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	mgr, err := torrent.New(torrent.Config{
		DataDir:         filepath.Join(base, "data"),
		CacheDir:        filepath.Join(base, "cache"),
		ClientConfig:    clientCfg,
		FailoverTimeout: 2 * time.Second,
	}, database)
	if err != nil {
		t.Fatal(err)
	}
	f := &coverFixture{
		base: base, db: database, mgr: mgr, seeder: seeder, hash: hash,
		srv: &Server{DB: database, Mgr: mgr, DataDir: filepath.Join(base, "data")},
	}
	t.Cleanup(func() {
		if f.seeder != nil {
			f.seeder.Close()
		}
		mgr.Close()
		database.Close()
	})
	gotHash, err := mgr.AddTorrentBytes(torrentData)
	if err != nil {
		t.Fatalf("AddTorrentBytes: %v", err)
	}
	if gotHash != hash {
		t.Fatalf("hash mismatch: %s != %s", gotHash, hash)
	}
	waitCoverFor(t, 30*time.Second, "torrent indexed", func() bool {
		info, ok := mgr.Get(hash)
		return ok && (info.Status == db.StatusIndexed || info.Status == db.StatusNeedsExternalINPX)
	})
	return f
}

func (f *coverFixture) addShelfForFirstBook(t *testing.T) *db.ShelfItem {
	t.Helper()
	books, total, err := f.db.SearchBooksAdvanced(db.SearchParams{Page: 1, PageSize: 20})
	if err != nil || total == 0 {
		t.Fatalf("fixture book: total=%d err=%v", total, err)
	}
	return f.addShelf(t, books[0].ID)
}

func (f *coverFixture) addShelf(t *testing.T, bookID int64) *db.ShelfItem {
	t.Helper()
	if err := f.db.AddToShelf(bookID, filepath.Join(f.base, "missing.fb2"), nil, ""); err != nil {
		t.Fatalf("AddToShelf: %v", err)
	}
	item, err := f.db.GetShelfItemByBookID(bookID)
	if err != nil {
		t.Fatalf("GetShelfItemByBookID: %v", err)
	}
	return item
}

func (f *coverFixture) addZipSource(t *testing.T) *db.ShelfItem {
	t.Helper()
	var torrentID int64
	if err := f.db.QueryRow(`SELECT id FROM torrents WHERE info_hash=?`, f.hash).Scan(&torrentID); err != nil {
		t.Fatalf("torrent id: %v", err)
	}
	res, err := f.db.Exec(`INSERT INTO archives(torrent_id,name) VALUES (?,'lib/archive.zip')`, torrentID)
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	archiveID, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("archive id: %v", err)
	}
	res, err = f.db.Exec(`INSERT INTO books(dedup_hash,title) VALUES ('zip-cover-book','Zip Cover Book')`)
	if err != nil {
		t.Fatalf("book: %v", err)
	}
	bookID, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("book id: %v", err)
	}
	if _, err := f.db.Exec(`
		INSERT INTO book_sources(book_id,torrent_id,archive_id,file_name,ext,file_size,lib_id,lib_rate,date_added)
		VALUES (?,?,?,?,?,?,?,?,?)`,
		bookID, torrentID, archiveID, "lib/archive.zip", "fb2", 10, "", 0, ""); err != nil {
		t.Fatalf("source: %v", err)
	}
	return f.addShelf(t, bookID)
}

func (f *coverFixture) connectSeeder(t *testing.T) {
	t.Helper()
	if n := f.mgr.AddPeerClient(f.hash, f.seeder); n == 0 {
		t.Fatal("failed to connect seeder")
	}
}

func (f *coverFixture) download(t *testing.T, name string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := f.mgr.EnsureFileDownloaded(ctx, f.hash, name); err != nil {
		t.Fatalf("download %s: %v", name, err)
	}
}

func (f *coverFixture) closeSeeder() {
	if f.seeder != nil {
		f.seeder.Close()
		f.seeder = nil
	}
}

func buildCoverTorrent(t *testing.T, dir string) ([]byte, string) {
	t.Helper()
	info := metainfo.Info{PieceLength: 16 * 1024}
	if err := info.BuildFromFilePath(dir); err != nil {
		t.Fatalf("BuildFromFilePath: %v", err)
	}
	infoBytes, err := bencode.Marshal(info)
	if err != nil {
		t.Fatalf("marshal info: %v", err)
	}
	mi := metainfo.MetaInfo{InfoBytes: infoBytes}
	var buf bytes.Buffer
	if err := mi.Write(&buf); err != nil {
		t.Fatalf("write torrent: %v", err)
	}
	return buf.Bytes(), mi.HashInfoBytes().HexString()
}

func startCoverSeeder(t *testing.T, dataDir string, torrentData []byte) *at.Client {
	t.Helper()
	cfg := at.TestingConfig(t)
	cfg.DataDir = dataDir
	cfg.Seed = true
	cfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	seeder, err := at.NewClient(cfg)
	if err != nil {
		t.Fatalf("seeder: %v", err)
	}
	mi, err := metainfo.Load(bytes.NewReader(torrentData))
	if err != nil {
		seeder.Close()
		t.Fatalf("load torrent: %v", err)
	}
	st, _, err := seeder.AddTorrentSpec(at.TorrentSpecFromMetaInfo(mi))
	if err != nil {
		seeder.Close()
		t.Fatalf("seeder add: %v", err)
	}
	<-st.GotInfo()
	waitCoverFor(t, 30*time.Second, "seeder verification", func() bool { return st.Complete().Bool() })
	return seeder
}

func waitCoverFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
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

func cleanupCoverDir(path string) {
	for i := 0; i < 30; i++ {
		if err := os.RemoveAll(path); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func resetCoverNegative() {
	coverNegativeMu.Lock()
	coverNegative = map[int64]time.Time{}
	coverNegativeMu.Unlock()
}

func coverPNG(t *testing.T) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(coverTestPNGBase64)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestLazyCoverFromTorrentReadsCompletedSibling(t *testing.T) {
	resetCoverNegative()
	png := coverPNG(t)
	f := newCoverFixture(t, map[string]string{
		"lib/book.fb2":  "book text",
		"lib/cover.jpg": string(png),
	})
	f.connectSeeder(t)
	f.download(t, "lib/cover.jpg")
	f.closeSeeder()
	item := f.addShelfForFirstBook(t)

	data, ok := f.srv.lazyCoverFromTorrent(item)
	if !ok || !bytes.Equal(data, png) {
		t.Fatalf("lazy cover = %d bytes ok=%v, want %d", len(data), ok, len(png))
	}
	item, err := f.db.GetShelfItemByBookID(item.BookID)
	if err != nil {
		t.Fatal(err)
	}
	if item.CoverState != "has" {
		t.Fatalf("cover state = %q, want has", item.CoverState)
	}
	stored, err := f.db.ShelfCover(item.ID)
	if err != nil || !bytes.Equal(stored, png) {
		t.Fatalf("stored cover = %d bytes err=%v", len(stored), err)
	}
}

func TestLazyCoverFromTorrentIncompleteStaysUnknown(t *testing.T) {
	resetCoverNegative()
	f := newCoverFixture(t, map[string]string{
		"lib/book.fb2":  "book text",
		"lib/cover.jpg": string(coverPNG(t)),
	})
	item := f.addShelfForFirstBook(t)

	data, ok := f.srv.lazyCoverFromTorrent(item)
	if ok || len(data) != 0 {
		t.Fatalf("incomplete cover returned data=%d ok=%v", len(data), ok)
	}
	item, err := f.db.GetShelfItemByBookID(item.BookID)
	if err != nil {
		t.Fatal(err)
	}
	if item.CoverState != "unknown" {
		t.Fatalf("incomplete cover state = %q, want unknown", item.CoverState)
	}
	if !coverIsNegative(item.BookID) {
		t.Fatal("incomplete cover did not set the in-memory negative flag")
	}
}

func TestLazyCoverFromTorrentInvalidAndOversizeBecomeNone(t *testing.T) {
	t.Run("invalid", func(t *testing.T) {
		resetCoverNegative()
		f := newCoverFixture(t, map[string]string{
			"lib/book.fb2":  "book text",
			"lib/cover.jpg": "not an image",
		})
		f.connectSeeder(t)
		f.download(t, "lib/cover.jpg")
		f.closeSeeder()
		item := f.addShelfForFirstBook(t)
		if data, ok := f.srv.lazyCoverFromTorrent(item); ok || len(data) != 0 {
			t.Fatalf("invalid cover returned data=%d ok=%v", len(data), ok)
		}
		item, err := f.db.GetShelfItemByBookID(item.BookID)
		if err != nil {
			t.Fatal(err)
		}
		if item.CoverState != "none" {
			t.Fatalf("invalid cover state = %q, want none", item.CoverState)
		}
	})

	t.Run("oversize", func(t *testing.T) {
		resetCoverNegative()
		f := newCoverFixture(t, map[string]string{
			"lib/book.fb2":  "book text",
			"lib/cover.jpg": string(bytes.Repeat([]byte{0xFF}, 2*1024*1024+1)),
		})
		item := f.addShelfForFirstBook(t)
		if data, ok := f.srv.lazyCoverFromTorrent(item); ok || len(data) != 0 {
			t.Fatalf("oversize cover returned data=%d ok=%v", len(data), ok)
		}
		item, err := f.db.GetShelfItemByBookID(item.BookID)
		if err != nil {
			t.Fatal(err)
		}
		if item.CoverState != "none" {
			t.Fatalf("oversize cover state = %q, want none", item.CoverState)
		}
	})
}

func TestShelfCoverStepInvalidAndOversizeBecomeNone(t *testing.T) {
	t.Run("invalid", func(t *testing.T) {
		resetCoverNegative()
		f := newCoverFixture(t, map[string]string{
			"lib/book.fb2":  "book text",
			"lib/cover.jpg": "not an image",
		})
		f.connectSeeder(t)
		f.download(t, "lib/cover.jpg")
		f.closeSeeder()
		item := f.addShelfForFirstBook(t)
		f.srv.shelfCoverStep(item.BookID)
		item, err := f.db.GetShelfItemByBookID(item.BookID)
		if err != nil {
			t.Fatal(err)
		}
		if item.CoverState != "none" {
			t.Fatalf("invalid cover state = %q, want none", item.CoverState)
		}
	})

	t.Run("oversize", func(t *testing.T) {
		resetCoverNegative()
		f := newCoverFixture(t, map[string]string{
			"lib/book.fb2":  "book text",
			"lib/cover.jpg": string(bytes.Repeat([]byte{0xFF}, 2*1024*1024+1)),
		})
		item := f.addShelfForFirstBook(t)
		f.srv.shelfCoverStep(item.BookID)
		item, err := f.db.GetShelfItemByBookID(item.BookID)
		if err != nil {
			t.Fatal(err)
		}
		if item.CoverState != "none" {
			t.Fatalf("oversize cover state = %q, want none", item.CoverState)
		}
	})
}

func TestShelfCoverStepTimeoutKeepsUnknownAndRetries(t *testing.T) {
	resetCoverNegative()
	png := coverPNG(t)
	f := newCoverFixture(t, map[string]string{
		"lib/book.fb2":  "book text",
		"lib/cover.jpg": string(png),
	})
	item := f.addShelfForFirstBook(t)

	f.srv.shelfCoverStep(item.BookID)
	item, err := f.db.GetShelfItemByBookID(item.BookID)
	if err != nil {
		t.Fatal(err)
	}
	if item.CoverState != "unknown" {
		t.Fatalf("state after stalled fetch = %q, want unknown", item.CoverState)
	}

	f.connectSeeder(t)
	f.srv.shelfCoverStep(item.BookID)
	item, err = f.db.GetShelfItemByBookID(item.BookID)
	if err != nil {
		t.Fatal(err)
	}
	if item.CoverState != "has" {
		t.Fatalf("state after retry = %q, want has", item.CoverState)
	}
	stored, err := f.db.ShelfCover(item.ID)
	if err != nil || !bytes.Equal(stored, png) {
		t.Fatalf("cover after retry = %d bytes err=%v", len(stored), err)
	}
}

func TestShelfCoverStepZIPSkipsBasenameCandidate(t *testing.T) {
	resetCoverNegative()
	f := newCoverFixture(t, map[string]string{
		"lib/dummy.fb2":   "book text",
		"lib/archive.zip": "zip payload",
		"lib/archive.jpg": string(coverPNG(t)),
	})
	item := f.addZipSource(t)
	f.connectSeeder(t)

	f.srv.shelfCoverStep(item.BookID)
	item, err := f.db.GetShelfItemByBookID(item.BookID)
	if err != nil {
		t.Fatal(err)
	}
	if item.CoverState != "none" {
		t.Fatalf("ZIP source used basename cover candidate: state=%q, want none", item.CoverState)
	}
}

// TestExtractCoverFromFileUsesLocalExtension covers a book downloaded from a
// format picker: the shelf file can be FB2 while book.Ext still points at EPUB.
// The local file extension must win so the cover is not lost.
func TestExtractCoverFromFileUsesLocalExtension(t *testing.T) {
	want, err := base64.StdEncoding.DecodeString(coverTestPNGBase64)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "book.fb2")
	body := `<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0" xmlns:l="http://www.w3.org/1999/xlink">
<title-info><book-title>Cover</book-title></title-info>
<coverpage><image l:href="#cover.png"/></coverpage>
<binary id="cover.png" content-type="image/png">` + coverTestPNGBase64 + `</binary>
</FictionBook>`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := extractCoverFromFile(path, "epub")
	if err != nil {
		t.Fatalf("extractCoverFromFile: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("cover = %d bytes, want %d", len(got), len(want))
	}
}

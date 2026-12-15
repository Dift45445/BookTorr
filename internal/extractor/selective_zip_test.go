package extractor

import (
	"archive/zip"
	"bytes"
	"context"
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
	"booktorr/internal/torrent"
)

func makeSelectiveINPX(t *testing.T, archiveName, bookFile, title string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	si, err := zw.Create("structure.info")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(si, "AUTHOR;GENRE;TITLE;SERIES;SERNO;FILE;SIZE;LIBID;DEL;EXT;DATE;LANG;LIBRATE;KEYWORDS;")
	w, err := zw.Create(archiveName + ".inp")
	if err != nil {
		t.Fatal(err)
	}
	sep := string([]byte{0x04})
	fmt.Fprintln(w, strings.Join([]string{
		"Author", "sf", title, "Series", "1", bookFile, "1024", "LIB1", "0", "fb2", "2024", "ru", "", "",
	}, sep))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeSelectiveZip(t *testing.T, path string) (archiveSize int64) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	target := []byte(fb2XML("utf-8", "Selective ZIP Book", nil))

	const (
		// The archive only needs to be a little larger than
		// largeArchiveThreshold (30 MiB) to exercise selective extraction.
		fillerCount = 220
		fillerSize  = 144 * 1024
		targetAt    = 110
	)
	filler := bytes.Repeat([]byte("filler-data-"), fillerSize/12+1)
	for i := 0; i < fillerCount; i++ {
		if i == targetAt {
			w, err := zw.CreateHeader(&zip.FileHeader{Name: "12345.fb2", Method: zip.Store})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write(target); err != nil {
				t.Fatal(err)
			}
		}
		w, err := zw.CreateHeader(&zip.FileHeader{
			Name:   fmt.Sprintf("filler-%04d.bin", i),
			Method: zip.Store,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(filler[:fillerSize]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Size()
}

func buildSelectiveTorrent(t *testing.T, root string) ([]byte, string) {
	t.Helper()
	info := metainfo.Info{PieceLength: 256 * 1024}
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

func TestSelectiveZipExtractionFromLocalTorrent(t *testing.T) {
	base, err := os.MkdirTemp("", "booktorr-selective-*")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupSelective(t, base)
	seedRoot := filepath.Join(base, "seed")
	if err := os.MkdirAll(seedRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	const archiveName = "f.fb2-000001-000100"
	archivePath := filepath.Join(seedRoot, archiveName+".zip")
	archiveSize := makeSelectiveZip(t, archivePath)
	if archiveSize <= 30<<20 {
		t.Fatalf("test archive is too small: %d", archiveSize)
	}
	inpx := makeSelectiveINPX(t, archiveName, "12345", "Selective ZIP Book")
	if err := os.WriteFile(filepath.Join(seedRoot, "test.inpx"), inpx, 0o644); err != nil {
		t.Fatal(err)
	}
	torrentBytes, hash := buildSelectiveTorrent(t, seedRoot)

	seedCfg := at.TestingConfig(t)
	seedCfg.DataDir = base
	seedCfg.Seed = true
	seedCfg.MaxAllocPeerRequestDataPerConn = 1 << 20
	seeder, err := at.NewClient(seedCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.Close()
	mi, err := metainfo.Load(bytes.NewReader(torrentBytes))
	if err != nil {
		t.Fatal(err)
	}
	seedTorrent, _, err := seeder.AddTorrentSpec(at.TorrentSpecFromMetaInfo(mi))
	if err != nil {
		t.Fatal(err)
	}
	<-seedTorrent.GotInfo()
	waitForSelective(t, 30*time.Second, "seeder verification", func() bool {
		return seedTorrent.Complete().Bool()
	})

	database, err := db.Open(filepath.Join(base, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	mgr, err := torrent.New(torrent.Config{
		DataDir:         filepath.Join(base, "data"),
		CacheDir:        filepath.Join(base, "cache"),
		Broker:          events.New(),
		FailoverTimeout: 5 * time.Second,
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
		t.Fatalf("add torrent: hash=%s err=%v", got, err)
	}
	waitForSelective(t, 30*time.Second, "torrent metadata", func() bool {
		info, ok := mgr.Get(hash)
		return ok && info.Length > 0
	})
	if n := mgr.AddPeerClient(hash, seeder); n == 0 {
		t.Fatal("failed to add seeder peer")
	}
	waitForSelective(t, 60*time.Second, "indexing", func() bool {
		info, ok := mgr.Get(hash)
		return ok && info.Status == db.StatusIndexed
	})

	books, total, err := database.SearchBooks("Selective ZIP Book", "", "", 1, 10)
	if err != nil || total != 1 || len(books) != 1 {
		t.Fatalf("search: total=%d books=%d err=%v", total, len(books), err)
	}
	svc, err := NewService(database, mgr, filepath.Join(base, "books"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var progressCalls int
	item, err := svc.FetchWithProgress(ctx, books[0].ID, func(done, total int64) {
		progressCalls++
	})
	if err != nil {
		t.Fatalf("selective fetch: %v", err)
	}
	if item == nil {
		t.Fatal("nil shelf item")
	}
	data, err := os.ReadFile(item.LocalPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Selective ZIP Book") {
		t.Fatalf("extracted wrong book: %q", data)
	}
	if progressCalls == 0 {
		t.Error("expected progress callbacks")
	}

	info, ok := mgr.Get(hash)
	if !ok {
		t.Fatal("torrent missing")
	}
	limit := archiveSize / 4
	if info.Completed > limit {
		t.Fatalf("selective extraction downloaded %d bytes of %d (limit %d)", info.Completed, archiveSize, limit)
	}
	t.Logf("archive=%d bytes, torrent downloaded=%d bytes (%.2f%%), progress calls=%d",
		archiveSize, info.Completed, 100*float64(info.Completed)/float64(archiveSize), progressCalls)
}

func cleanupSelective(t *testing.T, path string) {
	t.Helper()
	for i := 0; i < 40; i++ {
		if err := os.RemoveAll(path); err == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	// Windows may keep the anacrolix file handles until the test process
	// exits. The next test run's janitor (internal/testutil) removes stale
	// booktorr-* directories, so this does not accumulate across runs.
	t.Logf("test directory left for the next run's janitor: %s", path)
}

func waitForSelective(t *testing.T, timeout time.Duration, what string, cond func() bool) {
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

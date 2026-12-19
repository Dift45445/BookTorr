package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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

func cachedAudioFiles(cacheDir string, needle string) []string {
	var out []string
	_ = filepath.WalkDir(cacheDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.Contains(name, needle) || strings.HasSuffix(strings.ToLower(name), ".part") {
			out = append(out, path)
		}
		return nil
	})
	return out
}

func TestStreamCacheSettings(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(filepath.Join(dataDir, "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	srv := httptest.NewServer(api.NewServer(database, nil, nil, events.New(), web.FS(), dataDir).Handler())
	defer srv.Close()

	var settings struct {
		StreamCacheMode     string `json:"stream_cache_mode"`
		StreamRAMLimitBytes int64  `json:"stream_ram_limit_bytes"`
		StreamRAMLimitMinMB int64  `json:"stream_ram_limit_min_mb"`
		StreamRAMLimitMaxMB int64  `json:"stream_ram_limit_max_mb"`
	}
	getJSON(t, srv.URL+"/api/settings", &settings)
	if settings.StreamCacheMode != torrent.StreamCacheModeRAM || settings.StreamRAMLimitBytes != torrent.StreamRAMCacheLimit ||
		settings.StreamRAMLimitMinMB != torrent.StreamRAMCacheMinMB || settings.StreamRAMLimitMaxMB != torrent.StreamRAMCacheMaxMB() {
		t.Fatalf("default stream cache settings = %+v", settings)
	}

	put := func(payload map[string]any) (int, string) {
		t.Helper()
		raw, _ := json.Marshal(payload)
		req, err := http.NewRequest(http.MethodPut, srv.URL+"/api/settings", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}

	if code, raw := put(map[string]any{"stream_cache_mode": "ssd"}); code != http.StatusBadRequest {
		t.Fatalf("invalid mode: code=%d body=%s", code, raw)
	}
	if code, raw := put(map[string]any{"stream_cache_mode": "disk"}); code != http.StatusOK {
		t.Fatalf("set disk: code=%d body=%s", code, raw)
	}
	getJSON(t, srv.URL+"/api/settings", &settings)
	if settings.StreamCacheMode != torrent.StreamCacheModeDisk {
		t.Fatalf("mode after PUT disk = %q", settings.StreamCacheMode)
	}
	stored, err := database.GetSetting("stream_cache_mode")
	if err != nil || stored != torrent.StreamCacheModeDisk {
		t.Fatalf("stored setting = %q err=%v", stored, err)
	}

	// RAM cache size is limited to 64..max MB (max = 512 on desktop, 256 on Android).
	maxMB := torrent.StreamRAMCacheMaxMB()
	for _, bad := range []int64{torrent.StreamRAMCacheMinMB - 1, maxMB + 1} {
		if code, raw := put(map[string]any{"stream_ram_limit_mb": bad}); code != http.StatusBadRequest {
			t.Fatalf("invalid ram limit %d: code=%d body=%s", bad, code, raw)
		}
	}
	if code, raw := put(map[string]any{"stream_ram_limit_mb": maxMB}); code != http.StatusOK {
		t.Fatalf("set ram limit max: code=%d body=%s", code, raw)
	}
	getJSON(t, srv.URL+"/api/settings", &settings)
	if settings.StreamRAMLimitBytes != maxMB<<20 {
		t.Fatalf("ram limit bytes = %d, want %d", settings.StreamRAMLimitBytes, maxMB<<20)
	}
	stored, err = database.GetSetting("stream_ram_limit_mb")
	if err != nil || stored != fmt.Sprint(maxMB) {
		t.Fatalf("stored ram limit = %q err=%v", stored, err)
	}
}

func TestAudioStreamRAMCacheLimitFromSettings(t *testing.T) {
	// Manager must pick up stream_ram_limit_mb at startup and allow changing
	// it at runtime without restart.
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	cacheDir := filepath.Join(base, "cache")
	for _, dir := range []string{dataDir, cacheDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	database, err := db.Open(filepath.Join(dataDir, "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.SetSetting("stream_ram_limit_mb", "192"); err != nil {
		t.Fatal(err)
	}
	mgr, err := torrent.New(torrent.Config{
		DataDir:      dataDir,
		CacheDir:     cacheDir,
		ClientConfig: at.TestingConfig(t),
	}, database)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	if got := mgr.RAMCacheLimitBytes(); got != 192<<20 {
		t.Fatalf("startup RAM limit = %d, want %d", got, 192<<20)
	}
	maxMB := torrent.StreamRAMCacheMaxMB()
	mgr.SetRAMCacheLimitMB(maxMB + 100) // clamped to platform max
	if got := mgr.RAMCacheLimitBytes(); got != maxMB<<20 {
		t.Fatalf("clamped RAM limit = %d, want %d", got, maxMB<<20)
	}
	mgr.SetRAMCacheLimitMB(1) // clamped to minimum 64 MB
	if got := mgr.RAMCacheLimitBytes(); got != torrent.StreamRAMCacheMinMB<<20 {
		t.Fatalf("min clamped RAM limit = %d, want %d", got, torrent.StreamRAMCacheMinMB<<20)
	}
}

func TestAudioStreamCacheRAMAndDisk(t *testing.T) {
	base, err := os.MkdirTemp("", "booktorr-stream-cache-*")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupDir(base)

	dataDir := filepath.Join(base, "data")
	cacheDir := filepath.Join(base, "cache")
	for _, dir := range []string{dataDir, cacheDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	seedRoot := filepath.Join(base, "seed")
	audioRoot := filepath.Join(seedRoot, "audio")
	bookDir := filepath.Join(audioRoot, "Иванов - Книга для прослушивания")
	if err := os.MkdirAll(bookDir, 0o755); err != nil {
		t.Fatal(err)
	}
	trackOne := bytes.Repeat([]byte("1"), 48*1024)
	trackTwo := bytes.Repeat([]byte("2"), 40*1024)
	if err := os.WriteFile(filepath.Join(bookDir, "01.mp3"), trackOne, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bookDir, "02.mp3"), trackTwo, 0o644); err != nil {
		t.Fatal(err)
	}
	torrentData, hash := buildTorrent(t, audioRoot)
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
		CacheDir:     cacheDir,
		Broker:       broker,
		ClientConfig: clientCfg,
	}, database)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	if got := mgr.StreamCacheMode(); got != torrent.StreamCacheModeRAM {
		t.Fatalf("default stream cache mode = %q, want %q", got, torrent.StreamCacheModeRAM)
	}
	shelfSvc, err := extractor.NewService(database, mgr, filepath.Join(dataDir, "my_books"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(api.NewServer(database, mgr, shelfSvc, broker, web.FS(), dataDir).Handler())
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
	if err != nil || total != 1 || len(books) != 1 {
		t.Fatalf("audio books: total=%d len=%d err=%v", total, len(books), err)
	}
	book := books[0]
	tracks, err := database.GetBookAudioTracks(book.ID)
	if err != nil || len(tracks) != 2 {
		t.Fatalf("tracks: %d err=%v", len(tracks), err)
	}

	// RAM mode: streaming the first chapter must not write payload files to
	// the disk cache, and the bytes must still be served correctly.
	resp, err := http.Get(fmt.Sprintf("%s/api/books/%d/audio/0", srv.URL, book.ID))
	if err != nil {
		t.Fatal(err)
	}
	body, readErr := io.ReadAll(resp.Body)
	resp.Body.Close()
	if readErr != nil || resp.StatusCode != http.StatusOK || !bytes.Equal(body, trackOne) {
		t.Fatalf("RAM stream: status=%d len=%d err=%v equal=%v", resp.StatusCode, len(body), readErr, bytes.Equal(body, trackOne))
	}
	waitFor(t, 10*time.Second, "RAM cache filled", func() bool { return mgr.RAMCacheBytes() > 0 })
	if files := cachedAudioFiles(cacheDir, "01.mp3"); len(files) > 0 {
		t.Fatalf("RAM streaming wrote audio payload to disk: %v", files)
	}
	if files := cachedAudioFiles(cacheDir, "02.mp3"); len(files) > 0 {
		t.Fatalf("RAM streaming touched another track on disk: %v", files)
	}

	// Explicit offline download after RAM streaming must flush/re-download the
	// chapter into real disk files instead of returning a missing path.
	localPath, err := mgr.EnsureFileDownloaded(context.Background(), hash, tracks[0].FileName)
	if err != nil {
		t.Fatalf("EnsureFileDownloaded after RAM stream: %v", err)
	}
	diskData, err := os.ReadFile(localPath)
	if err != nil || !bytes.Equal(diskData, trackOne) {
		t.Fatalf("disk copy after RAM stream: err=%v len=%d equal=%v", err, len(diskData), bytes.Equal(diskData, trackOne))
	}
	if files := cachedAudioFiles(cacheDir, "01.mp3"); len(files) == 0 {
		t.Fatalf("explicit download did not leave a disk cache file")
	}
	waitFor(t, 10*time.Second, "RAM cache drained after disk download", func() bool {
		return mgr.RAMCacheBytes() == 0
	})

	// Disk mode: the next chapter is streamed through torrent_cache again.
	mgr.SetStreamCacheMode(torrent.StreamCacheModeDisk)
	resp, err = http.Get(fmt.Sprintf("%s/api/books/%d/audio/1", srv.URL, book.ID))
	if err != nil {
		t.Fatal(err)
	}
	body, readErr = io.ReadAll(resp.Body)
	resp.Body.Close()
	if readErr != nil || resp.StatusCode != http.StatusOK || !bytes.Equal(body, trackTwo) {
		t.Fatalf("disk stream: status=%d len=%d err=%v equal=%v", resp.StatusCode, len(body), readErr, bytes.Equal(body, trackTwo))
	}
	waitFor(t, 10*time.Second, "disk cache file for chapter 2", func() bool {
		return len(cachedAudioFiles(cacheDir, "02.mp3")) > 0
	})
	if got := mgr.RAMCacheBytes(); got != 0 {
		t.Fatalf("disk streaming kept RAM bytes = %d", got)
	}
}

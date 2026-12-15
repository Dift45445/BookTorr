package torrent

import (
	"os"
	"path/filepath"
	"testing"
)

// TestPrepareCachePartDropsPreallocatedPlaceholder verifies that a stale
// non-sparse .part file (the case that filled the disk with a full archive
// size) is replaced by a genuinely sparse file instead of being kept.
func TestPrepareCachePartDropsPreallocatedPlaceholder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "archive.zip.part")
	const size = 65 << 20
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatalf("seed non-sparse .part: %v", err)
	}
	m := &Manager{cacheLimit: 512 << 20, activeReaders: map[string]int{}}
	if err := m.prepareCachePart(path, size); err != nil {
		t.Fatalf("prepareCachePart: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Size() != size {
		t.Fatalf("logical size = %d, want %d", info.Size(), size)
	}
	allocated, err := actualDiskSize(path)
	if err != nil {
		t.Fatalf("actualDiskSize: %v", err)
	}
	if allocated > 1<<20 {
		t.Fatalf("stale .part was not recreated sparse: allocated %d bytes", allocated)
	}
}

// TestCacheLimitBytesReflectsSetting keeps the hard cap observable in tests.
func TestCacheLimitBytesReflectsSetting(t *testing.T) {
	m := &Manager{}
	m.SetCacheLimitMB(7)
	if got := m.cacheLimitBytes(); got != 7<<20 {
		t.Fatalf("cacheLimitBytes = %d, want %d", got, int64(7<<20))
	}
}

// TestClearCacheRemovesOrphanPart covers the manual-clear path for cache files
// that are no longer present in the live torrent list: they must be truncated
// and counted, while the torrent client's piece database stays intact.
func TestClearCacheRemovesOrphanPart(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{cfg: Config{CacheDir: dir}, cacheLimit: 512 << 20, activeReaders: map[string]int{}}
	orphan := filepath.Join(dir, "old.index", "book.zip.part")
	if err := os.MkdirAll(filepath.Dir(orphan), 0o755); err != nil {
		t.Fatal(err)
	}
	const size = 3 << 20
	if err := os.WriteFile(orphan, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	bolt := filepath.Join(dir, ".torrent.bolt.db")
	if err := os.WriteFile(bolt, []byte("piece-db"), 0o644); err != nil {
		t.Fatal(err)
	}
	freed, cleared := m.ClearCache()
	if cleared < size {
		t.Fatalf("cleared = %d, want >= %d", cleared, int64(size))
	}
	if freed < size/2 {
		t.Fatalf("freed = %d, want most of %d", freed, int64(size))
	}
	info, err := os.Stat(orphan)
	if err != nil {
		t.Fatalf("orphan .part was removed instead of truncated: %v", err)
	}
	if info.Size() != 0 {
		t.Fatalf("orphan .part size = %d, want 0", info.Size())
	}
	if _, err := os.Stat(bolt); err != nil {
		t.Fatalf("piece database removed: %v", err)
	}
}

// TestClearCacheSparseLogicalVersusDisk verifies that a sparse .part reports
// the discarded logical data separately from the physical bytes it occupied.
func TestClearCacheSparseLogicalVersusDisk(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{cfg: Config{CacheDir: dir}, cacheLimit: 512 << 20, activeReaders: map[string]int{}}
	path := filepath.Join(dir, "fb2", "archive.zip.part")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	const logical = 64 << 20
	if err := ensureSparseFile(path, logical); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("data"), logical-4); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	freed, cleared := m.ClearCache()
	if cleared < logical-(1<<20) {
		t.Fatalf("cleared = %d, want about %d", cleared, int64(logical))
	}
	if freed >= cleared/2 {
		t.Fatalf("sparse .part should free far less than its logical size: freed=%d cleared=%d", freed, cleared)
	}
}

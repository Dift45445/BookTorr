//go:build windows

package torrent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureSparseFileIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.zip.part")
	for i := 0; i < 2; i++ {
		if err := ensureSparseFile(path, 1<<20); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != 1<<20 {
		t.Fatalf("size = %d, want %d", st.Size(), 1<<20)
	}
	allocated, err := actualDiskSize(path)
	if err != nil {
		t.Fatalf("actualDiskSize: %v", err)
	}
	if allocated > 64<<10 {
		t.Fatalf("sparse file allocated %d bytes, want <= 64 KiB", allocated)
	}
}

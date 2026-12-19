package torrent

import (
	"bytes"
	"io"
	"sync"
	"testing"

	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

type fakeStoragePiece struct {
	mu       sync.Mutex
	data     []byte
	complete bool
	writes   int
}

func (p *fakeStoragePiece) ReadAt(b []byte, off int64) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.complete || off >= int64(len(p.data)) {
		return 0, io.EOF
	}
	n := copy(b, p.data[off:])
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

func (p *fakeStoragePiece) WriteAt(b []byte, off int64) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.writes++
	if off < 0 || off > int64(len(p.data)) {
		return 0, io.ErrShortWrite
	}
	n := copy(p.data[off:], b)
	if n != len(b) {
		return n, io.ErrShortWrite
	}
	return n, nil
}

func (p *fakeStoragePiece) MarkComplete() error {
	p.mu.Lock()
	p.complete = true
	p.mu.Unlock()
	return nil
}

func (p *fakeStoragePiece) MarkNotComplete() error {
	p.mu.Lock()
	p.complete = false
	p.mu.Unlock()
	return nil
}

func (p *fakeStoragePiece) Completion() storage.Completion {
	p.mu.Lock()
	defer p.mu.Unlock()
	return storage.Completion{Ok: true, Complete: p.complete}
}

func (p *fakeStoragePiece) writeCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.writes
}

func (p *fakeStoragePiece) dataBytes() []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]byte(nil), p.data...)
}

type fakeStorageTorrent struct {
	mu     sync.Mutex
	pieces map[int]*fakeStoragePiece
	length int64
}

func (f *fakeStorageTorrent) piece(index int, length int64) *fakeStoragePiece {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pieces == nil {
		f.pieces = make(map[int]*fakeStoragePiece)
	}
	p := f.pieces[index]
	if p == nil {
		p = &fakeStoragePiece{data: make([]byte, length)}
		f.pieces[index] = p
	}
	return p
}

func (f *fakeStorageTorrent) impl() storage.TorrentImpl {
	return storage.TorrentImpl{
		Piece: func(p metainfo.Piece) storage.PieceImpl {
			return f.piece(p.Index(), p.Length())
		},
	}
}

func testInfo(pieceLen int64, pieces int) *metainfo.Info {
	return &metainfo.Info{
		Name:        "test",
		PieceLength: pieceLen,
		Pieces:      make([]byte, 20*pieces),
		Files: []metainfo.FileInfo{{
			Length: pieceLen * int64(pieces),
			Path:   []string{"track.mp3"},
		}},
	}
}

func TestStreamRAMCacheRoutesActiveStreamToRAM(t *testing.T) {
	const pieceLen = 1024
	info := testInfo(pieceLen, 6)
	hash := metainfo.Hash{1}
	hashKey := normalizeHash(hash.HexString())
	base := &fakeStorageTorrent{}
	cache := newStreamRAMCacheConfig(StreamCacheModeRAM, 1<<20, 4*pieceLen, 4*pieceLen)
	wrapped := cache.wrapTorrentImpl(base.impl(), hash)
	stream := cache.registerStreamRange(hashKey, 0, 4, pieceLen, 0)
	stream.UpdatePosition(2 * pieceLen)

	piece1 := wrapped.Piece(info.Piece(1))
	payload := bytes.Repeat([]byte("A"), pieceLen)
	if n, err := piece1.WriteAt(payload, 0); err != nil || n != len(payload) {
		t.Fatalf("write RAM piece: n=%d err=%v", n, err)
	}
	if err := piece1.MarkComplete(); err != nil {
		t.Fatalf("mark complete: %v", err)
	}
	if got := base.piece(1, pieceLen).writeCount(); got != 0 {
		t.Fatalf("disk writes for RAM-routed piece = %d, want 0", got)
	}
	got := make([]byte, pieceLen)
	if n, err := piece1.ReadAt(got, 0); err != nil || n != pieceLen || !bytes.Equal(got, payload) {
		t.Fatalf("read RAM piece: n=%d err=%v equal=%v", n, err, bytes.Equal(got, payload))
	}
	if c := piece1.Completion(); !c.Ok || !c.Complete {
		t.Fatalf("RAM completion = %+v, want complete", c)
	}
	if gotBytes := cache.Bytes(); gotBytes != pieceLen {
		t.Fatalf("RAM bytes = %d, want %d", gotBytes, pieceLen)
	}

	// A piece outside the registered file keeps using the base disk cache.
	outside := wrapped.Piece(info.Piece(5))
	if _, err := outside.WriteAt(payload, 0); err != nil {
		t.Fatalf("write outside piece: %v", err)
	}
	if err := outside.MarkComplete(); err != nil {
		t.Fatalf("mark outside complete: %v", err)
	}
	if got := base.piece(5, pieceLen).writeCount(); got == 0 {
		t.Fatalf("outside piece was not written to base storage")
	}
	if gotBytes := cache.Bytes(); gotBytes != pieceLen {
		t.Fatalf("RAM bytes after outside write = %d, want %d", gotBytes, pieceLen)
	}

	// Switching to disk evicts inactive RAM data and restores disk routing.
	stream.Close()
	cache.SetMode(StreamCacheModeDisk)
	cache.evict(true)
	if gotBytes := cache.Bytes(); gotBytes != 0 {
		t.Fatalf("RAM bytes after disk switch = %d, want 0", gotBytes)
	}
	if c := piece1.Completion(); !c.Ok || c.Complete {
		t.Fatalf("completion after eviction = %+v, want incomplete", c)
	}
	piece1Again := wrapped.Piece(info.Piece(1))
	replacement := bytes.Repeat([]byte("B"), pieceLen)
	if _, err := piece1Again.WriteAt(replacement, 0); err != nil {
		t.Fatalf("rewrite to disk: %v", err)
	}
	if got := base.piece(1, pieceLen).writeCount(); got == 0 {
		t.Fatalf("disk mode did not write to base storage")
	}
	if err := piece1Again.MarkComplete(); err != nil {
		t.Fatalf("mark disk complete: %v", err)
	}
	if c := piece1Again.Completion(); !c.Ok || !c.Complete {
		t.Fatalf("disk completion after rewrite = %+v, want complete", c)
	}
	if gotData := base.piece(1, pieceLen).dataBytes(); !bytes.Equal(gotData, replacement) {
		t.Fatalf("base storage data mismatch after disk rewrite")
	}
}

func TestStreamRAMCachePinDiskFlushesAndRedirects(t *testing.T) {
	const pieceLen = 1024
	info := testInfo(pieceLen, 2)
	hash := metainfo.Hash{2}
	hashKey := normalizeHash(hash.HexString())
	base := &fakeStorageTorrent{}
	cache := newStreamRAMCacheConfig(StreamCacheModeRAM, 1<<20, pieceLen, pieceLen)
	wrapped := cache.wrapTorrentImpl(base.impl(), hash)
	stream := cache.registerStreamRange(hashKey, 0, 2, pieceLen, 0)
	defer stream.Close()
	stream.UpdatePosition(0)

	// Complete piece 0 in RAM first.
	piece0 := wrapped.Piece(info.Piece(0))
	payload0 := bytes.Repeat([]byte("C"), pieceLen)
	if _, err := piece0.WriteAt(payload0, 0); err != nil {
		t.Fatal(err)
	}
	if err := piece0.MarkComplete(); err != nil {
		t.Fatal(err)
	}
	if base.piece(0, pieceLen).writeCount() != 0 {
		t.Fatalf("initial RAM piece must not write to disk")
	}

	// An explicit disk download pins the range: completed RAM pieces are
	// evicted and re-downloaded to the base storage.
	release := cache.PinDisk(hashKey, 0, 2)
	if got := cache.Bytes(); got != 0 {
		t.Fatalf("RAM bytes after pin = %d, want 0", got)
	}
	if c := piece0.Completion(); !c.Ok || c.Complete {
		t.Fatalf("pinned evicted piece completion = %+v, want incomplete", c)
	}
	piece0Disk := wrapped.Piece(info.Piece(0))
	if _, err := piece0Disk.WriteAt(payload0, 0); err != nil {
		t.Fatal(err)
	}
	if got := base.piece(0, pieceLen).writeCount(); got == 0 {
		t.Fatalf("pinned piece was not written to disk")
	}
	if err := piece0Disk.MarkComplete(); err != nil {
		t.Fatal(err)
	}
	if c := piece0Disk.Completion(); !c.Ok || !c.Complete {
		t.Fatalf("pinned disk piece completion = %+v, want complete", c)
	}
	release()

	// Incomplete RAM piece completed while pinned is flushed to disk.
	piece1 := wrapped.Piece(info.Piece(1))
	payload1 := bytes.Repeat([]byte("D"), pieceLen)
	half := pieceLen / 2
	if _, err := piece1.WriteAt(payload1[:half], 0); err != nil {
		t.Fatal(err)
	}
	release2 := cache.PinDisk(hashKey, 1, 2)
	if got := cache.Bytes(); got != pieceLen {
		t.Fatalf("incomplete RAM bytes after pin = %d, want %d", got, pieceLen)
	}
	if _, err := piece1.WriteAt(payload1[half:], int64(half)); err != nil {
		t.Fatal(err)
	}
	if got := base.piece(1, pieceLen).writeCount(); got != 0 {
		t.Fatalf("incomplete pinned piece wrote to disk too early: %d", got)
	}
	if err := piece1.MarkComplete(); err != nil {
		t.Fatal(err)
	}
	if got := base.piece(1, pieceLen).writeCount(); got == 0 {
		t.Fatalf("pinned completion did not flush to disk")
	}
	if gotData := base.piece(1, pieceLen).dataBytes(); !bytes.Equal(gotData, payload1) {
		t.Fatalf("flushed disk data mismatch")
	}
	if got := cache.Bytes(); got != 0 {
		t.Fatalf("RAM bytes after pinned completion = %d, want 0", got)
	}
	if c := piece1.Completion(); !c.Ok || !c.Complete {
		t.Fatalf("pinned completion = %+v, want complete", c)
	}
	release2()
}

func TestStreamRAMCacheEvictsOldCompletedPiecesOverBudget(t *testing.T) {
	const pieceLen = 1024
	info := testInfo(pieceLen, 6)
	hash := metainfo.Hash{3}
	hashKey := normalizeHash(hash.HexString())
	base := &fakeStorageTorrent{}
	budget := int64(3 * pieceLen)
	// Protect only the current piece and one piece ahead.
	cache := newStreamRAMCacheConfig(StreamCacheModeRAM, budget, 0, pieceLen)
	wrapped := cache.wrapTorrentImpl(base.impl(), hash)
	stream := cache.registerStreamRange(hashKey, 0, 6, pieceLen, 0)
	defer stream.Close()
	stream.UpdatePosition(3 * pieceLen)

	for i := 0; i <= 3; i++ {
		p := wrapped.Piece(info.Piece(i))
		if _, err := p.WriteAt(bytes.Repeat([]byte{byte('a' + i)}, pieceLen), 0); err != nil {
			t.Fatal(err)
		}
		if err := p.MarkComplete(); err != nil {
			t.Fatal(err)
		}
	}
	// Give each piece a deterministic age: piece 0 is the oldest.
	cache.mu.Lock()
	for i := 0; i <= 3; i++ {
		if e := cache.entries[ramPieceKey{hash: hashKey, index: i}]; e != nil {
			e.accessed.Store(int64(i + 1))
		}
	}
	cache.mu.Unlock()

	cache.evict(false)
	if got := cache.Bytes(); got != budget {
		t.Fatalf("RAM bytes after eviction = %d, want %d", got, budget)
	}
	if e := cache.lookup(ramPieceKey{hash: hashKey, index: 0}); e != nil {
		t.Fatalf("oldest piece 0 should have been evicted")
	}
	for i := 1; i <= 3; i++ {
		if e := cache.lookup(ramPieceKey{hash: hashKey, index: i}); e == nil {
			t.Fatalf("piece %d should stay in RAM", i)
		}
	}

	// Lowering the budget evicts the oldest completed pieces outside the window.
	stream.UpdatePosition(0)
	cache.SetLimitBytes(2 * pieceLen)
	cache.evict(false)
	if got := cache.Bytes(); got != 2*pieceLen {
		t.Fatalf("RAM bytes after limit change = %d, want %d", got, 2*pieceLen)
	}
	if e := cache.lookup(ramPieceKey{hash: hashKey, index: 2}); e != nil {
		t.Fatalf("piece 2 should have been evicted after lowering the limit")
	}
	if e := cache.lookup(ramPieceKey{hash: hashKey, index: 3}); e == nil {
		t.Fatalf("piece 3 should stay within the new budget")
	}

	// An incomplete piece must never be dropped mid-write.
	partial := wrapped.Piece(info.Piece(4))
	if _, err := partial.WriteAt([]byte("partial"), 0); err != nil {
		t.Fatal(err)
	}
	stream.UpdatePosition(0)
	cache.evict(true)
	if e := cache.lookup(ramPieceKey{hash: hashKey, index: 4}); e == nil {
		t.Fatalf("incomplete piece was evicted")
	}
}

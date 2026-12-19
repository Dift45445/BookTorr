package torrent

import (
	"context"
	"io"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	g "github.com/anacrolix/generics"
	at "github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

// Audio streaming cache modes. RAM keeps downloaded stream pieces in memory
// and never writes them to the torrent payload files, which avoids flash wear
// on Android. Disk is the historical file-backed cache in <data>/torrent_cache.
const (
	StreamCacheModeRAM  = "ram"
	StreamCacheModeDisk = "disk"

	DefaultStreamCacheMode = StreamCacheModeRAM

	// RAM cache size bounds for audio streaming.
	StreamRAMCacheMinMB        = int64(64)
	StreamRAMCacheMaxMBAndroid = int64(256)
	StreamRAMCacheMaxMBDefault = int64(512)
	// StreamRAMCacheLimit is the default RAM cache budget in bytes.
	StreamRAMCacheLimit = StreamRAMCacheMinMB << 20

	// A stream pins the pieces around its current position in RAM; completed
	// pieces outside this window are evicted first.
	streamRAMWindowBehind = int64(8 << 20)
	streamRAMWindowAhead  = int64(24 << 20)
)

// StreamRAMCacheMaxMB returns the maximum allowed RAM cache size for the
// current platform: 256 MB on Android, 512 MB elsewhere.
func StreamRAMCacheMaxMB() int64 {
	if runtime.GOOS == "android" {
		return StreamRAMCacheMaxMBAndroid
	}
	return StreamRAMCacheMaxMBDefault
}

// NormalizeRAMCacheLimitMB clamps a requested RAM cache size to the allowed
// range for the current platform.
func NormalizeRAMCacheLimitMB(mb int64) int64 {
	if mb < StreamRAMCacheMinMB {
		mb = StreamRAMCacheMinMB
	}
	if max := StreamRAMCacheMaxMB(); mb > max {
		mb = max
	}
	return mb
}

// NormalizeStreamCacheMode maps stored/requested values to a known mode.
func NormalizeStreamCacheMode(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), StreamCacheModeDisk) {
		return StreamCacheModeDisk
	}
	return StreamCacheModeRAM
}

func normalizeHash(hash string) string {
	return strings.ToLower(strings.TrimSpace(hash))
}

type ramPieceKey struct {
	hash  string
	index int
}

type ramPinKey struct {
	hash  string
	begin int
	end   int
}

type ramPieceEntry struct {
	mu       sync.RWMutex
	data     []byte
	complete bool
	accessed atomic.Int64
}

func newRAMPieceEntry(length int64) *ramPieceEntry {
	if length <= 0 {
		length = 1
	}
	e := &ramPieceEntry{data: make([]byte, int(length))}
	e.accessed.Store(time.Now().UnixNano())
	return e
}

func (e *ramPieceEntry) touch() {
	e.accessed.Store(time.Now().UnixNano())
}

func (e *ramPieceEntry) isComplete() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.complete
}

func (e *ramPieceEntry) writeAt(b []byte, off int64) (int, error) {
	if off < 0 {
		return 0, os.ErrInvalid
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if off > int64(len(e.data)) {
		return 0, io.ErrShortWrite
	}
	n := copy(e.data[off:], b)
	if n != len(b) {
		return n, io.ErrShortWrite
	}
	e.touch()
	return n, nil
}

func (e *ramPieceEntry) readAt(b []byte, off int64) (int, error) {
	if off < 0 {
		return 0, os.ErrInvalid
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if off >= int64(len(e.data)) {
		return 0, io.EOF
	}
	n := copy(b, e.data[off:])
	if n == 0 {
		return 0, io.EOF
	}
	e.touch()
	return n, nil
}

type ramStream struct {
	cache      *streamRAMCache
	hash       string
	begin      int
	end        int
	pieceLen   int64
	fileOffset int64
	posPiece   int
	closed     bool
}

func (s *ramStream) pieceForOffset(pos int64) int {
	if s.end <= s.begin {
		return s.begin
	}
	if pos < 0 {
		pos = 0
	}
	idx := int((s.fileOffset + pos) / s.pieceLen)
	if idx < s.begin {
		idx = s.begin
	}
	if idx >= s.end {
		idx = s.end - 1
	}
	return idx
}

// UpdatePosition moves the stream's retention window to the read position.
func (s *ramStream) UpdatePosition(pos int64) {
	if s == nil {
		return
	}
	idx := s.pieceForOffset(pos)
	c := s.cache
	c.mu.Lock()
	if !s.closed {
		s.posPiece = idx
	}
	c.mu.Unlock()
}

// Close unregisters the stream and lets the cache drop its unused pieces.
func (s *ramStream) Close() {
	if s == nil {
		return
	}
	c := s.cache
	c.mu.Lock()
	if !s.closed {
		s.closed = true
		delete(c.streams, s)
	}
	mode := c.mode
	c.mu.Unlock()
	c.triggerEvict(mode == StreamCacheModeDisk)
}

type streamRAMCache struct {
	mu          sync.Mutex
	mode        string
	budget      int64
	windowBack  int64
	windowAhead int64

	entries    map[ramPieceKey]*ramPieceEntry
	filled     int64
	tombstones map[ramPieceKey]struct{}
	streams    map[*ramStream]struct{}
	pins       map[ramPinKey]int
	torrents   map[string]*at.Torrent
	closed     bool

	evictMu sync.Mutex
}

func newStreamRAMCache(mode string) *streamRAMCache {
	return newStreamRAMCacheConfig(mode, StreamRAMCacheLimit, streamRAMWindowBehind, streamRAMWindowAhead)
}

func newStreamRAMCacheConfig(mode string, budget, behind, ahead int64) *streamRAMCache {
	if budget <= 0 {
		budget = StreamRAMCacheLimit
	}
	return &streamRAMCache{
		mode:        NormalizeStreamCacheMode(mode),
		budget:      budget,
		windowBack:  behind,
		windowAhead: ahead,
		entries:     make(map[ramPieceKey]*ramPieceEntry),
		tombstones:  make(map[ramPieceKey]struct{}),
		streams:     make(map[*ramStream]struct{}),
		pins:        make(map[ramPinKey]int),
		torrents:    make(map[string]*at.Torrent),
	}
}

func (c *streamRAMCache) Mode() string {
	if c == nil {
		return DefaultStreamCacheMode
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mode
}

func (c *streamRAMCache) SetMode(mode string) {
	if c == nil {
		return
	}
	mode = NormalizeStreamCacheMode(mode)
	c.mu.Lock()
	changed := c.mode != mode
	c.mode = mode
	c.mu.Unlock()
	if changed && mode == StreamCacheModeDisk {
		c.triggerEvict(true)
	}
}

func (c *streamRAMCache) LimitBytes() int64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.budget
}

func (c *streamRAMCache) SetLimitBytes(limit int64) {
	if c == nil || limit <= 0 {
		return
	}
	c.mu.Lock()
	c.budget = limit
	over := c.filled > c.budget
	c.mu.Unlock()
	if over {
		c.triggerEvict(false)
	}
}

func (c *streamRAMCache) Bytes() int64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.filled
}

func (c *streamRAMCache) AttachTorrent(hash string, t *at.Torrent) {
	if c == nil || t == nil {
		return
	}
	c.mu.Lock()
	c.torrents[normalizeHash(hash)] = t
	c.mu.Unlock()
}

func (c *streamRAMCache) DropTorrent(hash string) {
	if c == nil {
		return
	}
	hash = normalizeHash(hash)
	c.mu.Lock()
	delete(c.torrents, hash)
	for k, e := range c.entries {
		if k.hash != hash {
			continue
		}
		delete(c.entries, k)
		c.filled -= int64(len(e.data))
	}
	for k := range c.tombstones {
		if k.hash == hash {
			delete(c.tombstones, k)
		}
	}
	c.mu.Unlock()
}

func (c *streamRAMCache) Close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.closed = true
	c.entries = make(map[ramPieceKey]*ramPieceEntry)
	c.filled = 0
	c.tombstones = make(map[ramPieceKey]struct{})
	c.streams = make(map[*ramStream]struct{})
	c.pins = make(map[ramPinKey]int)
	c.torrents = make(map[string]*at.Torrent)
	c.mu.Unlock()
}

// RegisterStream associates an active audio track with the RAM cache. While
// the mode is RAM, pieces requested for this file are routed to RAM.
func (c *streamRAMCache) RegisterStream(hash string, f *at.File) *ramStream {
	if c == nil || f == nil || f.Torrent() == nil || f.Torrent().Info() == nil {
		return nil
	}
	pieceLen := int64(f.Torrent().Info().PieceLength)
	if pieceLen <= 0 {
		pieceLen = 1
	}
	return c.registerStreamRange(hash, f.BeginPieceIndex(), f.EndPieceIndex(), pieceLen, f.Offset())
}

func (c *streamRAMCache) registerStreamRange(hash string, begin, end int, pieceLen, fileOffset int64) *ramStream {
	if c == nil || end <= begin {
		return nil
	}
	if pieceLen <= 0 {
		pieceLen = 1
	}
	s := &ramStream{
		cache:      c,
		hash:       normalizeHash(hash),
		begin:      begin,
		end:        end,
		pieceLen:   pieceLen,
		fileOffset: fileOffset,
	}
	s.posPiece = s.pieceForOffset(0)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.streams[s] = struct{}{}
	c.mu.Unlock()
	return s
}

func (c *streamRAMCache) inActiveWindowLocked(key ramPieceKey) bool {
	for s := range c.streams {
		if s.closed || s.hash != key.hash {
			continue
		}
		if key.index < s.begin || key.index >= s.end {
			continue
		}
		behind := int((c.windowBack + s.pieceLen - 1) / s.pieceLen)
		ahead := int((c.windowAhead + s.pieceLen - 1) / s.pieceLen)
		lo := s.posPiece - behind
		if lo < s.begin {
			lo = s.begin
		}
		hi := s.posPiece + ahead
		if hi >= s.end {
			hi = s.end - 1
		}
		if key.index >= lo && key.index <= hi {
			return true
		}
	}
	return false
}

func (c *streamRAMCache) pinActiveLocked(key ramPieceKey) bool {
	for p := range c.pins {
		if p.hash == key.hash && key.index >= p.begin && key.index < p.end {
			return true
		}
	}
	return false
}

func (c *streamRAMCache) shouldRouteRAMLocked(key ramPieceKey) bool {
	if c.mode != StreamCacheModeRAM || c.closed {
		return false
	}
	if c.pinActiveLocked(key) {
		return false
	}
	for s := range c.streams {
		if s.closed || s.hash != key.hash {
			continue
		}
		if key.index >= s.begin && key.index < s.end {
			return true
		}
	}
	return false
}

func (c *streamRAMCache) lookup(key ramPieceKey) *ramPieceEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.entries[key]
}

func (c *streamRAMCache) prepareRAMWrite(key ramPieceKey, length int64) *ramPieceEntry {
	c.mu.Lock()
	if e := c.entries[key]; e != nil {
		c.mu.Unlock()
		return e
	}
	if !c.shouldRouteRAMLocked(key) {
		c.mu.Unlock()
		return nil
	}
	e := newRAMPieceEntry(length)
	c.entries[key] = e
	c.filled += int64(len(e.data))
	delete(c.tombstones, key)
	over := c.filled > c.budget
	c.mu.Unlock()
	if over {
		c.triggerEvict(false)
	}
	return e
}

func (c *streamRAMCache) triggerEvict(force bool) {
	if c == nil {
		return
	}
	go func() {
		_ = c.evict(force)
	}()
}

// evict removes completed RAM pieces outside active stream windows. In RAM
// mode it only runs while over budget; in disk mode (or when forced) every
// candidate outside active windows is removed. Incomplete pieces are kept so
// the torrent client never loses partially received chunks.
func (c *streamRAMCache) evict(force bool) int64 {
	if c == nil {
		return 0
	}
	c.evictMu.Lock()
	defer c.evictMu.Unlock()

	type candidate struct {
		key      ramPieceKey
		entry    *ramPieceEntry
		accessed int64
	}
	var candidates []candidate
	var removed []ramPieceKey
	var freed int64

	c.mu.Lock()
	if c.closed || len(c.entries) == 0 {
		c.mu.Unlock()
		return 0
	}
	evictAll := c.mode == StreamCacheModeDisk || force
	if !evictAll && c.filled <= c.budget {
		c.mu.Unlock()
		return 0
	}
	for k, e := range c.entries {
		if !e.isComplete() || c.inActiveWindowLocked(k) {
			continue
		}
		candidates = append(candidates, candidate{key: k, entry: e, accessed: e.accessed.Load()})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].accessed != candidates[j].accessed {
			return candidates[i].accessed < candidates[j].accessed
		}
		if candidates[i].key.hash != candidates[j].key.hash {
			return candidates[i].key.hash < candidates[j].key.hash
		}
		return candidates[i].key.index < candidates[j].key.index
	})
	for _, cand := range candidates {
		if !evictAll && c.filled <= c.budget {
			break
		}
		if c.entries[cand.key] != cand.entry || !cand.entry.isComplete() || c.inActiveWindowLocked(cand.key) {
			continue
		}
		delete(c.entries, cand.key)
		c.filled -= int64(len(cand.entry.data))
		c.tombstones[cand.key] = struct{}{}
		removed = append(removed, cand.key)
		freed += int64(len(cand.entry.data))
	}
	c.mu.Unlock()

	if len(removed) > 0 {
		c.notifyIncomplete(removed)
	}
	return freed
}

// notifyIncomplete tells the torrent client that evicted pieces are no longer
// complete so it can request them again when a reader needs them.
func (c *streamRAMCache) notifyIncomplete(keys []ramPieceKey) {
	if c == nil || len(keys) == 0 {
		return
	}
	c.mu.Lock()
	torrents := make([]*at.Torrent, len(keys))
	for i, k := range keys {
		torrents[i] = c.torrents[k.hash]
	}
	c.mu.Unlock()

	for i, k := range keys {
		t := torrents[i]
		if t == nil {
			continue
		}
		select {
		case <-t.Closed():
			continue
		default:
		}
		p := t.Piece(k.index)
		if p == nil {
			continue
		}
		p.UpdateCompletion()
		p.SetPriority(at.PiecePriorityNone)
	}
}

// ClearInactive drops every completed RAM piece outside active stream
// windows. It is used by the "Clear torrent cache" action.
func (c *streamRAMCache) ClearInactive() int64 {
	return c.evict(true)
}

// PinDisk forces the given piece range to use disk storage. Existing complete
// RAM pieces in the range are evicted first and marked incomplete so the
// torrent client re-downloads them into the file-backed cache. Used for
// explicit book/audio downloads and extraction which need real local files.
func (c *streamRAMCache) PinDisk(hash string, begin, end int) func() {
	if c == nil || end <= begin {
		return func() {}
	}
	hash = normalizeHash(hash)
	key := ramPinKey{hash: hash, begin: begin, end: end}
	var removed []ramPieceKey

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return func() {}
	}
	c.pins[key]++
	for k, e := range c.entries {
		if k.hash != hash || k.index < begin || k.index >= end || !e.isComplete() {
			continue
		}
		delete(c.entries, k)
		c.filled -= int64(len(e.data))
		c.tombstones[k] = struct{}{}
		removed = append(removed, k)
	}
	c.mu.Unlock()

	if len(removed) > 0 {
		c.notifyIncomplete(removed)
	}
	released := false
	return func() {
		if released {
			return
		}
		released = true
		c.mu.Lock()
		if n := c.pins[key]; n <= 1 {
			delete(c.pins, key)
		} else {
			c.pins[key] = n - 1
		}
		c.mu.Unlock()
		c.triggerEvict(false)
	}
}

// hybridPiece routes storage operations either to the in-memory cache or to
// the underlying file-backed storage piece.
type hybridPiece struct {
	cache  *streamRAMCache
	key    ramPieceKey
	length int64
	base   storage.PieceImpl
}

func (p *hybridPiece) ReadAt(b []byte, off int64) (int, error) {
	if e := p.cache.lookup(p.key); e != nil {
		return e.readAt(b, off)
	}
	return p.base.ReadAt(b, off)
}

func (p *hybridPiece) WriteAt(b []byte, off int64) (int, error) {
	e := p.cache.prepareRAMWrite(p.key, p.length)
	if e == nil {
		return p.base.WriteAt(b, off)
	}
	return e.writeAt(b, off)
}

func (p *hybridPiece) MarkComplete() error {
	c := p.cache
	c.mu.Lock()
	e := c.entries[p.key]
	if e == nil {
		delete(c.tombstones, p.key)
		c.mu.Unlock()
		return p.base.MarkComplete()
	}
	e.mu.Lock()
	e.complete = true
	e.touch()
	e.mu.Unlock()
	if !c.pinActiveLocked(p.key) {
		mode := c.mode
		c.mu.Unlock()
		c.triggerEvict(mode == StreamCacheModeDisk)
		return nil
	}
	// The piece was completed while an explicit disk download was waiting:
	// flush the full buffer into file-backed storage before dropping it.
	if _, err := p.base.WriteAt(e.data, 0); err != nil {
		c.mu.Unlock()
		return err
	}
	if err := p.base.MarkComplete(); err != nil {
		c.mu.Unlock()
		return err
	}
	if c.entries[p.key] == e {
		delete(c.entries, p.key)
		c.filled -= int64(len(e.data))
	}
	delete(c.tombstones, p.key)
	c.mu.Unlock()
	c.triggerEvict(false)
	return nil
}

func (p *hybridPiece) MarkNotComplete() error {
	c := p.cache
	c.mu.Lock()
	if e := c.entries[p.key]; e != nil {
		e.mu.Lock()
		e.complete = false
		e.mu.Unlock()
		c.mu.Unlock()
		return nil
	}
	delete(c.tombstones, p.key)
	c.mu.Unlock()
	return p.base.MarkNotComplete()
}

func (p *hybridPiece) Completion() storage.Completion {
	c := p.cache
	c.mu.Lock()
	if e := c.entries[p.key]; e != nil {
		complete := e.isComplete()
		c.mu.Unlock()
		return storage.Completion{Ok: true, Complete: complete}
	}
	if _, dead := c.tombstones[p.key]; dead {
		c.mu.Unlock()
		return storage.Completion{Ok: true, Complete: false}
	}
	c.mu.Unlock()
	return p.base.Completion()
}

type hybridStorage struct {
	base      storage.ClientImpl
	cache     *streamRAMCache
	closeOnce sync.Once
	closeErr  error
}

func wrapStorageClient(base storage.ClientImpl, cache *streamRAMCache) storage.ClientImplCloser {
	if base == nil {
		base = storage.NewFile(".")
	}
	return &hybridStorage{base: base, cache: cache}
}

func (h *hybridStorage) OpenTorrent(ctx context.Context, info *metainfo.Info, infoHash metainfo.Hash) (storage.TorrentImpl, error) {
	impl, err := h.base.OpenTorrent(ctx, info, infoHash)
	if err != nil || h.cache == nil {
		return impl, err
	}
	return h.cache.wrapTorrentImpl(impl, infoHash), nil
}

func (h *hybridStorage) Close() error {
	h.closeOnce.Do(func() {
		if closer, ok := h.base.(io.Closer); ok {
			h.closeErr = closer.Close()
		}
	})
	return h.closeErr
}

func (c *streamRAMCache) wrapTorrentImpl(base storage.TorrentImpl, hash metainfo.Hash) storage.TorrentImpl {
	keyHash := normalizeHash(hash.HexString())
	wrapped := base
	origPiece := base.Piece
	origPieceWithHash := base.PieceWithHash
	if origPiece != nil {
		wrapped.Piece = func(p metainfo.Piece) storage.PieceImpl {
			return &hybridPiece{
				cache:  c,
				key:    ramPieceKey{hash: keyHash, index: p.Index()},
				length: p.Length(),
				base:   origPiece(p),
			}
		}
	}
	if origPieceWithHash != nil {
		wrapped.PieceWithHash = func(p metainfo.Piece, pieceHash g.Option[[]byte]) storage.PieceImpl {
			return &hybridPiece{
				cache:  c,
				key:    ramPieceKey{hash: keyHash, index: p.Index()},
				length: p.Length(),
				base:   origPieceWithHash(p, pieceHash),
			}
		}
	}
	if origPiece == nil && origPieceWithHash == nil {
		return base
	}
	origClose := base.Close
	wrapped.Close = func() error {
		c.DropTorrent(keyHash)
		if origClose != nil {
			return origClose()
		}
		return nil
	}
	return wrapped
}

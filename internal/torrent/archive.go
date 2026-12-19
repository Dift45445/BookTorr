package torrent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	at "github.com/anacrolix/torrent"

	"booktorr/internal/db"
)

const (
	// largeArchiveThreshold is the size above which a ZIP must be read
	// selectively instead of being downloaded as a whole.
	largeArchiveThreshold  = 30 << 20
	archiveReadaheadPieces = 2
)

// ErrNotArchive means the book has no ZIP source and can be copied directly.
var ErrNotArchive = errors.New("book source is not a zip archive")

// TorrentFileReaderAt adapts a torrent file to io.ReaderAt without downloading
// the whole file. Every ReadAt seeks the underlying torrent reader to the
// requested offset, so only the pieces covering that range are requested.
type TorrentFileReaderAt struct {
	file            *at.File
	reader          at.Reader
	progress        ProgressFunc
	failoverTimeout time.Duration

	ctx    context.Context
	cancel context.CancelFunc

	// lastRead stores the UnixNano of the last byte handed to the caller, so
	// the stall watcher can distinguish "decoding cached data" from "no peers".
	lastRead atomic.Int64

	mu     sync.Mutex
	closed bool
}

// NewTorrentFileReaderAt opens a selective random-access reader for f.
func NewTorrentFileReaderAt(ctx context.Context, f *at.File, progress ProgressFunc, failoverTimeout time.Duration) (*TorrentFileReaderAt, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if f == nil || f.Torrent() == nil {
		return nil, errors.New("torrent: nil file")
	}
	if f.Length() <= 0 {
		return nil, errors.New("torrent: empty file")
	}
	info := f.Torrent().Info()
	if info == nil {
		return nil, errors.New("torrent: missing metadata")
	}
	if failoverTimeout <= 0 {
		failoverTimeout = 15 * time.Second
	}

	readahead := int64(info.PieceLength) * archiveReadaheadPieces
	if readahead <= 0 {
		readahead = 1 << 20
	}

	readCtx, cancel := context.WithCancel(ctx)
	tr := f.NewReader()
	tr.SetContext(readCtx)
	tr.SetResponsive()
	tr.SetReadahead(readahead)

	r := &TorrentFileReaderAt{
		file:            f,
		reader:          tr,
		progress:        progress,
		failoverTimeout: failoverTimeout,
		ctx:             readCtx,
		cancel:          cancel,
	}
	r.report()
	return r, nil
}

// Size returns the archive size.
func (r *TorrentFileReaderAt) Size() int64 {
	return r.file.Length()
}

// SetReadahead adjusts how many bytes the torrent reader requests ahead.
func (r *TorrentFileReaderAt) SetReadahead(n int64) {
	if n <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.reader.SetReadahead(n)
	}
}

// AudioStream adapts TorrentFileReaderAt to io.ReadSeeker for http.ServeContent.
type AudioStream struct {
	reader     *TorrentFileReaderAt
	size       int64
	pos        int64
	prefetch   func()
	prefetched bool
	onClose    func()
	onPos      func(int64)
}

// NewAudioStream wraps a torrent reader with range/prefetch tracking.
func NewAudioStream(reader *TorrentFileReaderAt, prefetch func()) *AudioStream {
	return &AudioStream{reader: reader, size: reader.Size(), prefetch: prefetch}
}

func (s *AudioStream) notifyPos() {
	if s.onPos != nil {
		s.onPos(s.pos)
	}
}

func (s *AudioStream) Read(p []byte) (int, error) {
	if s.pos >= s.size {
		return 0, io.EOF
	}
	n, err := s.reader.ReadAt(p, s.pos)
	s.pos += int64(n)
	if n > 0 {
		s.notifyPos()
	}
	s.maybePrefetch()
	return n, err
}

func (s *AudioStream) Seek(offset int64, whence int) (int64, error) {
	var pos int64
	switch whence {
	case io.SeekStart:
		pos = offset
	case io.SeekCurrent:
		pos = s.pos + offset
	case io.SeekEnd:
		pos = s.size + offset
	default:
		return 0, errors.New("torrent: invalid seek whence")
	}
	if pos < 0 {
		return 0, errors.New("torrent: negative seek position")
	}
	s.pos = pos
	s.notifyPos()
	return pos, nil
}

func (s *AudioStream) maybePrefetch() {
	if s.prefetched || s.prefetch == nil || s.size <= 0 {
		return
	}
	if s.pos >= (s.size*4)/5 {
		s.prefetched = true
		s.prefetch()
	}
}

// Close releases the underlying torrent reader.
func (s *AudioStream) Close() error {
	err := s.reader.Close()
	if s.onClose != nil {
		s.onClose()
	}
	return err
}

// ReadAt implements io.ReaderAt using torrent piece requests.
func (r *TorrentFileReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("torrent: negative offset %d", off)
	}
	if len(p) == 0 {
		return 0, nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, os.ErrClosed
	}

	length := r.file.Length()
	if off >= length {
		return 0, io.EOF
	}
	want := p
	if int64(len(want)) > length-off {
		want = p[:length-off]
	}

	if _, err := r.reader.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}

	// The reader keeps one long-lived context. Re-creating and cancelling a
	// context per ReadAt aborted the library's readahead and produced a stream
	// of "context canceled" errors in the log.
	var stalled atomic.Bool
	done := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		r.watch(r.ctx, r.cancel, done, &stalled)
	}()

	r.lastRead.Store(time.Now().UnixNano())
	n, err := r.readChunks(want)
	close(done)
	<-watchDone
	r.report()

	if err != nil {
		if stalled.Load() {
			return n, ErrSourceStalled
		}
		if r.ctx.Err() != nil {
			return n, r.ctx.Err()
		}
		if err == io.ErrUnexpectedEOF && len(want) < len(p) {
			err = io.EOF
		}
		return n, err
	}
	if len(want) < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// readChunks fills buf while publishing read progress, so the stall watcher can
// tell a slow disk read from a dead swarm.
func (r *TorrentFileReaderAt) readChunks(buf []byte) (int, error) {
	const chunkSize = 256 << 10
	total := 0
	for total < len(buf) {
		chunk := buf[total:]
		if len(chunk) > chunkSize {
			chunk = chunk[:chunkSize]
		}
		n, err := r.reader.Read(chunk)
		if n > 0 {
			total += n
			r.lastRead.Store(time.Now().UnixNano())
		}
		if err != nil {
			if err == io.EOF {
				if total < len(buf) {
					return total, io.ErrUnexpectedEOF
				}
				return total, nil
			}
			return total, err
		}
		if n == 0 {
			return total, io.ErrNoProgress
		}
	}
	return total, nil
}

func (r *TorrentFileReaderAt) watch(ctx context.Context, cancel context.CancelFunc, done <-chan struct{}, stalled *atomic.Bool) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	lastBytes := r.file.BytesCompleted()
	lastProgress := time.Now()
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			if fileComplete(r.file) {
				return
			}
			cur := r.file.BytesCompleted()
			if cur > lastBytes {
				lastBytes = cur
				lastProgress = time.Now()
				continue
			}
			// Bytes read from already-cached pieces also count as progress:
			// decoding a 7z header can take a while without new downloads.
			if read := r.lastRead.Load(); read > 0 && time.Since(time.Unix(0, read)) < 2*time.Second {
				lastProgress = time.Now()
				continue
			}
			limit := r.failoverTimeout
			if len(r.file.Torrent().PeerConns()) == 0 {
				// Without peers the swarm needs time to be discovered, so give
				// DHT/trackers a longer window before failing the source.
				limit *= 4
			}
			if time.Since(lastProgress) >= limit {
				stalled.Store(true)
				cancel()
				return
			}
		}
	}
}

func (r *TorrentFileReaderAt) report() {
	if r.progress != nil {
		r.progress(r.file.BytesCompleted(), r.file.Length())
	}
}

// Close stops the reader and cancels any blocked ReadAt call.
func (r *TorrentFileReaderAt) Close() error {
	r.cancel()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	tr := r.reader
	r.mu.Unlock()
	return tr.Close()
}

// ArchiveConsumer receives a selective reader for one ZIP or 7z source.
type ArchiveConsumer func(io.ReaderAt, int64, db.BookSource) error

// WithBookArchive tries every ZIP or 7z source of a book and calls consume
// with a reader that downloads only the requested ranges. It never downloads a
// whole archive. ErrNotArchive is returned when the book has no archive source.
func (m *Manager) WithBookArchive(ctx context.Context, bookID int64, ext string, progress ProgressFunc, consume ArchiveConsumer) (db.BookSource, error) {
	return m.withBookArchive(ctx, bookID, 0, ext, progress, consume)
}

// WithBookSourceArchive is WithBookArchive restricted to one physical source
// id. It is used when the user picked a specific format on the book card.
func (m *Manager) WithBookSourceArchive(ctx context.Context, bookID, sourceID int64, progress ProgressFunc, consume ArchiveConsumer) (db.BookSource, error) {
	return m.withBookArchive(ctx, bookID, sourceID, "", progress, consume)
}

func (m *Manager) withBookArchive(ctx context.Context, bookID, sourceID int64, ext string, progress ProgressFunc, consume ArchiveConsumer) (db.BookSource, error) {
	sources, err := m.ListBookSources(bookID, ext)
	if err != nil {
		return db.BookSource{}, err
	}

	type candidate struct {
		src  db.BookSource
		mh   *managed
		file *at.File
	}
	var candidates []candidate
	for _, src := range sources {
		if sourceID != 0 && src.ID != sourceID {
			continue
		}
		mh, getErr := m.get(src.TorrentHash)
		var f *at.File
		if getErr == nil {
			f = bestArchiveFile(mh.t, src)
			if f != nil && isArchiveSource(src, f) {
				src.ArchiveName = f.DisplayPath()
			}
		}
		if !isArchiveSource(src, f) {
			continue
		}
		candidates = append(candidates, candidate{src: src, mh: mh, file: f})
	}
	if len(candidates) == 0 {
		return db.BookSource{}, ErrNotArchive
	}

	var failures []string
	for _, c := range candidates {
		if c.mh == nil {
			failures = append(failures, c.src.TorrentHash+": torrent not loaded")
			continue
		}
		if c.file == nil {
			archive := c.src.ArchiveName
			if archive == "" {
				archive = c.src.FileName
			}
			failures = append(failures, c.src.TorrentHash+": архив "+filepath.Base(archive)+
				" отсутствует в раздаче — каталог .inpx не соответствует файлам торрента")
			continue
		}
		m.resetMissingFile(c.mh, c.file)
		if fileComplete(c.file) {
			if progress != nil {
				progress(c.file.Length(), c.file.Length())
			}
			key := m.localPathFor(c.mh, c.file)
			m.acquireReader(key)
			local, openErr := os.Open(key)
			if openErr != nil {
				m.releaseReader(key)
				failures = append(failures, c.src.TorrentHash+": "+openErr.Error())
				continue
			}
			consumeErr := consume(local, c.file.Length(), c.src)
			_ = local.Close()
			m.releaseReader(key)
			if consumeErr == nil {
				return c.src, nil
			}
			failures = append(failures, c.src.TorrentHash+": "+consumeErr.Error())
			continue
		}

		if prepErr := m.prepareArchivePart(c.mh, c.file); prepErr != nil {
			failures = append(failures, c.src.TorrentHash+": prepare sparse part: "+prepErr.Error())
			continue
		}

		key := m.localPathFor(c.mh, c.file)
		for attempt := 0; ; attempt++ {
			before := c.file.BytesCompleted()
			m.acquireReader(key)
			reader, openErr := NewTorrentFileReaderAt(ctx, c.file, progress, m.cfg.FailoverTimeout)
			if openErr != nil {
				m.releaseReader(key)
				failures = append(failures, c.src.TorrentHash+": "+openErr.Error())
				break
			}
			consumeErr := consume(reader, c.file.Length(), c.src)
			_ = reader.Close()
			m.releaseReader(key)
			if consumeErr == nil {
				return c.src, nil
			}
			failures = append(failures, c.src.TorrentHash+": "+consumeErr.Error())
			if ctx.Err() != nil {
				return db.BookSource{}, ctx.Err()
			}
			// A cold 7z header can take longer than one stall window. If the
			// failed attempt still completed some pieces, a second pass reads
			// them from cache and continues instead of failing the whole book.
			if attempt == 0 && errors.Is(consumeErr, ErrSourceStalled) && c.file.BytesCompleted() > before {
				continue
			}
			break
		}
	}

	return db.BookSource{}, fmt.Errorf("all %d archive sources failed: %s", len(candidates), strings.Join(failures, "; "))
}

func (m *Manager) archivePartPath(mh *managed, f *at.File) (string, error) {
	if f == nil || f.Torrent() == nil || f.Torrent().Info() == nil {
		return "", errors.New("torrent: missing metadata")
	}
	info := f.Torrent().Info()
	fi := f.FileInfo()
	if info.BestName() == "" && len(fi.BestPath()) == 0 {
		return "", errors.New("torrent: empty file path")
	}
	return m.localPathFor(mh, f) + ".part", nil
}

func (m *Manager) prepareArchivePart(mh *managed, f *at.File) error {
	path, err := m.archivePartPath(mh, f)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create part directory: %w", err)
	}
	return m.prepareCachePart(path, f.Length())
}

// bestArchiveFile resolves an INPX archive name to the best matching file in
// the torrent. Some Flibusta torrents store book images as
// images/<range>.zip and the actual books as <range>.7z; preferring a
// root-level 7z avoids extracting the wrong archive.
func bestArchiveFile(t *at.Torrent, src db.BookSource) *at.File {
	if t == nil || t.Info() == nil {
		return nil
	}
	return sourceFile(t, src)
}

// preferRootArchive finds a root-level 7z or ZIP with the same base name as
// archiveName. A root-level 7z wins over a root-level ZIP.
func preferRootArchive(t *at.Torrent, archiveName string) *at.File {
	if t == nil || t.Info() == nil || archiveName == "" {
		return nil
	}
	archiveBase := strings.TrimSuffix(filepath.Base(archiveName), filepath.Ext(filepath.Base(archiveName)))
	archiveBase = strings.ToLower(archiveBase)
	var best *at.File
	bestRank := int(^uint(0) >> 1)
	for _, f := range t.Files() {
		p := filepath.ToSlash(f.DisplayPath())
		if strings.Contains(p, "/") {
			continue
		}
		base := filepath.Base(p)
		candidateBase := strings.TrimSuffix(base, filepath.Ext(base))
		if !strings.EqualFold(candidateBase, archiveBase) {
			continue
		}
		rank := 2
		switch strings.ToLower(filepath.Ext(base)) {
		case ".7z":
			rank = 0
		case ".zip":
			rank = 1
		}
		if best == nil || rank < bestRank {
			best = f
			bestRank = rank
		}
	}
	return best
}

func isArchiveSource(src db.BookSource, f *at.File) bool {
	if src.ArchiveName != "" {
		return true
	}
	if strings.EqualFold(strings.TrimPrefix(src.Ext, "."), "zip") {
		return false
	}
	if strings.EqualFold(filepath.Ext(src.FileName), ".zip") || strings.EqualFold(filepath.Ext(src.FileName), ".7z") {
		return true
	}
	return f != nil && (strings.EqualFold(filepath.Ext(f.Path()), ".zip") || strings.EqualFold(filepath.Ext(f.Path()), ".7z"))
}

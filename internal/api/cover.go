package api

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"booktorr/internal/db"
	"booktorr/internal/extractor"
	"booktorr/internal/torrent"
)

const (
	coverCacheDir   = "covers"
	coverFetchTimeout = 8 * time.Second
)

// coverNegativeTTL is how long a "no cover" result is remembered in memory
// so repeated shelf renders don't re-scan the disk every time.
const coverNegativeTTL = 2 * time.Minute

// coverFetchSem allows at most one concurrent explicit ?fetch=1 torrent
// extraction so the torrent engine is never saturated by card-grid renders.
var coverFetchSem = make(chan struct{}, 1)

// coverNegative remembers book IDs that recently resolved to "no cover".
var (
	coverNegative   = map[int64]time.Time{}
	coverNegativeMu sync.Mutex
)

func coverIsNegative(bookID int64) bool {
	coverNegativeMu.Lock()
	defer coverNegativeMu.Unlock()
	t, ok := coverNegative[bookID]
	if !ok {
		return false
	}
	if time.Since(t) > coverNegativeTTL {
		delete(coverNegative, bookID)
		return false
	}
	return true
}

func coverSetNegative(bookID int64) {
	coverNegativeMu.Lock()
	coverNegative[bookID] = time.Now()
	coverNegativeMu.Unlock()
}

// coverCachePath returns the on-disk cover cache location for a book.
func (s *Server) coverCachePath(bookID int64) string {
	return filepath.Join(s.DataDir, coverCacheDir, fmt.Sprintf("%d.img", bookID))
}

// writeCoverCache stores an extracted cover on disk for later direct hits.
func (s *Server) writeCoverCache(bookID int64, data []byte) {
	if len(data) == 0 || s.DataDir == "" {
		return
	}
	dir := filepath.Join(s.DataDir, coverCacheDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	_ = os.WriteFile(s.coverCachePath(bookID), data, 0o644)
}

// storeShelfCover writes an extracted cover back to the shelf row and the disk
// cache so subsequent requests never re-parse the book.
func (s *Server) storeShelfCover(bookID int64, data []byte) {
	if len(data) == 0 {
		return
	}
	s.writeCoverCache(bookID, data)
	if item, err := s.DB.GetShelfItemByBookID(bookID); err == nil && item.ID != 0 {
		_ = s.DB.SetShelfCover(item.ID, data)
	}
}

// extractCoverFromFile reads a cover from a local book file (fb2, fb2.zip,
// epub) or an audio folder (my_books/audio_{id}).
func extractCoverFromFile(localPath, ext string) ([]byte, error) {
	info, err := os.Stat(localPath)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return extractCoverFromAudioDir(localPath)
	}
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "fb2", "epub":
		meta, err := extractor.ParseMetadata(localPath, ext)
		if err != nil {
			return nil, err
		}
		return meta.Cover, nil
	case "zip":
		return extractCoverFromZip(localPath)
	default:
		return nil, nil
	}
}

// extractCoverFromZip opens a .fb2.zip (or plain zip) and extracts the cover
// from the first fb2/epub entry it finds.
func extractCoverFromZip(zipPath string) ([]byte, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := strings.ToLower(filepath.Base(f.Name))
		ext := strings.TrimPrefix(filepath.Ext(name), ".")
		if ext != "fb2" && ext != "epub" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil || len(data) == 0 {
			continue
		}
		switch ext {
		case "fb2":
			meta, err := extractor.ParseFB2(data)
			if err != nil {
				continue
			}
			if len(meta.Cover) > 0 {
				return meta.Cover, nil
			}
		case "epub":
			meta, err := extractor.ParseEPUB(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				continue
			}
			if len(meta.Cover) > 0 {
				return meta.Cover, nil
			}
		}
	}
	return nil, nil
}

// audioCoverNames lists image files that conventionally hold an audiobook cover.
var audioCoverNames = []string{"cover.jpg", "cover.png", "folder.jpg", "cover.jpeg", "folder.jpeg"}

// extractCoverFromAudioDir looks for cover.jpg/cover.png/folder.jpg in a
// folder and falls back to an ID3v2 APIC frame in the first .mp3 file (first
// 512 KB only, to avoid reading whole files).
func extractCoverFromAudioDir(dir string) ([]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, name := range audioCoverNames {
		for _, e := range entries {
			if !e.IsDir() && strings.EqualFold(e.Name(), name) {
				data, err := os.ReadFile(filepath.Join(dir, e.Name()))
				if err == nil && len(data) > 0 {
					return data, nil
				}
			}
		}
	}
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".mp3") {
			if data, err := readID3APIC(filepath.Join(dir, e.Name())); err == nil && len(data) > 0 {
				return data, nil
			}
		}
	}
	return nil, nil
}

// readID3APIC returns the first APIC (cover) image bytes from an ID3v2 tag,
// reading at most the first 512 KB of the file.
func readID3APIC(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data := make([]byte, 512*1024)
	n, err := io.ReadFull(f, data)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return nil, err
	}
	data = data[:n]
	if len(data) < 10 || string(data[:3]) != "ID3" {
		return nil, nil
	}
	if data[3] < 2 || data[3] > 4 {
		return nil, nil
	}
	tagSize := synchsafeInt(data[6:10])
	if tagSize < 10 || int(tagSize)+10 > len(data) {
		return nil, nil
	}
	pos := 10
	end := 10 + int(tagSize)
	for pos+10 <= end {
		frameID := string(data[pos : pos+4])
		if frameID == "\x00\x00\x00\x00" {
			break
		}
		frameSize := int(data[pos+4])<<21 | int(data[pos+5])<<14 | int(data[pos+6])<<7 | int(data[pos+7])
		if frameSize < 0 || pos+10+frameSize > end {
			break
		}
		if frameID == "APIC" {
			body := data[pos+10 : pos+10+frameSize]
			if len(body) < 2 {
				return nil, nil
			}
			// mime (latin-1 NUL), picture type (1 byte), description (NUL or NUL NUL).
			i := 0
			for i < len(body) && body[i] != 0 {
				i++
			}
			i++
			if i >= len(body) {
				return nil, nil
			}
			i++ // picture type
			if i >= len(body) {
				return nil, nil
			}
			descLen := 0
			if body[0] == 0x00 || body[0] == 0x03 {
				// latin-1 or utf-8 description: single NUL terminator.
				for i+descLen < len(body) && body[i+descLen] != 0 {
					descLen++
				}
				descLen++
			} else {
				// utf-16 description: two NUL bytes.
				for i+descLen+1 < len(body) && !(body[i+descLen] == 0 && body[i+descLen+1] == 0) {
					descLen += 2
				}
				descLen += 2
			}
			start := i + descLen
			if start >= len(body) {
				return nil, nil
			}
			img := body[start:]
			if len(img) == 0 {
				return nil, nil
			}
			return img, nil
		}
		pos += 10 + frameSize
	}
	return nil, nil
}

func synchsafeInt(b []byte) int {
	if len(b) < 4 {
		return 0
	}
	return int(b[0])<<21 | int(b[1])<<14 | int(b[2])<<7 | int(b[3])
}

// resolveCover finds a book cover using the priority: disk cache, shelf
// cover_data BLOB, local my_books file (fb2/epub/fb2.zip/audio folder), audio
// folder in BooksDir. It never touches the torrent engine unless the request
// explicitly passes ?fetch=1 (used only by the book-detail modal, never by
// card grids). When no cover is found locally it returns nil immediately so
// the handler can emit a fast 404 with a short negative cache.
func (s *Server) resolveCover(bookID int64, allowFetch bool) ([]byte, error) {
	if coverIsNegative(bookID) {
		return nil, nil
	}

	if cached, err := os.ReadFile(s.coverCachePath(bookID)); err == nil && len(cached) > 0 {
		return cached, nil
	}

	if item, err := s.DB.GetShelfItemByBookID(bookID); err == nil {
		if data, err := s.DB.ShelfCover(item.ID); err == nil && len(data) > 0 {
			s.writeCoverCache(bookID, data)
			return data, nil
		}
		if item.LocalPath != "" {
			localPath := item.LocalPath
			if !filepath.IsAbs(localPath) && s.Shelf.BooksDir != "" {
				localPath = filepath.Join(s.Shelf.BooksDir, localPath)
			}
			if data, err := extractCoverFromFile(localPath, item.Book.Ext); err == nil && len(data) > 0 {
				s.storeShelfCover(bookID, data)
				return data, nil
			}
		}
	}

	audioDir := filepath.Join(s.Shelf.BooksDir, fmt.Sprintf("audio_%d", bookID))
	if data, err := extractCoverFromAudioDir(audioDir); err == nil && len(data) > 0 {
		s.storeShelfCover(bookID, data)
		return data, nil
	}

	if !allowFetch || s.Mgr == nil {
		coverSetNegative(bookID)
		return nil, nil
	}

	select {
	case coverFetchSem <- struct{}{}:
		defer func() { <-coverFetchSem }()
	default:
		return nil, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), coverFetchTimeout)
	defer cancel()
	return s.extractCoverFromTorrent(ctx, bookID)
}

// extractCoverFromTorrent performs a lazy, cover-only extraction from the
// torrent archive (or direct file source) as a last resort.
func (s *Server) extractCoverFromTorrent(ctx context.Context, bookID int64) ([]byte, error) {
	book, err := s.DB.GetBook(bookID)
	if err != nil {
		return nil, err
	}
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(book.Ext), "."))
	if ext == "" {
		return nil, errors.New("cover: empty book extension")
	}
	var cover []byte
	consumer := func(r io.ReaderAt, size int64, src db.BookSource) error {
		var err error
		cover, err = extractor.ExtractCoverFromArchiveReader(r, size, src.ArchiveName, src.FileName, src.Ext)
		return err
	}
	if _, err := s.Mgr.WithBookArchive(ctx, bookID, book.Ext, nil, consumer); err != nil {
		if errors.Is(err, torrent.ErrNotArchive) {
			srcPath, _, err := s.Mgr.EnsureBookSourceWithProgress(ctx, bookID, book.Ext, nil)
			if err != nil {
				return nil, err
			}
			meta, err := extractor.ParseMetadata(srcPath, ext)
			if err != nil {
				return nil, err
			}
			return meta.Cover, nil
		}
		return nil, err
	}
	return cover, nil
}

// serveBookCover writes the resolved cover bytes with a proper content type and
// cache header, or a clean 404 when the book has no cover.
func (s *Server) serveBookCover(w http.ResponseWriter, r *http.Request, bookID int64) {
	allowFetch := r != nil && r.URL.Query().Get("fetch") == "1"
	data, err := s.resolveCover(bookID, allowFetch)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(data) == 0 {
		w.Header().Set("Cache-Control", "public, max-age=300")
		writeError(w, http.StatusNotFound, "cover not found")
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleBookCover(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid book id")
		return
	}
	s.serveBookCover(w, r, id)
}

func (s *Server) handleShelfCover(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid shelf id")
		return
	}
	item, err := s.DB.GetShelfItem(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "cover not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.serveBookCover(w, r, item.BookID)
}
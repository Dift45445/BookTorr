package api

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image/jpeg"
	"image/png"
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
	coverCacheDir = "covers"
	// coverFetchTimeout bounds the explicit cover download step (fetch/audio-job).
	coverFetchTimeout = 8 * time.Second
	// maxCoverFileSize is the largest sibling cover accepted as a book cover.
	maxCoverFileSize = 2 * 1024 * 1024
)

// coverNegativeTTL is how long a "no cover" result is remembered in memory
// so repeated shelf renders don't re-scan the disk every time.
const coverNegativeTTL = 2 * time.Minute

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

func coverClearNegative(bookID int64) {
	coverNegativeMu.Lock()
	delete(coverNegative, bookID)
	coverNegativeMu.Unlock()
}

// coverCachePath returns the on-disk cover location for a book.
func (s *Server) coverCachePath(bookID int64) string {
	return filepath.Join(s.coversDir(), fmt.Sprintf("%d.img", bookID))
}

// coverVersion returns the modification timestamp of the cover file so clients
// can bust browser caches after a new cover is uploaded.
func (s *Server) coverVersion(bookID int64) int64 {
	if info, err := os.Stat(s.coverCachePath(bookID)); err == nil && !info.IsDir() {
		return info.ModTime().UnixMilli()
	}
	return 0
}

// writeCoverCache stores an extracted or uploaded cover on disk for later
// direct hits.
func (s *Server) writeCoverCache(bookID int64, data []byte) {
	if len(data) == 0 {
		return
	}
	dir := s.coversDir()
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	_ = os.WriteFile(s.coverCachePath(bookID), data, 0o644)
}

func writeCoverCacheAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".cover-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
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
	// The shelf file name is built from the source format, while book.Ext may
	// point at a different available format (for example, when the user chose
	// EPUB in the format picker). Prefer the real local extension so the cover
	// is parsed with the correct reader.
	localExt := strings.ToLower(strings.TrimPrefix(filepath.Ext(localPath), "."))
	switch localExt {
	case "fb2", "epub", "zip":
		ext = localExt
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
// folder in BooksDir. It never touches the torrent engine. When no cover is
// found locally it returns nil immediately so the handler can emit a fast 404
// with a short negative cache.
func (s *Server) resolveCover(bookID int64) ([]byte, error) {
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
		// A stale "none" from an older format-picker mismatch must not hide a
		// cover forever: retry the local file once per negative-cache window.
		if item.LocalPath != "" {
			localPath := item.LocalPath
			if !filepath.IsAbs(localPath) {
				localPath = filepath.Join(s.booksDir(), localPath)
			}
			if data, err := extractCoverFromFile(localPath, item.Book.Ext); err == nil && len(data) > 0 {
				s.storeShelfCover(bookID, data)
				_ = s.DB.SetShelfCoverState(item.ID, "has")
				return data, nil
			}
			if s.Mgr != nil {
				if d, ok := s.lazyCoverFromTorrent(item); ok {
					return d, nil
				}
			}
		}
	}

	audioDir := s.audioDir(bookID)
	if data, err := extractCoverFromAudioDir(audioDir); err == nil && len(data) > 0 {
		s.storeShelfCover(bookID, data)
		if item, err := s.DB.GetShelfItemByBookID(bookID); err == nil && item.ID != 0 {
			_ = s.DB.SetShelfCoverState(item.ID, "has")
		}
		return data, nil
	}

	coverSetNegative(bookID)
	return nil, nil
}

// lazyCoverFromTorrent reads a sibling cover file from the torrent folder
// without any network activity: only files whose every piece is already
// complete locally are candidates. A missing or incomplete candidate is
// silently skipped — the state stays "unknown" and no download is started.
func (s *Server) lazyCoverFromTorrent(item *db.ShelfItem) ([]byte, bool) {
	book, err := s.DB.GetBook(item.BookID)
	if err != nil || book == nil {
		return nil, false
	}
	retry := false
	for _, src := range book.Sources {
		t, err := s.Mgr.ManagedTorrent(src.TorrentHash)
		if err != nil {
			continue
		}
		f := torrent.FindFile(t, src.FileName)
		if f == nil {
			continue
		}
		for _, cand := range coverCandidates(src) {
			cf := torrent.FindFile(t, cand)
			if cf == nil {
				continue
			}
			if cf.Length() > maxCoverFileSize {
				continue
			}
			if ok, err := s.Mgr.FileComplete(src.TorrentHash, cand); err != nil || !ok {
				retry = true
				continue
			}
			p, err := s.Mgr.FileLocalPath(src.TorrentHash, cand)
			if err != nil || p == "" {
				retry = true
				continue
			}
			info, err := os.Stat(p)
			if err != nil {
				retry = true
				continue
			}
			if info.Size() <= 0 || info.Size() > maxCoverFileSize {
				continue
			}
			data, err := os.ReadFile(p)
			if err != nil {
				retry = true
				continue
			}
			if !isCoverImage(data) {
				continue
			}
			s.storeShelfCover(item.BookID, data)
			_ = s.DB.SetShelfCoverState(item.ID, "has")
			return data, true
		}
	}
	if retry {
		_ = s.DB.SetShelfCoverState(item.ID, "unknown")
		coverSetNegative(item.BookID)
	} else {
		_ = s.DB.SetShelfCoverState(item.ID, "none")
	}
	return nil, false
}

// coverCandidates lists sibling cover names for a source. Basename-derived
// names are only valid for direct files and audio; a ZIP/archive source must
// not be turned into archive.jpg.
func coverCandidates(src db.BookSource) []string {
	dir := filepath.Dir(src.FileName)
	candidates := []string{
		filepath.Join(dir, "cover.jpg"), filepath.Join(dir, "cover.jpeg"),
		filepath.Join(dir, "cover.png"), filepath.Join(dir, "cover.webp"),
		filepath.Join(dir, "folder.jpg"), filepath.Join(dir, "folder.jpeg"),
		filepath.Join(dir, "folder.png"), filepath.Join(dir, "folder.webp"),
	}
	if src.ArchiveID != 0 {
		return candidates
	}
	ext := strings.ToLower(filepath.Ext(src.FileName))
	switch ext {
	case ".zip", ".7z", ".rar":
		return candidates
	}
	base := strings.TrimSuffix(filepath.Base(src.FileName), ext)
	for _, e := range []string{".jpg", ".jpeg", ".png", ".webp"} {
		candidates = append(candidates, filepath.Join(dir, base+e))
	}
	return candidates
}

// shelfCoverStep performs the explicit cover extraction step for a shelf book
// after a fetch or an audio job completes. It is idempotent: when the state is
// already "has" the file is not touched, and when it is "none" the step is
// skipped entirely. A network/timeout/stall error never fails the caller —
// the state is left as "unknown" so the next explicit action retries.
func (s *Server) shelfCoverStep(bookID int64) {
	item, err := s.DB.GetShelfItemByBookID(bookID)
	if err != nil || item.ID == 0 {
		return
	}
	if item.CoverState == "has" || item.CoverState == "none" {
		return
	}
	if s.Mgr == nil {
		_ = s.DB.SetShelfCoverState(item.ID, "unknown")
		return
	}

	var data []byte
	candidateSeen := false
	retry := false
	if item.LocalPath != "" {
		localPath := item.LocalPath
		if !filepath.IsAbs(localPath) {
			localPath = filepath.Join(s.booksDir(), localPath)
		}
		if d, err := extractCoverFromFile(localPath, item.Book.Ext); err == nil && len(d) > 0 {
			data = d
		}
	}
	if len(data) == 0 {
		var torrentData []byte
		torrentData, candidateSeen, retry = s.shelfCoverStepTorrent(item)
		if len(torrentData) > 0 {
			data = torrentData
		}
	}
	if len(data) > 0 {
		s.storeShelfCover(bookID, data)
		_ = s.DB.SetShelfCoverState(item.ID, "has")
		return
	}
	if retry {
		// Timeout/stall/network failure is not proof of absence: retry later.
		_ = s.DB.SetShelfCoverState(item.ID, "unknown")
		return
	}
	if !candidateSeen {
		// Proven absence without network: no candidate, an oversized candidate,
		// or a candidate that does not decode as JPEG/PNG/WebP.
		_ = s.DB.SetShelfCoverState(item.ID, "none")
		return
	}
	_ = s.DB.SetShelfCoverState(item.ID, "unknown")
}

// shelfCoverStepTorrent looks for a cover in the torrent folder next to the
// shelf book's source file (cover.jpg/folder.png/…) or, for direct files and
// audio, a sibling <basename>.jpg/.png. Candidates larger than 2 MiB in the
// torrent metadata are skipped. The download goes through the torrent path
// that holds activeReaders so eviction never truncates the file mid-read; a
// timeout/stall or a missing candidate leaves the state "unknown" without
// failing the caller.
func (s *Server) shelfCoverStepTorrent(item *db.ShelfItem) (data []byte, candidateSeen bool, retry bool) {
	book, err := s.DB.GetBook(item.BookID)
	if err != nil || book == nil {
		return nil, false, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), coverFetchTimeout)
	defer cancel()

	for _, src := range book.Sources {
		t, err := s.Mgr.ManagedTorrent(src.TorrentHash)
		if err != nil {
			continue
		}
		f := torrent.FindFile(t, src.FileName)
		if f == nil {
			continue
		}
		for _, cand := range coverCandidates(src) {
			cf := torrent.FindFile(t, cand)
			if cf == nil {
				continue
			}
			if cf.Length() > maxCoverFileSize {
				continue
			}
			path, err := s.Mgr.EnsureFileDownloaded(ctx, src.TorrentHash, cand)
			if err != nil {
				retry = true
				continue
			}
			info, err := os.Stat(path)
			if err != nil {
				retry = true
				continue
			}
			if info.Size() <= 0 || info.Size() > maxCoverFileSize {
				continue
			}
			d, err := os.ReadFile(path)
			if err != nil {
				retry = true
				continue
			}
			if !isCoverImage(d) {
				continue
			}
			candidateSeen = true
			return d, candidateSeen, false
		}
	}
	return nil, candidateSeen, retry
}

// isCoverImage reports whether data is a decodable JPEG/PNG image or a WebP
// image identified by its RIFF....WEBP signature.
func isCoverImage(data []byte) bool {
	if len(data) < 12 {
		return false
	}
	if data[0] == 0xFF && data[1] == 0xD8 {
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
		return err == nil && cfg.Width > 0 && cfg.Height > 0
	}
	if data[0] == 0x89 && data[1] == 0x50 && data[2] == 0x4E && data[3] == 0x47 {
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		return err == nil && cfg.Width > 0 && cfg.Height > 0
	}
	return string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP"
}

// serveBookCover writes the resolved cover bytes with a proper content type and
// cache header, or a clean 404 when the book has no cover. Only shelf books
// have covers; non-shelf books always get a 404 without touching the network.
func (s *Server) serveBookCover(w http.ResponseWriter, r *http.Request, bookID int64) {
	item, err := s.DB.GetShelfItemByBookID(bookID)
	if err != nil || item.ID == 0 {
		writeError(w, http.StatusNotFound, "cover not found")
		return
	}
	data, err := s.resolveCover(bookID)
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

// handleUploadBookCover accepts a user-provided cover image for a shelf book
// (text books and audiobooks alike), stores it in the covers directory and
// updates the shelf row so the cover is used everywhere.
func (s *Server) handleUploadBookCover(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid book id")
		return
	}
	item, err := s.DB.GetShelfItemByBookID(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "book is not on shelf")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if item == nil || item.ID == 0 {
		writeError(w, http.StatusNotFound, "book is not on shelf")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadCoverSize+2<<20)
	var data []byte
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		if err := r.ParseMultipartForm(maxUploadCoverSize + 1<<20); err != nil {
			writeError(w, http.StatusBadRequest, "не удалось прочитать файл обложки")
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		file, _, err := r.FormFile("cover")
		if err != nil {
			file, _, err = r.FormFile("file")
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "файл обложки не выбран")
			return
		}
		data, err = io.ReadAll(io.LimitReader(file, maxUploadCoverSize+1))
		_ = file.Close()
		if err != nil {
			writeError(w, http.StatusBadRequest, "не удалось прочитать файл обложки")
			return
		}
	} else {
		data, err = io.ReadAll(io.LimitReader(r.Body, maxUploadCoverSize+1))
		if err != nil {
			writeError(w, http.StatusBadRequest, "не удалось прочитать файл обложки")
			return
		}
	}
	if len(data) == 0 {
		writeError(w, http.StatusBadRequest, "файл обложки пуст")
		return
	}
	if len(data) > maxUploadCoverSize {
		writeError(w, http.StatusRequestEntityTooLarge, "обложка больше 10 МБ")
		return
	}
	if !isCoverImage(data) {
		writeError(w, http.StatusBadRequest, "обложка должна быть изображением JPEG, PNG или WebP")
		return
	}
	path := s.coverCachePath(id)
	if err := writeCoverCacheAtomic(path, data); err != nil {
		writeError(w, http.StatusInternalServerError, "не удалось сохранить обложку: "+err.Error())
		return
	}
	if err := s.DB.SetShelfCover(item.ID, data); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	coverClearNegative(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"book_id":       id,
		"cover_version": s.coverVersion(id),
	})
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

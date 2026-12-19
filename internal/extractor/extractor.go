// Package extractor turns a selectively downloaded torrent file into a local
// book on "My Shelf", parsing FB2/EPUB metadata along the way.
package extractor

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/bodgit/sevenzip"

	"booktorr/internal/db"
	"booktorr/internal/torrent"
)

// ProgressFunc reports downloaded bytes for the current source.
type ProgressFunc = torrent.ProgressFunc

// Service coordinates the torrent manager, database and shelf directory.
type Service struct {
	DB       *db.DB
	Mgr      *torrent.Manager
	BooksDir string
}

// NewService creates a shelf service. booksDir is created if missing.
func NewService(database *db.DB, mgr *torrent.Manager, booksDir string) (*Service, error) {
	if err := os.MkdirAll(booksDir, 0o755); err != nil {
		return nil, err
	}
	return &Service{DB: database, Mgr: mgr, BooksDir: booksDir}, nil
}

// Fetch downloads (if needed), extracts and registers a book on "My Shelf".
func (s *Service) Fetch(ctx context.Context, bookID int64) (*db.ShelfItem, error) {
	return s.FetchWithProgress(ctx, bookID, nil)
}

// FetchWithProgress is Fetch with a callback for source download progress.
func (s *Service) FetchWithProgress(ctx context.Context, bookID int64, progress ProgressFunc) (*db.ShelfItem, error) {
	return s.fetchWithProgress(ctx, bookID, 0, progress)
}

// FetchSourceWithProgress downloads the exact physical source the user picked
// on the book card (format selector) instead of the card's default source.
func (s *Service) FetchSourceWithProgress(ctx context.Context, bookID, sourceID int64, progress ProgressFunc) (*db.ShelfItem, error) {
	return s.fetchWithProgress(ctx, bookID, sourceID, progress)
}

func (s *Service) fetchWithProgress(ctx context.Context, bookID, sourceID int64, progress ProgressFunc) (*db.ShelfItem, error) {
	book, err := s.DB.GetBook(bookID)
	if err != nil {
		return nil, fmt.Errorf("book %d: %w", bookID, err)
	}

	if sourceID == 0 && strings.EqualFold(strings.TrimSpace(book.Ext), "audio") {
		// Audiobooks stream from the torrent: adding one to "My Shelf" only
		// registers the card so it appears in the Audiobooks section. Offline
		// tracks are downloaded separately via /api/shelf/{id}/download-audio.
		if item, err := s.DB.GetShelfItemByBookID(bookID); err == nil {
			return item, nil
		}
		audioDir := filepath.Join(s.BooksDir, fmt.Sprintf("audio_%d", bookID))
		if err := s.DB.AddToShelf(bookID, audioDir, nil, ""); err != nil {
			return nil, fmt.Errorf("save shelf entry: %w", err)
		}
		return s.DB.GetShelfItemByBookID(bookID)
	}

	var src db.BookSource
	if sourceID > 0 {
		resolved, srcErr := s.DB.GetBookSource(sourceID)
		if srcErr != nil {
			return nil, fmt.Errorf("book %d source %d: %w", bookID, sourceID, srcErr)
		}
		if resolved.BookID != bookID {
			return nil, fmt.Errorf("book %d: source %d belongs to book %d", bookID, sourceID, resolved.BookID)
		}
		src = *resolved
	}

	if sourceID == 0 {
		if item, err := s.DB.GetShelfItemByBookID(bookID); err == nil {
			if _, statErr := os.Stat(item.LocalPath); statErr == nil {
				return item, nil
			}
			// Stale DB entry: the file was removed manually.
			_ = s.DB.DeleteShelfItem(bookID)
		}
	}

	ext := book.Ext
	if sourceID > 0 {
		ext = src.Ext
	}
	dst := filepath.Join(s.BooksDir, ShelfFilenameExt(book, ext))
	var meta *Metadata

	if sourceID > 0 && src.ArchiveName == "" {
		var srcPath string
		srcPath, err = s.Mgr.EnsureFileDownloaded(ctx, src.TorrentHash, src.FileName)
		if err != nil {
			return nil, fmt.Errorf("download book: %w", err)
		}
		meta, err = CopyBookFile(srcPath, dst)
	} else if sourceID > 0 {
		_, err = s.Mgr.WithBookSourceArchive(ctx, book.ID, sourceID, progress, func(r io.ReaderAt, size int64, src db.BookSource) error {
			archiveName := src.ArchiveName
			if archiveName == "" {
				archiveName = src.FileName
			}
			var extractErr error
			meta, extractErr = ExtractBookFromArchiveReader(r, size, archiveName, src.FileName, src.Ext, dst)
			return extractErr
		})
	} else {
		_, err = s.Mgr.WithBookArchive(ctx, book.ID, book.Ext, progress, func(r io.ReaderAt, size int64, src db.BookSource) error {
			archiveName := src.ArchiveName
			if archiveName == "" {
				archiveName = src.FileName
			}
			var extractErr error
			meta, extractErr = ExtractBookFromArchiveReader(r, size, archiveName, src.FileName, src.Ext, dst)
			return extractErr
		})
		if errors.Is(err, torrent.ErrNotArchive) {
			var srcPath string
			srcPath, _, err = s.Mgr.EnsureBookSourceWithProgress(ctx, book.ID, book.Ext, progress)
			if err != nil {
				return nil, fmt.Errorf("download book: %w", err)
			}
			meta, err = CopyBookFile(srcPath, dst)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("extract book: %w", err)
	}

	var cover []byte
	var annotation string
	if meta != nil {
		cover = meta.Cover
		annotation = meta.Annotation
	}
	if err := s.DB.AddToShelf(book.ID, dst, cover, annotation); err != nil {
		return nil, fmt.Errorf("save shelf entry: %w", err)
	}
	if meta != nil {
		if err := s.DB.SaveShelfMetadata(book.ID, meta.Publisher, meta.City, meta.PubYear, meta.ISBN, meta.Translators); err != nil {
			return nil, fmt.Errorf("save shelf metadata: %w", err)
		}
	}
	return s.DB.GetShelfItemByBookID(book.ID)
}

// MaterializeSource makes one physical source available as a local file.
// Direct torrent files are returned from the download cache; archive entries
// are extracted into a stable cache file inside BooksDir and reused on later
// requests. Keeping the file (instead of deleting it right after the handler
// returns) matters for "open in system reader": the external application may
// read the file asynchronously, after the HTTP handler is done.
func (s *Service) MaterializeSource(ctx context.Context, bookID, sourceID int64) (string, db.BookSource, func(), error) {
	src, err := s.DB.GetBookSource(sourceID)
	if err != nil {
		return "", db.BookSource{}, func() {}, err
	}
	if src.BookID != bookID {
		return "", *src, func() {}, fmt.Errorf("book %d: source %d belongs to book %d", bookID, sourceID, src.BookID)
	}
	if s.Mgr == nil {
		return "", *src, func() {}, errors.New("torrent manager is not configured")
	}
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(src.Ext), "."))
	if src.ArchiveName == "" {
		path, dlErr := s.Mgr.EnsureFileDownloaded(ctx, src.TorrentHash, src.FileName)
		return path, *src, func() {}, dlErr
	}
	dir := s.BooksDir
	if dir == "" {
		dir = os.TempDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", *src, func() {}, err
	}
	dst := filepath.Join(dir, fmt.Sprintf("source_%d_%d.%s", bookID, sourceID, ext))
	_, err = s.Mgr.WithBookSourceArchive(ctx, bookID, sourceID, nil, func(r io.ReaderAt, size int64, resolved db.BookSource) error {
		archiveName := resolved.ArchiveName
		if archiveName == "" {
			archiveName = resolved.FileName
		}
		_, extractErr := ExtractBookFromArchiveReader(r, size, archiveName, resolved.FileName, resolved.Ext, dst)
		return extractErr
	})
	if err != nil {
		_ = os.Remove(dst)
		return "", *src, func() {}, err
	}
	return dst, *src, func() {}, nil
}

// ExtractBookFromZip extracts a book entry from a ZIP archive and parses its
// metadata. When fileName is empty the first entry with the requested
// extension is used (handy for direct *.fb2.zip torrents).
func ExtractBookFromZip(zipPath, fileName, ext, dst string) (*Metadata, error) {
	archive, err := os.Open(zipPath)
	if err != nil {
		return nil, fmt.Errorf("extract: open zip %s: %w", zipPath, err)
	}
	defer archive.Close()
	st, err := archive.Stat()
	if err != nil {
		return nil, err
	}
	return ExtractBookFromZipReader(archive, st.Size(), fileName, ext, dst)
}

// ExtractBookFromZipReader extracts one book entry through an io.ReaderAt.
// The reader may be backed by a torrent, so only the requested ZIP ranges are
// fetched from the network.
func ExtractBookFromZipReader(archive io.ReaderAt, size int64, fileName, ext, dst string) (*Metadata, error) {
	ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	if ext == "" {
		return nil, errors.New("extract: empty book extension")
	}
	if archive == nil || size <= 0 {
		return nil, errors.New("extract: empty zip archive")
	}

	zr, err := zip.NewReader(archive, size)
	if err != nil {
		return nil, fmt.Errorf("extract: open zip: %w", err)
	}

	entry := findBookEntry(zr, fileName, ext)
	if entry == nil {
		return nil, fmt.Errorf("extract: %q (*.%s) not found", fileName, ext)
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, err
	}
	rc, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	out, err := os.Create(dst)
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(out, rc); err != nil {
		out.Close()
		os.Remove(dst)
		return nil, fmt.Errorf("extract: write %s: %w", dst, err)
	}
	if err := out.Close(); err != nil {
		os.Remove(dst)
		return nil, err
	}
	meta, err := ParseMetadata(dst, ext)
	if err != nil {
		os.Remove(dst)
		return nil, err
	}
	return meta, nil
}

// ExtractBookFromArchiveReader extracts a book from either a ZIP or 7z
// archive. archiveName is used only to detect the container format.
func ExtractBookFromArchiveReader(archive io.ReaderAt, size int64, archiveName, fileName, ext, dst string) (*Metadata, error) {
	if strings.EqualFold(filepath.Ext(archiveName), ".7z") {
		return ExtractBookFrom7zReader(archive, size, fileName, ext, dst)
	}
	return ExtractBookFromZipReader(archive, size, fileName, ext, dst)
}

// ExtractBookFrom7zReader extracts one book entry from a 7z archive through an
// io.ReaderAt. The reader may be backed by a torrent, so the sevenzip package
// only requests the compressed ranges it needs.
func ExtractBookFrom7zReader(archive io.ReaderAt, size int64, fileName, ext, dst string) (*Metadata, error) {
	ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	if ext == "" {
		return nil, errors.New("extract: empty book extension")
	}
	if archive == nil || size <= 0 {
		return nil, errors.New("extract: empty 7z archive")
	}

	zr, err := sevenzip.NewReader(archive, size)
	if err != nil {
		return nil, fmt.Errorf("extract: open 7z: %w", err)
	}

	entry := find7zBookEntry(zr, fileName, ext)
	if entry == nil {
		return nil, fmt.Errorf("extract: %q (*.%s) not found in 7z", fileName, ext)
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, err
	}
	rc, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	out, err := os.Create(dst)
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(out, rc); err != nil {
		out.Close()
		os.Remove(dst)
		return nil, fmt.Errorf("extract: write %s: %w", dst, err)
	}
	if err := out.Close(); err != nil {
		os.Remove(dst)
		return nil, err
	}
	meta, err := ParseMetadata(dst, ext)
	if err != nil {
		os.Remove(dst)
		return nil, err
	}
	return meta, nil
}

func find7zBookEntry(zr *sevenzip.Reader, fileName, ext string) *sevenzip.File {
	fileName = strings.ReplaceAll(strings.TrimSpace(fileName), `\`, "/")
	want := strings.ToLower(fileName)
	wantWithExt := strings.ToLower(strings.TrimSuffix(fileName, "."+ext) + "." + ext)
	wantNoExt := strings.ToLower(strings.TrimSuffix(path.Base(wantWithExt), "."+ext))
	wantBase := path.Base(wantWithExt)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := strings.ToLower(strings.ReplaceAll(f.Name, `\`, "/"))
		base := path.Base(name)
		if name == want || name == wantWithExt || base == wantBase || base == path.Base(want) || base == wantNoExt {
			return f
		}
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := strings.ToLower(strings.ReplaceAll(f.Name, `\`, "/"))
		if strings.TrimSuffix(path.Base(name), "."+ext) == wantNoExt {
			return f
		}
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if strings.ToLower(path.Ext(f.Name)) == "."+ext {
			return f
		}
	}
	return nil
}

func findBookEntry(zr *zip.Reader, fileName, ext string) *zip.File {
	fileName = strings.ReplaceAll(strings.TrimSpace(fileName), `\`, "/")
	if fileName != "" {
		want := strings.ToLower(fileName + "." + ext)
		wantBase := path.Base(want)
		wantNoExt := strings.ToLower(strings.TrimSuffix(path.Base(want), "."+ext))
		for _, f := range zr.File {
			name := strings.ToLower(strings.ReplaceAll(f.Name, `\`, "/"))
			if name == want || path.Base(name) == wantBase {
				return f
			}
		}
		for _, f := range zr.File {
			name := strings.ToLower(strings.ReplaceAll(f.Name, `\`, "/"))
			if strings.TrimSuffix(path.Base(name), "."+ext) == wantNoExt {
				return f
			}
		}
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if strings.ToLower(path.Ext(f.Name)) == "."+ext {
			return f
		}
	}
	return nil
}

// CopyBookFile copies a direct torrent file to the shelf and parses metadata.
func CopyBookFile(srcPath, dst string) (*Metadata, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, err
	}
	in, err := os.Open(srcPath)
	if err != nil {
		return nil, err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return nil, err
	}
	if err := out.Close(); err != nil {
		return nil, err
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(srcPath)), ".")
	return ParseMetadata(dst, ext)
}

// ParseMetadata reads book metadata from a local file.
func ParseMetadata(filePath, ext string) (*Metadata, error) {
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "fb2":
		data, err := os.ReadFile(filePath)
		if err != nil {
			return nil, err
		}
		return ParseFB2(data)
	case "epub":
		f, err := os.Open(filePath)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return nil, err
		}
		return ParseEPUB(f, st.Size())
	default:
		return nil, nil
	}
}

// ShelfFilename builds a safe local file name for a shelf book.
func ShelfFilename(book *db.Book) string {
	return ShelfFilenameExt(book, book.Ext)
}

// ShelfFilenameExt builds a safe local file name using the given extension,
// so a source picked in the format selector keeps its real format.
func ShelfFilenameExt(book *db.Book, ext string) string {
	ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	if ext == "" {
		ext = "bin"
	}
	return fmt.Sprintf("%d_%s.%s", book.ID, SanitizeFilename(book.Title), ext)
}

// SanitizeFilename makes a string safe for use as a file name on Windows and
// Linux, keeping Unicode letters intact.
func SanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	var b strings.Builder
	count := 0
	for _, r := range name {
		if count >= 120 {
			break
		}
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			b.WriteRune('_')
			count++
			continue
		}
		if unicode.IsSpace(r) {
			b.WriteRune(' ')
			count++
			continue
		}
		b.WriteRune(r)
		count++
	}
	out := strings.Trim(strings.TrimSpace(b.String()), ".")
	if out == "" {
		return "book"
	}
	return out
}

// MIMEForExt returns the HTTP MIME type for a book extension.
func MIMEForExt(ext string) string {
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "fb2":
		return "application/x-fictionbook+xml"
	case "epub":
		return "application/epub+zip"
	case "pdf":
		return "application/pdf"
	case "djvu":
		return "image/vnd.djvu"
	case "azw3":
		return "application/vnd.amazon.ebook"
	case "mobi":
		return "application/x-mobipocket-ebook"
	case "txt":
		return "text/plain; charset=utf-8"
	case "rtf":
		return "application/rtf"
	default:
		return "application/octet-stream"
	}
}

// IsDownloadOnlyExt reports formats that are download/open-in-external-app only:
// no EPUB conversion and no chapter reading is offered for them.
func IsDownloadOnlyExt(ext string) bool {
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "azw3", "mobi", "djvu":
		return true
	}
	return false
}

// DownloadName builds a human-friendly file name for Content-Disposition.
func DownloadName(book *db.Book) string {
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(book.Ext), "."))
	if ext == "" {
		ext = "bin"
	}
	author := strings.TrimSpace(book.Authors)
	title := strings.TrimSpace(book.Title)
	name := title
	if author != "" && title != "" {
		name = author + " - " + title
	}
	return SanitizeFilename(name) + "." + ext
}

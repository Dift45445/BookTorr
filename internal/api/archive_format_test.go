package api

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"booktorr/internal/extractor"
)

func zipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestArchiveSourceFormatDownloadAndFetch covers the format picker for books
// whose files live inside a ZIP archive (the INPX case): downloading the
// selected source must stream that exact entry instead of returning 400, and
// fetching it must put that format on the shelf.
func TestArchiveSourceFormatDownloadAndFetch(t *testing.T) {
	resetCoverNegative()
	fb2 := "fb2 archive payload"
	pdf := "%PDF-1.4 archive pdf payload"
	f := newCoverFixture(t, map[string]string{
		"lib/fmt.zip": string(zipBytes(t, map[string]string{
			"fmt.fb2":    fb2,
			"fmt.pdf":    pdf,
			"filler.bin": strings.Repeat("x", 1<<20),
		})),
	})
	var torrentID int64
	if err := f.db.QueryRow(`SELECT id FROM torrents WHERE info_hash=?`, f.hash).Scan(&torrentID); err != nil {
		t.Fatalf("torrent id: %v", err)
	}
	res, err := f.db.Exec(`INSERT INTO archives(torrent_id,name) VALUES (?,'fmt.zip')`, torrentID)
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	archiveID, _ := res.LastInsertId()
	res, err = f.db.Exec(`INSERT INTO books(dedup_hash,title,authors) VALUES ('archive-format','Архивная книга','Автор')`)
	if err != nil {
		t.Fatalf("book: %v", err)
	}
	bookID, _ := res.LastInsertId()
	sourceIDs := map[string]int64{}
	for _, src := range []struct{ name, ext string }{
		{"fmt.fb2", "fb2"},
		{"fmt.pdf", "pdf"},
	} {
		res, err := f.db.Exec(`INSERT INTO book_sources
			(book_id,torrent_id,archive_id,file_name,ext,file_size,lib_id,lib_rate,date_added)
			VALUES (?,?,?,?,?,?,?,?,?)`,
			bookID, torrentID, archiveID, src.name, src.ext, 100, "", 0, "")
		if err != nil {
			t.Fatalf("source %s: %v", src.name, err)
		}
		id, _ := res.LastInsertId()
		sourceIDs[src.ext] = id
	}

	booksDir := filepath.Join(f.base, "my_books")
	shelf, err := extractor.NewService(f.db, f.mgr, booksDir)
	if err != nil {
		t.Fatal(err)
	}
	f.srv.Shelf = shelf
	f.srv.fetches = newFetchCoordinator(shelf, nil)
	srv := httptest.NewServer(f.srv.Handler())
	defer srv.Close()
	f.connectSeeder(t)
	// Make the archive complete before exercising format selection: this test
	// covers the download/fetch path, while selective extraction has its own
	// test in internal/extractor.
	f.download(t, "fmt.zip")

	resp, err := http.Get(fmt.Sprintf("%s/api/books/%d/download?source_id=%d", srv.URL, bookID, sourceIDs["pdf"]))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("download archive pdf: status=%d body=%s", resp.StatusCode, body)
	}
	if string(body) != pdf {
		t.Fatalf("download archive pdf: got %q, want %q", body, pdf)
	}

	resp, err = http.Post(fmt.Sprintf("%s/api/books/%d/fetch?source_id=%d", srv.URL, bookID, sourceIDs["pdf"]), "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fetch archive pdf: status=%d body=%s", resp.StatusCode, raw)
	}
	item, err := f.db.GetShelfItemByBookID(bookID)
	if err != nil {
		t.Fatalf("shelf item: %v", err)
	}
	if got := filepath.Ext(item.LocalPath); got != ".pdf" {
		t.Fatalf("shelf file ext = %q, want .pdf (path %q)", got, item.LocalPath)
	}
	fh, err := os.Open(item.LocalPath)
	if err != nil {
		t.Fatalf("open shelf file: %v", err)
	}
	stored, err := io.ReadAll(fh)
	_ = fh.Close()
	if err != nil {
		t.Fatal(err)
	}
	if string(stored) != pdf {
		t.Fatalf("shelf file = %q, want the selected PDF bytes", stored)
	}

	// The default (no source_id) download must still work after a format
	// was fetched, using the shelf copy.
	resp, err = http.Get(fmt.Sprintf("%s/api/books/%d/download", srv.URL, bookID))
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != pdf {
		t.Fatalf("default download after fetch: status=%d body=%q", resp.StatusCode, body)
	}
}

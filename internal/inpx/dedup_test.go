package inpx_test

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"booktorr/internal/db"
	"booktorr/internal/inpx"
)

func makeDedupINPX(t *testing.T, archive string, shared, unique int, prefix string, withDeleted bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	si, err := zw.Create("structure.info")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(si, "AUTHOR;GENRE;TITLE;SERIES;SERNO;FILE;SIZE;LIBID;DEL;EXT;DATE;LANG;LIBRATE;KEYWORDS;")
	w, err := zw.Create(archive + ".inp")
	if err != nil {
		t.Fatal(err)
	}
	sep := string([]byte{0x04})
	line := func(author, title, series, file, del string) string {
		return strings.Join([]string{
			author, "sf", title, series, "1", file, "1024", "L" + file,
			del, "fb2", "2024-01-15", "ru", "5", "",
		}, sep)
	}
	for i := 0; i < shared; i++ {
		fmt.Fprintln(w, line("Иванов,Иван,Иванович", fmt.Sprintf("Общая книга %d", i+1), "Общая серия", fmt.Sprintf("s%d", i+1), "0"))
	}
	for i := 0; i < unique; i++ {
		fmt.Fprintln(w, line("Петров,Пётр,Сергеевич", fmt.Sprintf("Уникальная %s %d", prefix, i+1), "Своя серия", fmt.Sprintf("%s%d", prefix, i+1), "0"))
	}
	if withDeleted {
		fmt.Fprintln(w, line("Удалённый,Автор,", "Удалённая книга", "", "deleted", "1"))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCrossTorrentDedupAndWAL(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "catalog.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	torrentA, err := database.InsertTorrent("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "a.inpx", 0)
	if err != nil {
		t.Fatal(err)
	}
	torrentB, err := database.InsertTorrent("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "b.inpx", 0)
	if err != nil {
		t.Fatal(err)
	}

	const shared, unique = 80, 20
	for i, tc := range []struct {
		torrentID int64
		archive   string
		prefix    string
		deleted   bool
	}{
		{torrentA, "a", "A", true},
		{torrentB, "b", "B", false},
	} {
		data := makeDedupINPX(t, tc.archive, shared, unique, tc.prefix, tc.deleted)
		results, err := (&inpx.Parser{BatchSize: 17}).ParseBytes(data)
		if err != nil {
			t.Fatalf("parse %d: %v", i, err)
		}
		for _, result := range results {
			if err := database.BatchInsertBooks(tc.torrentID, result.Books); err != nil {
				t.Fatalf("insert %d: %v", i, err)
			}
		}
		if err := database.FinalizeImport(); err != nil {
			t.Fatalf("finalize %d: %v", i, err)
		}
	}

	var books, sources, fts int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&books); err != nil {
		t.Fatal(err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM book_sources`).Scan(&sources); err != nil {
		t.Fatal(err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM books_fts`).Scan(&fts); err != nil {
		t.Fatal(err)
	}
	if want := shared + 2*unique; books != want {
		t.Errorf("books = %d, want %d (dedup failed)", books, want)
	}
	if want := 2 * (shared + unique); sources != want {
		t.Errorf("sources = %d, want %d", sources, want)
	}
	if fts != books {
		t.Errorf("FTS rows = %d, want %d", fts, books)
	}

	countA, err := database.BookCountForTorrent(torrentA)
	if err != nil {
		t.Fatal(err)
	}
	countB, err := database.BookCountForTorrent(torrentB)
	if err != nil {
		t.Fatal(err)
	}
	if countA != shared+unique || countB != shared+unique {
		t.Errorf("torrent counts = %d/%d, want %d", countA, countB, shared+unique)
	}

	found, total, err := database.SearchBooks("Общая книга 42", "", "", 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(found) != 1 {
		t.Errorf("shared search total = %d, books = %d, want 1", total, len(found))
	}
	book, err := database.GetBook(found[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	srcs, err := database.ListSources(book.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(srcs) != 2 {
		t.Errorf("shared book sources = %d, want 2", len(srcs))
	}

	if err := database.UpdateTorrentStatus("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", db.StatusIndexed, countA); err != nil {
		t.Fatal(err)
	}
	if err := database.CheckpointWAL(); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(dbPath + "-wal"); err == nil && fi.Size() != 0 {
		t.Errorf("WAL size = %d, want 0", fi.Size())
	}
}

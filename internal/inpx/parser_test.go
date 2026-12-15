package inpx_test

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"booktorr/internal/db"
	"booktorr/internal/inpx"
)

// generateTestInpx creates an .inpx archive with `count` books spread over `numInp` .inp files.
func generateTestInpx(t *testing.T, count, numInp int) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	// Write structure.info
	si, _ := zw.Create("structure.info")
	fmt.Fprint(si, "AUTHOR;GENRE;TITLE;SERIES;SERNO;FILE;SIZE;LIBID;DEL;EXT;DATE;LANG;LIBRATE;KEYWORDS;")

	perFile := count / numInp

	for fi := 0; fi < numInp; fi++ {
		archiveName := fmt.Sprintf("f.fb2-%06d-%06d", fi*perFile+1, (fi+1)*perFile)
		inpName := archiveName + ".inp"
		w, _ := zw.Create(inpName)

		// Generate books
		start := fi * perFile
		end := start + perFile
		if fi == numInp-1 {
			end = count
		}

		sep := string([]byte{0x04})
		for i := start; i < end; i++ {
			// Alternate: even books have 1 author, odd — 2 authors; mix cyrillic/latin titles
			var authors string
			if i%2 == 0 {
				authors = fmt.Sprintf("Иванов,Иван,Иванович")
			} else {
				authors = fmt.Sprintf("Петров,Пётр,Сергеевич:Сидорова,Анна,")
			}

			series := ""
			seriesNo := ""
			if i%3 == 0 {
				series = "Тестовая Серия"
				seriesNo = fmt.Sprintf("%d", i%50+1)
			}

			line := strings.Join([]string{
				authors, // AUTHOR
				"sf",    // GENRE
				fmt.Sprintf("Тестовая книга %d", i), // TITLE
				series,                       // SERIES
				seriesNo,                     // SERNO
				fmt.Sprintf("%d", i+1000000), // FILE
				"102400",                     // SIZE
				fmt.Sprintf("LIB%d", i),      // LIBID
				"0",                          // DEL
				"fb2",                        // EXT
				"2024-01-15",                 // DATE
				"ru",                         // LANG
				"4",                          // LIBRATE
				"тест,книга",                 // KEYWORDS
			}, sep)
			fmt.Fprintln(w, line)
		}

		// Add a few deleted books (DEL=1) that should be skipped
		for d := 0; d < 5; d++ {
			line := strings.Join([]string{
				"Удалённый,Автор,",
				"sf",
				fmt.Sprintf("Удалённая книга %d", d),
				"", "", fmt.Sprintf("%d", 9000000+d),
				"512", "", "1", "fb2", "", "ru", "", "",
			}, sep)
			fmt.Fprintln(w, line)
		}
	}

	zw.Close()
	return buf.Bytes()
}

func TestParserPerformance(t *testing.T) {
	const totalBooks = 10_000
	const numInpFiles = 2

	data := generateTestInpx(t, totalBooks, numInpFiles)
	t.Logf("Generated .inpx size: %d bytes", len(data))

	p := &inpx.Parser{}
	start := time.Now()
	results, err := p.ParseBytes(data)
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	var total int
	for _, r := range results {
		total += len(r.Books)
	}

	t.Logf("Parsed %d books from %d .inp files in %s", total, len(results), elapsed)

	if total != totalBooks {
		t.Errorf("Expected %d books, got %d", totalBooks, total)
	}
	if elapsed > time.Second {
		t.Errorf("Parsing took %s, expected < 1s", elapsed)
	}
	if len(results) != numInpFiles {
		t.Errorf("Expected %d result sets, got %d", numInpFiles, len(results))
	}
}

func TestParserDeletedSkipped(t *testing.T) {
	sep := string([]byte{0x04})
	// Create minimal .inpx with 3 books: 2 normal, 1 deleted
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	si, _ := zw.Create("structure.info")
	fmt.Fprint(si, "AUTHOR;GENRE;TITLE;SERIES;SERNO;FILE;SIZE;LIBID;DEL;EXT;DATE;LANG;LIBRATE;KEYWORDS;")
	w, _ := zw.Create("books.inp")
	lines := []string{
		strings.Join([]string{"Автор,Один,", "sf", "Книга 1", "", "", "1", "1024", "L1", "0", "fb2", "2024", "ru", "", ""}, sep),
		strings.Join([]string{"Автор,Два,", "sf", "Книга 2", "", "", "2", "1024", "L2", "1", "fb2", "2024", "ru", "", ""}, sep), // DEL=1
		strings.Join([]string{"Автор,Три,", "sf", "Книга 3", "", "", "3", "1024", "L3", "0", "epub", "2024", "en", "", ""}, sep),
	}
	for _, l := range lines {
		fmt.Fprintln(w, l)
	}
	zw.Close()

	p := &inpx.Parser{}
	results, err := p.ParseBytes(buf.Bytes())
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("Expected 1 result, got %d", len(results))
	}
	if len(results[0].Books) != 2 {
		t.Errorf("Expected 2 books (deleted skipped), got %d", len(results[0].Books))
	}
	for _, b := range results[0].Books {
		if b.FileName == "2" {
			t.Error("Deleted book should not be included")
		}
	}
}

func TestParserMultipleAuthors(t *testing.T) {
	sep := string([]byte{0x04})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	si, _ := zw.Create("structure.info")
	fmt.Fprint(si, "AUTHOR;GENRE;TITLE;SERIES;SERNO;FILE;SIZE;LIBID;DEL;EXT;DATE;LANG;LIBRATE;KEYWORDS;")
	w, _ := zw.Create("test.inp")
	line := strings.Join([]string{
		"Толстой,Лев,Николаевич:Достоевский,Фёдор,Михайлович",
		"classic", "Совместный труд", "", "", "42", "2048", "LX", "0", "fb2", "2020", "ru", "", "",
	}, sep)
	fmt.Fprintln(w, line)
	zw.Close()

	p := &inpx.Parser{}
	results, err := p.ParseBytes(buf.Bytes())
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if len(results[0].Books) != 1 {
		t.Fatalf("Expected 1 book, got %d", len(results[0].Books))
	}
	authors := results[0].Books[0].Authors
	if !strings.Contains(authors, "Толстой") || !strings.Contains(authors, "Достоевский") {
		t.Errorf("Authors not correctly normalized: %q", authors)
	}
	t.Logf("Authors: %s", authors)
}

func TestParserCustomStructureInfo(t *testing.T) {
	// Custom field order: swap TITLE and AUTHOR positions
	sep := string([]byte{0x04})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	si, _ := zw.Create("structure.info")
	fmt.Fprint(si, "TITLE;AUTHOR;EXT;FILE;SIZE;DEL;GENRE;SERIES;SERNO;LIBID;DATE;LANG;LIBRATE;KEYWORDS;")
	w, _ := zw.Create("custom.inp")
	line := strings.Join([]string{
		"Моя Книга",         // TITLE
		"Кузнецов,Алексей,", // AUTHOR
		"epub",              // EXT
		"789",               // FILE
		"4096",              // SIZE
		"0",                 // DEL
		"fiction",           // GENRE
		"",                  // SERIES
		"",                  // SERNO
		"LCustom",           // LIBID
		"2023-05-01",        // DATE
		"ru",                // LANG
		"5",                 // LIBRATE
		"",                  // KEYWORDS
	}, sep)
	fmt.Fprintln(w, line)
	zw.Close()

	p := &inpx.Parser{}
	results, err := p.ParseBytes(buf.Bytes())
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if len(results[0].Books) != 1 {
		t.Fatalf("Expected 1 book, got %d", len(results[0].Books))
	}
	b := results[0].Books[0]
	if b.Title != "Моя Книга" {
		t.Errorf("Wrong title: %q", b.Title)
	}
	if !strings.Contains(b.Authors, "Кузнецов") {
		t.Errorf("Wrong authors: %q", b.Authors)
	}
	if b.Ext != "epub" {
		t.Errorf("Wrong ext: %q", b.Ext)
	}
}

func TestDBBatchInsertAndFTS(t *testing.T) {
	// Use in-memory SQLite for testing
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open DB: %v", err)
	}
	defer database.Close()

	// Insert a fake torrent
	torrentID, err := database.InsertTorrent("aabbccddeeff001122334455", "magnet:?test", 0)
	if err != nil {
		t.Fatalf("InsertTorrent: %v", err)
	}

	// Generate 10000 books
	const totalBooks = 10_000
	data := generateTestInpx(t, totalBooks, 2)
	p := &inpx.Parser{}
	results, err := p.ParseBytes(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	// Insert all books in batches
	start := time.Now()
	var inserted int
	for _, r := range results {
		for i := range r.Books {
			if r.Books[i].ArchiveName != r.ArchiveName {
				t.Fatalf("Book archive name %q != result archive %q", r.Books[i].ArchiveName, r.ArchiveName)
			}
		}
		if err := database.BatchInsertBooks(torrentID, r.Books); err != nil {
			t.Fatalf("BatchInsertBooks: %v", err)
		}
		inserted += len(r.Books)
	}
	elapsed := time.Since(start)
	t.Logf("Inserted %d books into DB in %s", inserted, elapsed)
	if elapsed > 5*time.Second {
		t.Errorf("Insertion took %s, expected < 5s", elapsed)
	}

	// Verify count
	count, err := database.BookCountForTorrent(torrentID)
	if err != nil {
		t.Fatalf("BookCountForTorrent: %v", err)
	}
	if count != totalBooks {
		t.Errorf("Expected %d books in DB, got %d", totalBooks, count)
	}

	// Test FTS search — search for "Тестовая книга 500"
	searchStart := time.Now()
	books, total, err := database.SearchBooks("Тестовая книга 500", "", "", 1, 10)
	searchElapsed := time.Since(searchStart)
	if err != nil {
		t.Fatalf("SearchBooks: %v", err)
	}
	t.Logf("FTS search returned %d total hits in %s", total, searchElapsed)
	if len(books) == 0 {
		t.Error("FTS search returned no results for 'Тестовая книга 500'")
	}
	if searchElapsed > 10*time.Millisecond {
		t.Logf("WARNING: FTS search took %s (expected < 10ms)", searchElapsed)
	}

	// Test author search
	booksA, totalA, err := database.SearchBooks("Иванов", "", "", 1, 20)
	if err != nil {
		t.Fatalf("SearchBooks by author: %v", err)
	}
	t.Logf("Author search 'Иванов' returned %d hits", totalA)
	if len(booksA) == 0 {
		t.Error("Author FTS search returned no results")
	}

	// Test series filter
	_, totalS, err := database.SearchBooks("", "", "Тестовая Серия", 1, 20)
	if err != nil {
		t.Fatalf("SearchBooks by series: %v", err)
	}
	t.Logf("Series filter 'Тестовая Серия' returned %d hits", totalS)
	if totalS == 0 {
		t.Error("Series search returned no results")
	}
}

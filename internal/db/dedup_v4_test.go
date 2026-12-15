package db

import (
	"os"
	"path/filepath"
	"testing"
)

// dedupSeedV4 inserts two cards that share normalized title and author but
// differ in series, language, spacing and author word order. Old-style hashes
// are stored, as a pre-v4 database would have them.
func dedupSeedV4(t *testing.T, db *DB) {
	t.Helper()
	mustExec := func(q string, args ...any) {
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("seed exec: %v", err)
		}
	}
	if _, err := db.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
		t.Fatalf("seed pragma: %v", err)
	}
	mustExec(`INSERT INTO torrents(id,info_hash,source,status) VALUES
		(1,'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','a.torrent','INDEXED'),
		(2,'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','b.torrent','INDEXED')`)
	mustExec(`INSERT INTO books(id,dedup_hash,title,authors,series,lang,year,created_at) VALUES
		(1,'old-1','Пикник  на обочине!','Стругацкий, Аркадий','Сталкер','ru',1972,'2020-01-01'),
		(2,'old-2','пикник на обочине','Аркадий Стругацкий','','',1972,'2020-01-02')`)
	mustExec(`INSERT INTO book_sources(id,book_id,torrent_id,file_name,ext,file_size) VALUES
		(1,1,1,'a.fb2','fb2',100),
		(2,2,2,'b.epub','epub',200)`)
	mustExec(`INSERT INTO book_series(book_id,series_id,ser_no) VALUES(1,10,1)`)
	mustExec(`INSERT INTO book_genres(book_id,genre_id) VALUES(1,5),(2,6)`)
	mustExec(`INSERT INTO user_book_meta(dedup_hash,is_favorite,user_rating,reading_progress,review,custom_tags,updated_at) VALUES
		('old-1',1,5,10,'первая','tag1','2020-01-01'),
		('old-2',0,4,80,'вторая','tag2','2020-01-02')`)
	mustExec(`INSERT INTO my_shelf(book_id,local_path) VALUES(1,'')`)
}

func TestDedupMergeV4NormalizesAndMerges(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Exec(`DELETE FROM settings WHERE key='dedup_merge_version'`); err != nil {
		t.Fatal(err)
	}
	dedupSeedV4(t, database)
	if err := database.migrateDedupV4(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var cards int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&cards); err != nil {
		t.Fatal(err)
	}
	if cards != 1 {
		t.Fatalf("books after merge: %d, want 1", cards)
	}
	var sources int
	if err := database.QueryRow(`SELECT COUNT(*) FROM book_sources WHERE book_id=1`).Scan(&sources); err != nil {
		t.Fatal(err)
	}
	if sources != 2 {
		t.Fatalf("sources on survivor: %d, want 2", sources)
	}
	var hash string
	if err := database.QueryRow(`SELECT dedup_hash FROM books WHERE id=1`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	want := DedupHash("Пикник  на обочине!", "Стругацкий, Аркадий", "Сталкер", 1, "ru")
	if hash != want {
		t.Fatalf("dedup_hash = %q, want %q", hash, want)
	}
	var marker string
	if err := database.QueryRow(`SELECT COALESCE((SELECT value FROM settings WHERE key='dedup_merge_version'),'')`).Scan(&marker); err != nil {
		t.Fatal(err)
	}
	if marker != "5" {
		t.Fatalf("marker = %q, want 5", marker)
	}

	// The newest personal state must survive under the new hash.
	var fav, rating, progress int
	var review, tags string
	if err := database.QueryRow(`SELECT is_favorite,user_rating,reading_progress,review,custom_tags FROM user_book_meta WHERE dedup_hash=?`, want).
		Scan(&fav, &rating, &progress, &review, &tags); err != nil {
		t.Fatalf("meta: %v", err)
	}
	if fav != 1 || rating != 4 || progress != 80 || review != "вторая" || tags != "tag2" {
		t.Fatalf("merged meta = fav=%d rating=%d progress=%d review=%q tags=%q", fav, rating, progress, review, tags)
	}
}

func TestDedupMergeV4Idempotent(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Exec(`DELETE FROM settings WHERE key='dedup_merge_version'`); err != nil {
		t.Fatal(err)
	}
	dedupSeedV4(t, database)
	if err := database.migrateDedupV4(); err != nil {
		t.Fatalf("first migrate: %v", err)
	}
	var before int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := database.migrateDedupV4(); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	var after int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if before != after || after != 1 {
		t.Fatalf("not idempotent: %d -> %d, want 1 -> 1", before, after)
	}
}

func TestDedupMergeV4AutoOnOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "booktorr.db")

	database, err := Open(path)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	if _, err := database.Exec(`DELETE FROM settings WHERE key='dedup_merge_version'`); err != nil {
		t.Fatalf("clear marker: %v", err)
	}
	dedupSeedV4(t, database)
	if err := database.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	var marker string
	if err := reopened.QueryRow(`SELECT COALESCE((SELECT value FROM settings WHERE key='dedup_merge_version'),'')`).Scan(&marker); err != nil {
		t.Fatal(err)
	}
	if marker != "5" {
		t.Fatalf("marker after auto-migration = %q, want 5", marker)
	}
	for _, suffix := range []string{".bak-4", ".bak-5"} {
		if _, err := os.Stat(path + suffix); err != nil {
			t.Fatalf("%s not created on Open: %v", suffix, err)
		}
	}
	var cards int
	if err := reopened.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&cards); err != nil {
		t.Fatal(err)
	}
	if cards != 1 {
		t.Fatalf("books after auto-merge: %d, want 1", cards)
	}
}

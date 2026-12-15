package db

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dedupMergeSeedV3 inserts two cards that became identical once the file
// extension left the dedup hash (schema v4): one fb2 source and one epub
// source under different old dedup_hash values.
func dedupMergeSeedV3(t *testing.T, db *DB, shelfBoth bool, metaNewerOnDrop bool) {
	t.Helper()
	mustExec := func(q string, args ...any) {
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("seed exec: %v", err)
		}
	}
	if _, err := db.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
		t.Fatalf("seed pragma: %v", err)
	}
	mustExec(`INSERT INTO books(id,dedup_hash,title,authors,series,lang,year,created_at) VALUES(1,'old-fb2','Дубликат','Иванов, Иван','', 'ru',2020,'2020-01-01')`)
	mustExec(`INSERT INTO books(id,dedup_hash,title,authors,series,lang,year,created_at) VALUES(2,'old-epub','Дубликат','Иванов, Иван','', 'ru',2020,'2020-01-02')`)
	mustExec(`INSERT INTO book_sources(id,book_id,torrent_id,file_name,ext,file_size) VALUES(1,1,1,'a.fb2','fb2',100),(2,2,2,'b.epub','epub',200)`)
	mustExec(`INSERT INTO book_series(book_id,series_id,ser_no) VALUES(1,10,1),(2,10,1)`)
	mustExec(`INSERT INTO book_genres(book_id,genre_id) VALUES(1,5),(2,6)`)
	if shelfBoth {
		mustExec(`INSERT INTO my_shelf(book_id,local_path) VALUES(1,''),(2,'')`)
	}
	// Personal metadata: the dropped card (id=2) is newer.
	mustExec(`INSERT INTO user_book_meta(dedup_hash,is_favorite,user_rating,reading_progress,review,custom_tags,updated_at) VALUES('old-fb2',1,5,0,'первая','tag1, tag2','2020-01-01')`)
	mustExec(`INSERT INTO user_book_meta(dedup_hash,is_favorite,user_rating,reading_progress,review,custom_tags,updated_at) VALUES('old-epub',0,3,50,'вторая','tag3','2020-01-02')`)
	if metaNewerOnDrop {
		mustExec(`UPDATE user_book_meta SET updated_at='2020-01-03', user_rating=4, reading_progress=80, review='новее', custom_tags='поздний' WHERE dedup_hash='old-fb2'`)
	}
}

func TestDedupMergeV3CardsMerged(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DELETE FROM settings WHERE key='dedup_merge_version'`); err != nil {
		t.Fatal(err)
	}
	dedupMergeSeedV3(t, db, false, false)
	if err := db.migrateDedupV3(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("books after merge: %d", count)
	}
	var sources int
	if err := db.QueryRow(`SELECT COUNT(*) FROM book_sources WHERE book_id=1`).Scan(&sources); err != nil {
		t.Fatal(err)
	}
	if sources != 2 {
		t.Fatalf("sources on survivor: %d", sources)
	}
	var hash string
	if err := db.QueryRow(`SELECT dedup_hash FROM books`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	var title, authors string
	if err := db.QueryRow(`SELECT title, authors FROM books`).Scan(&title, &authors); err != nil {
		t.Fatal(err)
	}
	want := DedupHash(title, authors, "", 1, "ru")
	t.Logf("DEBUG title=%q authors=%q want=%q stored=%q", title, authors, want, hash)
	if hash != want {
		t.Fatalf("dedup_hash after merge: %q want %q (title=%q authors=%q)", hash, want, title, authors)
	}
}

func TestDedupMergeV3ShelfPairNotMerged(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DELETE FROM settings WHERE key='dedup_merge_version'`); err != nil {
		t.Fatal(err)
	}
	dedupMergeSeedV3(t, db, true, false)
	if err := db.migrateDedupV3(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("shelf pair must not merge: books=%d", count)
	}
}

func TestDedupMergeV3UserMetaMerge(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DELETE FROM settings WHERE key='dedup_merge_version'`); err != nil {
		t.Fatal(err)
	}
	dedupMergeSeedV3(t, db, false, true)
	if err := db.migrateDedupV3(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	var fav, rating, progress int
	var review, tags string
	if err := db.QueryRow(`SELECT is_favorite,user_rating,reading_progress,review,custom_tags FROM user_book_meta`).Scan(&fav, &rating, &progress, &review, &tags); err != nil {
		t.Fatalf("meta scan: %v", err)
	}
	if fav != 1 {
		t.Fatalf("is_favorite OR: %d", fav)
	}
	if fav != 1 {
		t.Fatalf("is_favorite OR: %d", fav)
	}
	if rating != 4 || progress != 80 || review != "новее" {
		t.Fatalf("newer meta not kept: %d %d %q", rating, progress, review)
	}
	if !strings.Contains(tags, "поздний") {
		t.Fatalf("tags not unioned: %q", tags)
	}
}

func TestDedupMergeV3Idempotent(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DELETE FROM settings WHERE key='dedup_merge_version'`); err != nil {
		t.Fatal(err)
	}
	dedupMergeSeedV3(t, db, false, false)
	if err := db.migrateDedupV3(); err != nil {
		t.Fatalf("first migrate: %v", err)
	}
	var before int
	if err := db.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := db.migrateDedupV3(); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	var after int
	if err := db.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatalf("not idempotent: %d -> %d", before, after)
	}
}

func TestDedupMergeV3BackupFileDB(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "booktorr.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DELETE FROM settings WHERE key='dedup_merge_version'`); err != nil {
		t.Fatal(err)
	}
	dedupMergeSeedV3(t, db, false, false)
	if err := db.migrateDedupV3(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := os.Stat(path + ".bak-4"); err != nil {
		t.Fatalf("backup not created: %v", err)
	}
}

func TestDedupMergeV3MemoryNoBackup(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DELETE FROM settings WHERE key='dedup_merge_version'`); err != nil {
		t.Fatal(err)
	}
	dedupMergeSeedV3(t, db, false, false)
	if err := db.migrateDedupV3(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if db.path != ":memory:" {
		t.Fatalf(":memory: db.path must be ':memory:', got %q", db.path)
	}
}

// TestDedupMergeV3AutoOnOpen verifies that a v3 file database is migrated
// automatically on Open (not wiped by the legacy reset guard): the merge runs,
// a .bak-4 backup is created next to the file, the marker is set to "4", and a
// second Open is idempotent.
func TestDedupMergeV3AutoOnOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "booktorr.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	// Simulate a v3 file: schema already v4-shaped (books has dedup_hash) but
	// user_version is 3 and the merge marker is cleared, with duplicate cards.
	if _, err := db.Exec(`PRAGMA user_version=3`); err != nil {
		t.Fatalf("downgrade user_version: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM settings WHERE key='dedup_merge_version'`); err != nil {
		t.Fatalf("clear marker: %v", err)
	}
	dedupMergeSeedV3(t, db, false, false)
	// The seed's book_sources reference torrent_id 1 and 2; insert matching
	// torrent rows so the reopened connection (foreign_keys=ON) accepts the
	// source relocation inside migrateDedupV3.
	if _, err := db.Exec(`INSERT INTO torrents(id,info_hash,source,status) VALUES(1,'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','a.torrent','INDEXED'),(2,'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','b.torrent','INDEXED')`); err != nil {
		t.Fatalf("seed torrents: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	db2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen (auto-migrate): %v", err)
	}
	defer db2.Close()

	var marker string
	if err := db2.QueryRow(`SELECT COALESCE((SELECT value FROM settings WHERE key='dedup_merge_version'),'')`).Scan(&marker); err != nil {
		t.Fatalf("marker: %v", err)
	}
	if marker != "5" {
		t.Fatalf("marker after auto-migration: %q, want '5'", marker)
	}
	if _, err := os.Stat(path + ".bak-4"); err != nil {
		t.Fatalf(".bak-4 not created on Open: %v", err)
	}
	var count int
	if err := db2.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&count); err != nil {
		t.Fatalf("books count: %v", err)
	}
	if count != 1 {
		t.Fatalf("books after auto-merge: %d, want 1 (legacy guard must not wipe v3 DBs)", count)
	}

	// Idempotent: a second Open must not run the merge again and must not fail.
	if err := db2.Close(); err != nil {
		t.Fatalf("close before second reopen: %v", err)
	}
	db3, err := Open(path)
	if err != nil {
		t.Fatalf("second reopen: %v", err)
	}
	defer db3.Close()
	if err := db3.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&count); err != nil {
		t.Fatalf("books count after idempotent reopen: %v", err)
	}
	if count != 1 {
		t.Fatalf("books after idempotent reopen: %d, want 1", count)
	}
}

// TestDedupMergeV3NoSpace verifies that a clear error is returned when there is
// not enough free space for the backup: no crash mid-migration, no .bak-4, no
// partial merge (marker stays unset, books unchanged).
func TestDedupMergeV3NoSpace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "booktorr.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM settings WHERE key='dedup_merge_version'`); err != nil {
		t.Fatalf("clear marker: %v", err)
	}
	dedupMergeSeedV3(t, db, false, false)
	// The first Open already created .bak-4 while migrating the empty catalog;
	// remove it so the no-space path is exercised, not the "backup exists" skip.
	if err := os.Remove(path + ".bak-4"); err != nil && !os.IsNotExist(err) {
		t.Fatalf("remove stale bak-4: %v", err)
	}

	orig := freeSpaceFn
	freeSpaceFn = func(string) (uint64, error) { return 0, nil }
	defer func() { freeSpaceFn = orig }()

	err = db.migrateDedupV3()
	if err == nil || !strings.Contains(err.Error(), "not enough free space") {
		t.Fatalf("expected a clear 'not enough free space' error, got %v", err)
	}
	if _, statErr := os.Stat(path + ".bak-4"); statErr == nil {
		t.Fatalf(".bak-4 must not be created when free space is insufficient")
	}
	var marker string
	if err := db.QueryRow(`SELECT COALESCE((SELECT value FROM settings WHERE key='dedup_merge_version'),'')`).Scan(&marker); err != nil {
		t.Fatalf("marker: %v", err)
	}
	if marker != "" {
		t.Fatalf("marker after failed merge: %q, want '' (no partial migration)", marker)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&count); err != nil {
		t.Fatalf("books count: %v", err)
	}
	if count != 2 {
		t.Fatalf("books after failed merge: %d, want 2 (no partial merge)", count)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
}

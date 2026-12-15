package db

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateCoverStateV5Idempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "booktorr.db")

	db1, err := Open(path)
	if err != nil {
		t.Fatalf("Open first: %v", err)
	}
	// Simulate an old v4 database that predates the cover_state column:
	// drop the column and lower user_version so the next Open runs the migration.
	if _, err := db1.Exec(`ALTER TABLE my_shelf DROP COLUMN cover_state`); err != nil {
		t.Fatalf("drop cover_state: %v", err)
	}
	if _, err := db1.Exec(`PRAGMA user_version=4`); err != nil {
		t.Fatalf("downgrade user_version: %v", err)
	}
	if _, err := db1.Exec(`INSERT INTO books(id, dedup_hash, title) VALUES (1,'h1','t1'), (2,'h2','t2')`); err != nil {
		t.Fatalf("seed books: %v", err)
	}
	if _, err := db1.Exec(`INSERT INTO my_shelf(book_id, local_path, cover_data) VALUES (1,'x',x'ffd8'), (2,'y',NULL)`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	db1.Close()

	db2, err := Open(path)
	if err != nil {
		t.Fatalf("Open second (migration): %v", err)
	}
	defer db2.Close()

	var version int
	if err := db2.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != schemaVersion {
		t.Fatalf("user_version=%d err=%v", version, err)
	}
	if ok, err := db2.columnExists("my_shelf", "cover_state"); err != nil || !ok {
		t.Fatalf("cover_state column missing: ok=%v err=%v", ok, err)
	}
	rows, err := db2.Query(`SELECT book_id, cover_state FROM my_shelf ORDER BY book_id`)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer rows.Close()
	got := map[int64]string{}
	for rows.Next() {
		var id int64
		var st string
		if err := rows.Scan(&id, &st); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got[id] = st
	}
	if got[1] != "has" || got[2] != "unknown" {
		t.Fatalf("fill states: %v", got)
	}

	// Idempotent: a second Open must not fail and must not overwrite states.
	if _, err := db2.Exec(`UPDATE my_shelf SET cover_state='none' WHERE book_id=2`); err != nil {
		t.Fatalf("force none: %v", err)
	}
	db2.Close()

	db3, err := Open(path)
	if err != nil {
		t.Fatalf("Open third (idempotency): %v", err)
	}
	defer db3.Close()
	var st string
	if err := db3.QueryRow(`SELECT cover_state FROM my_shelf WHERE book_id=2`).Scan(&st); err != nil || st != "none" {
		t.Fatalf("idempotency broken: state=%q err=%v", st, err)
	}
}

func TestMigrateCoverStateV5MemoryHasColumn(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	if ok, err := database.columnExists("my_shelf", "cover_state"); err != nil || !ok {
		t.Fatalf("memory db must ship cover_state in CREATE TABLE: ok=%v err=%v", ok, err)
	}
}

func TestShelfCoverStateSetters(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	if _, err := database.Exec(`INSERT INTO books(id, dedup_hash, title) VALUES (7,'h7','t7')`); err != nil {
		t.Fatalf("seed book: %v", err)
	}
	if err := database.AddToShelf(7, "my_books/b7.fb2", nil, ""); err != nil {
		t.Fatalf("AddToShelf: %v", err)
	}
	var id int64
	if err := database.QueryRow(`SELECT id FROM my_shelf WHERE book_id=7`).Scan(&id); err != nil {
		t.Fatalf("lookup id: %v", err)
	}
	var st string
	if err := database.QueryRow(`SELECT cover_state FROM my_shelf WHERE id=?`, id).Scan(&st); err != nil || st != "unknown" {
		t.Fatalf("default state=%q err=%v", st, err)
	}
	if err := database.SetShelfCoverState(id, "none"); err != nil {
		t.Fatalf("SetShelfCoverState: %v", err)
	}
	if err := database.QueryRow(`SELECT cover_state FROM my_shelf WHERE id=?`, id).Scan(&st); err != nil || st != "none" {
		t.Fatalf("state after set=%q err=%v", st, err)
	}
	if err := database.SetShelfCover(id, []byte{0xFF, 0xD8}); err != nil {
		t.Fatalf("SetShelfCover: %v", err)
	}
	if err := database.QueryRow(`SELECT cover_state, length(cover_data) FROM my_shelf WHERE id=?`, id).Scan(&st, &st); err != nil {
		t.Fatalf("query after set cover: %v", err)
	}
	if st != "has" {
		_ = os.WriteFile(filepath.Join(t.TempDir(), "probe"), nil, 0o644)
	}
	var state string
	if err := database.QueryRow(`SELECT cover_state FROM my_shelf WHERE id=?`, id).Scan(&state); err != nil || state != "has" {
		t.Fatalf("state after SetShelfCover=%q err=%v", state, err)
	}
}

func TestShelfItemCoverStateScanned(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	if _, err := database.Exec(`INSERT INTO books(id, dedup_hash, title) VALUES (3,'h3','t3')`); err != nil {
		t.Fatalf("seed book: %v", err)
	}
	if err := database.AddToShelf(3, "my_books/b3.fb2", []byte{0xFF, 0xD8}, "ann"); err != nil {
		t.Fatalf("AddToShelf: %v", err)
	}
	items, err := database.ListShelf()
	if err != nil || len(items) != 1 {
		t.Fatalf("ListShelf: %v %d", err, len(items))
	}
	if items[0].CoverState != "has" || !items[0].HasCover {
		t.Fatalf("scan: CoverState=%q HasCover=%v", items[0].CoverState, items[0].HasCover)
	}
}

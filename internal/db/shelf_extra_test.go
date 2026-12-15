package db_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"booktorr/internal/db"
)

func seedShelfBooks(t *testing.T, database *db.DB, count int) []int64 {
	t.Helper()
	torrentID, err := database.InsertTorrent("ffffffffffffffffffffffffffffffffffffffff", "magnet:?xt=urn:btih:ffff", 0)
	if err != nil {
		t.Fatal(err)
	}
	books := make([]db.BookInsert, 0, count)
	for i := 0; i < count; i++ {
		books = append(books, db.BookInsert{
			DedupHash:   "shelf-hash-" + string(rune('a'+i)),
			ArchiveName: "a.zip",
			FileName:    "book" + string(rune('a'+i)) + ".fb2",
			Ext:         "fb2",
			Title:       "Книга " + string(rune('A'+i)),
			Authors:     "Автор",
			FileSize:    100 * int64(i+1),
		})
	}
	if err := database.BatchInsertBooks(torrentID, books); err != nil {
		t.Fatal(err)
	}
	rows, err := database.Query(`SELECT id FROM books ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(ids) != count {
		t.Fatalf("book ids = %v, want %d", ids, count)
	}
	return ids
}

func shelfBookOrder(t *testing.T, database *db.DB) []int64 {
	t.Helper()
	items, err := database.ListShelf()
	if err != nil {
		t.Fatal(err)
	}
	out := make([]int64, len(items))
	for i, item := range items {
		out[i] = item.BookID
	}
	return out
}

func TestUpdateShelfOrderPartialUnknownAndAppend(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	ids := seedShelfBooks(t, database, 4)
	for _, id := range ids {
		if err := database.AddToShelf(id, "book.fb2", nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	// New books are appended in insertion order.
	if got := shelfBookOrder(t, database); len(got) != 4 || got[0] != ids[0] || got[3] != ids[3] {
		t.Fatalf("initial shelf order = %v, want %v", got, ids)
	}

	if err := database.UpdateShelfOrder([]int64{ids[2], 999999, ids[0], ids[2]}); err != nil {
		t.Fatalf("UpdateShelfOrder: %v", err)
	}
	want := []int64{ids[2], ids[0], ids[1], ids[3]}
	got := shelfBookOrder(t, database)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order after partial update = %v, want %v", got, want)
		}
	}

	var positions []int
	for _, id := range got {
		var pos int
		if err := database.QueryRow(`SELECT sort_order FROM my_shelf WHERE book_id=?`, id).Scan(&pos); err != nil {
			t.Fatal(err)
		}
		positions = append(positions, pos)
	}
	for i, pos := range positions {
		if pos != i+1 {
			t.Fatalf("sort_order positions = %v, want consecutive 1..N", positions)
		}
	}
}

func TestEnsureShelfOrderV8Migration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "booktorr.db")
	database, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ids := seedShelfBooks(t, database, 3)
	for _, id := range ids {
		if err := database.AddToShelf(id, "book.fb2", nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	// Distinct historical timestamps: newest is ids[1], then ids[2], then ids[0].
	for _, pair := range []struct {
		id  int64
		at  string
	}{
		{ids[0], "2024-01-01 10:00:00"},
		{ids[1], "2024-01-03 10:00:00"},
		{ids[2], "2024-01-02 10:00:00"},
	} {
		if _, err := database.Exec(`UPDATE my_shelf SET added_at=? WHERE book_id=?`, pair.at, pair.id); err != nil {
			t.Fatal(err)
		}
	}

	// Simulate a schema v7 database without my_shelf.sort_order.
	if _, err := database.Exec(`ALTER TABLE my_shelf DROP COLUMN sort_order`); err != nil {
		t.Fatalf("drop sort_order: %v", err)
	}
	if _, err := database.Exec(`PRAGMA user_version = 7`); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := db.Open(path)
	if err != nil {
		t.Fatalf("reopen v7 database: %v", err)
	}

	var version int
	if err := reopened.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 8 {
		t.Fatalf("user_version = %d, want 8", version)
	}
	got := shelfBookOrder(t, reopened)
	want := []int64{ids[1], ids[2], ids[0]}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("migrated order = %v, want newest-first %v", got, want)
		}
	}
	cols, err := reopened.Query(`PRAGMA table_info(my_shelf)`)
	if err != nil {
		t.Fatal(err)
	}
	hasSortOrder := false
	for cols.Next() {
		var cid, notNull, pk int
		var name, colType string
		var dflt any
		if err := cols.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			cols.Close()
			t.Fatal(err)
		}
		if name == "sort_order" {
			hasSortOrder = true
		}
	}
	if err := cols.Close(); err != nil {
		t.Fatal(err)
	}
	if !hasSortOrder {
		t.Fatal("my_shelf.sort_order column was not added by migration")
	}
	// Re-running the migration path must be idempotent.
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := db.Open(path)
	if err != nil {
		t.Fatalf("reopen v8 database: %v", err)
	}
	defer again.Close()
	if got := shelfBookOrder(t, again); len(got) != 3 || got[0] != ids[1] {
		t.Fatalf("order changed after second open: %v", got)
	}
}

func TestShelfCollectionsCRUDAndCascade(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	ids := seedShelfBooks(t, database, 3)

	id, err := database.CreateShelfCollection("На отпуск", "static", "{}", []int64{ids[1], ids[0], ids[1], 424242})
	if err != nil {
		t.Fatalf("CreateShelfCollection: %v", err)
	}
	created, err := database.GetShelfCollection(id)
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != "На отпуск" || created.Kind != "static" || len(created.BookIDs) != 2 || created.BookIDs[0] != ids[1] || created.BookIDs[1] != ids[0] {
		t.Fatalf("created collection = %+v", created)
	}

	smartID, err := database.CreateShelfCollection("Умная", "smart", `{"favorite":true}`, []int64{ids[0]})
	if err != nil {
		t.Fatal(err)
	}
	smart, err := database.GetShelfCollection(smartID)
	if err != nil {
		t.Fatal(err)
	}
	if smart.Kind != "smart" || smart.Rules != `{"favorite":true}` || len(smart.BookIDs) != 0 {
		t.Fatalf("smart collection = %+v", smart)
	}

	collections, err := database.ListShelfCollections()
	if err != nil {
		t.Fatal(err)
	}
	if len(collections) != 2 {
		t.Fatalf("collections = %d, want 2", len(collections))
	}

	// Updating replaces items and metadata.
	if err := database.UpdateShelfCollection(id, "Выходные", "static", "{}", []int64{ids[2], 555}); err != nil {
		t.Fatalf("UpdateShelfCollection: %v", err)
	}
	updated, err := database.GetShelfCollection(id)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "Выходные" || len(updated.BookIDs) != 1 || updated.BookIDs[0] != ids[2] {
		t.Fatalf("updated collection = %+v", updated)
	}

	// Switching static to smart clears book ids.
	if err := database.UpdateShelfCollection(id, "Умная снова", "smart", `{"min_rating":4}`, []int64{ids[0], ids[1]}); err != nil {
		t.Fatalf("UpdateShelfCollection to smart: %v", err)
	}
	updated, err = database.GetShelfCollection(id)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Kind != "smart" || len(updated.BookIDs) != 0 {
		t.Fatalf("smart updated collection = %+v", updated)
	}

	if err := database.UpdateShelfCollection(999999, "X", "static", "{}", nil); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("update missing collection err = %v, want sql.ErrNoRows", err)
	}
	if err := database.DeleteShelfCollection(999999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("delete missing collection err = %v, want sql.ErrNoRows", err)
	}

	if err := database.DeleteShelfCollection(id); err != nil {
		t.Fatalf("DeleteShelfCollection: %v", err)
	}
	// Deleting a collection cascades its items.
	var leftover int
	if err := database.QueryRow(`SELECT COUNT(*) FROM shelf_collection_items WHERE collection_id IN (?,?)`, id, smartID).Scan(&leftover); err != nil {
		t.Fatal(err)
	}
	if leftover != 0 {
		t.Fatalf("collection items left after delete = %d, want 0", leftover)
	}
	collections, err = database.ListShelfCollections()
	if err != nil {
		t.Fatal(err)
	}
	if len(collections) != 1 || collections[0].ID != smartID {
		t.Fatalf("collections after delete = %+v", collections)
	}
}

func TestEnsureShelfCollectionCreatesAndMerges(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	ids := seedShelfBooks(t, database, 3)

	id, created, err := database.EnsureShelfCollection("Гарри Поттер (перевод Росмэн)", []int64{ids[0], ids[1]})
	if err != nil {
		t.Fatalf("EnsureShelfCollection create: %v", err)
	}
	if !created || id == 0 {
		t.Fatalf("created=%v id=%d, want new collection", created, id)
	}
	// A second call with the same name (case-insensitive) must not duplicate
	// the collection and must append only new books.
	againID, againCreated, err := database.EnsureShelfCollection("гарри поттер (перевод росмэн)", []int64{ids[1], ids[2]})
	if err != nil {
		t.Fatalf("EnsureShelfCollection merge: %v", err)
	}
	if againCreated || againID != id {
		t.Fatalf("again id=%d created=%v, want existing %d", againID, againCreated, id)
	}
	collection, err := database.GetShelfCollection(id)
	if err != nil {
		t.Fatal(err)
	}
	if collection.Kind != "static" || len(collection.BookIDs) != 3 ||
		collection.BookIDs[0] != ids[0] || collection.BookIDs[1] != ids[1] || collection.BookIDs[2] != ids[2] {
		t.Fatalf("merged collection = %+v", collection)
	}

	// A smart collection with the same series rule already represents the
	// series and must be reused instead of creating a duplicate.
	smartName := "Умный цикл"
	if _, err := database.CreateShelfCollection("Другой цикл", "smart", `{"series":"`+smartName+`"}`, nil); err != nil {
		t.Fatal(err)
	}
	smartID, ok, err := database.EnsureShelfCollection(smartName, []int64{ids[0]})
	if err != nil {
		t.Fatalf("EnsureShelfCollection smart: %v", err)
	}
	if ok || smartID == 0 {
		t.Fatalf("smart collection not reused: id=%d created=%v", smartID, ok)
	}
	list, err := database.ListShelfCollections()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("collections = %d, want 2 (no duplicate for matching smart rule)", len(list))
	}
}

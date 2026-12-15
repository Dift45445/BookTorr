package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ensureShelfOrderV8 adds my_shelf.sort_order to an existing database and
// initializes it from the historical newest-first order.
func (db *DB) ensureShelfOrderV8() error {
	has, err := db.columnExists("my_shelf", "sort_order")
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.Exec(`ALTER TABLE my_shelf ADD COLUMN sort_order INTEGER NOT NULL DEFAULT 0`); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT id FROM my_shelf ORDER BY added_at DESC, id DESC`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE my_shelf SET sort_order=? WHERE id=?`, i+1, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpdateShelfOrder persists the manual order of shelf books. Unknown IDs are
// ignored; shelf entries omitted from the list keep their relative order after
// the provided ones so a partial update can never hide a book.
func (db *DB) UpdateShelfOrder(bookIDs []int64) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	seen := make(map[int64]bool, len(bookIDs))
	position := 0
	for _, bookID := range bookIDs {
		if bookID <= 0 || seen[bookID] {
			continue
		}
		res, err := tx.Exec(`UPDATE my_shelf SET sort_order=? WHERE book_id=?`, position+1, bookID)
		if err != nil {
			return err
		}
		affected, _ := res.RowsAffected()
		if affected > 0 {
			position++
			seen[bookID] = true
		}
	}
	rows, err := tx.Query(`SELECT book_id FROM my_shelf
		ORDER BY CASE WHEN sort_order>0 THEN 0 ELSE 1 END, sort_order, added_at DESC, id DESC`)
	if err != nil {
		return err
	}
	var remaining []int64
	for rows.Next() {
		var bookID int64
		if err := rows.Scan(&bookID); err != nil {
			rows.Close()
			return err
		}
		if !seen[bookID] {
			remaining = append(remaining, bookID)
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, bookID := range remaining {
		position++
		if _, err := tx.Exec(`UPDATE my_shelf SET sort_order=? WHERE book_id=?`, position, bookID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ShelfCollection is a user-created collection on "My Shelf". Static
// collections store explicit book ids; smart collections store a JSON rule
// evaluated by the client against the current shelf.
type ShelfCollection struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	Rules     string    `json:"rules"`
	BookIDs   []int64   `json:"book_ids"`
	CreatedAt time.Time `json:"created_at"`
}

func (db *DB) ListShelfCollections() ([]ShelfCollection, error) {
	rows, err := db.queryRead(`SELECT id,name,kind,rules,created_at FROM shelf_collections ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ShelfCollection
	for rows.Next() {
		var c ShelfCollection
		var created string
		if err := rows.Scan(&c.ID, &c.Name, &c.Kind, &c.Rules, &created); err != nil {
			return nil, err
		}
		c.CreatedAt, _ = time.Parse(time.RFC3339, created)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		itemRows, err := db.queryRead(`SELECT book_id FROM shelf_collection_items WHERE collection_id=? ORDER BY position, book_id`, out[i].ID)
		if err != nil {
			return nil, err
		}
		for itemRows.Next() {
			var bookID int64
			if err := itemRows.Scan(&bookID); err != nil {
				itemRows.Close()
				return nil, err
			}
			out[i].BookIDs = append(out[i].BookIDs, bookID)
		}
		if err := itemRows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (db *DB) GetShelfCollection(id int64) (*ShelfCollection, error) {
	var c ShelfCollection
	var created string
	err := db.queryRowRead(`SELECT id,name,kind,rules,created_at FROM shelf_collections WHERE id=?`, id).
		Scan(&c.ID, &c.Name, &c.Kind, &c.Rules, &created)
	if err != nil {
		return nil, err
	}
	c.CreatedAt, _ = time.Parse(time.RFC3339, created)
	rows, err := db.queryRead(`SELECT book_id FROM shelf_collection_items WHERE collection_id=? ORDER BY position, book_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var bookID int64
		if err := rows.Scan(&bookID); err != nil {
			return nil, err
		}
		c.BookIDs = append(c.BookIDs, bookID)
	}
	return &c, rows.Err()
}

func (db *DB) CreateShelfCollection(name, kind, rules string, bookIDs []int64) (int64, error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck
	res, err := tx.Exec(`INSERT INTO shelf_collections(name,kind,rules) VALUES (?,?,?)`, name, kind, rules)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if kind == "static" {
		if err := replaceShelfCollectionItems(tx, id, bookIDs); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

func (db *DB) UpdateShelfCollection(id int64, name, kind, rules string, bookIDs []int64) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	res, err := tx.Exec(`UPDATE shelf_collections SET name=?, kind=?, rules=? WHERE id=?`, name, kind, rules, id)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return sql.ErrNoRows
	}
	if _, err := tx.Exec(`DELETE FROM shelf_collection_items WHERE collection_id=?`, id); err != nil {
		return err
	}
	if kind == "static" {
		if err := replaceShelfCollectionItems(tx, id, bookIDs); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func replaceShelfCollectionItems(tx *sql.Tx, collectionID int64, bookIDs []int64) error {
	seen := make(map[int64]bool, len(bookIDs))
	pos := 0
	for _, bookID := range bookIDs {
		if bookID <= 0 || seen[bookID] {
			continue
		}
		seen[bookID] = true
		pos++
		if _, err := tx.Exec(`INSERT OR IGNORE INTO shelf_collection_items(collection_id,book_id,position)
			SELECT ?, id, ? FROM books WHERE id=?`, collectionID, pos, bookID); err != nil {
			return fmt.Errorf("collection item %d: %w", bookID, err)
		}
	}
	return nil
}

// EnsureShelfCollection creates or updates the static shelf collection that
// mirrors a catalog collection. Existing books keep their order and new ids are
// appended; a matching smart collection is treated as already present.
func (db *DB) EnsureShelfCollection(name string, bookIDs []int64) (int64, bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, false, fmt.Errorf("shelf collection name is required")
	}
	list, err := db.ListShelfCollections()
	if err != nil {
		return 0, false, err
	}
	lower := strings.ToLower(name)
	for _, c := range list {
		if strings.ToLower(strings.TrimSpace(c.Name)) == lower {
			if c.Kind == "smart" {
				return c.ID, false, nil
			}
			seen := make(map[int64]bool, len(c.BookIDs)+len(bookIDs))
			merged := make([]int64, 0, len(c.BookIDs)+len(bookIDs))
			for _, id := range c.BookIDs {
				if id > 0 && !seen[id] {
					seen[id] = true
					merged = append(merged, id)
				}
			}
			for _, id := range bookIDs {
				if id > 0 && !seen[id] {
					seen[id] = true
					merged = append(merged, id)
				}
			}
			if err := db.UpdateShelfCollection(c.ID, c.Name, "static", "{}", merged); err != nil {
				return 0, false, err
			}
			return c.ID, false, nil
		}
		if c.Kind == "smart" {
			var rules struct {
				Series string `json:"series"`
			}
			if json.Unmarshal([]byte(c.Rules), &rules) == nil &&
				strings.ToLower(strings.TrimSpace(rules.Series)) == lower {
				return c.ID, false, nil
			}
		}
	}
	id, err := db.CreateShelfCollection(name, "static", "{}", bookIDs)
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

func (db *DB) DeleteShelfCollection(id int64) error {
	res, err := db.Exec(`DELETE FROM shelf_collections WHERE id=?`, id)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

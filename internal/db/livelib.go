package db

import (
	"fmt"
	"strings"
)

// FindBooksByFTS returns books matching an FTS5 query over books_fts.
// It is used by the LiveLib importer: the caller builds a safe query from
// normalized title/author tokens and scores the returned candidates in Go.
func (db *DB) FindBooksByFTS(query string, limit int) ([]Book, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := db.queryRead(bookSelect+`
		WHERE b.id IN (SELECT rowid FROM books_fts WHERE books_fts MATCH ?)
		ORDER BY b.id LIMIT ?`, query, limit)
	if err != nil {
		return nil, fmt.Errorf("fts candidates: %w", err)
	}
	defer rows.Close()
	var out []Book
	for rows.Next() {
		bk, err := scanBook(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *bk)
	}
	return out, rows.Err()
}

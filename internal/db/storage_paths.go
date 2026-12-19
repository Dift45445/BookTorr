package db

import (
	"os"
	"path/filepath"
	"strings"
)

// RewriteShelfPathPrefix updates absolute local_path values under oldPrefix so
// they point into newPrefix after the books directory was relocated.
func (db *DB) RewriteShelfPathPrefix(oldPrefix, newPrefix string) error {
	oldPrefix = filepath.Clean(oldPrefix)
	newPrefix = filepath.Clean(newPrefix)
	if oldPrefix == "" || newPrefix == "" || oldPrefix == newPrefix {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	rows, err := tx.Query(`SELECT id, local_path FROM my_shelf WHERE local_path <> ''`)
	if err != nil {
		return err
	}
	type pathUpdate struct {
		id   int64
		path string
	}
	var updates []pathUpdate
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			_ = rows.Close()
			return err
		}
		if !filepath.IsAbs(p) {
			continue
		}
		var next string
		if p == oldPrefix {
			next = newPrefix
		} else if strings.HasPrefix(p, oldPrefix+string(os.PathSeparator)) {
			next = filepath.Join(newPrefix, p[len(oldPrefix)+1:])
		} else {
			continue
		}
		updates = append(updates, pathUpdate{id: id, path: next})
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	for _, u := range updates {
		if _, err := tx.Exec(`UPDATE my_shelf SET local_path=? WHERE id=?`, u.path, u.id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

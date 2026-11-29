package db

import (
	"database/sql"
	"errors"
	"fmt"
)

// Settings is a small key/value store used by the HTTP API and headless mode.
// Unknown keys are preserved so newer builds can share an older database.
type Settings map[string]string

// GetSettings loads every setting.
func (db *DB) GetSettings() (Settings, error) {
	rows, err := db.queryRead(`SELECT key,value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(Settings)
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		out[key] = value
	}
	return out, rows.Err()
}

// GetSetting returns one setting or an empty string when it is absent.
func (db *DB) GetSetting(key string) (string, error) {
	var value string
	err := db.queryRowRead(`SELECT value FROM settings WHERE key=?`, key).Scan(&value)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return value, nil
}

// SetSetting writes one setting.
func (db *DB) SetSetting(key, value string) error {
	_, err := db.Exec(`
		INSERT INTO settings(key,value) VALUES (?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	if err != nil {
		return fmt.Errorf("save setting %q: %w", key, err)
	}
	return nil
}

// SetSettings writes several settings in one transaction.
func (db *DB) SetSettings(values Settings) error {
	if len(values) == 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	for key, value := range values {
		if _, err := tx.Exec(`
			INSERT INTO settings(key,value) VALUES (?,?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value); err != nil {
			return fmt.Errorf("save setting %q: %w", key, err)
		}
	}
	return tx.Commit()
}

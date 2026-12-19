package db

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// DB wraps sql.DB with helper methods. Writes go through the embedded *sql.DB
// (a single connection, because the INPX importer uses connection-local TEMP
// tables). Reads use a separate query_only pool so a long import or VACUUM does
// not block search, catalog and OPDS requests.
type DB struct {
	*sql.DB

	path       string
	read       *sql.DB
	readShared bool

	catalogMu    sync.RWMutex
	catalogCache map[string]*CatalogFacets
	catalogGen   uint64
}

// OpenOptions tunes the SQLite pools. The zero value matches the desktop
// defaults; headless OPDS deployments on small boards use a smaller cache.
type OpenOptions struct {
	// CacheSizeKB is the page cache per connection (negative means KiB).
	// Zero selects the default 16 MiB.
	CacheSizeKB int
	// ReadConns is the size of the read-only pool. Zero selects 8.
	ReadConns int
}

const defaultCacheSizeKB = -16384

func (o OpenOptions) cacheSize() int {
	if o.CacheSizeKB == 0 {
		return defaultCacheSizeKB
	}
	return o.CacheSizeKB
}

func (o OpenOptions) readConns() int {
	if o.ReadConns <= 0 {
		return 8
	}
	return o.ReadConns
}

// Open opens (or creates) the SQLite database at path and applies migrations.
// Build with -tags fts5 to get FTS5 support.
func Open(path string) (*DB, error) {
	return OpenWithOptions(path, OpenOptions{})
}

// OpenWithOptions is Open with an explicit pool configuration.
func OpenWithOptions(path string, opts OpenOptions) (*DB, error) {
	cache := opts.cacheSize()
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout%%3d15000&_pragma=journal_mode%%28WAL%%29&_pragma=synchronous%%28NORMAL%%29&_pragma=foreign_keys%%281%%29&_pragma=cache_size%%28%d%%29&_pragma=temp_store%%28MEMORY%%29&_txlock=immediate", path, cache)
	raw, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("db.Open: %w", err)
	}
	// TEMP staging tables used by the INPX importer are connection-local, so
	// the write pool must stay at one connection unless the importer is
	// refactored. Reads use a separate pool.
	raw.SetMaxOpenConns(1)
	if err := raw.Ping(); err != nil {
		return nil, fmt.Errorf("db.Ping: %w", err)
	}
	db := &DB{DB: raw, path: path, catalogCache: make(map[string]*CatalogFacets)}
	if err := db.applySchema(); err != nil {
		return nil, fmt.Errorf("db.applySchema: %w", err)
	}
	if isMemoryPath(path) {
		// A second connection to ":memory:" would see a different database.
		db.read = raw
		db.readShared = true
		if _, err := raw.Exec(`PRAGMA foreign_keys=ON`); err != nil {
			return nil, fmt.Errorf("db.Open read pragma: %w", err)
		}
		return db, nil
	}
	readDSN := fmt.Sprintf("file:%s?_pragma=busy_timeout%%3d15000&_pragma=query_only%%281%%29&_pragma=cache_size%%28%d%%29&_pragma=temp_store%%28MEMORY%%29", path, cache)
	read, err := sql.Open("sqlite", readDSN)
	if err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("db.Open read: %w", err)
	}
	read.SetMaxOpenConns(opts.readConns())
	read.SetMaxIdleConns(opts.readConns())
	if err := read.Ping(); err != nil {
		_ = read.Close()
		_ = raw.Close()
		return nil, fmt.Errorf("db.Ping read: %w", err)
	}
	if _, err := read.Exec(`PRAGMA foreign_keys=ON`); err != nil {
		_ = read.Close()
		_ = raw.Close()
		return nil, fmt.Errorf("db.Open read pragma: %w", err)
	}
	db.read = read
	return db, nil
}

func isMemoryPath(path string) bool {
	return path == ":memory:" || strings.Contains(strings.ToLower(path), "mode=memory")
}

// Close closes the read pool and the writer.
func (db *DB) Close() error {
	var readErr error
	if db.read != nil && !db.readShared {
		readErr = db.read.Close()
	}
	if err := db.DB.Close(); readErr == nil {
		return err
	}
	return readErr
}

func (db *DB) queryRead(query string, args ...any) (*sql.Rows, error) {
	return db.read.Query(query, args...)
}

func (db *DB) queryRowRead(query string, args ...any) *sql.Row {
	return db.read.QueryRow(query, args...)
}

func (db *DB) applySchema() error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	var legacyBooks int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='books'`).Scan(&legacyBooks); err != nil {
		return err
	}
	// Only pre-v2 catalogs (a books table without dedup_hash) are wiped and
	// rebuilt from the INPX. v2/v3 file databases already carry dedup_hash and
	// must be migrated by migrateDedupV3 instead of being reset on Open.
	reset := false
	if legacyBooks > 0 {
		hasDedup, err := db.columnExists("books", "dedup_hash")
		if err != nil {
			return err
		}
		reset = !hasDedup
	}
	if reset {
		if err := db.resetLegacyCatalog(); err != nil {
			return err
		}
	}

	if _, err := db.Exec(`PRAGMA foreign_keys=ON`); err != nil {
		return err
	}
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	if err := db.ensureTorrentColumns(); err != nil {
		return err
	}
	if err := db.ensureEditionColumns(); err != nil {
		return err
	}
	if err := db.migrateDedupV3(); err != nil {
		return fmt.Errorf("db.migrateDedupV3: %w", err)
	}
	if err := db.migrateDedupV4(); err != nil {
		return fmt.Errorf("db.migrateDedupV4: %w", err)
	}
	if err := db.migrateCoverStateV5(); err != nil {
		return fmt.Errorf("db.migrateCoverStateV5: %w", err)
	}
	if err := db.ensureShelfOrderV8(); err != nil {
		return fmt.Errorf("db.ensureShelfOrderV8: %w", err)
	}
	if err := db.migrateFTSYo(); err != nil {
		return fmt.Errorf("db.migrateFTSYo: %w", err)
	}
	if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		return err
	}
	if reset {
		if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
			return err
		}
		if _, err := db.Exec(`VACUUM`); err != nil {
			return err
		}
		_, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
		return err
	}
	return nil
}

// resetLegacyCatalog removes the pre-v2 catalog but keeps the torrents table
// and the torrent source/cache files. The catalog is rebuilt from the INPX.
func (db *DB) resetLegacyCatalog() error {
	if _, err := db.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
		return err
	}
	statements := []string{
		`DROP TRIGGER IF EXISTS books_fts_insert`,
		`DROP TRIGGER IF EXISTS books_fts_delete`,
		`DROP TRIGGER IF EXISTS books_fts_update`,
		`DROP TABLE IF EXISTS books_fts`,
		`DROP TABLE IF EXISTS search_presets`,
		`DROP TABLE IF EXISTS user_book_meta`,
		`DROP TABLE IF EXISTS favorite_authors`,
		`DROP TABLE IF EXISTS my_shelf`,
		`DROP TABLE IF EXISTS book_sources`,
		`DROP TABLE IF EXISTS editions`,
		`DROP TABLE IF EXISTS archives`,
		`DROP TABLE IF EXISTS book_series`,
		`DROP TABLE IF EXISTS book_genres`,
		`DROP TABLE IF EXISTS series_dict`,
		`DROP TABLE IF EXISTS genres_dict`,
		`DROP TABLE IF EXISTS books`,
	}
	for _, stmt := range statements {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`UPDATE torrents SET book_count=0, status='PENDING', indexed_at=NULL`); err != nil {
		return err
	}
	_, err := db.Exec(`PRAGMA foreign_keys=ON`)
	return err
}

func (db *DB) ensureTorrentColumns() error {
	hasPriority, err := db.columnExists("torrents", "priority")
	if err != nil {
		return err
	}
	if !hasPriority {
		if _, err := db.Exec(`ALTER TABLE torrents ADD COLUMN priority INTEGER NOT NULL DEFAULT 1`); err != nil {
			return err
		}
	}
	hasParent, err := db.columnExists("torrents", "parent_id")
	if err != nil {
		return err
	}
	if !hasParent {
		if _, err := db.Exec(`ALTER TABLE torrents ADD COLUMN parent_id INTEGER NULL REFERENCES torrents(id) ON DELETE CASCADE`); err != nil {
			return err
		}
		if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_torrents_parent ON torrents(parent_id)`); err != nil {
			return err
		}
	}
	return nil
}

// ensureEditionColumns adds the editions link to existing catalogs. New
// catalogs get the column from schema; old ones are altered in place without
// rebuilding or losing sources.
func (db *DB) ensureEditionColumns() error {
	has, err := db.columnExists("book_sources", "edition_id")
	if err != nil {
		return err
	}
	if !has {
		if _, err := db.Exec(`ALTER TABLE book_sources ADD COLUMN edition_id INTEGER REFERENCES editions(id) ON DELETE SET NULL`); err != nil {
			return err
		}
	}
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS idx_sources_edition ON book_sources(edition_id)`)
	return err
}

// migrateCoverStateV5 adds my_shelf.cover_state (schemaVersion 4→5) and fills
// it in a single transaction: non-empty cover_data → has, empty → unknown.
// It is idempotent and runs on the Open path only, never during VACUUM.
func (db *DB) migrateCoverStateV5() error {
	has, err := db.columnExists("my_shelf", "cover_state")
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
	if _, err := tx.Exec(`ALTER TABLE my_shelf ADD COLUMN cover_state TEXT NOT NULL DEFAULT 'unknown'`); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE my_shelf SET cover_state='has' WHERE cover_data IS NOT NULL AND length(cover_data)>0`); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE my_shelf SET cover_state='unknown' WHERE cover_state IS NULL OR cover_state='' OR cover_data IS NULL OR length(cover_data)=0`); err != nil {
		return err
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) columnExists(table, column string) (bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// ---- Torrents ----

type TorrentStatus string

const (
	StatusPending           TorrentStatus = "PENDING"
	StatusGettingInfo       TorrentStatus = "GETTING_INFO"
	StatusIndexing          TorrentStatus = "INDEXING"
	StatusIndexed           TorrentStatus = "INDEXED"
	StatusNeedsExternalINPX TorrentStatus = "NEEDS_EXTERNAL_INPX"
	StatusError             TorrentStatus = "ERROR"
)

type Torrent struct {
	ID        int64
	InfoHash  string
	Source    string
	Status    TorrentStatus
	BookCount int
	Priority  int
	ParentID  int64
	AddedAt   time.Time
	IndexedAt *time.Time
}

func (db *DB) InsertTorrent(infoHash, source string, parentID int64) (int64, error) {
	var id int64
	if parentID == 0 {
		res, err := db.Exec(
			`INSERT OR IGNORE INTO torrents(info_hash, source, status) VALUES (?,?,?)`,
			infoHash, source, StatusPending,
		)
		if err != nil {
			return 0, err
		}
		id, _ = res.LastInsertId()
	} else {
		res, err := db.Exec(
			`INSERT OR IGNORE INTO torrents(info_hash, source, status, parent_id) VALUES (?,?,?,?)`,
			infoHash, source, StatusPending, parentID,
		)
		if err != nil {
			return 0, err
		}
		id, _ = res.LastInsertId()
	}
	if id != 0 {
		db.InvalidateCatalogCache()
		return id, nil
	}
	if err := db.QueryRow(`SELECT id FROM torrents WHERE info_hash=?`, infoHash).Scan(&id); err != nil {
		return 0, err
	}
	db.InvalidateCatalogCache()
	return id, nil
}

func (db *DB) UpdateTorrentStatus(infoHash string, status TorrentStatus, bookCount int) error {
	indexedAt := (*string)(nil)
	if status == StatusIndexed {
		now := time.Now().UTC().Format(time.RFC3339)
		indexedAt = &now
	}
	if bookCount < 0 {
		_, err := db.Exec(
			`UPDATE torrents SET status=?, indexed_at=? WHERE info_hash=?`,
			status, indexedAt, infoHash,
		)
		return err
	}
	_, err := db.Exec(
		`UPDATE torrents SET status=?, book_count=?, indexed_at=? WHERE info_hash=?`,
		status, bookCount, indexedAt, infoHash,
	)
	return err
}

func (db *DB) UpdateTorrentPriority(infoHash string, priority int) error {
	if priority < 0 {
		priority = 0
	}
	_, err := db.Exec(`UPDATE torrents SET priority=? WHERE info_hash=?`, priority, infoHash)
	return err
}

func (db *DB) GetTorrentByHash(hash string) (*Torrent, error) {
	row := db.QueryRow(`SELECT id,info_hash,source,status,book_count,priority,parent_id,added_at,indexed_at FROM torrents WHERE info_hash=?`, hash)
	return scanTorrent(row)
}

// GetTorrentByID retrieves a torrent row by its numeric ID.
func (db *DB) GetTorrentByID(id int64) (*Torrent, error) {
	row := db.QueryRow(`SELECT id,info_hash,source,status,book_count,priority,parent_id,added_at,indexed_at FROM torrents WHERE id=?`, id)
	return scanTorrent(row)
}

// detachedTorrentPrefix marks hidden torrent rows from the old v1 schema.
const detachedTorrentPrefix = "shelf:"

// ListTorrents returns visible root torrents, excluding hidden shelf-only rows
// and any branch attached to a root via parent_id.
func (db *DB) ListTorrents() ([]*Torrent, error) {
	rows, err := db.Query(`SELECT id,info_hash,source,status,book_count,priority,parent_id,added_at,indexed_at FROM torrents WHERE parent_id IS NULL AND info_hash NOT LIKE 'shelf:%' ORDER BY added_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Torrent
	for rows.Next() {
		t, err := scanTorrent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListTorrentChildren returns the direct branches attached to a root torrent.
func (db *DB) ListTorrentChildren(rootID int64) ([]*Torrent, error) {
	rows, err := db.Query(`SELECT id,info_hash,source,status,book_count,priority,parent_id,added_at,indexed_at FROM torrents WHERE parent_id=? ORDER BY added_at`, rootID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Torrent
	for rows.Next() {
		t, err := scanTorrent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CountTorrentChildren returns the number of direct branches of a root.
func (db *DB) CountTorrentChildren(rootID int64) (int, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM torrents WHERE parent_id=?`, rootID).Scan(&n)
	return n, err
}

// UpdateTorrentParent reattaches a branch to a new root (or makes it a root).
func (db *DB) UpdateTorrentParent(infoHash string, parentID int64) error {
	var err error
	if parentID == 0 {
		_, err = db.Exec(`UPDATE torrents SET parent_id=NULL WHERE info_hash=?`, infoHash)
	} else {
		_, err = db.Exec(`UPDATE torrents SET parent_id=? WHERE info_hash=?`, parentID, infoHash)
	}
	return err
}

// ReplaceRootReattach moves every non-absorbed child of the old root to the new
// root id and deletes the old root row in a single transaction. Absorbed child
// hashes are skipped here and deleted through the full branch path by the
// caller. If any statement fails the whole transaction rolls back, so children
// are never left pointing at a deleted root.
func (db *DB) ReplaceRootReattach(oldRootID, newRootID int64, absorbed []string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	absorbedSet := make(map[string]bool, len(absorbed))
	for _, a := range absorbed {
		absorbedSet[strings.ToLower(strings.TrimSpace(a))] = true
	}

	rows, err := tx.Query(`SELECT id, info_hash FROM torrents WHERE parent_id=?`, oldRootID)
	if err != nil {
		return err
	}
	defer rows.Close()

	type childRow struct {
		id       int64
		infoHash string
	}
	var children []childRow
	for rows.Next() {
		var c childRow
		if err := rows.Scan(&c.id, &c.infoHash); err != nil {
			return err
		}
		children = append(children, c)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, c := range children {
		if absorbedSet[strings.ToLower(strings.TrimSpace(c.infoHash))] {
			continue
		}
		if _, err := tx.Exec(`UPDATE torrents SET parent_id=? WHERE id=?`, newRootID, c.id); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(`DELETE FROM torrents WHERE id=?`, oldRootID); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	db.InvalidateCatalogCache()
	return nil
}

// DeleteTorrentByID removes a torrent row by numeric ID without orphan cleanup.
func (db *DB) DeleteTorrentByID(id int64) error {
	_, err := db.Exec(`DELETE FROM torrents WHERE id=?`, id)
	if err != nil {
		return err
	}
	db.InvalidateCatalogCache()
	return nil
}

// DeleteTorrent removes a torrent and then cleans orphan catalog rows.
func (db *DB) DeleteTorrent(hash string) error {
	if _, err := db.DeleteTorrentWithShelf(hash, true); err != nil {
		return err
	}
	return db.CleanupOrphans()
}

// DeleteTorrentWithShelf removes the torrent row in a short transaction.
// book_sources and archives are removed by foreign-key cascades. Orphan books
// are cleaned separately so a slow catalog cleanup cannot roll back or delay
// the torrent deletion itself.
func (db *DB) DeleteTorrentWithShelf(hash string, keepShelf bool) ([]string, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck

	var torrentID int64
	if err := tx.QueryRow(`SELECT id FROM torrents WHERE info_hash=?`, hash).Scan(&torrentID); err != nil {
		return nil, err
	}

	var shelfPaths []string
	if !keepShelf {
		rows, err := tx.Query(`
			SELECT s.local_path FROM my_shelf s
			JOIN book_sources bs ON bs.book_id=s.book_id
			WHERE bs.torrent_id=?
			AND NOT EXISTS (
				SELECT 1 FROM book_sources x
				WHERE x.book_id=s.book_id AND x.torrent_id<>?
			)`, torrentID, torrentID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				rows.Close()
				return nil, err
			}
			shelfPaths = append(shelfPaths, p)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()

		if _, err := tx.Exec(`
			DELETE FROM my_shelf WHERE book_id IN (
				SELECT bs.book_id FROM book_sources bs
				WHERE bs.torrent_id=?
				AND NOT EXISTS (
					SELECT 1 FROM book_sources x
					WHERE x.book_id=bs.book_id AND x.torrent_id<>?
				)
			)`, torrentID, torrentID); err != nil {
			return nil, err
		}
	}

	if _, err := tx.Exec(`DELETE FROM torrents WHERE id=?`, torrentID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	db.InvalidateCatalogCache()
	return shelfPaths, nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanTorrent(s scanner) (*Torrent, error) {
	var t Torrent
	var addedStr string
	var indexedStr *string
	var parent sql.NullInt64
	err := s.Scan(&t.ID, &t.InfoHash, &t.Source, &t.Status, &t.BookCount, &t.Priority, &parent, &addedStr, &indexedStr)
	if err != nil {
		return nil, err
	}
	if parent.Valid {
		t.ParentID = parent.Int64
	}
	t.AddedAt, _ = time.Parse(time.RFC3339, addedStr)
	if indexedStr != nil {
		ts, _ := time.Parse(time.RFC3339, *indexedStr)
		t.IndexedAt = &ts
	}
	return &t, nil
}

// ---- Books ----

type Book struct {
	ID              int64
	DedupHash       string
	TorrentID       int64
	ArchiveName     string
	FileName        string
	Ext             string
	Title           string
	Authors         string
	Series          string
	SeriesNo        int
	PrimarySeries   string
	PrimarySeriesNo int
	Genre           string
	Lang            string
	Year            int
	FileSize        int64
	LibID           string
	LibRate         int
	Date            string
	Keywords        string
	Deleted         bool
	OnShelf         bool
	CreatedAt       string
	IsFavorite      bool
	UserRating      int
	ReadingProgress int
	Review          string
	CustomTags      string
	Sources         []BookSource
	Tracks          []AudioTrack
}

// BookSource is a physical copy of a book in one torrent.
type BookSource struct {
	ID          int64
	BookID      int64
	TorrentID   int64
	ArchiveID   int64
	ArchiveName string
	FileName    string
	Ext         string
	FileSize    int64
	LibID       string
	LibRate     int
	DateAdded   string
	EditionID   int64
	TorrentHash string
	TorrentName string
	Priority    int
	Peers       int
	Cached      bool
}

// AudioTrack is one playable chapter of an audiobook.
type AudioTrack struct {
	Index       int
	Title       string
	FileName    string
	Ext         string
	Size        int64
	TorrentHash string
}

const audioExtSQL = `('mp3','m4b','m4a','ogg','opus','flac')`

// ftsFold folds ё/Ё into е/Е before text is written to books_fts. ftsQuery()
// and normalizeCatalogSearch() already fold the query, so the index has to
// keep the same form; otherwise "алена*" misses "Алёна" and an unfiltered
// search (whose FTS count is non-zero because of other books) never runs the
// bt_contains fallback, while the audio-only/text-only filter does.
func ftsFold(col string) string {
	return `replace(replace(` + col + `,'ё','е'),'Ё','Е')`
}

func ftsNormalizedColumnsSQL() string {
	return `id, ` + ftsFold("title") + `, ` + ftsFold("authors") + `, ` + ftsFold("COALESCE(series,'')")
}

func ftsInsertTriggerSQL() string {
	return `CREATE TRIGGER books_fts_insert AFTER INSERT ON books
		BEGIN
			INSERT INTO books_fts(rowid, title, authors, series)
			VALUES (new.id, ` + ftsFold("new.title") + `, ` + ftsFold("new.authors") + `, ` + ftsFold("COALESCE(new.series,'')") + `);
		END`
}

func ftsUpdateTriggerSQL() string {
	return `CREATE TRIGGER books_fts_update AFTER UPDATE ON books
		BEGIN
			DELETE FROM books_fts WHERE rowid = old.id;
			INSERT INTO books_fts(rowid, title, authors, series)
			VALUES (new.id, ` + ftsFold("new.title") + `, ` + ftsFold("new.authors") + `, ` + ftsFold("COALESCE(new.series,'')") + `);
		END`
}

// BookInsert holds data for batch insertion.
type BookInsert struct {
	DedupHash   string
	ArchiveName string
	FileName    string
	Ext         string
	Title       string
	Authors     string
	Series      string
	SeriesNo    int
	Genre       string
	Lang        string
	Year        int
	FileSize    int64
	LibID       string
	LibRate     int
	Date        string
	Keywords    string
}

// BatchInsertBooks inserts a slice of books and their sources in one
// transaction. It is a convenience wrapper around BookImporter for callers
// that do not stream a full INPX. The importer keeps dedup_hash lookups in
// memory and never issues a SELECT per book.
func (db *DB) BatchInsertBooks(torrentID int64, books []BookInsert) error {
	if len(books) == 0 {
		return nil
	}
	imp, err := db.NewBookImporter(torrentID)
	if err != nil {
		return err
	}
	if err := imp.Add(books); err != nil {
		return err
	}
	return imp.Finalize()
}

func nullableString(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func nullableInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

// SearchParams describes a catalog query.
type SearchParams struct {
	Query        string
	Author       string
	Title        string
	Series       string
	Genre        string
	Lang         string
	Ext          string
	Year         int
	MinRate      int
	SeriesID     int64
	TorrentID    int64
	TorrentHash  string
	ContentType  string
	Sort         string
	FavoriteOnly bool
	Page         int
	PageSize     int
}

// SearchBooks performs a basic full-text search returning unique book cards.
func (db *DB) SearchBooks(q, author, series string, page, pageSize int) ([]Book, int, error) {
	return db.SearchBooksAdvanced(SearchParams{
		Query: q, Author: author, Series: series, Page: page, PageSize: pageSize,
	})
}

// SearchBooksAdvanced returns one card per unique book and attaches every
// available physical source to it.
func (db *DB) SearchBooksAdvanced(p SearchParams) ([]Book, int, error) {
	if p.SeriesID == 0 && strings.TrimSpace(p.Series) != "" {
		// A series tag is an exact series name even though the free-form
		// filter uses substring matching. Resolving it to an id lets the
		// result rows keep the opened series as their context instead of the
		// arbitrary primary series of a work merged across translations.
		if id, err := db.exactSeriesID(p.Series); err == nil {
			p.SeriesID = id
			if id > 0 {
				p.Series = ""
			}
		}
	}
	books, total, err := db.searchBooks(p, false)
	if err != nil {
		return nil, 0, err
	}
	if total > 0 || strings.TrimSpace(p.Query) == "" {
		return books, total, nil
	}
	// The content-type filter must not change how the query is matched:
	// «Все» is the union of «Текст» and «Аудио». FTS found nothing under the
	// selected type, but if it does match something without that restriction,
	// the unfiltered view would return its FTS result without the fallback;
	// running the substring scan here would show cards in «Текст»/«Аудио»
	// that «Все» does not contain.
	ctype := strings.ToLower(strings.TrimSpace(p.ContentType))
	if ctype != "" && ctype != "all" {
		probe := p
		probe.ContentType = ""
		if db.ftsHasMatches(probe) {
			return books, total, nil
		}
	}
	// FTS5 prefix matching misses inflected forms, hyphenated titles and names
	// written in another case/encoding. When it finds nothing, retry once with
	// a substring scan so a user query never returns a bare empty list.
	fallback, fallbackTotal, fallbackErr := db.searchBooks(p, true)
	if fallbackErr != nil {
		return books, total, nil
	}
	return fallback, fallbackTotal, nil
}

// ftsHasMatches reports whether the FTS part of the filter matches at least one
// book. The substring scan is deliberately not used here.
func (db *DB) ftsHasMatches(p SearchParams) bool {
	p.Page, p.PageSize = 1, 1
	filter := db.buildSearchFilter(p, false)
	if filter.ftsText == "" {
		return false
	}
	var one int
	err := db.queryRowRead(`SELECT 1 FROM books b`+filter.where+` LIMIT 1`, filter.args...).Scan(&one)
	return err == nil && one == 1
}

func (db *DB) searchBooks(p SearchParams, substring bool) ([]Book, int, error) {
	if p.Page < 1 {
		p.Page = 1
	}
	if p.PageSize < 1 {
		p.PageSize = 20
	}
	if p.PageSize > 100 {
		p.PageSize = 100
	}
	offset := (p.Page - 1) * p.PageSize

	filter := db.buildSearchFilter(p, substring)

	var total int
	if err := db.queryRowRead(`SELECT COUNT(*) FROM books b`+filter.where, filter.args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("SearchBooks count: %w", err)
	}

	order := ` ORDER BY b.title COLLATE NOCASE, b.id`
	orderArgs := []any{}
	sortKey := strings.ToLower(strings.TrimSpace(p.Sort))
	if p.SeriesID > 0 && (sortKey == "" || sortKey == "collection" || sortKey == "series_asc") {
		order = ` ORDER BY
			CASE WHEN COALESCE((SELECT x.ser_no FROM book_series x WHERE x.book_id=b.id AND x.series_id=?),0)=0 THEN 1 ELSE 0 END,
			COALESCE((SELECT x.ser_no FROM book_series x WHERE x.book_id=b.id AND x.series_id=?),0),
			b.title COLLATE NOCASE, b.id`
		orderArgs = append(orderArgs, p.SeriesID, p.SeriesID)
	} else {
		switch sortKey {
		case "year_desc":
			order = ` ORDER BY COALESCE(b.year,0) DESC, b.title COLLATE NOCASE, b.id`
		case "series_asc":
			order = ` ORDER BY COALESCE(b.series,'') COLLATE NOCASE,
				COALESCE((SELECT bg.ser_no FROM book_series bg WHERE bg.book_id=b.id ORDER BY bg.ser_no,bg.series_id LIMIT 1),0),
				b.title COLLATE NOCASE, b.id`
		case "relevance":
			// The FTS table is contentless with detail=column (no term
			// frequencies), so bm25() is always 0 there. Rank SQL-side by
			// where and how the match occurs: title > author > series, exact
			// / prefix / word start / substring. Works for FTS and fallback.
			if query := strings.TrimSpace(p.Query); query != "" {
				order = ` ORDER BY bt_best_rank(b.title, b.authors, COALESCE(b.series,''), ?),
					b.title COLLATE NOCASE, b.id`
				orderArgs = append(orderArgs, query)
			}
		}
	}
	dataArgs := append(append([]any{}, filter.args...), orderArgs...)
	dataArgs = append(dataArgs, p.PageSize, offset)
	rows, err := db.queryRead(bookSelect+filter.where+order+` LIMIT ? OFFSET ?`, dataArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("SearchBooks query: %w", err)
	}
	var out []Book
	for rows.Next() {
		bk, err := scanBook(rows)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		out = append(out, *bk)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, err
	}
	rows.Close()

	if p.SeriesID > 0 {
		if err := db.applySeriesContext(out, p.SeriesID); err != nil {
			return nil, 0, err
		}
	}

	for i := range out {
		sources, err := db.ListSources(out[i].ID)
		if err != nil {
			return nil, 0, err
		}
		out[i].Sources = sources
	}
	return out, total, nil
}

// searchFilter is the reusable WHERE clause of a catalog search. It is kept
// separate so collection discovery and the normal book list always agree on
// which books match the query.
type searchFilter struct {
	where   string
	args    []any
	ftsText string
}

func (db *DB) buildSearchFilter(p SearchParams, substring bool) searchFilter {
	conditions := []string{`(
		EXISTS (SELECT 1 FROM book_sources src WHERE src.book_id=b.id)
		OR EXISTS (SELECT 1 FROM my_shelf sh WHERE sh.book_id=b.id)
	)`}
	var args []any
	ftsText := ""
	if p.Query != "" {
		if fts := ftsQuery(p.Query); fts != "" && !substring {
			ftsText = fts
			conditions = append(conditions, `b.id IN (SELECT rowid FROM books_fts WHERE books_fts MATCH ?)`)
			args = append(args, fts)
		} else {
			query := strings.TrimSpace(p.Query)
			conditions = append(conditions, `(bt_contains(b.title, ?) OR bt_contains(b.authors, ?) OR bt_contains(COALESCE(b.series,''), ?))`)
			args = append(args, query, query, query)
		}
	}
	if p.Author != "" {
		conditions = append(conditions, `bt_contains(b.authors, ?)`)
		args = append(args, p.Author)
	}
	if p.Title != "" {
		conditions = append(conditions, `bt_contains(b.title, ?)`)
		args = append(args, p.Title)
	}
	if p.Series != "" {
		conditions = append(conditions, `b.id IN (
			SELECT bs.book_id FROM book_series bs
			JOIN series_dict sd ON sd.id=bs.series_id
			WHERE bt_contains(sd.name, ?))`)
		args = append(args, p.Series)
	}
	if p.SeriesID > 0 {
		conditions = append(conditions, `b.id IN (
			SELECT bs.book_id FROM book_series bs WHERE bs.series_id=?)`)
		args = append(args, p.SeriesID)
	}
	if p.Genre != "" {
		conditions = append(conditions, `b.id IN (
			SELECT bg.book_id FROM book_genres bg
			JOIN genres_dict gd ON gd.id=bg.genre_id
			WHERE gd.code=? OR gd.code LIKE ?)`)
		args = append(args, p.Genre, p.Genre+":%")
	}
	if p.Lang != "" {
		conditions = append(conditions, `b.lang=?`)
		args = append(args, strings.ToLower(strings.TrimSpace(p.Lang)))
	}
	if p.Year > 0 {
		conditions = append(conditions, `b.year=?`)
		args = append(args, p.Year)
	}
	if p.Ext != "" {
		ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(p.Ext), "."))
		if ext == "audio" {
			conditions = append(conditions, `b.id IN (
				SELECT sx.book_id FROM book_sources sx WHERE lower(sx.ext) IN `+audioExtSQL+`)`)
		} else {
			conditions = append(conditions, `b.id IN (
				SELECT sx.book_id FROM book_sources sx WHERE sx.ext=?)`)
			args = append(args, ext)
		}
	}
	switch strings.ToLower(strings.TrimSpace(p.ContentType)) {
	case "all":
		// No format restriction: text and audio books together.
	case "audio":
		conditions = append(conditions, `b.id IN (
			SELECT sx.book_id FROM book_sources sx WHERE lower(sx.ext) IN `+audioExtSQL+`)`)
	case "text":
		conditions = append(conditions, `b.id IN (
			SELECT sx.book_id FROM book_sources sx WHERE lower(sx.ext) NOT IN `+audioExtSQL+`)`)
	}
	if p.MinRate > 0 {
		conditions = append(conditions, `EXISTS (
			SELECT 1 FROM book_sources sx WHERE sx.book_id=b.id AND sx.lib_rate>=?)`)
		args = append(args, p.MinRate)
	}
	if p.TorrentID > 0 {
		cond, cargs := torrentIDCondition(p.TorrentID)
		conditions = append(conditions, `b.id IN (SELECT book_id FROM book_sources WHERE `+cond+`)`)
		args = append(args, cargs...)
	}
	if hash := strings.ToLower(strings.TrimSpace(p.TorrentHash)); hash != "" {
		cond, cargs := torrentHashCondition(hash)
		conditions = append(conditions, `b.id IN (`+cond+`)`)
		args = append(args, cargs...)
	}
	if p.FavoriteOnly {
		conditions = append(conditions, `b.dedup_hash IN (
			SELECT dedup_hash FROM user_book_meta WHERE is_favorite=1)`)
	}
	where := ""
	if len(conditions) > 0 {
		where = " WHERE " + strings.Join(conditions, " AND ")
	}
	return searchFilter{where: where, args: args, ftsText: ftsText}
}

// applySeriesContext makes a collection view show the series that the user
// actually opened instead of the arbitrary primary series stored on a merged
// work card. The physical sources are still aggregated at the work level.
func (db *DB) applySeriesContext(books []Book, seriesID int64) error {
	if len(books) == 0 {
		return nil
	}
	var name string
	if err := db.queryRowRead(`SELECT name FROM series_dict WHERE id=?`, seriesID).Scan(&name); err != nil {
		return fmt.Errorf("series context: %w", err)
	}
	placeholders := make([]string, len(books))
	args := make([]any, 0, len(books)+1)
	args = append(args, seriesID)
	for i := range books {
		placeholders[i] = "?"
		args = append(args, books[i].ID)
	}
	rows, err := db.queryRead(`SELECT book_id, ser_no FROM book_series
		WHERE series_id=? AND book_id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return fmt.Errorf("series context: %w", err)
	}
	defer rows.Close()
	numbers := make(map[int64]int, len(books))
	for rows.Next() {
		var id int64
		var no int
		if err := rows.Scan(&id, &no); err != nil {
			return err
		}
		numbers[id] = no
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range books {
		if books[i].PrimarySeries == "" {
			books[i].PrimarySeries = books[i].Series
			books[i].PrimarySeriesNo = books[i].SeriesNo
		}
		books[i].Series = name
		books[i].SeriesNo = numbers[books[i].ID]
	}
	return nil
}

// exactSeriesID resolves a series tag to its dictionary id. It returns 0 for
// partial filter input so the free-form series filter keeps working.
func (db *DB) exactSeriesID(name string) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, nil
	}
	var id int64
	err := db.queryRowRead(`SELECT id FROM series_dict WHERE name = ? LIMIT 1`, name).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return id, err
}

const bookSelect = `
	SELECT b.id,b.dedup_hash,b.title,b.authors,COALESCE(b.series,''),COALESCE(b.lang,''),COALESCE(b.year,0),
	       COALESCE(bs.torrent_id,0),COALESCE(a.name,''),COALESCE(bs.file_name,''),
	       CASE WHEN lower(COALESCE(bs.ext,'')) IN ` + audioExtSQL + `
	            THEN 'audio' ELSE COALESCE(bs.ext,'') END,
	       CASE WHEN lower(COALESCE(bs.ext,'')) IN ` + audioExtSQL + `
	            THEN COALESCE(
	                (SELECT SUM(s.file_size) FROM book_sources s
	                 WHERE s.book_id=b.id AND lower(s.ext) IN ` + audioExtSQL + `),
	                COALESCE(bs.file_size,0))
	            ELSE COALESCE(bs.file_size,0) END,
	       COALESCE(bs.lib_id,''),COALESCE(bs.lib_rate,0),COALESCE(bs.date_added,''),
	       COALESCE((SELECT bg.ser_no FROM book_series bg WHERE bg.book_id=b.id ORDER BY bg.ser_no,bg.series_id LIMIT 1),0),
	       COALESCE((SELECT GROUP_CONCAT(gd.code,':') FROM book_genres bg JOIN genres_dict gd ON gd.id=bg.genre_id WHERE bg.book_id=b.id),''),
	       EXISTS(SELECT 1 FROM my_shelf s WHERE s.book_id=b.id),
	       b.created_at,
	       COALESCE(um.is_favorite,0),COALESCE(um.user_rating,0),COALESCE(um.reading_progress,0),
	       COALESCE(um.review,''),COALESCE(um.custom_tags,'')
	FROM books b
	LEFT JOIN user_book_meta um ON um.dedup_hash=b.dedup_hash
	LEFT JOIN book_sources bs ON bs.id=(
	    SELECT id FROM book_sources WHERE book_id=b.id
	    ORDER BY (lower(ext) IN ` + audioExtSQL + `),
	             CASE lower(ext)
	                 WHEN 'fb2' THEN 0 WHEN 'epub' THEN 1 WHEN 'azw3' THEN 2
	                 WHEN 'mobi' THEN 3 WHEN 'pdf' THEN 4 WHEN 'djvu' THEN 5
	                 WHEN 'txt' THEN 6 ELSE 7 END,
	             (archive_id IS NULL),id LIMIT 1)
	LEFT JOIN archives a ON a.id=bs.archive_id`

func scanBook(s scanner) (*Book, error) {
	var bk Book
	var onShelf, favorite int
	if err := s.Scan(
		&bk.ID, &bk.DedupHash, &bk.Title, &bk.Authors, &bk.Series, &bk.Lang, &bk.Year,
		&bk.TorrentID, &bk.ArchiveName, &bk.FileName, &bk.Ext,
		&bk.FileSize, &bk.LibID, &bk.LibRate, &bk.Date,
		&bk.SeriesNo, &bk.Genre, &onShelf, &bk.CreatedAt,
		&favorite, &bk.UserRating, &bk.ReadingProgress, &bk.Review, &bk.CustomTags,
	); err != nil {
		return nil, err
	}
	bk.OnShelf = onShelf != 0
	bk.IsFavorite = favorite != 0
	return &bk, nil
}

// GetBook retrieves a single book card by ID.
func (db *DB) GetBook(id int64) (*Book, error) {
	row := db.queryRowRead(bookSelect+` WHERE b.id=?`, id)
	bk, err := scanBook(row)
	if err != nil {
		return nil, err
	}
	sources, err := db.ListSources(bk.ID)
	if err != nil {
		return nil, err
	}
	bk.Sources = sources
	return bk, nil
}

// GetBookByDedupHash retrieves a book card by its stable identity.
func (db *DB) GetBookByDedupHash(hash string) (*Book, error) {
	row := db.queryRowRead(bookSelect+` WHERE b.dedup_hash=?`, hash)
	bk, err := scanBook(row)
	if err != nil {
		return nil, err
	}
	sources, err := db.ListSources(bk.ID)
	if err != nil {
		return nil, err
	}
	bk.Sources = sources
	return bk, nil
}

// FindDedupHashByTitleAuthors resolves a work imported from a shelf backup
// when the original dedup hash is no longer present in this catalog.
func (db *DB) FindDedupHashByTitleAuthors(title, authors string) (string, error) {
	title = strings.TrimSpace(title)
	authors = strings.TrimSpace(authors)
	if title == "" {
		return "", sql.ErrNoRows
	}
	var hash string
	err := db.queryRowRead(`
		SELECT dedup_hash FROM books
		WHERE lower(trim(title))=lower(?) AND lower(trim(authors))=lower(?)
		ORDER BY id LIMIT 1`, title, authors).Scan(&hash)
	return hash, err
}

// GetBookSource resolves a single physical source by id across all books.
func (db *DB) GetBookSource(sourceID int64) (*BookSource, error) {
	row := db.queryRowRead(`
		SELECT bs.id,bs.book_id,bs.torrent_id,COALESCE(bs.archive_id,0),COALESCE(a.name,''),
		       bs.file_name,bs.ext,bs.file_size,bs.lib_id,bs.lib_rate,bs.date_added,
		       t.info_hash,t.priority,COALESCE(bs.edition_id,0)
		FROM book_sources bs
		JOIN torrents t ON t.id=bs.torrent_id
		LEFT JOIN archives a ON a.id=bs.archive_id
		WHERE bs.id=?`, sourceID)
	var src BookSource
	if err := row.Scan(
		&src.ID, &src.BookID, &src.TorrentID, &src.ArchiveID, &src.ArchiveName,
		&src.FileName, &src.Ext, &src.FileSize, &src.LibID, &src.LibRate,
		&src.DateAdded, &src.TorrentHash, &src.Priority, &src.EditionID,
	); err != nil {
		return nil, err
	}
	src.TorrentName = src.TorrentHash
	return &src, nil
}

// ListSources returns all physical sources of a book.
func (db *DB) ListSources(bookID int64) ([]BookSource, error) {
	rows, err := db.queryRead(`
		SELECT bs.id,bs.book_id,bs.torrent_id,COALESCE(bs.archive_id,0),COALESCE(a.name,''),
		       bs.file_name,bs.ext,bs.file_size,bs.lib_id,bs.lib_rate,bs.date_added,
		       t.info_hash,t.priority,COALESCE(bs.edition_id,0)
		FROM book_sources bs
		JOIN torrents t ON t.id=bs.torrent_id
		LEFT JOIN archives a ON a.id=bs.archive_id
		WHERE bs.book_id=? ORDER BY bs.id`, bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BookSource
	for rows.Next() {
		var src BookSource
		if err := rows.Scan(
			&src.ID, &src.BookID, &src.TorrentID, &src.ArchiveID, &src.ArchiveName,
			&src.FileName, &src.Ext, &src.FileSize, &src.LibID, &src.LibRate,
			&src.DateAdded, &src.TorrentHash, &src.Priority, &src.EditionID,
		); err != nil {
			return nil, err
		}
		src.TorrentName = src.TorrentHash
		out = append(out, src)
	}
	return out, rows.Err()
}

// GetBookAudioTracks returns the natural-sorted chapters of an audiobook.
func (db *DB) GetBookAudioTracks(bookID int64) ([]AudioTrack, error) {
	rows, err := db.queryRead(`
		SELECT bs.file_name,bs.ext,bs.file_size,t.info_hash
		FROM book_sources bs
		JOIN torrents t ON t.id=bs.torrent_id
		WHERE bs.book_id=? AND lower(bs.ext) IN `+audioExtSQL+`
		ORDER BY bs.id`, bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	seen := make(map[string]bool)
	var out []AudioTrack
	for rows.Next() {
		var track AudioTrack
		if err := rows.Scan(&track.FileName, &track.Ext, &track.Size, &track.TorrentHash); err != nil {
			return nil, err
		}
		if seen[track.FileName] {
			continue
		}
		seen[track.FileName] = true
		track.Title = AudioTrackTitle(track.FileName)
		out = append(out, track)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		return NaturalLess(out[i].FileName, out[j].FileName)
	})
	for i := range out {
		out[i].Index = i
	}
	return out, nil
}

// NaturalLess compares strings treating runs of digits as numbers.
func NaturalLess(a, b string) bool {
	la, lb := strings.ToLower(a), strings.ToLower(b)
	for i, j := 0, 0; i < len(la) && j < len(lb); {
		if isASCIIDigit(la[i]) && isASCIIDigit(lb[j]) {
			ia, jb := i, j
			for ia < len(la) && isASCIIDigit(la[ia]) {
				ia++
			}
			for jb < len(lb) && isASCIIDigit(lb[jb]) {
				jb++
			}
			na := strings.TrimLeft(la[i:ia], "0")
			nb := strings.TrimLeft(lb[j:jb], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			i, j = ia, jb
			continue
		}
		if la[i] != lb[j] {
			return la[i] < lb[j]
		}
		i++
		j++
	}
	return len(la) < len(lb)
}

func isASCIIDigit(b byte) bool { return b >= '0' && b <= '9' }

// AudioTrackTitle makes a human-readable chapter title from a file name.
func AudioTrackTitle(name string) string {
	base := filepath.Base(name)
	base = strings.TrimSuffix(base, filepath.Ext(base))
	base = strings.TrimSpace(strings.ReplaceAll(base, "_", " "))
	i := 0
	for i < len(base) && isASCIIDigit(base[i]) {
		i++
	}
	if i > 0 {
		rest := strings.TrimLeft(base[i:], " .-–—")
		if rest != "" {
			base = rest
		}
	}
	return strings.TrimSpace(base)
}

// DeleteBooksByTorrent removes all sources of a torrent and cleans up books
// that no longer have any source (except books kept on My Shelf).
func (db *DB) DeleteBooksByTorrent(torrentID int64) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.Exec(`DELETE FROM book_sources WHERE torrent_id=?`, torrentID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM archives WHERE torrent_id=?`, torrentID); err != nil {
		return err
	}
	if err := cleanupOrphanBooksTx(tx); err != nil {
		return err
	}
	if err := cleanupOrphanDictionariesTx(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	db.InvalidateCatalogCache()
	return nil
}

// CleanupOrphanBooks removes catalog cards with no source and no shelf entry.
func (db *DB) CleanupOrphanBooks() error {
	return db.CleanupOrphans()
}

// CleanupOrphans removes catalog rows that no longer belong to any torrent.
func (db *DB) CleanupOrphans() error {
	return db.CleanupOrphansContext(context.Background())
}

// CleanupOrphansContext is CleanupOrphans with cancellation between batches.
// Books are deleted in small batches so a large catalog cleanup does not hold
// SQLite's single writer lock for minutes and can stop during shutdown.
func (db *DB) CleanupOrphansContext(ctx context.Context) error {
	const batchSize = 5000
	var deleted int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		res, err := tx.Exec(`DELETE FROM books WHERE id IN (
			SELECT b.id FROM books b
			WHERE NOT EXISTS (SELECT 1 FROM book_sources s WHERE s.book_id=b.id)
			AND NOT EXISTS (SELECT 1 FROM my_shelf m WHERE m.book_id=b.id)
			LIMIT ?)`, batchSize)
		if err != nil {
			tx.Rollback() //nolint:errcheck
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			tx.Rollback() //nolint:errcheck
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		deleted += n
		if n < batchSize {
			break
		}
	}
	if deleted > 0 {
		db.InvalidateCatalogCache()
		if err := db.optimizeFTS(ctx); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return db.cleanupOrphanDictionaries()
}

func (db *DB) optimizeFTS(ctx context.Context) error {
	_, err := db.ExecContext(ctx, `INSERT INTO books_fts(books_fts) VALUES('optimize')`)
	return err
}

func (db *DB) cleanupOrphanDictionaries() error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := cleanupOrphanDictionariesTx(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func cleanupOrphanBooksTx(tx *sql.Tx) error {
	if _, err := tx.Exec(`DELETE FROM books WHERE
		NOT EXISTS (SELECT 1 FROM book_sources s WHERE s.book_id=books.id)
		AND NOT EXISTS (SELECT 1 FROM my_shelf m WHERE m.book_id=books.id)`); err != nil {
		return err
	}
	return cleanupOrphanDictionariesTx(tx)
}

func cleanupOrphanDictionariesTx(tx *sql.Tx) error {
	for _, q := range []string{
		`DELETE FROM archives WHERE NOT EXISTS (
			SELECT 1 FROM book_sources s WHERE s.archive_id=archives.id)`,
		`DELETE FROM editions WHERE NOT EXISTS (
			SELECT 1 FROM book_sources s WHERE s.edition_id=editions.id)`,
		`DELETE FROM series_dict WHERE NOT EXISTS (
			SELECT 1 FROM book_series bs WHERE bs.series_id=series_dict.id)
			AND NOT EXISTS (
			SELECT 1 FROM editions e WHERE e.series_id=series_dict.id)`,
		`DELETE FROM genres_dict WHERE NOT EXISTS (
			SELECT 1 FROM book_genres bg WHERE bg.genre_id=genres_dict.id)`,
		`DELETE FROM user_book_meta WHERE NOT EXISTS (
			SELECT 1 FROM books b WHERE b.dedup_hash=user_book_meta.dedup_hash)`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

// BookCountForTorrent returns how many source rows a torrent has indexed.
func (db *DB) BookCountForTorrent(torrentID int64) (int, error) {
	var n int
	// A hybrid card has one row per text/audio source, so count unique books.
	err := db.QueryRow(`SELECT COUNT(DISTINCT book_id) FROM book_sources WHERE torrent_id=?`, torrentID).Scan(&n)
	return n, err
}

// FinalizeImport compacts FTS and the database. Call once after an INPX import,
// never inside a transaction or per batch.
func (db *DB) FinalizeImport() error {
	if _, err := db.Exec(`INSERT INTO books_fts(books_fts) VALUES('optimize')`); err != nil {
		return err
	}
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return err
	}
	if _, err := db.Exec(`VACUUM`); err != nil {
		return err
	}
	db.InvalidateCatalogCache()
	return db.CheckpointWAL()
}

// CheckpointWAL truncates the write-ahead log. Call it after the final status
// update so the database can sit at rest with a zero-length WAL.
func (db *DB) CheckpointWAL() error {
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return fmt.Errorf("checkpoint: %w", err)
	}
	return nil
}

// ---- My Shelf ----

// ShelfItem is a downloaded book together with its book metadata.
type ShelfItem struct {
	ID          int64
	BookID      int64
	LocalPath   string
	Annotation  string
	Publisher   string
	City        string
	PubYear     string
	ISBN        string
	Translators string
	HasCover    bool
	CoverState  string // unknown | has | none
	AddedAt     time.Time
	Book        Book
}

// AddToShelf registers a downloaded book on "My Shelf". It is idempotent: an
// existing entry for the same book is updated.
func (db *DB) AddToShelf(bookID int64, localPath string, cover []byte, annotation string) error {
	state := "unknown"
	if len(cover) > 0 {
		state = "has"
	}
	_, err := db.Exec(`
		INSERT INTO my_shelf(book_id, local_path, cover_data, cover_state, annotation, sort_order)
		VALUES (?,?,?,?,?, (SELECT COALESCE(MAX(sort_order),0)+1 FROM my_shelf))
		ON CONFLICT(book_id) DO UPDATE SET
		    local_path=excluded.local_path,
		    cover_data=CASE WHEN excluded.cover_state='has' THEN excluded.cover_data ELSE my_shelf.cover_data END,
		    cover_state=CASE WHEN excluded.cover_state='has' THEN 'has' ELSE my_shelf.cover_state END,
		    annotation=CASE WHEN excluded.annotation<>'' THEN excluded.annotation ELSE my_shelf.annotation END`,
		bookID, localPath, cover, state, annotation,
	)
	if err != nil {
		return err
	}
	db.InvalidateCatalogCache()
	return nil
}

// SaveShelfMetadata stores bibliographic details extracted from a downloaded
// FB2 file.
func (db *DB) SaveShelfMetadata(bookID int64, publisher, city, pubYear, isbn, translators string) error {
	_, err := db.Exec(`
		UPDATE my_shelf SET publisher=?, city=?, pub_year=?, isbn=?, translators=?
		WHERE book_id=?`,
		publisher, city, pubYear, isbn, translators, bookID,
	)
	return err
}

// GetShelfItemByBookID returns the shelf entry for a book, if present.
func (db *DB) GetShelfItemByBookID(bookID int64) (*ShelfItem, error) {
	row := db.queryRowRead(shelfSelect+` WHERE s.book_id=?`, bookID)
	return scanShelfItem(row)
}

// GetShelfItem returns a single shelf entry by its internal id.
func (db *DB) GetShelfItem(id int64) (*ShelfItem, error) {
	row := db.queryRowRead(shelfSelect+` WHERE s.id=?`, id)
	return scanShelfItem(row)
}

// SetShelfCover stores an extracted cover image for a shelf entry.
func (db *DB) SetShelfCover(id int64, cover []byte) error {
	_, err := db.Exec(`UPDATE my_shelf SET cover_data=?, cover_state='has' WHERE id=?`, cover, id)
	return err
}

// SetShelfCoverState records the cover resolution state for a shelf entry.
func (db *DB) SetShelfCoverState(id int64, state string) error {
	_, err := db.Exec(`UPDATE my_shelf SET cover_state=? WHERE id=?`, state, id)
	return err
}

// ListShelf returns all downloaded books, newest first.
func (db *DB) ListShelf() ([]ShelfItem, error) {
	rows, err := db.queryRead(shelfSelect + ` ORDER BY CASE WHEN s.sort_order>0 THEN 0 ELSE 1 END, s.sort_order, s.added_at DESC, s.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ShelfItem
	for rows.Next() {
		it, err := scanShelfItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *it)
	}
	return out, rows.Err()
}

// ShelfCover returns the stored cover image bytes for a shelf item.
func (db *DB) ShelfCover(shelfID int64) ([]byte, error) {
	var data []byte
	err := db.queryRowRead(`SELECT cover_data FROM my_shelf WHERE id=?`, shelfID).Scan(&data)
	return data, err
}

// DeleteShelfItem removes a shelf entry and cleans up an unsourced book card.
func (db *DB) DeleteShelfItem(bookID int64) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.Exec(`DELETE FROM my_shelf WHERE book_id=?`, bookID); err != nil {
		return err
	}
	if err := cleanupOrphanBooksTx(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	db.InvalidateCatalogCache()
	return nil
}

// DeleteShelfForTorrent removes shelf entries that depend only on this torrent.
// Shelf books with another source stay on the shelf.
func (db *DB) DeleteShelfForTorrent(torrentID int64) error {
	_, err := db.Exec(`
		DELETE FROM my_shelf WHERE book_id IN (
			SELECT bs.book_id FROM book_sources bs
			WHERE bs.torrent_id=?
			AND NOT EXISTS (
				SELECT 1 FROM book_sources x
				WHERE x.book_id=bs.book_id AND x.torrent_id<>?
			)
		)`, torrentID, torrentID)
	if err != nil {
		return err
	}
	db.InvalidateCatalogCache()
	return nil
}

// ShelfPathsForTorrent returns local paths of shelf books whose only source is
// this torrent. Books with another source keep their local copy.
func (db *DB) ShelfPathsForTorrent(torrentID int64) ([]string, error) {
	rows, err := db.Query(`
		SELECT s.local_path FROM my_shelf s
		JOIN book_sources bs ON bs.book_id=s.book_id
		WHERE bs.torrent_id=?
		AND NOT EXISTS (SELECT 1 FROM book_sources x WHERE x.book_id=s.book_id AND x.torrent_id<>?)`,
		torrentID, torrentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

const shelfSelect = `
	SELECT s.id,s.book_id,s.local_path,COALESCE(s.annotation,''),
	       COALESCE(s.publisher,''),COALESCE(s.city,''),COALESCE(s.pub_year,''),
	       COALESCE(s.isbn,''),COALESCE(s.translators,''),
	       s.cover_data IS NOT NULL AND length(s.cover_data)>0,
	       COALESCE(s.cover_state,'unknown'),s.added_at,
	       b.id,b.dedup_hash,b.title,b.authors,COALESCE(b.series,''),COALESCE(b.lang,''),COALESCE(b.year,0),
	       COALESCE(bs.torrent_id,0),COALESCE(a.name,''),COALESCE(bs.file_name,''),
	       COALESCE(
	           (SELECT s.ext FROM book_sources s
	            WHERE s.book_id=b.id AND lower(s.ext) NOT IN ` + audioExtSQL + `
	            ORDER BY CASE lower(s.ext)
	                WHEN 'fb2' THEN 0 WHEN 'epub' THEN 1 WHEN 'pdf' THEN 2
	                WHEN 'djvu' THEN 3 WHEN 'mobi' THEN 4 WHEN 'txt' THEN 5 ELSE 9 END,
	                (s.archive_id IS NULL),s.id LIMIT 1),
	           CASE WHEN EXISTS(SELECT 1 FROM book_sources sx WHERE sx.book_id=b.id AND lower(sx.ext) IN ` + audioExtSQL + `)
	                THEN 'audio' ELSE COALESCE(bs.ext,'') END),
	       COALESCE((SELECT SUM(s.file_size) FROM book_sources s WHERE s.book_id=b.id AND lower(s.ext) IN ` + audioExtSQL + `),
	                COALESCE(bs.file_size,0)),
	       COALESCE(bs.lib_id,''),COALESCE(bs.lib_rate,0),COALESCE(bs.date_added,''),
	       COALESCE((SELECT bg.ser_no FROM book_series bg WHERE bg.book_id=b.id ORDER BY bg.ser_no,bg.series_id LIMIT 1),0),
	       COALESCE((SELECT GROUP_CONCAT(gd.code,':') FROM book_genres bg JOIN genres_dict gd ON gd.id=bg.genre_id WHERE bg.book_id=b.id),''),
	       1,b.created_at,
	       COALESCE(um.is_favorite,0),COALESCE(um.user_rating,0),COALESCE(um.reading_progress,0),
	       COALESCE(um.review,''),COALESCE(um.custom_tags,'')
	FROM my_shelf s
	JOIN books b ON b.id=s.book_id
	LEFT JOIN user_book_meta um ON um.dedup_hash=b.dedup_hash
	LEFT JOIN book_sources bs ON bs.id=(
	    SELECT id FROM book_sources WHERE book_id=b.id
	    ORDER BY (archive_id IS NULL),id LIMIT 1)
	LEFT JOIN archives a ON a.id=bs.archive_id`

func scanShelfItem(s scanner) (*ShelfItem, error) {
	var it ShelfItem
	var addedStr string
	var hasCover, onShelf, favorite int
	if err := s.Scan(
		&it.ID, &it.BookID, &it.LocalPath, &it.Annotation,
		&it.Publisher, &it.City, &it.PubYear, &it.ISBN, &it.Translators,
		&hasCover, &it.CoverState, &addedStr,
		&it.Book.ID, &it.Book.DedupHash, &it.Book.Title, &it.Book.Authors,
		&it.Book.Series, &it.Book.Lang, &it.Book.Year,
		&it.Book.TorrentID, &it.Book.ArchiveName, &it.Book.FileName, &it.Book.Ext,
		&it.Book.FileSize, &it.Book.LibID, &it.Book.LibRate, &it.Book.Date,
		&it.Book.SeriesNo, &it.Book.Genre, &onShelf, &it.Book.CreatedAt,
		&favorite, &it.Book.UserRating, &it.Book.ReadingProgress, &it.Book.Review, &it.Book.CustomTags,
	); err != nil {
		return nil, err
	}
	it.HasCover = hasCover != 0
	it.Book.OnShelf = onShelf != 0
	it.Book.IsFavorite = favorite != 0
	it.AddedAt, _ = time.Parse(time.RFC3339, addedStr)
	return &it, nil
}

// ---- User data ----

// UserBookMeta is stable per-work user state keyed by dedup_hash.
type UserBookMeta struct {
	DedupHash       string `json:"dedup_hash"`
	IsFavorite      bool   `json:"is_favorite"`
	UserRating      int    `json:"user_rating"`
	ReadingProgress int    `json:"reading_progress"`
	Review          string `json:"review"`
	CustomTags      string `json:"custom_tags"`
	UpdatedAt       string `json:"updated_at,omitempty"`
}

// UpsertUserBookMeta saves the full user state for one work.
func (db *DB) UpsertUserBookMeta(meta UserBookMeta) error {
	if meta.UserRating < 0 {
		meta.UserRating = 0
	}
	if meta.UserRating > 5 {
		meta.UserRating = 5
	}
	if meta.ReadingProgress < 0 {
		meta.ReadingProgress = 0
	}
	if meta.ReadingProgress > 100 {
		meta.ReadingProgress = 100
	}
	_, err := db.Exec(`
		INSERT INTO user_book_meta(dedup_hash,is_favorite,user_rating,reading_progress,review,custom_tags,updated_at)
		VALUES (?,?,?,?,?,?,CURRENT_TIMESTAMP)
		ON CONFLICT(dedup_hash) DO UPDATE SET
		    is_favorite=excluded.is_favorite,
		    user_rating=excluded.user_rating,
		    reading_progress=excluded.reading_progress,
		    review=excluded.review,
		    custom_tags=excluded.custom_tags,
		    updated_at=CURRENT_TIMESTAMP`,
		meta.DedupHash, boolInt(meta.IsFavorite), meta.UserRating, meta.ReadingProgress,
		meta.Review, meta.CustomTags,
	)
	return err
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// GetUserBookMeta returns user state for a work, or a zero value if absent.
func (db *DB) GetUserBookMeta(dedupHash string) (*UserBookMeta, error) {
	var meta UserBookMeta
	var favorite int
	err := db.queryRowRead(`
		SELECT dedup_hash,is_favorite,user_rating,reading_progress,review,custom_tags,updated_at
		FROM user_book_meta WHERE dedup_hash=?`, dedupHash).
		Scan(&meta.DedupHash, &favorite, &meta.UserRating, &meta.ReadingProgress,
			&meta.Review, &meta.CustomTags, &meta.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return &UserBookMeta{DedupHash: dedupHash}, nil
	}
	if err != nil {
		return nil, err
	}
	meta.IsFavorite = favorite != 0
	return &meta, nil
}

// SearchPreset is a saved catalog query.
type SearchPreset struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Query     string `json:"query"`
	Filters   string `json:"filters"`
	CreatedAt string `json:"created_at,omitempty"`
}

// SaveSearchPreset creates or replaces a named preset.
func (db *DB) SaveSearchPreset(name, query, filters string) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, errors.New("preset name is required")
	}
	if strings.TrimSpace(filters) == "" {
		filters = "{}"
	}
	var id int64
	err := db.QueryRow(`
		INSERT INTO search_presets(name,query,filters)
		VALUES (?,?,?)
		ON CONFLICT(name) DO UPDATE SET query=excluded.query, filters=excluded.filters
		RETURNING id`, name, query, filters).Scan(&id)
	return id, err
}

// ListSearchPresets returns presets alphabetically.
func (db *DB) ListSearchPresets() ([]SearchPreset, error) {
	rows, err := db.queryRead(`SELECT id,name,query,filters,created_at FROM search_presets ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SearchPreset
	for rows.Next() {
		var p SearchPreset
		if err := rows.Scan(&p.ID, &p.Name, &p.Query, &p.Filters, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeleteSearchPreset removes a preset by ID.
func (db *DB) DeleteSearchPreset(id int64) error {
	_, err := db.Exec(`DELETE FROM search_presets WHERE id=?`, id)
	return err
}

// CatalogFacet is a named catalog value with its book count.
type CatalogFacet struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// CatalogFacets is a cached snapshot of the browseable catalog.
type CatalogFacets struct {
	Genres  []CatalogFacet `json:"genres"`
	Authors []CatalogFacet `json:"authors"`
	Series  []CatalogFacet `json:"series"`
	Langs   []CatalogFacet `json:"langs"`
	Exts    []CatalogFacet `json:"exts"`
}

// InvalidateCatalogCache drops cached facets after catalog mutations.
func (db *DB) InvalidateCatalogCache() {
	db.catalogMu.Lock()
	db.catalogGen++
	db.catalogCache = make(map[string]*CatalogFacets)
	db.catalogMu.Unlock()
	_, _ = db.Exec(`DELETE FROM catalog_cache`)
}

// loadCatalogCache reads a gzip-compressed facet snapshot from disk.
func (db *DB) loadCatalogCache(hash string) (*CatalogFacets, error) {
	var blob []byte
	err := db.queryRowRead(`SELECT payload FROM catalog_cache WHERE scope_key=?`, hash).Scan(&blob)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var out CatalogFacets
	if err := json.NewDecoder(zr).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// saveCatalogCache persists a facet snapshot so a restart does not rebuild
// 700k-book facets from scratch.
func (db *DB) saveCatalogCache(hash string, snapshot *CatalogFacets) {
	data, err := json.Marshal(snapshot)
	if err != nil {
		return
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		_ = zw.Close()
		return
	}
	if err := zw.Close(); err != nil {
		return
	}
	_, _ = db.Exec(`INSERT INTO catalog_cache(scope_key,payload,updated_at) VALUES (?,?,?)
		ON CONFLICT(scope_key) DO UPDATE SET payload=excluded.payload, updated_at=excluded.updated_at`,
		hash, buf.Bytes(), time.Now().Unix())
}

// CatalogSnapshot returns facets for all books or for one torrent hash.
func (db *DB) CatalogSnapshot(torrentHash string) (*CatalogFacets, error) {
	hash := strings.ToLower(strings.TrimSpace(torrentHash))
	db.catalogMu.RLock()
	if cached := db.catalogCache[hash]; cached != nil {
		db.catalogMu.RUnlock()
		return cached, nil
	}
	gen := db.catalogGen
	db.catalogMu.RUnlock()

	if persisted, err := db.loadCatalogCache(hash); err == nil && persisted != nil {
		db.catalogMu.Lock()
		if gen == db.catalogGen {
			db.catalogCache[hash] = persisted
		}
		db.catalogMu.Unlock()
		return persisted, nil
	}

	snapshot, err := db.buildCatalogFacets(hash)
	if err != nil {
		return nil, err
	}

	db.catalogMu.Lock()
	if gen == db.catalogGen {
		if db.catalogCache == nil {
			db.catalogCache = make(map[string]*CatalogFacets)
		}
		if len(db.catalogCache) >= 8 {
			for key := range db.catalogCache {
				delete(db.catalogCache, key)
				break
			}
		}
		db.catalogCache[hash] = snapshot
		db.catalogMu.Unlock()
		db.saveCatalogCache(hash, snapshot)
		return snapshot, nil
	}
	db.catalogMu.Unlock()
	return snapshot, nil
}

// CatalogView returns filtered facets for the web catalog.
func (db *DB) CatalogView(torrentHash, prefix, query string, limit int) (*CatalogFacets, error) {
	snapshot, err := db.CatalogSnapshot(torrentHash)
	if err != nil {
		return nil, err
	}
	return &CatalogFacets{
		Genres:  filterCatalogFacets(snapshot.Genres, "", query, limit),
		Authors: filterCatalogFacets(snapshot.Authors, prefix, query, limit),
		Series:  filterCatalogFacets(snapshot.Series, prefix, query, limit),
		Langs:   filterCatalogFacets(snapshot.Langs, "", query, limit),
		Exts:    filterCatalogFacets(snapshot.Exts, "", query, limit),
	}, nil
}

// CatalogSection returns one facet section for MCP clients.
func (db *DB) CatalogSection(torrentHash, section, prefix, query string, limit int) ([]CatalogFacet, error) {
	snapshot, err := db.CatalogSnapshot(torrentHash)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(section)) {
	case "genres":
		return filterCatalogFacets(snapshot.Genres, "", query, limit), nil
	case "authors":
		return filterCatalogFacets(snapshot.Authors, prefix, query, limit), nil
	case "series":
		return filterCatalogFacets(snapshot.Series, prefix, query, limit), nil
	case "languages", "langs":
		return filterCatalogFacets(snapshot.Langs, "", query, limit), nil
	case "formats", "exts":
		return filterCatalogFacets(snapshot.Exts, "", query, limit), nil
	default:
		return nil, fmt.Errorf("unknown catalog section %q", section)
	}
}

func (db *DB) buildCatalogFacets(torrentHash string) (*CatalogFacets, error) {
	bookIDs, bookIDArgs := catalogBookIDSubquery(torrentHash)
	out := &CatalogFacets{}

	rows, err := db.queryRead(`SELECT gd.code, COUNT(DISTINCT bg.book_id)
		FROM book_genres bg
		JOIN genres_dict gd ON gd.id=bg.genre_id
		WHERE bg.book_id IN `+bookIDs+`
		GROUP BY gd.id ORDER BY COUNT(DISTINCT bg.book_id) DESC, gd.code`, bookIDArgs...)
	if err != nil {
		return nil, err
	}
	out.Genres, err = scanFacets(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}

	rows, err = db.queryRead(`SELECT b.authors FROM books b WHERE b.authors <> '' AND b.id IN `+bookIDs, bookIDArgs...)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return nil, err
		}
		seen := make(map[string]bool)
		for _, name := range strings.Split(raw, ",") {
			name = strings.TrimSpace(name)
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			counts[name]++
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	out.Authors = sortedFacets(counts)

	rows, err = db.queryRead(`SELECT sd.name, COUNT(DISTINCT bs.book_id)
		FROM book_series bs
		JOIN series_dict sd ON sd.id=bs.series_id
		WHERE bs.book_id IN `+bookIDs+`
		GROUP BY sd.id ORDER BY COUNT(DISTINCT bs.book_id) DESC, sd.name`, bookIDArgs...)
	if err != nil {
		return nil, err
	}
	out.Series, err = scanFacets(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}

	rows, err = db.queryRead(`SELECT LOWER(COALESCE(b.lang,'')), COUNT(*)
		FROM books b
		WHERE COALESCE(b.lang,'') <> '' AND b.id IN `+bookIDs+`
		GROUP BY LOWER(COALESCE(b.lang,'')) ORDER BY COUNT(*) DESC, 1`, bookIDArgs...)
	if err != nil {
		return nil, err
	}
	out.Langs, err = scanFacets(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}

	rows, err = db.queryRead(`SELECT bs.ext, COUNT(DISTINCT bs.book_id)
		FROM book_sources bs
		WHERE bs.ext <> '' AND bs.book_id IN `+bookIDs+`
		GROUP BY bs.ext ORDER BY COUNT(DISTINCT bs.book_id) DESC, bs.ext`, bookIDArgs...)
	if err != nil {
		return nil, err
	}
	out.Exts, err = scanFacets(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}

	return out, nil
}

func catalogBookIDSubquery(torrentHash string) (string, []any) {
	if torrentHash == "" {
		return `(SELECT id FROM books)`, nil
	}
	return torrentHashCondition(torrentHash)
}

// torrentHashCondition matches the books of a root torrent and of every branch
// attached to it (parent_id). A child hash matches only its own books, because
// nesting is forbidden and no torrent can have a branch as its parent.
func torrentHashCondition(hash string) (string, []any) {
	return `(SELECT src.book_id FROM book_sources src
		JOIN torrents t ON t.id=src.torrent_id
		WHERE t.info_hash=? OR t.parent_id=(SELECT id FROM torrents WHERE info_hash=?))`, []any{hash, hash}
}

// torrentIDCondition matches the books of a torrent id and of every branch
// attached to it.
func torrentIDCondition(id int64) (string, []any) {
	return `torrent_id=? OR torrent_id IN (SELECT id FROM torrents WHERE parent_id=?)`, []any{id, id}
}

func scanFacets(rows *sql.Rows) ([]CatalogFacet, error) {
	out := make([]CatalogFacet, 0)
	for rows.Next() {
		var facet CatalogFacet
		if err := rows.Scan(&facet.Name, &facet.Count); err != nil {
			return nil, err
		}
		out = append(out, facet)
	}
	return out, rows.Err()
}

func sortedFacets(counts map[string]int) []CatalogFacet {
	out := make([]CatalogFacet, 0, len(counts))
	for name, count := range counts {
		out = append(out, CatalogFacet{Name: name, Count: count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func filterCatalogFacets(items []CatalogFacet, prefix, query string, limit int) []CatalogFacet {
	if limit < 1 {
		limit = 500
	}
	if limit > 5000 {
		limit = 5000
	}
	prefix = strings.TrimSpace(prefix)
	if strings.EqualFold(prefix, "all") || prefix == "Все" {
		prefix = ""
	}
	prefix = strings.ToUpper(prefix)
	query = strings.ToLower(strings.TrimSpace(query))
	out := make([]CatalogFacet, 0, len(items))
	for _, item := range items {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			continue
		}
		if prefix != "" && !strings.HasPrefix(strings.ToUpper(name), prefix) {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(name), query) {
			continue
		}
		out = append(out, item)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// ListAuthors returns distinct authors ordered by catalog size.
func (db *DB) ListAuthors(query string, limit int) ([]CatalogFacet, error) {
	if limit < 1 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	needle := strings.ToLower(strings.TrimSpace(query))
	rows, err := db.queryRead(`SELECT authors FROM books b WHERE authors <> ''
		AND (
			EXISTS (SELECT 1 FROM book_sources src WHERE src.book_id=b.id)
			OR EXISTS (SELECT 1 FROM my_shelf sh WHERE sh.book_id=b.id)
		)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := make(map[string]int)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		seen := make(map[string]bool)
		for _, name := range strings.Split(raw, ",") {
			name = strings.TrimSpace(name)
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			if needle != "" && !strings.Contains(strings.ToLower(name), needle) {
				continue
			}
			counts[name]++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return topFacets(counts, limit), nil
}

// ListSeries returns series ordered by catalog size.
func (db *DB) ListSeries(query string, limit int) ([]CatalogFacet, error) {
	return db.listDictionaryFacets(`series_dict`, `book_series`, `series_id`, `name`, query, limit)
}

// ListGenres returns genre codes ordered by catalog size.
func (db *DB) ListGenres(query string, limit int) ([]CatalogFacet, error) {
	return db.listDictionaryFacets(`genres_dict`, `book_genres`, `genre_id`, `code`, query, limit)
}

func (db *DB) listDictionaryFacets(dict, link, column, nameColumn, query string, limit int) ([]CatalogFacet, error) {
	if limit < 1 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	sqlText := fmt.Sprintf(`SELECT d.%s, COUNT(*) FROM %s d
		JOIN %s x ON x.%s=d.id
		WHERE (?='' OR bt_contains(d.%s, ?))
		AND (
			EXISTS (SELECT 1 FROM book_sources src WHERE src.book_id=x.book_id)
			OR EXISTS (SELECT 1 FROM my_shelf sh WHERE sh.book_id=x.book_id)
		)
		GROUP BY d.id ORDER BY COUNT(*) DESC, d.%s LIMIT ?`, nameColumn, dict, link, column, nameColumn, nameColumn)
	rows, err := db.queryRead(sqlText, strings.TrimSpace(query), strings.TrimSpace(query), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CatalogFacet
	for rows.Next() {
		var f CatalogFacet
		if err := rows.Scan(&f.Name, &f.Count); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func topFacets(counts map[string]int, limit int) []CatalogFacet {
	out := make([]CatalogFacet, 0, len(counts))
	for name, count := range counts {
		out = append(out, CatalogFacet{Name: name, Count: count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Vacuum compacts the database and truncates the WAL afterwards.
func (db *DB) Vacuum() error {
	if err := db.migrateFTSIfNeeded(); err != nil {
		return err
	}
	if err := db.migrateDedupV2(); err != nil {
		return err
	}
	if err := db.migrateDedupV3(); err != nil {
		return err
	}
	if err := db.migrateDedupV4(); err != nil {
		return err
	}
	if err := db.optimizeFTS(context.Background()); err != nil {
		return err
	}
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return err
	}
	if _, err := db.Exec(`VACUUM`); err != nil {
		return err
	}
	_, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	return err
}

// migrateFTSIfNeeded rebuilds books_fts as a contentless table when the
// database still uses the older external-content layout. This removes the
// duplicate title/authors/series copy and typically halves the catalog size.
func (db *DB) migrateFTSIfNeeded() error {
	var sqlText string
	err := db.QueryRow(`SELECT COALESCE(sql,'') FROM sqlite_master WHERE type='table' AND name='books_fts'`).Scan(&sqlText)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if strings.Contains(sqlText, "content=''") || strings.Contains(sqlText, `content=""`) {
		return nil
	}
	statements := []string{
		`DROP TRIGGER IF EXISTS books_fts_insert`,
		`DROP TRIGGER IF EXISTS books_fts_delete`,
		`DROP TRIGGER IF EXISTS books_fts_update`,
		`DROP TABLE IF EXISTS books_fts`,
		`CREATE VIRTUAL TABLE books_fts USING fts5(
			title, authors, series,
			tokenize='unicode61 remove_diacritics 2',
			content='', contentless_delete=1, detail=column)`,
		`INSERT INTO books_fts(rowid,title,authors,series)
			SELECT ` + ftsNormalizedColumnsSQL() + ` FROM books`,
		ftsInsertTriggerSQL(),
		`CREATE TRIGGER books_fts_delete AFTER DELETE ON books BEGIN
			DELETE FROM books_fts WHERE rowid = old.id;
		END`,
		ftsUpdateTriggerSQL(),
		ftsYoMarkerSQL,
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	for _, q := range statements {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("migrate fts: %w", err)
		}
	}
	return tx.Commit()
}

const (
	ftsYoVersionKey = "fts_yo_version"
	ftsYoMarkerSQL  = `INSERT INTO settings(key,value) VALUES ('fts_yo_version','1')
		ON CONFLICT(key) DO UPDATE SET value='1'`
	ftsYoRowCondition = `(instr(title,'ё')>0 OR instr(title,'Ё')>0
		OR instr(authors,'ё')>0 OR instr(authors,'Ё')>0
		OR instr(COALESCE(series,''),'ё')>0 OR instr(COALESCE(series,''),'Ё')>0)`
)

// migrateFTSYo rewrites legacy FTS rows that still contain raw ё/Ё tokens into
// the folded form used by new imports and triggers. It is idempotent through
// the fts_yo_version setting; only the affected rows are reindexed, so a large
// existing catalog does not have to rebuild the whole FTS table on startup.
func (db *DB) migrateFTSYo() error {
	// applySchema runs before the read-only pool is opened, so read the
	// marker through the writer connection.
	var marker string
	if err := db.QueryRow(`SELECT COALESCE((SELECT value FROM settings WHERE key=?),'')`, ftsYoVersionKey).Scan(&marker); err != nil {
		return err
	}
	if marker == "1" {
		return nil
	}
	var sqlText string
	err := db.QueryRow(`SELECT COALESCE(sql,'') FROM sqlite_master WHERE type='table' AND name='books_fts'`).Scan(&sqlText)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if sqlText == "" {
		return nil
	}
	// Older FTS layouts (external content or contentless without
	// contentless_delete) cannot delete a single row in place: recreate the
	// normalized index instead, which also updates the triggers.
	if !strings.Contains(sqlText, "contentless_delete=1") {
		return db.rebuildFTS()
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	for _, q := range []string{
		`DELETE FROM books_fts WHERE rowid IN (SELECT id FROM books WHERE ` + ftsYoRowCondition + `)`,
		`INSERT INTO books_fts(rowid,title,authors,series)
			SELECT ` + ftsNormalizedColumnsSQL() + ` FROM books WHERE ` + ftsYoRowCondition,
		`DROP TRIGGER IF EXISTS books_fts_insert`,
		`DROP TRIGGER IF EXISTS books_fts_update`,
		ftsInsertTriggerSQL(),
		ftsUpdateTriggerSQL(),
		ftsYoMarkerSQL,
	} {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("migrate fts yo: %w", err)
		}
	}
	return tx.Commit()
}

// FavoriteAuthor is an author monitored for new releases.
type FavoriteAuthor struct {
	ID            int64   `json:"id"`
	Name          string  `json:"author_name"`
	LastCheckedAt *string `json:"last_checked_at,omitempty"`
}

// AddFavoriteAuthor starts monitoring an author.
func (db *DB) AddFavoriteAuthor(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("author name is required")
	}
	_, err := db.Exec(`INSERT OR IGNORE INTO favorite_authors(author_name) VALUES (?)`, name)
	return err
}

// RemoveFavoriteAuthor stops monitoring an author.
func (db *DB) RemoveFavoriteAuthor(name string) error {
	_, err := db.Exec(`DELETE FROM favorite_authors WHERE author_name=?`, strings.TrimSpace(name))
	return err
}

// ListFavoriteAuthors returns monitored authors.
func (db *DB) ListFavoriteAuthors() ([]FavoriteAuthor, error) {
	rows, err := db.queryRead(`SELECT id,author_name,last_checked_at FROM favorite_authors ORDER BY author_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FavoriteAuthor
	for rows.Next() {
		var a FavoriteAuthor
		if err := rows.Scan(&a.ID, &a.Name, &a.LastCheckedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// NewReleases returns the newest catalog cards by monitored authors.
func (db *DB) NewReleases(limit int) ([]Book, error) {
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	authors, err := db.ListFavoriteAuthors()
	if err != nil {
		return nil, err
	}
	var conditions []string
	var args []any
	for _, a := range authors {
		name := strings.TrimSpace(a.Name)
		if name == "" {
			continue
		}
		if fts := ftsQuery(name); fts != "" {
			conditions = append(conditions, `b.id IN (
				SELECT rowid FROM books_fts WHERE books_fts MATCH ?)`)
			args = append(args, fts)
		} else {
			conditions = append(conditions, `b.authors LIKE ?`)
			args = append(args, "%"+name+"%")
		}
	}
	if len(conditions) == 0 {
		return []Book{}, nil
	}
	authorWhere := "(" + strings.Join(conditions, " OR ") + ")"
	args = append(args, limit)
	rows, err := db.queryRead(bookSelect+`
		WHERE `+authorWhere+` AND (
			EXISTS (SELECT 1 FROM book_sources src WHERE src.book_id=b.id)
			OR EXISTS (SELECT 1 FROM my_shelf sh WHERE sh.book_id=b.id)
		)
		ORDER BY b.created_at DESC, b.id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	var out []Book
	for rows.Next() {
		bk, err := scanBook(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, *bk)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for i := range out {
		sources, err := db.ListSources(out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Sources = sources
	}
	return out, nil
}

// MarkFavoriteAuthorsChecked updates the radar timestamp.
func (db *DB) MarkFavoriteAuthorsChecked() error {
	_, err := db.Exec(`UPDATE favorite_authors SET last_checked_at=CURRENT_TIMESTAMP`)
	return err
}

// UserDataExport is the JSON backup format for personal data.
type UserDataExport struct {
	Version         int            `json:"version"`
	ExportedAt      string         `json:"exported_at"`
	Books           []UserBookMeta `json:"books"`
	Presets         []SearchPreset `json:"presets"`
	FavoriteAuthors []string       `json:"favorite_authors"`
}

// ExportUserData returns all personal data in one JSON-friendly value.
func (db *DB) ExportUserData() (*UserDataExport, error) {
	rows, err := db.queryRead(`
		SELECT dedup_hash,is_favorite,user_rating,reading_progress,review,custom_tags,updated_at
		FROM user_book_meta ORDER BY dedup_hash`)
	if err != nil {
		return nil, err
	}
	out := &UserDataExport{Version: 1, ExportedAt: time.Now().UTC().Format(time.RFC3339)}
	for rows.Next() {
		var meta UserBookMeta
		var favorite int
		if err := rows.Scan(&meta.DedupHash, &favorite, &meta.UserRating, &meta.ReadingProgress,
			&meta.Review, &meta.CustomTags, &meta.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		meta.IsFavorite = favorite != 0
		out.Books = append(out.Books, meta)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	presets, err := db.ListSearchPresets()
	if err != nil {
		return nil, err
	}
	out.Presets = presets

	authors, err := db.ListFavoriteAuthors()
	if err != nil {
		return nil, err
	}
	for _, a := range authors {
		out.FavoriteAuthors = append(out.FavoriteAuthors, a.Name)
	}
	return out, nil
}

// ImportUserData merges a backup into the current database.
func (db *DB) ImportUserData(data *UserDataExport) error {
	if data == nil {
		return errors.New("empty user data")
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	for _, meta := range data.Books {
		if strings.TrimSpace(meta.DedupHash) == "" {
			continue
		}
		rating := meta.UserRating
		if rating < 0 {
			rating = 0
		}
		if rating > 5 {
			rating = 5
		}
		progress := meta.ReadingProgress
		if progress < 0 {
			progress = 0
		}
		if progress > 100 {
			progress = 100
		}
		if _, err := tx.Exec(`
			INSERT INTO user_book_meta(dedup_hash,is_favorite,user_rating,reading_progress,review,custom_tags,updated_at)
			VALUES (?,?,?,?,?,?,CURRENT_TIMESTAMP)
			ON CONFLICT(dedup_hash) DO UPDATE SET
			    is_favorite=excluded.is_favorite,
			    user_rating=excluded.user_rating,
			    reading_progress=excluded.reading_progress,
			    review=excluded.review,
			    custom_tags=excluded.custom_tags,
			    updated_at=CURRENT_TIMESTAMP`,
			meta.DedupHash, boolInt(meta.IsFavorite), rating, progress, meta.Review, meta.CustomTags,
		); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(`DELETE FROM search_presets`); err != nil {
		return err
	}
	for _, preset := range data.Presets {
		name := strings.TrimSpace(preset.Name)
		if name == "" {
			continue
		}
		filters := preset.Filters
		if strings.TrimSpace(filters) == "" {
			filters = "{}"
		}
		if _, err := tx.Exec(`INSERT INTO search_presets(name,query,filters) VALUES (?,?,?)`,
			name, preset.Query, filters); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(`DELETE FROM favorite_authors`); err != nil {
		return err
	}
	for _, name := range data.FavoriteAuthors {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO favorite_authors(author_name) VALUES (?)`, name); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	db.InvalidateCatalogCache()
	return nil
}

// ftsQuery converts user input into bare prefix terms. The compact
// detail=column FTS index does not support phrase queries.
func ftsQuery(q string) string {
	fields := strings.Fields(NormalizeText(q))
	if len(fields) == 0 {
		return ""
	}
	terms := make([]string, 0, len(fields))
	for _, field := range fields {
		terms = append(terms, field+"*")
	}
	return strings.Join(terms, " AND ")
}

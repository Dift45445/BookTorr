package db

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

// dedupVersionKey marks that books.dedup_hash already uses the sha1 formula.
const dedupVersionKey = "dedup_version"

// dedupMergeVersionKey marks that the extension-less dedup merge (schema v4)
// has been applied: books with the same identity but different file formats
// now share one catalog card.
const dedupMergeVersionKey = "dedup_merge_version"

// backupFreeSpaceMargin is the safety margin kept between the database file
// size and the free space required before creating a .bak-<version> copy.
const backupFreeSpaceMargin = 1 << 20 // 1 MiB

// freeSpaceFn returns the free bytes on the volume containing path. It is a
// variable so tests can override it without touching the real filesystem.
var freeSpaceFn = diskFree

type dedupRow struct {
	id       int64
	oldHash  string
	title    string
	authors  string
	series   string
	seriesNo int
	lang     string
	ext      string
}

// migrateDedupV2 merges catalog cards that have the same identity under the
// sha1 formula. It is deliberately idempotent and runs only once per database
// (the marker is stored in settings).
func (db *DB) migrateDedupV2() error {
	marker, err := db.GetSetting(dedupVersionKey)
	if err != nil {
		return err
	}
	if marker == "2" {
		return nil
	}

	query := `SELECT b.id,b.dedup_hash,b.title,b.authors,COALESCE(b.series,''),
		COALESCE((SELECT bg.ser_no FROM book_series bg WHERE bg.book_id=b.id
		          ORDER BY bg.ser_no,bg.series_id LIMIT 1),0),
		COALESCE(b.lang,''),
		COALESCE(
		  (SELECT s.ext FROM book_sources s
		   WHERE s.book_id=b.id AND lower(s.ext) NOT IN ` + audioExtSQL + `
		   ORDER BY CASE lower(s.ext)
		       WHEN 'fb2' THEN 0 WHEN 'epub' THEN 1 WHEN 'pdf' THEN 2
		       WHEN 'djvu' THEN 3 WHEN 'mobi' THEN 4 WHEN 'txt' THEN 5 ELSE 9 END,
		       (s.archive_id IS NULL),s.id LIMIT 1),
		  CASE WHEN EXISTS(SELECT 1 FROM book_sources sx
		                   WHERE sx.book_id=b.id AND lower(sx.ext) IN ` + audioExtSQL + `)
		       THEN 'audio' ELSE '' END)
		FROM books b`

	// A second connection to an in-memory database is impossible, and the
	// single writer connection would deadlock while a transaction is open.
	// Tests use :memory:, so materialize those rows first.
	var memoryRows []dedupRow
	if db.readShared {
		memoryRows, err = db.loadDedupRows(query)
		if err != nil {
			return err
		}
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	for _, stmt := range []string{
		`DROP TABLE IF EXISTS temp.booktorr_dedup_work`,
		`DROP TABLE IF EXISTS temp.booktorr_dedup_keep`,
		`DROP TABLE IF EXISTS temp.booktorr_dedup_meta`,
		`CREATE TEMP TABLE booktorr_dedup_work(
			book_id INTEGER PRIMARY KEY, old_hash TEXT NOT NULL, new_hash TEXT NOT NULL)`,
	} {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("dedup prepare: %w", err)
		}
	}

	insert, err := tx.Prepare(`INSERT INTO booktorr_dedup_work(book_id,old_hash,new_hash) VALUES (?,?,?)`)
	if err != nil {
		return err
	}
	defer insert.Close()

	add := func(row dedupRow) error {
		hash := DedupHash(row.title, row.authors, row.series, row.seriesNo, row.lang)
		_, err := insert.Exec(row.id, row.oldHash, hash)
		return err
	}

	if db.readShared {
		for _, row := range memoryRows {
			if err := add(row); err != nil {
				return fmt.Errorf("dedup stage: %w", err)
			}
		}
	} else {
		rows, err := db.queryRead(query)
		if err != nil {
			return err
		}
		for rows.Next() {
			var row dedupRow
			if err := rows.Scan(&row.id, &row.oldHash, &row.title, &row.authors,
				&row.series, &row.seriesNo, &row.lang, &row.ext); err != nil {
				rows.Close()
				return err
			}
			if err := add(row); err != nil {
				rows.Close()
				return fmt.Errorf("dedup stage: %w", err)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}

	steps := []string{
		`CREATE INDEX temp.idx_booktorr_dedup_hash ON booktorr_dedup_work(new_hash)`,
		`CREATE TEMP TABLE booktorr_dedup_keep AS
			SELECT new_hash,MIN(book_id) AS keep_id FROM booktorr_dedup_work GROUP BY new_hash`,

		// Move physical sources to the surviving card. INSERT OR IGNORE keeps
		// the unique source index happy when both cards already had the same
		// file; the duplicate's rows are removed afterwards.
		`INSERT OR IGNORE INTO book_sources
			(book_id,torrent_id,archive_id,file_name,ext,file_size,lib_id,lib_rate,date_added)
		 SELECT k.keep_id,s.torrent_id,s.archive_id,s.file_name,s.ext,s.file_size,
		        s.lib_id,s.lib_rate,s.date_added
		 FROM book_sources s
		 JOIN booktorr_dedup_work w ON w.book_id=s.book_id
		 JOIN booktorr_dedup_keep k ON k.new_hash=w.new_hash
		 WHERE w.book_id<>k.keep_id`,
		`DELETE FROM book_sources WHERE book_id IN (
			SELECT w.book_id FROM booktorr_dedup_work w
			JOIN booktorr_dedup_keep k ON k.new_hash=w.new_hash
			WHERE w.book_id<>k.keep_id)`,

		// Shelf entries are unique per book; keep the surviving card's entry
		// if it already has one, otherwise move the first duplicate's entry.
		`INSERT OR IGNORE INTO my_shelf
			(book_id,local_path,cover_data,annotation,publisher,city,pub_year,isbn,translators,added_at)
		 SELECT k.keep_id,m.local_path,m.cover_data,m.annotation,m.publisher,m.city,
		        m.pub_year,m.isbn,m.translators,m.added_at
		 FROM my_shelf m
		 JOIN booktorr_dedup_work w ON w.book_id=m.book_id
		 JOIN booktorr_dedup_keep k ON k.new_hash=w.new_hash
		 WHERE w.book_id<>k.keep_id`,
		`DELETE FROM my_shelf WHERE book_id IN (
			SELECT w.book_id FROM booktorr_dedup_work w
			JOIN booktorr_dedup_keep k ON k.new_hash=w.new_hash
			WHERE w.book_id<>k.keep_id)`,

		// Personal state is keyed by dedup_hash, so it must follow the merge.
		`CREATE TEMP TABLE booktorr_dedup_meta AS
		 SELECT w.new_hash AS new_hash,
		        MAX(COALESCE(m.is_favorite,0)) AS is_favorite,
		        MAX(COALESCE(m.user_rating,0)) AS user_rating,
		        MAX(COALESCE(m.reading_progress,0)) AS reading_progress,
		        COALESCE(MAX(NULLIF(m.review,'')),'') AS review,
		        COALESCE(MAX(NULLIF(m.custom_tags,'')),'') AS custom_tags
		 FROM booktorr_dedup_work w
		 JOIN user_book_meta m ON m.dedup_hash=w.old_hash
		 GROUP BY w.new_hash`,
		`DELETE FROM user_book_meta WHERE dedup_hash IN (SELECT old_hash FROM booktorr_dedup_work)`,
		`INSERT OR REPLACE INTO user_book_meta
			(dedup_hash,is_favorite,user_rating,reading_progress,review,custom_tags,updated_at)
		 SELECT new_hash,is_favorite,user_rating,reading_progress,review,custom_tags,CURRENT_TIMESTAMP
		 FROM booktorr_dedup_meta`,

		`DELETE FROM books WHERE id IN (
			SELECT w.book_id FROM booktorr_dedup_work w
			JOIN booktorr_dedup_keep k ON k.new_hash=w.new_hash
			WHERE w.book_id<>k.keep_id)`,

		// dedup_hash does not participate in FTS content, so suppress the
		// update trigger for the bulk hash rewrite.
		`DROP TRIGGER IF EXISTS books_fts_update`,
		`UPDATE books SET dedup_hash=(
			SELECT w.new_hash FROM booktorr_dedup_work w WHERE w.book_id=books.id)
		 WHERE id IN (SELECT book_id FROM booktorr_dedup_work WHERE old_hash<>new_hash)`,
		`CREATE TRIGGER IF NOT EXISTS books_fts_update AFTER UPDATE ON books
		 BEGIN
		     DELETE FROM books_fts WHERE rowid = old.id;
		     INSERT INTO books_fts(rowid, title, authors, series)
		     VALUES (new.id, new.title, new.authors, COALESCE(new.series, ''));
		 END`,

		`UPDATE torrents SET book_count=(
			SELECT COUNT(DISTINCT book_id) FROM book_sources WHERE torrent_id=torrents.id)`,
		`DELETE FROM catalog_cache`,
		`INSERT INTO settings(key,value) VALUES ('` + dedupVersionKey + `','2')
		 ON CONFLICT(key) DO UPDATE SET value='2'`,
		`DROP TABLE IF EXISTS temp.booktorr_dedup_work`,
		`DROP TABLE IF EXISTS temp.booktorr_dedup_keep`,
		`DROP TABLE IF EXISTS temp.booktorr_dedup_meta`,
	}
	for _, stmt := range steps {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("dedup migrate: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	db.InvalidateCatalogCache()
	return nil
}

// firstWord returns the first whitespace-separated token of sql (for debug).
func firstWord(sql string) string {
	f := strings.Fields(sql)
	if len(f) > 0 {
		return f[0]
	}
	return sql
}

// backupBeforeMerge copies the file database to booktorr.db.bak-<version> right
// before the schema-v4 dedup merge runs. In-memory databases are skipped.
func (db *DB) backupBeforeMerge(version int) error {
	if db.path == "" || isMemoryPath(db.path) {
		return nil
	}
	dest := db.path + ".bak-" + strconv.Itoa(version)
	if _, err := os.Stat(dest); err == nil {
		return nil
	}
	srcInfo, err := os.Stat(db.path)
	if err != nil {
		return fmt.Errorf("dedup backup stat: %w", err)
	}
	dbSize := srcInfo.Size()
	if free, spaceErr := freeSpaceFn(db.path); spaceErr == nil {
		need := uint64(dbSize) + backupFreeSpaceMargin
		if free < need {
			return fmt.Errorf("dedup backup: not enough free space: need %d bytes, have %d", need, free)
		}
	} else {
		log.Printf("dedup backup: free-space check skipped: %v", spaceErr)
	}
	src, err := os.Open(db.path)
	if err != nil {
		return fmt.Errorf("dedup backup open: %w", err)
	}
	defer src.Close()
	dst, err := os.Create(dest)
	if err != nil {
		return fmt.Errorf("dedup backup create: %w", err)
	}
	defer dst.Close()
	if _, err := io.Copy(dst, src); err != nil {
		return fmt.Errorf("dedup backup copy: %w", err)
	}
	return dst.Sync()
}

// migrateDedupV3 merges catalog cards that became identical once the file
// extension left the dedup hash (schema v4). It is idempotent: the marker in
// settings makes every subsequent run a no-op. Shelf pairs of the same book
// are deliberately left untouched, and personal metadata (rating, progress,
// review, tags) is merged from the newest entry instead of being dropped.
func (db *DB) migrateDedupV3() error {
	return db.mergeDedupCards(4, "4")
}

// migrateDedupV4 re-hashes the catalog with the normalized title/author key
// and merges cards that the old series/lang/ext-sensitive hash kept apart
// (schema v6). It is idempotent through the same settings marker.
func (db *DB) migrateDedupV4() error {
	return db.mergeDedupCards(5, "5")
}

// mergeDedupCards performs one dedup re-hash + merge pass. backupVersion names
// the .bak-<n> copy and markerValue is stored in dedup_merge_version, so a
// second run of the same migration is a no-op.
func (db *DB) mergeDedupCards(backupVersion int, markerValue string) error {
	var marker string
	if err := db.QueryRow(`SELECT COALESCE((SELECT value FROM settings WHERE key=?),'')`, dedupMergeVersionKey).Scan(&marker); err != nil {
		return err
	}
	if marker == markerValue {
		return nil
	}
	// A newer marker means this and all earlier merge passes are already done.
	// Without this check migrateDedupV3 reruns on a database marked "5" and
	// re-hashes the whole catalog on every launch.
	if marker != "" {
		if version, err := strconv.Atoi(marker); err == nil && version >= backupVersion {
			return nil
		}
	}
	start := time.Now()
	log.Printf("dedup merge v%s: starting", markerValue)
	defer func() { log.Printf("dedup merge v%s: finished in %v", markerValue, time.Since(start)) }()
	// The merge bulk-relocates and deletes rows across tables in a fixed order
	// that is already FK-consistent; enforcing foreign keys mid-transaction on
	// connections opened with foreign_keys=1 rejects the intermediate states
	// (e.g. a source moved to the survivor before the duplicate book row is
	// dropped). Disable enforcement for the duration of the merge only.
	if _, err := db.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
		return fmt.Errorf("dedup merge v%s disable foreign_keys: %w", markerValue, err)
	}
	defer func() {
		_, _ = db.Exec(`PRAGMA foreign_keys=ON`)
	}()
	if err := db.backupBeforeMerge(backupVersion); err != nil {
		return err
	}

	query := `SELECT b.id,b.dedup_hash,b.title,b.authors,COALESCE(b.series,''),
		COALESCE((SELECT bg.ser_no FROM book_series bg WHERE bg.book_id=b.id
		          ORDER BY bg.ser_no,bg.series_id LIMIT 1),0),
		COALESCE(b.lang,'')
		FROM books b`

	rows, err := db.Query(query)
	if err != nil {
		return err
	}
	var work []dedupRow
	for rows.Next() {
		var row dedupRow
		if err := rows.Scan(&row.id, &row.oldHash, &row.title, &row.authors,
			&row.series, &row.seriesNo, &row.lang); err != nil {
			rows.Close()
			return err
		}
		work = append(work, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	for _, stmt := range []string{
		`DROP TABLE IF EXISTS temp.booktorr_dedup_work`,
		`DROP TABLE IF EXISTS temp.booktorr_dedup_keep`,
		`DROP TABLE IF EXISTS temp.booktorr_dedup_meta`,
		`CREATE TEMP TABLE booktorr_dedup_work(
			book_id INTEGER PRIMARY KEY, old_hash TEXT NOT NULL, new_hash TEXT NOT NULL)`,
	} {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("dedup merge v%s prepare: %w", markerValue, err)
		}
	}

	insert, err := tx.Prepare(`INSERT INTO booktorr_dedup_work(book_id,old_hash,new_hash) VALUES (?,?,?)`)
	if err != nil {
		return err
	}
	defer insert.Close()

	for _, row := range work {
		hash := DedupHash(row.title, row.authors, row.series, row.seriesNo, row.lang)
		if _, err := insert.Exec(row.id, row.oldHash, hash); err != nil {
			return fmt.Errorf("dedup merge v%s stage: %w", markerValue, err)
		}
	}

	steps := []string{
		`CREATE INDEX temp.idx_booktorr_dedup_hash ON booktorr_dedup_work(new_hash)`,
		`CREATE TEMP TABLE booktorr_dedup_keep AS
			SELECT new_hash,MIN(book_id) AS keep_id FROM booktorr_dedup_work GROUP BY new_hash`,

		// Shelf pairs of one book are never merged: if both the survivor and
		// the duplicate already sit on "My shelf", leave the duplicate alone.
		`DELETE FROM booktorr_dedup_work WHERE book_id IN (
			SELECT w.book_id FROM booktorr_dedup_work w
			JOIN booktorr_dedup_keep k ON k.new_hash=w.new_hash
			JOIN my_shelf ms ON ms.book_id=w.book_id
			JOIN my_shelf mk ON mk.book_id=k.keep_id
			WHERE w.book_id<>k.keep_id)`,

		// Move physical sources, series and genre links to the surviving card.
		`INSERT OR IGNORE INTO book_sources
			(book_id,torrent_id,archive_id,file_name,ext,file_size,lib_id,lib_rate,date_added)
		 SELECT k.keep_id,s.torrent_id,s.archive_id,s.file_name,s.ext,s.file_size,
		        s.lib_id,s.lib_rate,s.date_added
		 FROM book_sources s
		 JOIN booktorr_dedup_work w ON w.book_id=s.book_id
		 JOIN booktorr_dedup_keep k ON k.new_hash=w.new_hash
		 WHERE w.book_id<>k.keep_id`,
		`DELETE FROM book_sources WHERE book_id IN (
			SELECT w.book_id FROM booktorr_dedup_work w
			JOIN booktorr_dedup_keep k ON k.new_hash=w.new_hash
			WHERE w.book_id<>k.keep_id)`,
		`INSERT OR IGNORE INTO book_series(book_id,series_id,ser_no)
		 SELECT k.keep_id,bs.series_id,bs.ser_no
		 FROM book_series bs
		 JOIN booktorr_dedup_work w ON w.book_id=bs.book_id
		 JOIN booktorr_dedup_keep k ON k.new_hash=w.new_hash
		 WHERE w.book_id<>k.keep_id`,
		`DELETE FROM book_series WHERE book_id IN (
			SELECT w.book_id FROM booktorr_dedup_work w
			JOIN booktorr_dedup_keep k ON k.new_hash=w.new_hash
			WHERE w.book_id<>k.keep_id)`,
		`INSERT OR IGNORE INTO book_genres(book_id,genre_id)
		 SELECT k.keep_id,bg.genre_id
		 FROM book_genres bg
		 JOIN booktorr_dedup_work w ON w.book_id=bg.book_id
		 JOIN booktorr_dedup_keep k ON k.new_hash=w.new_hash
		 WHERE w.book_id<>k.keep_id`,
		`DELETE FROM book_genres WHERE book_id IN (
			SELECT w.book_id FROM booktorr_dedup_work w
			JOIN booktorr_dedup_keep k ON k.new_hash=w.new_hash
			WHERE w.book_id<>k.keep_id)`,

		// Shelf entries are unique per book: keep the survivor's entry when it
		// already has one, otherwise move the first duplicate's entry over.
		`INSERT OR IGNORE INTO my_shelf
			(book_id,local_path,cover_data,annotation,publisher,city,pub_year,isbn,translators,added_at)
		 SELECT k.keep_id,m.local_path,m.cover_data,m.annotation,m.publisher,m.city,
		        m.pub_year,m.isbn,m.translators,m.added_at
		 FROM my_shelf m
		 JOIN booktorr_dedup_work w ON w.book_id=m.book_id
		 JOIN booktorr_dedup_keep k ON k.new_hash=w.new_hash
		 WHERE w.book_id<>k.keep_id`,
		`DELETE FROM my_shelf WHERE book_id IN (
			SELECT w.book_id FROM booktorr_dedup_work w
			JOIN booktorr_dedup_keep k ON k.new_hash=w.new_hash
			WHERE w.book_id<>k.keep_id)`,

		// Personal state follows the merge: favorite is an OR across all
		// merged entries; rating/progress/review/tags come from the newest
		// updated_at entry.
		`CREATE TEMP TABLE booktorr_dedup_meta AS
		SELECT new_hash AS new_hash,
		       MAX(COALESCE(is_favorite,0)) AS is_favorite,
		       MAX(CASE WHEN rn=1 THEN user_rating END) AS user_rating,
		       MAX(CASE WHEN rn=1 THEN reading_progress END) AS reading_progress,
		       MAX(CASE WHEN rn=1 THEN review END) AS review,
		       MAX(CASE WHEN rn=1 THEN custom_tags END) AS custom_tags
		FROM (
			SELECT w.new_hash AS new_hash,
			       m.is_favorite, m.user_rating, m.reading_progress, m.review,
			       COALESCE(NULLIF(m.custom_tags,''),'') AS custom_tags,
			       ROW_NUMBER() OVER (PARTITION BY w.new_hash ORDER BY m.updated_at DESC, m.rowid DESC) AS rn
			FROM booktorr_dedup_work w
			JOIN user_book_meta m ON m.dedup_hash=w.old_hash)
		GROUP BY new_hash`,
		`DELETE FROM user_book_meta WHERE dedup_hash IN (SELECT old_hash FROM booktorr_dedup_work)`,
		`INSERT OR REPLACE INTO user_book_meta
			(dedup_hash,is_favorite,user_rating,reading_progress,review,custom_tags,updated_at)
		 SELECT new_hash,is_favorite,user_rating,reading_progress,review,custom_tags,CURRENT_TIMESTAMP
		 FROM booktorr_dedup_meta`,

		`DELETE FROM books WHERE id IN (
			SELECT w.book_id FROM booktorr_dedup_work w
			JOIN booktorr_dedup_keep k ON k.new_hash=w.new_hash
			WHERE w.book_id<>k.keep_id)`,

		// dedup_hash does not participate in the FTS content, so suppress the
		// update trigger for the bulk hash rewrite.
		`DROP TRIGGER IF EXISTS books_fts_update`,
		`UPDATE books SET dedup_hash=(
			SELECT w.new_hash FROM booktorr_dedup_work w WHERE w.book_id=books.id)
		 WHERE id IN (SELECT book_id FROM booktorr_dedup_work WHERE old_hash<>new_hash)`,
		`CREATE TRIGGER IF NOT EXISTS books_fts_update AFTER UPDATE ON books
		 BEGIN
		     DELETE FROM books_fts WHERE rowid = old.id;
		     INSERT INTO books_fts(rowid, title, authors, series)
		     VALUES (new.id, new.title, new.authors, COALESCE(new.series, ''));
		 END`,

		`UPDATE torrents SET book_count=(
			SELECT COUNT(DISTINCT book_id) FROM book_sources WHERE torrent_id=torrents.id)`,
		`DELETE FROM catalog_cache`,
		fmt.Sprintf(`INSERT INTO settings(key,value) VALUES ('%s','%s')
		 ON CONFLICT(key) DO UPDATE SET value='%s'`, dedupMergeVersionKey, markerValue, markerValue),
		`DROP TABLE IF EXISTS temp.booktorr_dedup_work`,
		`DROP TABLE IF EXISTS temp.booktorr_dedup_keep`,
		`DROP TABLE IF EXISTS temp.booktorr_dedup_meta`,
	}
	for i, stmt := range steps {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("dedup merge v%s migrate step %d [%s]: %w", markerValue, i, strings.TrimSpace(strings.SplitN(stmt, "\n", 2)[0]), err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if err := db.rebuildFTS(); err != nil {
		return fmt.Errorf("dedup merge v%s rebuild fts: %w", markerValue, err)
	}
	db.InvalidateCatalogCache()
	return nil
}

// rebuildFTS drops and recreates the books_fts index from the books table.
// It is a no-op when the FTS table is absent (builds without the fts5 tag).
func (db *DB) rebuildFTS() error {
	var sqlText string
	if err := db.QueryRow(`SELECT COALESCE(sql,'') FROM sqlite_master WHERE type='table' AND name='books_fts'`).Scan(&sqlText); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if sqlText == "" {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	for _, q := range []string{
		`DROP TRIGGER IF EXISTS books_fts_insert`,
		`DROP TRIGGER IF EXISTS books_fts_delete`,
		`DROP TRIGGER IF EXISTS books_fts_update`,
		`DROP TABLE IF EXISTS books_fts`,
		`CREATE VIRTUAL TABLE books_fts USING fts5(
			title, authors, series,
			tokenize='unicode61 remove_diacritics 2',
			content='', contentless_delete=1, detail=column)`,
		`INSERT INTO books_fts(rowid,title,authors,series)
			SELECT id,title,authors,COALESCE(series,'') FROM books`,
		`CREATE TRIGGER books_fts_insert AFTER INSERT ON books
		 BEGIN
		     INSERT INTO books_fts(rowid, title, authors, series)
		     VALUES (new.id, new.title, new.authors, COALESCE(new.series, ''));
		 END`,
		`CREATE TRIGGER books_fts_delete AFTER DELETE ON books BEGIN
			DELETE FROM books_fts WHERE rowid = old.id;
		END`,
		`CREATE TRIGGER books_fts_update AFTER UPDATE ON books BEGIN
			DELETE FROM books_fts WHERE rowid = old.id;
			INSERT INTO books_fts(rowid, title, authors, series)
			VALUES (new.id, new.title, new.authors, COALESCE(new.series, ''));
		END`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("rebuild fts: %w", err)
		}
	}
	return tx.Commit()
}

func (db *DB) loadDedupRows(query string) ([]dedupRow, error) {
	rows, err := db.queryRead(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []dedupRow
	for rows.Next() {
		var row dedupRow
		if err := rows.Scan(&row.id, &row.oldHash, &row.title, &row.authors,
			&row.series, &row.seriesNo, &row.lang, &row.ext); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

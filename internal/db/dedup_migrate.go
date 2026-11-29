package db

import "fmt"

// dedupVersionKey marks that books.dedup_hash already uses the sha1 formula.
const dedupVersionKey = "dedup_version"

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
		hash := DedupHash(row.title, row.authors, row.series, row.seriesNo, row.lang, row.ext)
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

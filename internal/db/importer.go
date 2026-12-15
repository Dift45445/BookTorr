package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	defaultBookImportBatchSize = 5000
)

// BookImporter streams an INPX catalog into TEMP tables, then merges the whole
// batch into the catalog in one transaction. Existing dedup hashes are loaded
// once, so no SELECT is issued per book.
type BookImporter struct {
	db        *DB
	torrentID int64
	batchSize int
	closed    bool
	stageTx   *sql.Tx

	bookIDs  map[string]int64
	newCount int64
	newBase  int64

	books      []pendingBook
	sources    []pendingSource
	bookSeries []pendingBookSeries
	bookGenres []pendingBookGenre
}

type pendingBook struct {
	key    int64
	hash   string
	insert BookInsert
}

type pendingSource struct {
	bookID      int64
	bookKey     int64
	bookHash    string
	title       string
	series      string
	seriesNo    int
	lang        string
	editionKey  string
	archiveName string
	fileName    string
	ext         string
	fileSize    int64
	libID       string
	libRate     int
	date        string
}

type pendingBookSeries struct {
	bookID   int64
	bookKey  int64
	series   string
	seriesNo int
}

type pendingBookGenre struct {
	bookID  int64
	bookKey int64
	code    string
}

type bookRow struct {
	Key     int64  `json:"k"`
	Hash    string `json:"h"`
	Title   string `json:"t"`
	Authors string `json:"a"`
	Series  any    `json:"s"`
	Lang    any    `json:"l"`
	Year    any    `json:"y"`
}

type sourceRow struct {
	BookID     int64  `json:"b"`
	BookKey    int64  `json:"k"`
	Archive    string `json:"a"`
	File       string `json:"f"`
	Ext        string `json:"e"`
	Size       int64  `json:"s"`
	LibID      string `json:"i"`
	LibRate    int    `json:"r"`
	Date       string `json:"d"`
	Title      string `json:"t"`
	Series     string `json:"se"`
	SerNo      int    `json:"n"`
	Lang       string `json:"l"`
	EditionKey string `json:"ek"`
}

type seriesRow struct {
	BookID  int64  `json:"b"`
	BookKey int64  `json:"k"`
	Series  string `json:"s"`
	SerNo   int    `json:"n"`
}

type genreRow struct {
	BookID  int64  `json:"b"`
	BookKey int64  `json:"k"`
	Code    string `json:"c"`
}

// NewBookImporter loads existing dedup hashes and prepares TEMP staging tables.
func (db *DB) NewBookImporter(torrentID int64) (*BookImporter, error) {
	for _, q := range []string{
		`PRAGMA cache_size=-131072`,
		`PRAGMA temp_store=MEMORY`,
	} {
		if _, err := db.Exec(q); err != nil {
			return nil, err
		}
	}
	imp := &BookImporter{
		db:        db,
		torrentID: torrentID,
		batchSize: defaultBookImportBatchSize,
		bookIDs:   make(map[string]int64),
	}
	if err := imp.load(); err != nil {
		return nil, err
	}
	if err := imp.prepareTempTables(); err != nil {
		return nil, err
	}
	return imp, nil
}

func (imp *BookImporter) load() error {
	var err error
	imp.bookIDs, err = loadInt64Map(imp.db, `SELECT dedup_hash,id FROM books`)
	if err != nil {
		return fmt.Errorf("load dedup hashes: %w", err)
	}
	return nil
}

func loadInt64Map(db *DB, query string, args ...any) (map[string]int64, error) {
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]int64)
	for rows.Next() {
		var key string
		var id int64
		if err := rows.Scan(&key, &id); err != nil {
			return nil, err
		}
		out[key] = id
	}
	return out, rows.Err()
}

func (imp *BookImporter) prepareTempTables() error {
	statements := []string{
		`DROP TABLE IF EXISTS temp.booktorr_imp_books`,
		`DROP TABLE IF EXISTS temp.booktorr_imp_sources`,
		`DROP TABLE IF EXISTS temp.booktorr_imp_series`,
		`DROP TABLE IF EXISTS temp.booktorr_imp_genres`,
		`CREATE TEMP TABLE booktorr_imp_books(
			book_key INTEGER NOT NULL, hash TEXT NOT NULL, title TEXT NOT NULL,
			authors TEXT NOT NULL, series TEXT, lang TEXT, year INTEGER)`,
		`CREATE TEMP TABLE booktorr_imp_sources(
			book_id INTEGER NOT NULL, book_key INTEGER NOT NULL,
			archive_name TEXT NOT NULL, file_name TEXT NOT NULL,
			ext TEXT NOT NULL, file_size INTEGER NOT NULL, lib_id TEXT NOT NULL,
			lib_rate INTEGER NOT NULL, date_added TEXT NOT NULL,
			title TEXT NOT NULL DEFAULT '', series TEXT NOT NULL DEFAULT '',
			ser_no INTEGER NOT NULL DEFAULT 0, lang TEXT NOT NULL DEFAULT '',
			edition_key TEXT NOT NULL DEFAULT '')`,
		`CREATE TEMP TABLE booktorr_imp_series(
			book_id INTEGER NOT NULL, book_key INTEGER NOT NULL,
			series TEXT NOT NULL, ser_no INTEGER NOT NULL)`,
		`CREATE TEMP TABLE booktorr_imp_genres(
			book_id INTEGER NOT NULL, book_key INTEGER NOT NULL, code TEXT NOT NULL)`,
	}
	for _, q := range statements {
		if _, err := imp.db.Exec(q); err != nil {
			return fmt.Errorf("prepare import temp table: %w", err)
		}
	}
	return nil
}

func (imp *BookImporter) dropTempTables() {
	for _, q := range []string{
		`DROP TABLE IF EXISTS temp.booktorr_imp_books`,
		`DROP TABLE IF EXISTS temp.booktorr_imp_sources`,
		`DROP TABLE IF EXISTS temp.booktorr_imp_series`,
		`DROP TABLE IF EXISTS temp.booktorr_imp_genres`,
	} {
		_, _ = imp.db.Exec(q)
	}
}

// Add queues parsed books and flushes staging when the batch is full.
func (imp *BookImporter) Add(books []BookInsert) error {
	if imp.closed {
		return fmt.Errorf("db: importer is closed")
	}
	for _, b := range books {
		hash := b.DedupHash
		if hash == "" {
			hash = DedupHash(b.Title, b.Authors, b.Series, b.SeriesNo, b.Lang)
		}

		id, ok := imp.bookIDs[hash]
		if !ok {
			key := imp.newCount
			imp.newCount++
			id = -(key + 1)
			imp.bookIDs[hash] = id
			imp.books = append(imp.books, pendingBook{key: key, hash: hash, insert: b})
		}

		bookID := id
		bookKey := int64(-1)
		if id < 0 {
			bookID = 0
			bookKey = -id - 1
		}

		series := strings.TrimSpace(b.Series)
		lang := strings.ToLower(strings.TrimSpace(b.Lang))
		imp.sources = append(imp.sources, pendingSource{
			bookID:      bookID,
			bookKey:     bookKey,
			bookHash:    hash,
			title:       b.Title,
			series:      series,
			seriesNo:    b.SeriesNo,
			lang:        lang,
			editionKey:  EditionKey(hash, lang, series),
			archiveName: b.ArchiveName,
			fileName:    b.FileName,
			ext:         normalizeExt(b.Ext),
			fileSize:    b.FileSize,
			libID:       b.LibID,
			libRate:     b.LibRate,
			date:        b.Date,
		})
		if b.Series != "" {
			imp.bookSeries = append(imp.bookSeries, pendingBookSeries{
				bookID:   bookID,
				bookKey:  bookKey,
				series:   b.Series,
				seriesNo: b.SeriesNo,
			})
		}
		for _, code := range SplitGenres(b.Genre) {
			imp.bookGenres = append(imp.bookGenres, pendingBookGenre{
				bookID: bookID, bookKey: bookKey, code: code,
			})
		}

		if len(imp.sources) >= imp.batchSize {
			if err := imp.Flush(); err != nil {
				return err
			}
		}
	}
	return nil
}

// Flush stages pending rows. All batches share one staging transaction, which
// Finalize commits together with the catalog merge.
func (imp *BookImporter) Flush() error {
	if len(imp.books) == 0 && len(imp.sources) == 0 {
		return nil
	}
	if imp.closed {
		return fmt.Errorf("db: importer is closed")
	}

	if imp.stageTx == nil {
		tx, err := imp.db.Begin()
		if err != nil {
			return err
		}
		imp.stageTx = tx
	}
	if err := imp.stage(imp.stageTx); err != nil {
		imp.rollback()
		return err
	}

	imp.books = imp.books[:0]
	imp.sources = imp.sources[:0]
	imp.bookSeries = imp.bookSeries[:0]
	imp.bookGenres = imp.bookGenres[:0]
	return nil
}

// Finalize stages the last batch, merges all TEMP rows and commits.
func (imp *BookImporter) Finalize() error {
	if imp.closed {
		return nil
	}
	if err := imp.Flush(); err != nil {
		return err
	}
	if imp.stageTx != nil {
		imp.bookIDs = nil
		tx := imp.stageTx
		if err := imp.dropBulkIndexes(tx); err != nil {
			imp.rollback()
			return err
		}
		if err := imp.mergeBooks(tx); err != nil {
			imp.rollback()
			return err
		}
		if err := imp.mergeArchives(tx); err != nil {
			imp.rollback()
			return err
		}
		if err := imp.mergeSeries(tx); err != nil {
			imp.rollback()
			return err
		}
		if err := imp.mergeGenres(tx); err != nil {
			imp.rollback()
			return err
		}
		if err := imp.assignNewBookIDs(tx); err != nil {
			imp.rollback()
			return err
		}
		if err := imp.mergeEditions(tx); err != nil {
			imp.rollback()
			return err
		}
		if err := imp.mergeSources(tx); err != nil {
			imp.rollback()
			return err
		}
		if err := imp.mergeBookSeries(tx); err != nil {
			imp.rollback()
			return err
		}
		if err := imp.mergeBookGenres(tx); err != nil {
			imp.rollback()
			return err
		}
		if err := imp.createBulkIndexes(tx); err != nil {
			imp.rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			imp.rollback()
			return err
		}
		imp.stageTx = nil
	}
	imp.closed = true
	imp.dropTempTables()
	imp.db.InvalidateCatalogCache()
	return nil
}

func (imp *BookImporter) rollback() {
	if imp.stageTx != nil {
		_ = imp.stageTx.Rollback()
		imp.stageTx = nil
	}
}

func (imp *BookImporter) stage(tx *sql.Tx) error {
	if err := imp.stageBooks(tx); err != nil {
		return err
	}
	if err := imp.stageSources(tx); err != nil {
		return err
	}
	if err := imp.stageBookSeries(tx); err != nil {
		return err
	}
	return imp.stageBookGenres(tx)
}

func (imp *BookImporter) stageBooks(tx *sql.Tx) error {
	if len(imp.books) == 0 {
		return nil
	}
	rows := make([]bookRow, len(imp.books))
	for i, b := range imp.books {
		year := b.insert.Year
		if year == 0 {
			year = YearFromDate(b.insert.Date)
		}
		rows[i] = bookRow{
			Key:     b.key,
			Hash:    b.hash,
			Title:   b.insert.Title,
			Authors: b.insert.Authors,
			Series:  nullableString(b.insert.Series),
			Lang:    nullableString(strings.ToLower(strings.TrimSpace(b.insert.Lang))),
			Year:    nullableInt(year),
		}
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO temp.booktorr_imp_books(book_key,hash,title,authors,series,lang,year)
		SELECT json_extract(value,'$.k'),json_extract(value,'$.h'),
			json_extract(value,'$.t'),json_extract(value,'$.a'),
			json_extract(value,'$.s'),json_extract(value,'$.l'),
			json_extract(value,'$.y')
		FROM json_each(?)`, string(data))
	return err
}

func (imp *BookImporter) stageSources(tx *sql.Tx) error {
	if len(imp.sources) == 0 {
		return nil
	}
	rows := make([]sourceRow, len(imp.sources))
	for i, s := range imp.sources {
		rows[i] = sourceRow{
			BookID: s.bookID, BookKey: s.bookKey, Archive: s.archiveName,
			File: s.fileName, Ext: s.ext, Size: s.fileSize,
			LibID: s.libID, LibRate: s.libRate, Date: s.date,
			Title: s.title, Series: s.series, SerNo: s.seriesNo,
			Lang: s.lang, EditionKey: s.editionKey,
		}
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO temp.booktorr_imp_sources(
			book_id,book_key,archive_name,file_name,ext,file_size,lib_id,lib_rate,date_added,
			title,series,ser_no,lang,edition_key)
		SELECT json_extract(value,'$.b'),json_extract(value,'$.k'),
			json_extract(value,'$.a'),json_extract(value,'$.f'),
			json_extract(value,'$.e'),json_extract(value,'$.s'),
			json_extract(value,'$.i'),json_extract(value,'$.r'),
			json_extract(value,'$.d'),json_extract(value,'$.t'),
			json_extract(value,'$.se'),json_extract(value,'$.n'),
			json_extract(value,'$.l'),json_extract(value,'$.ek')
		FROM json_each(?)`, string(data))
	return err
}

func (imp *BookImporter) stageBookSeries(tx *sql.Tx) error {
	if len(imp.bookSeries) == 0 {
		return nil
	}
	rows := make([]seriesRow, len(imp.bookSeries))
	for i, s := range imp.bookSeries {
		rows[i] = seriesRow{BookID: s.bookID, BookKey: s.bookKey, Series: s.series, SerNo: s.seriesNo}
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO temp.booktorr_imp_series(book_id,book_key,series,ser_no)
		SELECT json_extract(value,'$.b'),json_extract(value,'$.k'),
			json_extract(value,'$.s'),json_extract(value,'$.n')
		FROM json_each(?)`, string(data))
	return err
}

func (imp *BookImporter) stageBookGenres(tx *sql.Tx) error {
	if len(imp.bookGenres) == 0 {
		return nil
	}
	rows := make([]genreRow, len(imp.bookGenres))
	for i, g := range imp.bookGenres {
		rows[i] = genreRow{BookID: g.bookID, BookKey: g.bookKey, Code: g.code}
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO temp.booktorr_imp_genres(book_id,book_key,code)
		SELECT json_extract(value,'$.b'),json_extract(value,'$.k'),json_extract(value,'$.c')
		FROM json_each(?)`, string(data))
	return err
}

func (imp *BookImporter) dropBulkIndexes(tx *sql.Tx) error {
	for _, q := range []string{
		`DROP INDEX IF EXISTS idx_books_title_nocase`,
		`DROP INDEX IF EXISTS idx_books_lang`,
		`DROP INDEX IF EXISTS idx_sources_book`,
		`DROP INDEX IF EXISTS idx_sources_torrent`,
		`DROP INDEX IF EXISTS idx_sources_archive`,
		`DROP INDEX IF EXISTS idx_book_sources_torrent_book`,
		`DROP INDEX IF EXISTS idx_sources_edition`,
		`DROP INDEX IF EXISTS idx_book_series_series`,
		`DROP INDEX IF EXISTS idx_book_genres_genre`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

func (imp *BookImporter) createBulkIndexes(tx *sql.Tx) error {
	for _, q := range []string{
		`CREATE INDEX IF NOT EXISTS idx_books_title_nocase ON books(title COLLATE NOCASE)`,
		`CREATE INDEX IF NOT EXISTS idx_books_lang ON books(lang)`,
		`CREATE INDEX IF NOT EXISTS idx_sources_book ON book_sources(book_id)`,
		`CREATE INDEX IF NOT EXISTS idx_sources_torrent ON book_sources(torrent_id)`,
		`CREATE INDEX IF NOT EXISTS idx_sources_archive ON book_sources(archive_id)`,
		`CREATE INDEX IF NOT EXISTS idx_book_sources_torrent_book ON book_sources(torrent_id, book_id)`,
		`CREATE INDEX IF NOT EXISTS idx_sources_edition ON book_sources(edition_id)`,
		`CREATE INDEX IF NOT EXISTS idx_book_series_series ON book_series(series_id)`,
		`CREATE INDEX IF NOT EXISTS idx_book_genres_genre ON book_genres(genre_id)`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	return nil
}
func (imp *BookImporter) mergeBooks(tx *sql.Tx) error {
	if imp.newCount == 0 {
		return nil
	}
	var seq, maxID int64
	if err := tx.QueryRow(`SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name='books'),0),
		COALESCE(MAX(id),0) FROM books`).Scan(&seq, &maxID); err != nil {
		return err
	}
	if seq < maxID {
		seq = maxID
	}
	imp.newBase = seq + 1
	if _, err := tx.Exec(`DROP TRIGGER IF EXISTS books_fts_insert`); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO books(dedup_hash,title,authors,series,lang,year)
		SELECT hash,title,authors,series,lang,year
		FROM temp.booktorr_imp_books ORDER BY rowid`); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO books_fts(rowid,title,authors,series)
		SELECT id,title,authors,COALESCE(series,'') FROM books WHERE id >= ?`, imp.newBase); err != nil {
		return err
	}
	_, err := tx.Exec(`CREATE TRIGGER books_fts_insert AFTER INSERT ON books
		BEGIN
			INSERT INTO books_fts(rowid, title, authors, series)
			VALUES (new.id, new.title, new.authors, COALESCE(new.series, ''));
		END`)
	return err
}

func (imp *BookImporter) assignNewBookIDs(tx *sql.Tx) error {
	if imp.newCount == 0 {
		return nil
	}
	for _, table := range []string{
		"booktorr_imp_sources",
		"booktorr_imp_series",
		"booktorr_imp_genres",
	} {
		if _, err := tx.Exec(`UPDATE temp.`+table+`
			SET book_id=? + book_key WHERE book_id=0`, imp.newBase); err != nil {
			return err
		}
	}
	return nil
}

func (imp *BookImporter) mergeArchives(tx *sql.Tx) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO archives(torrent_id,name)
		SELECT DISTINCT ?,archive_name FROM temp.booktorr_imp_sources WHERE archive_name<>''`, imp.torrentID)
	return err
}

func (imp *BookImporter) mergeSeries(tx *sql.Tx) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO series_dict(name)
		SELECT DISTINCT series FROM temp.booktorr_imp_series`)
	return err
}

func (imp *BookImporter) mergeGenres(tx *sql.Tx) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO genres_dict(code)
		SELECT DISTINCT code FROM temp.booktorr_imp_genres`)
	return err
}

func (imp *BookImporter) mergeEditions(tx *sql.Tx) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO editions(
			book_id,series_id,ser_no,lang,title,edition_key)
		SELECT s.book_id, sd.id, MAX(s.ser_no), MAX(s.lang), MAX(s.title), s.edition_key
		FROM temp.booktorr_imp_sources s
		LEFT JOIN series_dict sd ON s.series<>'' AND sd.name=s.series
		WHERE s.book_id>0 AND s.edition_key<>''
		GROUP BY s.edition_key`)
	return err
}

func (imp *BookImporter) mergeSources(tx *sql.Tx) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO book_sources(
			book_id,torrent_id,archive_id,file_name,ext,file_size,lib_id,lib_rate,date_added,edition_id)
		SELECT s.book_id,?,a.id,s.file_name,s.ext,s.file_size,s.lib_id,s.lib_rate,s.date_added,e.id
		FROM temp.booktorr_imp_sources s
		LEFT JOIN archives a ON a.torrent_id=? AND a.name=s.archive_name
		LEFT JOIN editions e ON e.edition_key=s.edition_key`,
		imp.torrentID, imp.torrentID)
	if err != nil {
		return err
	}
	// A source may already exist from an earlier import. Fill its edition link
	// now that the edition rows are known. lib_id is scoped by torrent, so use
	// the torrent id in both the source temp join and the target filter.
	_, err = tx.Exec(`UPDATE book_sources SET edition_id=(
			SELECT e.id FROM temp.booktorr_imp_sources s
			JOIN editions e ON e.edition_key=s.edition_key
			WHERE s.book_id=book_sources.book_id
			  AND s.lib_id<>'' AND s.lib_id=book_sources.lib_id
			LIMIT 1)
		WHERE torrent_id=? AND edition_id IS NULL`, imp.torrentID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE book_sources SET edition_id=(
			SELECT e.id FROM temp.booktorr_imp_sources s
			JOIN editions e ON e.edition_key=s.edition_key
			WHERE s.book_id=book_sources.book_id
			  AND s.file_name=book_sources.file_name
			  AND s.ext=book_sources.ext
			LIMIT 1)
		WHERE torrent_id=? AND edition_id IS NULL`, imp.torrentID)
	return err
}

func (imp *BookImporter) mergeBookSeries(tx *sql.Tx) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO book_series(book_id,series_id,ser_no)
		SELECT s.book_id,sd.id,s.ser_no
		FROM temp.booktorr_imp_series s
		JOIN series_dict sd ON sd.name=s.series`)
	return err
}

func (imp *BookImporter) mergeBookGenres(tx *sql.Tx) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO book_genres(book_id,genre_id)
		SELECT g.book_id,gd.id
		FROM temp.booktorr_imp_genres g
		JOIN genres_dict gd ON gd.code=g.code`)
	return err
}

func normalizeExt(ext string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
}

// EditionKey is the cross-torrent identity of one edition. The work hash is
// stable across imports; language and series distinguish translations and
// publisher variants without involving a database id or a torrent id.
func EditionKey(workHash, lang, series string) string {
	return workHash + "|" + NormalizeText(lang) + "|" + NormalizeText(series)
}

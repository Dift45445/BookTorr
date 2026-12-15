package db

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// Collection is a user-facing series card. It is built from the catalog's
// book_series links and intentionally does not require the full editions
// migration yet: it gives the UI a reliable "these books belong together"
// object while physical source selection can be tightened later.
type Collection struct {
	ID             int64   `json:"id"`
	Kind           string  `json:"kind"`
	Name           string  `json:"name"`
	Author         string  `json:"author"`
	Count          int     `json:"count"`
	Matched        int     `json:"matched"`
	Lang           string  `json:"lang"`
	YearMin        int     `json:"year_min"`
	YearMax        int     `json:"year_max"`
	DistinctAuthors int    `json:"distinct_authors,omitempty"`
	CoverBookIDs   []int64 `json:"cover_book_ids"`
}

// SearchCollections returns the most relevant series for the current catalog
// query. total is the number of books matched by the same filters; it lets the
// caller skip collection discovery for very broad result sets.
func (db *DB) SearchCollections(p SearchParams, total, limit int) ([]Collection, error) {
	if limit < 1 {
		limit = 6
	}
	if limit > 12 {
		limit = 12
	}
	// Collections are a search aid, not a replacement for browsing the whole
	// catalog by genre. Require a query or an explicit author/series/title.
	if strings.TrimSpace(p.Query) == "" &&
		strings.TrimSpace(p.Author) == "" &&
		strings.TrimSpace(p.Series) == "" &&
		strings.TrimSpace(p.Title) == "" {
		return nil, nil
	}

	// An exact series tag is a direct request for one collection. Do not let
	// other translations of the same merged works leak into the shelf.
	forcedSeriesID := p.SeriesID
	if forcedSeriesID == 0 && strings.TrimSpace(p.Series) != "" {
		if id, err := db.exactSeriesID(p.Series); err == nil {
			forcedSeriesID = id
		}
	}
	if forcedSeriesID > 0 {
		p.SeriesID = forcedSeriesID
		p.Series = ""
	}

	filter := db.buildSearchFilter(p, false)
	if total <= 0 {
		if err := db.queryRowRead(`SELECT COUNT(*) FROM books b`+filter.where, filter.args...).Scan(&total); err != nil {
			return nil, fmt.Errorf("collections count: %w", err)
		}
	}
	if total <= 0 || total > 2500 {
		return nil, nil
	}

	candidates, err := db.collectionCandidates(filter)
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 && strings.TrimSpace(p.Query) != "" {
		// Mirror SearchBooksAdvanced: FTS can miss inflected forms, so retry
		// once with the substring filter before deciding there are no series.
		candidates, err = db.collectionCandidates(db.buildSearchFilter(p, true))
		if err != nil {
			return nil, err
		}
	}
	if forcedSeriesID > 0 {
		filtered := candidates[:0]
		for _, candidate := range candidates {
			if candidate.id == forcedSeriesID {
				filtered = append(filtered, candidate)
			}
		}
		candidates = filtered
	}

	dominantAuthor := ""
	if strings.TrimSpace(p.Query) != "" {
		dominantAuthor = db.dominantAuthor(filter)
	}

	out := make([]Collection, 0, len(candidates))
	for _, candidate := range candidates {
		collection, err := db.collectionStats(candidate.id, candidate.name)
		if err != nil {
			if err == sql.ErrNoRows {
				continue
			}
			return nil, err
		}
		collection.Matched = candidate.matched
		collection.Kind = "series"
		if collection.Count < 2 {
			continue
		}
		if collectionLooksJunk(collection.Name, collection.Count, collection.Matched, collection.DistinctAuthors) {
			continue
		}
		// When the query has a clear representative author, keep other authors
		// out of the collection shelf unless the collection explicitly names a
		// translation/original. This is the generic "don't lead with fan
		// fiction by Vasya Pupkin" rule; such books still appear in the normal
		// catalog below.
		if dominantAuthor != "" && !containsAllTokens(collection.Author, dominantAuthor) {
			lowerName := strings.ToLower(collection.Name)
			if forcedSeriesID == 0 &&
				!strings.Contains(lowerName, "перевод") &&
				!strings.Contains(lowerName, "оригинал") &&
				!strings.Contains(lowerName, "язык") {
				continue
			}
		}
		out = append(out, collection)
	}

	sort.SliceStable(out, func(i, j int) bool {
		si := collectionScore(out[i], p, dominantAuthor)
		sj := collectionScore(out[j], p, dominantAuthor)
		if si != sj {
			return si > sj
		}
		if out[i].Matched != out[j].Matched {
			return out[i].Matched > out[j].Matched
		}
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

type collectionCandidate struct {
	id      int64
	name    string
	matched int
}

func (db *DB) collectionCandidates(filter searchFilter) ([]collectionCandidate, error) {
	rows, err := db.queryRead(`
		SELECT sd.id, sd.name, COUNT(DISTINCT bs.book_id) AS matched
		FROM book_series bs
		JOIN series_dict sd ON sd.id=bs.series_id
		WHERE bs.book_id IN (SELECT b.id FROM books b`+filter.where+`)
		GROUP BY sd.id, sd.name
		ORDER BY matched DESC, sd.name
		LIMIT 80`, filter.args...)
	if err != nil {
		return nil, fmt.Errorf("collection candidates: %w", err)
	}
	defer rows.Close()
	var out []collectionCandidate
	for rows.Next() {
		var c collectionCandidate
		if err := rows.Scan(&c.id, &c.name, &c.matched); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetCollection returns one series card. Matched equals Count because there is
// no search context for a direct lookup.
func (db *DB) GetCollection(id int64) (*Collection, error) {
	var name string
	if err := db.queryRowRead(`SELECT name FROM series_dict WHERE id=?`, id).Scan(&name); err != nil {
		return nil, err
	}
	c, err := db.collectionStats(id, name)
	if err != nil {
		return nil, err
	}
	c.Matched = c.Count
	c.Kind = "series"
	return &c, nil
}

// FindSeriesCollectionByName resolves an exact series name (for example from a
// book's series tag) to a series collection usable with the collection
// endpoints. It returns sql.ErrNoRows when the series does not exist.
func (db *DB) FindSeriesCollectionByName(name string) (*Collection, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, sql.ErrNoRows
	}
	var id int64
	if err := db.queryRowRead(`SELECT id FROM series_dict WHERE name = ? LIMIT 1`, name).Scan(&id); err != nil {
		return nil, err
	}
	return db.GetCollection(id)
}

// Edition is one language/translator/publisher variant of a work. Sources
// belong to an edition; a work can have several editions.
type Edition struct {
	ID                int64
	BookID            int64
	SeriesID          int64
	Series            string
	SeriesNo          int
	Lang              string
	Title             string
	Legacy            bool
	SourceCount       int
	PreferredSourceID int64
}

const editionSourceOrder = `(lower(s.ext) IN ` + audioExtSQL + `),
	CASE lower(s.ext)
		WHEN 'fb2' THEN 0 WHEN 'epub' THEN 1 WHEN 'azw3' THEN 2
		WHEN 'mobi' THEN 3 WHEN 'pdf' THEN 4 WHEN 'djvu' THEN 5
		WHEN 'txt' THEN 6 ELSE 7 END,
	(s.archive_id IS NULL), s.id`

// ListBookEditionsBatch returns editions for the supplied works, grouped by
// book. It is used by the collection dialog to render an edition selector.
func (db *DB) ListBookEditionsBatch(bookIDs []int64) (map[int64][]Edition, error) {
	out := make(map[int64][]Edition, len(bookIDs))
	if len(bookIDs) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(bookIDs))
	args := make([]any, len(bookIDs))
	for i, id := range bookIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := db.queryRead(`
		SELECT e.id,e.book_id,COALESCE(e.series_id,0),COALESCE(sd.name,''),
		       e.ser_no,e.lang,e.title,e.legacy,
		       (SELECT COUNT(*) FROM book_sources s WHERE s.edition_id=e.id),
		       COALESCE((SELECT s.id FROM book_sources s WHERE s.edition_id=e.id
		                 ORDER BY `+editionSourceOrder+` LIMIT 1),0)
		FROM editions e
		LEFT JOIN series_dict sd ON sd.id=e.series_id
		WHERE e.book_id IN (`+strings.Join(placeholders, ",")+`)
		ORDER BY e.book_id, COALESCE(sd.name,''), e.lang, e.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ed Edition
		var legacy int
		if err := rows.Scan(
			&ed.ID, &ed.BookID, &ed.SeriesID, &ed.Series, &ed.SeriesNo,
			&ed.Lang, &ed.Title, &legacy, &ed.SourceCount, &ed.PreferredSourceID,
		); err != nil {
			return nil, err
		}
		ed.Legacy = legacy != 0
		out[ed.BookID] = append(out[ed.BookID], ed)
	}
	return out, rows.Err()
}

// EditionSource returns the preferred physical source of an edition.
func (db *DB) EditionSource(editionID int64) (*BookSource, error) {
	row := db.queryRowRead(`
		SELECT s.id,s.book_id,s.torrent_id,COALESCE(s.archive_id,0),COALESCE(a.name,''),
		       s.file_name,s.ext,s.file_size,s.lib_id,s.lib_rate,s.date_added,
		       t.info_hash,t.priority,COALESCE(s.edition_id,0)
		FROM book_sources s
		JOIN torrents t ON t.id=s.torrent_id
		LEFT JOIN archives a ON a.id=s.archive_id
		WHERE s.edition_id=?
		ORDER BY `+editionSourceOrder+` LIMIT 1`, editionID)
	var src BookSource
	var editionIDValue int64
	if err := row.Scan(
		&src.ID, &src.BookID, &src.TorrentID, &src.ArchiveID, &src.ArchiveName,
		&src.FileName, &src.Ext, &src.FileSize, &src.LibID, &src.LibRate,
		&src.DateAdded, &src.TorrentHash, &src.Priority, &editionIDValue,
	); err != nil {
		return nil, err
	}
	src.EditionID = editionIDValue
	src.TorrentName = src.TorrentHash
	return &src, nil
}

// BookEditionCount reports whether a work has any mapped editions. It lets
// callers distinguish "no editions at all" (legacy catalog) from "editions
// exist, but none belongs to this collection".
func (db *DB) BookEditionCount(bookID int64) (int, error) {
	var count int
	err := db.queryRowRead(`SELECT COUNT(*) FROM editions WHERE book_id=?`, bookID).Scan(&count)
	return count, err
}

// EditionBookID returns the work id an edition belongs to.
func (db *DB) EditionBookID(editionID int64) (int64, error) {
	var bookID int64
	err := db.queryRowRead(`SELECT book_id FROM editions WHERE id=?`, editionID).Scan(&bookID)
	return bookID, err
}

// EditionIDForSeries finds the edition of a work that belongs to the series
// the user opened. It returns 0 when the edition is not mapped yet.
func (db *DB) EditionIDForSeries(bookID, seriesID int64) (int64, error) {
	var id int64
	err := db.queryRowRead(`
		SELECT e.id FROM editions e
		WHERE e.book_id=? AND e.series_id=?
		  AND EXISTS (SELECT 1 FROM book_sources s WHERE s.edition_id=e.id)
		ORDER BY e.id LIMIT 1`, bookID, seriesID).Scan(&id)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, nil
		}
		return 0, err
	}
	return id, nil
}

// BookSeriesCount reports how many series links a work has. A count above
// one means the work was merged across translations/publisher series and the
// physical source cannot be attributed safely without the editions layer.
func (db *DB) BookSeriesCount(bookID int64) (int, error) {
	var count int
	err := db.queryRowRead(`SELECT COUNT(*) FROM book_series WHERE book_id=?`, bookID).Scan(&count)
	return count, err
}

// BookSeriesCounts is the batch form of BookSeriesCount.
func (db *DB) BookSeriesCounts(bookIDs []int64) (map[int64]int, error) {
	out := make(map[int64]int, len(bookIDs))
	if len(bookIDs) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(bookIDs))
	args := make([]any, len(bookIDs))
	for i, id := range bookIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := db.queryRead(`SELECT book_id, COUNT(*) FROM book_series
		WHERE book_id IN (`+strings.Join(placeholders, ",")+`) GROUP BY book_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var count int
		if err := rows.Scan(&id, &count); err != nil {
			return nil, err
		}
		out[id] = count
	}
	return out, rows.Err()
}

// Translation statuses for legacy catalogs. The editions layer is the exact
// answer; without it, the only attribution stored on a merged work is its
// primary series (the record that created the work) and its series links.
const (
	// TranslationExact: the collection has an edition of the work with an
	// available physical source.
	TranslationExact = "exact"
	// TranslationPrimary: no editions exist, but the work's primary record or
	// its only series link points at this collection.
	TranslationPrimary = "primary"
	// TranslationUnverified: no editions exist and the work is merged across
	// several translations; the preferred source may belong to another one.
	TranslationUnverified = "unverified"
	// TranslationMissing: editions exist, but none belongs to this collection.
	TranslationMissing = "missing"
)

// CollectionBookTranslations classifies how safely each book can be fetched
// from a collection. It lets the UI and the bulk job distinguish a legacy
// catalog without INPX (primary/unverified) from a migrated catalog where an
// edition is genuinely missing.
func (db *DB) CollectionBookTranslations(collectionID int64, bookIDs []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(bookIDs))
	if len(bookIDs) == 0 {
		return out, nil
	}
	var collectionName string
	if err := db.queryRowRead(`SELECT name FROM series_dict WHERE id=?`, collectionID).Scan(&collectionName); err != nil {
		return nil, err
	}
	placeholders := make([]string, len(bookIDs))
	args := make([]any, 0, len(bookIDs)+1)
	args = append(args, collectionID)
	for i, id := range bookIDs {
		placeholders[i] = "?"
		args = append(args, id)
	}
	rows, err := db.queryRead(`
		SELECT b.id, COALESCE(b.series,''),
		       (SELECT COUNT(*) FROM editions e WHERE e.book_id=b.id),
		       (SELECT COUNT(*) FROM book_series x WHERE x.book_id=b.id),
		       EXISTS(SELECT 1 FROM editions e
		              JOIN book_sources s ON s.edition_id=e.id
		              WHERE e.book_id=b.id AND e.series_id=?)
		FROM books b
		WHERE b.id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	normalizedName := NormalizeText(collectionName)
	for rows.Next() {
		var id int64
		var editionCount, seriesCount int
		var primary string
		var hasSource bool
		if err := rows.Scan(&id, &primary, &editionCount, &seriesCount, &hasSource); err != nil {
			return nil, err
		}
		switch {
		case hasSource:
			out[id] = TranslationExact
		case editionCount > 0:
			out[id] = TranslationMissing
		case seriesCount <= 1:
			out[id] = TranslationPrimary
		case primary != "" && NormalizeText(primary) == normalizedName:
			out[id] = TranslationPrimary
		default:
			out[id] = TranslationUnverified
		}
	}
	return out, rows.Err()
}


// CollectionBookIDs returns all books in a series in reading order. Zero
// series numbers are placed after known volumes.
func (db *DB) CollectionBookIDs(id int64) ([]int64, error) {
	rows, err := db.queryRead(`
		SELECT book_id FROM book_series
		WHERE series_id=?
		ORDER BY CASE WHEN ser_no>0 THEN 0 ELSE 1 END, ser_no, book_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var bookID int64
		if err := rows.Scan(&bookID); err != nil {
			return nil, err
		}
		out = append(out, bookID)
	}
	return out, rows.Err()
}

func (db *DB) collectionStats(id int64, name string) (Collection, error) {
	c := Collection{ID: id, Name: name, Kind: "series"}
	err := db.queryRowRead(`
		SELECT
			(SELECT COUNT(*) FROM book_series x WHERE x.series_id=?),
			(SELECT COALESCE(MIN(b.year),0) FROM book_series x JOIN books b ON b.id=x.book_id
			 WHERE x.series_id=? AND b.year>0),
			(SELECT COALESCE(MAX(b.year),0) FROM book_series x JOIN books b ON b.id=x.book_id
			 WHERE x.series_id=? AND b.year>0),
			COALESCE((
				SELECT b.authors FROM book_series x JOIN books b ON b.id=x.book_id
				WHERE x.series_id=? AND b.authors<>''
				GROUP BY b.authors ORDER BY COUNT(*) DESC, b.authors LIMIT 1
			),''),
			COALESCE((
				SELECT b.lang FROM book_series x JOIN books b ON b.id=x.book_id
				WHERE x.series_id=? AND COALESCE(b.lang,'')<>''
				GROUP BY b.lang ORDER BY COUNT(*) DESC, b.lang LIMIT 1
			),''),
			(SELECT COUNT(DISTINCT b.authors) FROM book_series x JOIN books b ON b.id=x.book_id
			 WHERE x.series_id=? AND b.authors<>'')
		FROM series_dict sd WHERE sd.id=?`,
		id, id, id, id, id, id, id,
	).Scan(&c.Count, &c.YearMin, &c.YearMax, &c.Author, &c.Lang, &c.DistinctAuthors)
	if err != nil {
		return c, err
	}
	rows, err := db.queryRead(`
		SELECT book_id FROM book_series
		WHERE series_id=?
		ORDER BY CASE WHEN ser_no>0 THEN 0 ELSE 1 END, ser_no, book_id
		LIMIT 4`, id)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var bookID int64
		if err := rows.Scan(&bookID); err != nil {
			return c, err
		}
		c.CoverBookIDs = append(c.CoverBookIDs, bookID)
	}
	return c, rows.Err()
}

func collectionLooksJunk(name string, total, matched, distinctAuthors int) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, marker := range []string{
		"компиляция", "антология", "подборка", "сборник", "рассказы",
		"журнал", "газета", "полное собрание", "собрание сочинений",
		"все книги", "межавторск", "фанфик", "альтернатив",
		"попаданц", "кроссовер", "женская версия",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	if total > 500 && matched < 10 {
		return true
	}
	if distinctAuthors > 20 {
		return true
	}
	return false
}

func collectionScore(c Collection, p SearchParams, dominantAuthor string) float64 {
	score := float64(c.Matched*10) + float64(min(c.Count, 50))
	if containsAllTokens(c.Name, p.Query) || containsAllTokens(c.Name, p.Series) {
		score += 120
	}
	if containsAllTokens(c.Author, p.Author) {
		score += 70
	}
	if p.Query != "" && containsAllTokens(c.Author, p.Query) {
		score += 50
	}
	if dominantAuthor != "" {
		if containsAllTokens(c.Author, dominantAuthor) {
			score += 20
		} else {
			// The query's representative author is usually the original one.
			// Other authors are still searchable below, but should not lead the
			// collection shelf (fan fiction, adaptations, shared universes).
			score -= 60
		}
	}
	lower := strings.ToLower(c.Name)
	// Quality signals, not a canon verdict: official/publisher translations
	// are more useful above amateur ones, and fan fiction is already filtered
	// out. Nothing here is shown as a badge to the user.
	if strings.Contains(lower, "росмэн") || strings.Contains(lower, "официальн") {
		score += 90
	}
	if strings.Contains(lower, "народн") {
		score -= 10
	}
	if c.Count > 300 {
		score -= 40
	}
	if c.DistinctAuthors > 10 {
		score -= 30
	}
	return score
}

func (db *DB) dominantAuthor(filter searchFilter) string {
	var author string
	err := db.queryRowRead(
		`SELECT b.authors FROM books b`+filter.where+` AND b.authors<>''
		 GROUP BY b.authors ORDER BY COUNT(*) DESC, b.authors LIMIT 1`,
		filter.args...,
	).Scan(&author)
	if err != nil {
		return ""
	}
	return author
}

func containsAllTokens(haystack, query string) bool {
	h := " " + NormalizeText(haystack) + " "
	tokens := strings.Fields(NormalizeText(query))
	if len(tokens) == 0 {
		return false
	}
	for _, token := range tokens {
		if !strings.Contains(h, " "+token+" ") {
			return false
		}
	}
	return true
}

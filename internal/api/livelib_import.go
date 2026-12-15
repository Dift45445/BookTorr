package api

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"booktorr/internal/db"
)

const (
	liveLibMaxUploadBytes = 10 << 20
	liveLibPreviewTTL     = time.Hour
	liveLibMaxPreviews    = 16
	liveLibUnmatchedLimit = 50
)

type liveLibRow struct {
	Index    int
	Title    string
	Author   string
	ISBN     string
	DateRead string
	Rating   string
}

type liveLibUnmatchedItem struct {
	Title  string `json:"title"`
	Author string `json:"author"`
}

type liveLibPreviewResponse struct {
	ImportID       string                 `json:"import_id"`
	FileName       string                 `json:"file_name"`
	TotalRows      int                    `json:"total_rows"`
	Unique         int                    `json:"unique"`
	Duplicates     int                    `json:"duplicates"`
	Matched        int                    `json:"matched"`
	Unmatched      int                    `json:"unmatched"`
	TotalBytes     int64                  `json:"total_bytes"`
	AvgBytes       int64                  `json:"avg_bytes"`
	Ambiguous      int                    `json:"ambiguous"`
	OnShelf        int                    `json:"on_shelf"`
	Downloadable   int                    `json:"downloadable"`
	UnmatchedItems []liveLibUnmatchedItem `json:"unmatched_items,omitempty"`
}

type liveLibPreview struct {
	response  liveLibPreviewResponse
	items     []collectionFetchItem
	createdAt time.Time
}

type liveLibPreviewStore struct {
	mu       sync.Mutex
	previews map[string]*liveLibPreview
}

func newLiveLibPreviewStore() *liveLibPreviewStore {
	return &liveLibPreviewStore{previews: make(map[string]*liveLibPreview)}
}

func (s *liveLibPreviewStore) cleanupLocked(now time.Time) {
	for id, p := range s.previews {
		if now.Sub(p.createdAt) > liveLibPreviewTTL {
			delete(s.previews, id)
		}
	}
}

func (s *liveLibPreviewStore) put(p *liveLibPreview) string {
	id := newCollectionFetchID()
	p.createdAt = time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked(p.createdAt)
	if len(s.previews) >= liveLibMaxPreviews {
		var oldestID string
		var oldest time.Time
		for candidateID, candidate := range s.previews {
			if oldestID == "" || candidate.createdAt.Before(oldest) {
				oldestID = candidateID
				oldest = candidate.createdAt
			}
		}
		if oldestID != "" {
			delete(s.previews, oldestID)
		}
	}
	s.previews[id] = p
	return id
}

func (s *liveLibPreviewStore) take(id string) *liveLibPreview {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.cleanupLocked(now)
	p := s.previews[id]
	if p != nil {
		delete(s.previews, id)
	}
	return p
}

func (s *Server) handleLiveLibPreview(w http.ResponseWriter, r *http.Request) {
	if s.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "database is not configured")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, liveLibMaxUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(liveLibMaxUploadBytes); err != nil {
		writeError(w, http.StatusBadRequest, "не удалось прочитать файл: "+err.Error())
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		file, header, err = r.FormFile("csv")
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "CSV-файл не передан в поле file")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, liveLibMaxUploadBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "не удалось прочитать CSV-файл")
		return
	}
	if len(data) > liveLibMaxUploadBytes {
		writeError(w, http.StatusBadRequest, "CSV-файл больше 10 МБ")
		return
	}
	rows, err := parseLiveLibCSV(data)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(rows) == 0 {
		writeError(w, http.StatusBadRequest, "в CSV-файле не найдено ни одной книги")
		return
	}
	fileName := "livelib.csv"
	if header != nil && strings.TrimSpace(header.Filename) != "" {
		clean := path.Base(strings.ReplaceAll(header.Filename, "\\", "/"))
		if clean != "" && clean != "." && clean != "/" {
			fileName = clean
		}
	}
	resp, items, err := s.matchLiveLibRows(rows, fileName)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "не удалось сопоставить книги: "+err.Error())
		return
	}
	preview := &liveLibPreview{response: resp, items: items}
	preview.response.ImportID = s.liveLibPreviews.put(preview)
	writeJSON(w, http.StatusOK, preview.response)
}

func (s *Server) handleLiveLibStart(w http.ResponseWriter, r *http.Request) {
	if s.Shelf == nil {
		writeError(w, http.StatusServiceUnavailable, "shelf service is not configured")
		return
	}
	var req struct {
		ImportID string `json:"import_id"`
	}
	if r.Body == nil {
		writeError(w, http.StatusBadRequest, "import_id is required")
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.ImportID = strings.TrimSpace(req.ImportID)
	if req.ImportID == "" {
		writeError(w, http.StatusBadRequest, "import_id is required")
		return
	}
	preview := s.liveLibPreviews.take(req.ImportID)
	if preview == nil {
		writeError(w, http.StatusNotFound, "предпросмотр импорта устарел — загрузите CSV заново")
		return
	}
	if len(preview.items) == 0 || preview.response.Matched == 0 {
		writeError(w, http.StatusBadRequest, "в файле нет сопоставленных книг")
		return
	}
	if preview.response.Downloadable == 0 {
		writeError(w, http.StatusBadRequest, "все сопоставленные книги уже на полке или требуют выбора издания")
		return
	}
	job := s.startCollectionFetch(0, preview.items)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"job_id": job.id,
		"total":  len(preview.items),
	})
}

// ---- CSV parsing ----

func decodeLiveLibCSV(data []byte) string {
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		data = data[3:]
	}
	if utf8.Valid(data) {
		return string(data)
	}
	if decoded, _, err := transform.Bytes(charmap.Windows1251.NewDecoder(), data); err == nil {
		return string(decoded)
	}
	return string(data)
}

func detectLiveLibDelimiter(text string) rune {
	first := text
	if idx := strings.IndexAny(text, "\r\n"); idx >= 0 {
		first = text[:idx]
	}
	counts := map[rune]int{';': 0, ',': 0, '\t': 0}
	for _, r := range first {
		if _, ok := counts[r]; ok {
			counts[r]++
		}
	}
	best := ';'
	bestCount := counts[';']
	for _, r := range []rune{',', '\t'} {
		if counts[r] > bestCount {
			best = r
			bestCount = counts[r]
		}
	}
	return best
}

func liveLibHeaderColumn(header []string) (titleCol, authorCol, isbnCol, dateCol, ratingCol int) {
	titleCol, authorCol, isbnCol, dateCol, ratingCol = -1, -1, -1, -1, -1
	for i, raw := range header {
		h := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(raw, "\uFEFF")))
		switch h {
		case "название", "наименование", "title", "book title":
			titleCol = i
		case "автор", "авторы", "author", "authors":
			authorCol = i
		case "isbn":
			isbnCol = i
		case "дата прочтения", "date read", "дата":
			dateCol = i
		case "моя оценка", "my rating", "оценка":
			ratingCol = i
		}
	}
	for i, raw := range header {
		h := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(raw, "\uFEFF")))
		if titleCol < 0 && (strings.Contains(h, "назван") || h == "title") {
			titleCol = i
		}
		if authorCol < 0 && (strings.Contains(h, "автор") || h == "author") {
			authorCol = i
		}
	}
	return
}

func parseLiveLibCSV(data []byte) ([]liveLibRow, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("CSV-файл пуст")
	}
	text := decodeLiveLibCSV(data)
	delimiter := detectLiveLibDelimiter(text)
	reader := csv.NewReader(strings.NewReader(text))
	reader.Comma = delimiter
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true

	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("не удалось прочитать заголовок CSV: %w", err)
	}
	titleCol, authorCol, isbnCol, dateCol, ratingCol := liveLibHeaderColumn(header)
	if titleCol < 0 || authorCol < 0 {
		return nil, errors.New("в CSV не найдены обязательные колонки «Название» и «Автор»")
	}
	cell := func(record []string, index int) string {
		if index < 0 || index >= len(record) {
			return ""
		}
		return strings.TrimSpace(record[index])
	}
	var rows []liveLibRow
	index := 0
	for {
		record, readErr := reader.Read()
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, fmt.Errorf("ошибка чтения CSV: %w", readErr)
		}
		index++
		title := cell(record, titleCol)
		if title == "" {
			continue
		}
		rows = append(rows, liveLibRow{
			Index:    index,
			Title:    title,
			Author:   cell(record, authorCol),
			ISBN:     cell(record, isbnCol),
			DateRead: cell(record, dateCol),
			Rating:   cell(record, ratingCol),
		})
	}
	return rows, nil
}

// ---- normalization and matching ----

var liveLibStopWords = map[string]bool{
	"и": true, "в": true, "на": true, "с": true, "к": true, "о": true,
	"об": true, "от": true, "до": true, "по": true, "за": true, "из": true,
	"у": true, "а": true, "но": true, "или": true, "для": true, "не": true,
	"что": true, "как": true, "the": true, "a": true, "an": true,
	"of": true, "and": true, "to": true, "in": true, "on": true,
	"for": true, "with": true,
}

var liveLibHomoglyphs = map[rune]rune{
	'a': 'а', 'b': 'в', 'c': 'с', 'e': 'е', 'h': 'н',
	'k': 'к', 'm': 'м', 'o': 'о', 'p': 'р', 't': 'т',
	'x': 'х', 'y': 'у',
}

func liveLibFixToken(token string) string {
	hasCyrillic, hasLatin := false, false
	for _, r := range token {
		if unicode.Is(unicode.Cyrillic, r) {
			hasCyrillic = true
		} else if unicode.Is(unicode.Latin, r) {
			hasLatin = true
		}
	}
	if !hasCyrillic || !hasLatin {
		return token
	}
	var b strings.Builder
	for _, r := range token {
		if mapped, ok := liveLibHomoglyphs[r]; ok {
			b.WriteRune(mapped)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func liveLibNormalizeTokens(value string) []string {
	value = strings.ToLower(norm.NFKC.String(value))
	value = strings.ReplaceAll(value, "ё", "е")
	var out []string
	var current strings.Builder
	flush := func() {
		if current.Len() == 0 {
			return
		}
		out = append(out, liveLibFixToken(current.String()))
		current.Reset()
	}
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			current.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

func liveLibContentTokens(value string) []string {
	tokens := liveLibNormalizeTokens(value)
	out := tokens[:0]
	for _, token := range tokens {
		if token != "" && !liveLibStopWords[token] {
			out = append(out, token)
		}
	}
	return out
}

func liveLibSortedKey(tokens []string) string {
	copied := append([]string(nil), tokens...)
	sort.Strings(copied)
	return strings.Join(copied, " ")
}

func liveLibTitleVariants(rawTitle string) []string {
	raw := strings.TrimSpace(rawTitle)
	seen := map[string]bool{}
	var variants []string
	add := func(text string) {
		key := liveLibSortedKey(liveLibContentTokens(text))
		if key != "" && !seen[key] {
			seen[key] = true
			variants = append(variants, key)
		}
	}
	add(raw)
	for _, sep := range []string{". ", " - ", " — ", " – ", ": "} {
		if idx := strings.Index(raw, sep); idx >= 0 {
			add(raw[idx+len(sep):])
			break
		}
	}
	return variants
}

func liveLibLevRunes(a, b []rune) int {
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min3(cur[j-1]+1, prev[j]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

func min3(a, b, c int) int {
	if a < b {
		if a < c {
			return a
		}
		return c
	}
	if b < c {
		return b
	}
	return c
}

func liveLibLev(a, b string) int {
	return liveLibLevRunes([]rune(a), []rune(b))
}

func liveLibTitleTokenEq(a, b string) bool {
	if a == b {
		return true
	}
	ra, rb := []rune(a), []rune(b)
	if len(ra) >= 4 && len(rb) >= 4 && liveLibLevRunes(ra, rb) <= 1 {
		return true
	}
	return false
}

func liveLibAuthorTokenEq(a, b string) bool {
	if a == b {
		return true
	}
	ra, rb := []rune(a), []rune(b)
	if len(ra) > len(rb) {
		ra, rb = rb, ra
		a, b = b, a
	}
	// Initials and short forms: "Л." -> "лев", "Дж." -> "джанет", "Т." -> "ти".
	if len(ra) == 1 && len(rb) >= 2 && ra[0] == rb[0] {
		return true
	}
	if len(ra) == 2 && len(rb) >= 3 && ra[0] == rb[0] && strings.HasPrefix(b, a) {
		return true
	}
	if len(ra) >= 3 && len(rb) >= 3 && liveLibLevRunes(ra, rb) <= 1 {
		return true
	}
	return false
}

// liveLibAuthorMatch requires a surname match and then verifies the given
// name/initials. A title-only match is never enough: titles like "Черный
// рыцарь" or "Кожа" exist for several unrelated authors in the catalog.
func liveLibAuthorMatch(csvAuthor, catalogAuthor string) (bool, float64) {
	csvTokens := liveLibNormalizeTokens(csvAuthor)
	catalogTokens := liveLibNormalizeTokens(catalogAuthor)
	if len(csvTokens) == 0 || len(catalogTokens) == 0 {
		return false, 0
	}
	surname := csvTokens[len(csvTokens)-1]
	surnameIndex := -1
	for i, token := range catalogTokens {
		ra, rb := []rune(token), []rune(surname)
		matched := token == surname
		if !matched && len(ra) >= 4 && len(rb) >= 4 && liveLibLevRunes(ra, rb) <= 1 {
			matched = true
		}
		if !matched && len(ra) >= 3 && len(rb) >= 3 && (strings.HasPrefix(token, surname) || strings.HasPrefix(surname, token)) {
			matched = true
		}
		if matched {
			surnameIndex = i
			break
		}
	}
	if surnameIndex < 0 {
		return false, 0
	}
	pool := make([]string, 0, len(catalogTokens)-1)
	pool = append(pool, catalogTokens[:surnameIndex]...)
	pool = append(pool, catalogTokens[surnameIndex+1:]...)
	given := csvTokens[:len(csvTokens)-1]
	if len(given) == 0 {
		return true, 1
	}
	matched := 0
	for _, g := range given {
		for i, d := range pool {
			if liveLibAuthorTokenEq(g, d) {
				matched++
				pool = append(pool[:i], pool[i+1:]...)
				break
			}
		}
	}
	score := float64(matched+1) / float64(len(given)+1)
	return score >= 0.75, score
}

func liveLibTitleMatchScore(variants []string, catalogTitle, catalogSeries string) float64 {
	keys := []string{liveLibSortedKey(liveLibContentTokens(catalogTitle))}
	if strings.TrimSpace(catalogSeries) != "" {
		combined := append(liveLibContentTokens(catalogSeries), liveLibContentTokens(catalogTitle)...)
		keys = append(keys, liveLibSortedKey(combined))
	}
	best := 0.0
	for _, variant := range variants {
		csvTokens := strings.Fields(variant)
		if len(csvTokens) == 0 {
			continue
		}
		for _, key := range keys {
			catalogTokens := strings.Fields(key)
			if len(catalogTokens) == 0 {
				continue
			}
			if variant == key {
				return 1
			}
			used := make([]bool, len(catalogTokens))
			matches := 0
			for _, a := range csvTokens {
				for i, b := range catalogTokens {
					if used[i] {
						continue
					}
					if liveLibTitleTokenEq(a, b) {
						used[i] = true
						matches++
						break
					}
				}
			}
			covCSV := float64(matches) / float64(len(csvTokens))
			covCatalog := float64(matches) / float64(len(catalogTokens))
			score := covCSV
			if covCatalog < score {
				score = covCatalog
			}
			score *= 0.9
			if score > best {
				best = score
			}
		}
	}
	return best
}

func liveLibFTSPhrase(column, token string) string {
	return column + ` : "` + token + `"`
}

func liveLibTitleQueryTokens(variants []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, variant := range variants {
		for _, token := range strings.Fields(variant) {
			if utf8.RuneCountInString(token) < 3 || seen[token] {
				continue
			}
			seen[token] = true
			out = append(out, token)
			if len(out) >= 4 {
				return out
			}
		}
	}
	return out
}

func liveLibRowKey(title, author string) string {
	return strings.Join(liveLibContentTokens(title), " ") + "|" + strings.Join(liveLibNormalizeTokens(author), " ")
}

func (s *Server) matchLiveLibRows(rows []liveLibRow, fileName string) (liveLibPreviewResponse, []collectionFetchItem, error) {
	uniqueRows := make([]liveLibRow, 0, len(rows))
	seenRows := make(map[string]bool, len(rows))
	duplicates := 0
	for _, row := range rows {
		key := liveLibRowKey(row.Title, row.Author)
		if key == "|" {
			continue
		}
		if seenRows[key] {
			duplicates++
			continue
		}
		seenRows[key] = true
		uniqueRows = append(uniqueRows, row)
	}

	resp := liveLibPreviewResponse{
		FileName:   fileName,
		TotalRows:  len(rows),
		Unique:     len(uniqueRows),
		Duplicates: duplicates,
	}

	authorCache := make(map[string][]db.Book)
	getAuthorBooks := func(surname string) ([]db.Book, error) {
		if books, ok := authorCache[surname]; ok {
			return books, nil
		}
		books, err := s.DB.FindBooksByFTS(liveLibFTSPhrase("authors", surname), 200)
		if err != nil {
			return nil, err
		}
		authorCache[surname] = books
		return books, nil
	}

	matchedByID := make(map[int64]db.Book)
	var matchedOrder []db.Book
	var unmatched []liveLibUnmatchedItem

	for _, row := range uniqueRows {
		variants := liveLibTitleVariants(row.Title)
		titleTokens := liveLibTitleQueryTokens(variants)
		candidates := make(map[int64]db.Book)
		addBooks := func(books []db.Book) {
			for _, book := range books {
				if _, exists := candidates[book.ID]; !exists {
					candidates[book.ID] = book
				}
			}
		}

		if len(titleTokens) > 0 {
			queries := make([]string, 0, 2)
			andParts := make([]string, 0, len(titleTokens))
			for _, token := range titleTokens {
				andParts = append(andParts, liveLibFTSPhrase("title", token))
			}
			queries = append(queries, strings.Join(andParts, " AND "))
			if len(titleTokens) >= 2 {
				queries = append(queries, liveLibFTSPhrase("title", titleTokens[0])+" OR "+liveLibFTSPhrase("title", titleTokens[1]))
			}
			for _, query := range queries {
				books, err := s.DB.FindBooksByFTS(query, 50)
				if err != nil {
					return resp, nil, err
				}
				if len(books) > 0 {
					addBooks(books)
					break
				}
			}
		}

		authorTokens := liveLibNormalizeTokens(row.Author)
		surname := ""
		if len(authorTokens) > 0 {
			surname = authorTokens[len(authorTokens)-1]
		}
		if surname != "" {
			books, err := getAuthorBooks(surname)
			if err != nil {
				return resp, nil, err
			}
			addBooks(books)
			if len(titleTokens) > 0 {
				// A targeted query catches titles of prolific authors that fall
				// outside the 200-row author cache.
				combined := liveLibFTSPhrase("authors", surname) + " AND " +
					liveLibFTSPhrase("title", titleTokens[0])
				if extra, extraErr := s.DB.FindBooksByFTS(combined, 50); extraErr == nil {
					addBooks(extra)
				}
			}
		}

		var scored []struct {
			titleScore  float64
			authorScore float64
			book        db.Book
		}
		for _, book := range candidates {
			authorOK, authorScore := liveLibAuthorMatch(row.Author, book.Authors)
			if !authorOK {
				continue
			}
			titleScore := liveLibTitleMatchScore(variants, book.Title, book.Series)
			if titleScore < 0.9-1e-9 {
				continue
			}
			scored = append(scored, struct {
				titleScore  float64
				authorScore float64
				book        db.Book
			}{titleScore: titleScore, authorScore: authorScore, book: book})
		}
		sort.SliceStable(scored, func(i, j int) bool {
			if scored[i].titleScore != scored[j].titleScore {
				return scored[i].titleScore > scored[j].titleScore
			}
			if scored[i].authorScore != scored[j].authorScore {
				return scored[i].authorScore > scored[j].authorScore
			}
			return scored[i].book.ID < scored[j].book.ID
		})
		if len(scored) == 0 {
			unmatched = append(unmatched, liveLibUnmatchedItem{Title: row.Title, Author: row.Author})
			continue
		}
		book := scored[0].book
		if _, exists := matchedByID[book.ID]; !exists {
			matchedByID[book.ID] = book
			matchedOrder = append(matchedOrder, book)
		}
	}

	resp.Matched = len(matchedOrder)
	resp.Unmatched = len(unmatched)
	if len(unmatched) > liveLibUnmatchedLimit {
		resp.UnmatchedItems = append([]liveLibUnmatchedItem(nil), unmatched[:liveLibUnmatchedLimit]...)
	} else if len(unmatched) > 0 {
		resp.UnmatchedItems = unmatched
	}

	items := make([]collectionFetchItem, 0, len(matchedOrder))
	for _, book := range matchedOrder {
		sources, err := s.DB.ListSources(book.ID)
		if err != nil {
			return resp, nil, err
		}
		var totalBytes int64
		for _, source := range sources {
			totalBytes += source.FileSize
		}
		resp.TotalBytes += totalBytes

		onShelf := book.OnShelf
		if !onShelf {
			if _, shelfErr := s.DB.GetShelfItemByBookID(book.ID); shelfErr == nil {
				onShelf = true
			}
		}

		ambiguous := false
		var editionID int64
		editionCount, editionErr := s.DB.BookEditionCount(book.ID)
		if editionErr == nil && editionCount > 0 {
			editionsByBook, listErr := s.DB.ListBookEditionsBatch([]int64{book.ID})
			if listErr != nil {
				return resp, nil, listErr
			}
			usable := 0
			var chosen int64
			for _, edition := range editionsByBook[book.ID] {
				if edition.PreferredSourceID > 0 {
					usable++
					chosen = edition.ID
				}
			}
			if usable == 1 && chosen > 0 {
				editionID = chosen
			} else {
				ambiguous = true
			}
		} else if seriesCount, seriesErr := s.DB.BookSeriesCount(book.ID); seriesErr == nil && seriesCount > 1 {
			ambiguous = true
		}
		if ambiguous {
			resp.Ambiguous++
		}
		if onShelf {
			resp.OnShelf++
		}
		if !ambiguous && !onShelf {
			resp.Downloadable++
		}
		items = append(items, collectionFetchItem{BookID: book.ID, EditionID: editionID})
	}
	if len(matchedOrder) > 0 {
		resp.AvgBytes = resp.TotalBytes / int64(len(matchedOrder))
	}
	return resp, items, nil
}

package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"booktorr/internal/db"
)

// ---- shelf search ----

var shelfHTMLTagRe = regexp.MustCompile(`(?s)<[^>]*>`)

func normalizeShelfSearch(value string) string {
	if value == "" {
		return ""
	}
	value = shelfHTMLTagRe.ReplaceAllString(value, " ")
	value = strings.ToLower(norm.NFKC.String(value))
	value = strings.ReplaceAll(value, "ё", "е")
	var b strings.Builder
	space := false
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteRune(r)
			space = false
		} else {
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

func shelfSearchTerms(query string) []string {
	parts := strings.Fields(normalizeShelfSearch(query))
	seen := map[string]bool{}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" || seen[part] {
			continue
		}
		seen[part] = true
		out = append(out, part)
	}
	return out
}

type shelfSearchField struct {
	name    string
	text    string
	weight  int
	snippet bool
}

type shelfSearchResult struct {
	item    db.ShelfItem
	score   int
	snippet string
	field   string
}

func shelfSnippet(raw string, terms []string, matched bool) string {
	raw = strings.TrimSpace(shelfHTMLTagRe.ReplaceAllString(raw, " "))
	if raw == "" {
		return ""
	}
	rawRunes := []rune(raw)
	lower := strings.ToLower(strings.ReplaceAll(raw, "ё", "е"))
	bestStart := -1
	bestLen := 0
	for _, term := range terms {
		idx := strings.Index(lower, term)
		if idx < 0 {
			continue
		}
		runeIdx := utf8.RuneCountInString(lower[:idx])
		if bestStart < 0 || runeIdx < bestStart {
			bestStart = runeIdx
			bestLen = utf8.RuneCountInString(term)
		}
	}
	if bestStart < 0 {
		if !matched {
			return ""
		}
		end := len(rawRunes)
		if end > 180 {
			end = 180
		}
		out := string(rawRunes[:end])
		if end < len(rawRunes) {
			out += "…"
		}
		return out
	}
	start := bestStart - 12
	if start > 0 {
		// Start at a word boundary so the snippet never opens with a cut word.
		start--
		for start < bestStart && !unicode.IsSpace(rawRunes[start]) {
			start++
		}
		for start < bestStart && unicode.IsSpace(rawRunes[start]) {
			start++
		}
	} else {
		start = 0
	}
	end := bestStart + bestLen + 80
	if end < len(rawRunes) {
		// End at a word boundary when one is available near the limit.
		for i := end; i > bestStart+bestLen; i-- {
			if unicode.IsSpace(rawRunes[i]) {
				end = i
				break
			}
		}
	} else {
		end = len(rawRunes)
	}
	out := strings.TrimSpace(string(rawRunes[start:end]))
	if start > 0 {
		out = "…" + out
	}
	if end < len(rawRunes) {
		out += "…"
	}
	return out
}

func matchShelfItem(it db.ShelfItem, terms []string) (int, string, string, bool) {
	fields := []shelfSearchField{
		{name: "title", text: it.Book.Title, weight: 100},
		{name: "authors", text: it.Book.Authors, weight: 90},
		{name: "series", text: it.Book.Series, weight: 80},
		{name: "annotation", text: it.Annotation, weight: 60, snippet: true},
		{name: "review", text: it.Book.Review, weight: 55, snippet: true},
		{name: "tags", text: it.Book.CustomTags, weight: 50},
		{name: "publisher", text: strings.Join([]string{it.Publisher, it.City, it.PubYear, it.Translators}, " "), weight: 45},
		{name: "isbn", text: it.ISBN, weight: 40},
		{name: "genre", text: it.Book.Genre, weight: 35},
		{name: "meta", text: strings.Join([]string{it.Book.Lang, strconv.Itoa(it.Book.Year), it.Book.FileName}, " "), weight: 30},
	}
	normalized := make([]string, len(fields))
	for i := range fields {
		normalized[i] = normalizeShelfSearch(fields[i].text)
	}
	score := 0
	for _, term := range terms {
		best := 0
		for i := range fields {
			if normalized[i] != "" && strings.Contains(normalized[i], term) && fields[i].weight > best {
				best = fields[i].weight
			}
		}
		if best == 0 {
			return 0, "", "", false
		}
		score += best
	}
	field := ""
	snippet := ""
	for i := range fields {
		if !fields[i].snippet || normalized[i] == "" {
			continue
		}
		matched := false
		for _, term := range terms {
			if strings.Contains(normalized[i], term) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if text := shelfSnippet(fields[i].text, terms, true); text != "" {
			field = fields[i].name
			snippet = text
			break
		}
	}
	return score, snippet, field, true
}

func searchShelfItems(items []db.ShelfItem, query string) []shelfSearchResult {
	terms := shelfSearchTerms(query)
	if len(terms) == 0 {
		out := make([]shelfSearchResult, 0, len(items))
		for i := range items {
			out = append(out, shelfSearchResult{item: items[i]})
		}
		return out
	}
	out := make([]shelfSearchResult, 0, len(items))
	for i := range items {
		score, snippet, field, ok := matchShelfItem(items[i], terms)
		if !ok {
			continue
		}
		out = append(out, shelfSearchResult{item: items[i], score: score, snippet: snippet, field: field})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	return out
}

// ---- shelf order and collections ----

func (s *Server) handleUpdateShelfOrder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BookIDs []int64 `json:"book_ids"`
	}
	if r.Body == nil {
		writeError(w, http.StatusBadRequest, "book_ids is required")
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if len(req.BookIDs) == 0 {
		writeError(w, http.StatusBadRequest, "book_ids is required")
		return
	}
	if err := s.DB.UpdateShelfOrder(req.BookIDs); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListShelfCollections(w http.ResponseWriter, r *http.Request) {
	collections, err := s.DB.ListShelfCollections()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if collections == nil {
		collections = []db.ShelfCollection{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"collections": collections})
}

type shelfCollectionRequest struct {
	Name    string          `json:"name"`
	Kind    string          `json:"kind"`
	Rules   json.RawMessage `json:"rules"`
	BookIDs []int64         `json:"book_ids"`
}

func parseShelfCollectionRules(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "{}", nil
	}
	var asString string
	if err := json.Unmarshal(raw, &asString); err == nil {
		asString = strings.TrimSpace(asString)
		if asString == "" {
			return "{}", nil
		}
		if !json.Valid([]byte(asString)) {
			return "", errors.New("rules must be valid JSON")
		}
		return asString, nil
	}
	if !json.Valid(raw) {
		return "", errors.New("rules must be valid JSON")
	}
	return string(raw), nil
}

func normalizeShelfCollectionRequest(req *shelfCollectionRequest) (string, string, string, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return "", "", "", errors.New("name is required")
	}
	if utf8.RuneCountInString(name) > 120 {
		return "", "", "", errors.New("name is too long")
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		kind = "static"
	}
	if kind != "static" && kind != "smart" {
		return "", "", "", errors.New("kind must be static or smart")
	}
	rules, err := parseShelfCollectionRules(req.Rules)
	if err != nil {
		return "", "", "", err
	}
	return name, kind, rules, nil
}

func (s *Server) handleCreateShelfCollection(w http.ResponseWriter, r *http.Request) {
	var req shelfCollectionRequest
	if r.Body == nil {
		writeError(w, http.StatusBadRequest, "request body is required")
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	name, kind, rules, err := normalizeShelfCollectionRequest(&req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	bookIDs := req.BookIDs
	if kind == "smart" {
		bookIDs = nil
	}
	id, err := s.DB.CreateShelfCollection(name, kind, rules, bookIDs)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	created, err := s.DB.GetShelfCollection(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateShelfCollection(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid collection id")
		return
	}
	var req shelfCollectionRequest
	if r.Body == nil {
		writeError(w, http.StatusBadRequest, "request body is required")
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	name, kind, rules, err := normalizeShelfCollectionRequest(&req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	bookIDs := req.BookIDs
	if kind == "smart" {
		bookIDs = nil
	}
	if err := s.DB.UpdateShelfCollection(id, name, kind, rules, bookIDs); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "collection not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	updated, err := s.DB.GetShelfCollection(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteShelfCollection(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid collection id")
		return
	}
	if err := s.DB.DeleteShelfCollection(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "collection not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

package db

import (
	"database/sql/driver"
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
	"modernc.org/sqlite"
)

// normalizeCatalogSearch builds a case-insensitive, punctuation-insensitive
// form for substring matching of Cyrillic and Latin text. SQLite's built-in
// LIKE/lower only fold ASCII, so catalog filters and the FTS fallback use the
// bt_contains() SQL function backed by this normalization.
func normalizeCatalogSearch(value string) string {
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

func sqlValueText(value driver.Value) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case []byte:
		return string(v)
	default:
		return fmt.Sprint(v)
	}
}

func catalogTextRank(text, query string) int {
	haystack := normalizeCatalogSearch(text)
	terms := strings.Fields(normalizeCatalogSearch(query))
	if haystack == "" || len(terms) == 0 {
		return 99
	}
	for _, term := range terms {
		if !strings.Contains(haystack, term) {
			return 99
		}
	}
	needle := normalizeCatalogSearch(query)
	if haystack == needle {
		return 0
	}
	if strings.HasPrefix(haystack, needle) {
		return 1
	}
	if strings.Contains(haystack, " "+needle) {
		return 2
	}
	if strings.HasPrefix(haystack, terms[0]) || strings.Contains(haystack, " "+terms[0]) {
		return 3
	}
	return 4
}

// bt_best_rank returns a relevance bucket for a book: title matches (0-4)
// outrank author matches (10-14), then series matches (20-24); 30 means the
// query matched only by fallback/id. Lower is better.
func catalogBestRank(title, authors, series, query string) int {
	best := 99
	if rank := catalogTextRank(title, query); rank < 10 {
		best = rank
	}
	if rank := catalogTextRank(authors, query); rank < 10 && 10+rank < best {
		best = 10 + rank
	}
	if rank := catalogTextRank(series, query); rank < 10 && 20+rank < best {
		best = 20 + rank
	}
	if best == 99 {
		return 30
	}
	return best
}

func init() {
	sqlite.MustRegisterDeterministicScalarFunction(
		"bt_contains",
		2,
		func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			if len(args) != 2 {
				return int64(0), nil
			}
			haystack := normalizeCatalogSearch(sqlValueText(args[0]))
			needle := normalizeCatalogSearch(sqlValueText(args[1]))
			if needle == "" {
				return int64(0), nil
			}
			if strings.Contains(haystack, needle) {
				return int64(1), nil
			}
			return int64(0), nil
		},
	)
	sqlite.MustRegisterDeterministicScalarFunction(
		"bt_best_rank",
		4,
		func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			if len(args) != 4 {
				return int64(30), nil
			}
			return int64(catalogBestRank(
				sqlValueText(args[0]),
				sqlValueText(args[1]),
				sqlValueText(args[2]),
				sqlValueText(args[3]),
			)), nil
		},
	)
}

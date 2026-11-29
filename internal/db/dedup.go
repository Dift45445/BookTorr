package db

import (
	"crypto/sha1"
	"encoding/hex"
	"strconv"
	"strings"
	"unicode"
)

// NormalizeText lowercases a value, replaces ё with е and collapses all
// non-alphanumeric characters into single spaces.
func NormalizeText(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "ё", "е")
	var b strings.Builder
	b.Grow(len(s))
	space := true
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
			continue
		}
		if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// PrimaryAuthor returns the first author from the normalized author list.
func PrimaryAuthor(authors string) string {
	first := strings.TrimSpace(strings.SplitN(authors, ",", 2)[0])
	return NormalizeText(first)
}

// DedupHash builds the stable cross-torrent identity of a work.
//
// The key deliberately excludes the file size and archive name: the same work
// can be packaged differently in two torrents and still be one catalog card.
// sha1(lower(trim(title))|lower(trim(first_author))|lower(trim(series))|
// series_no|lower(trim(lang))|lower(trim(ext)))
func DedupHash(title, authors, series string, seriesNo int, lang, ext string) string {
	firstAuthor := strings.TrimSpace(strings.SplitN(authors, ",", 2)[0])
	key := strings.ToLower(strings.TrimSpace(title)) + "|" +
		strings.ToLower(firstAuthor) + "|" +
		strings.ToLower(strings.TrimSpace(series)) + "|" +
		strconv.Itoa(seriesNo) + "|" +
		strings.ToLower(strings.TrimSpace(lang)) + "|" +
		strings.ToLower(strings.TrimSpace(ext))
	sum := sha1.Sum([]byte(key))
	return hex.EncodeToString(sum[:])
}

// YearFromDate extracts a four-digit publication year from an INPX date.
func YearFromDate(date string) int {
	date = strings.TrimSpace(date)
	for i := 0; i+4 <= len(date); i++ {
		part := date[i : i+4]
		n, err := strconv.Atoi(part)
		if err == nil && n >= 1 && n <= 3000 {
			return n
		}
	}
	return 0
}

// SplitGenres splits an INPX genre field (e.g. "sf_social:sf:") into codes.
func SplitGenres(genre string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, part := range strings.Split(genre, ":") {
		part = strings.TrimSpace(part)
		if part == "" || seen[part] {
			continue
		}
		seen[part] = true
		out = append(out, part)
	}
	return out
}

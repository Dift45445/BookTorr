package db

import (
	"crypto/sha1"
	"encoding/hex"
	"sort"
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

// AuthorKey returns an order-insensitive identity for an author list: every
// normalized word is sorted, so "Стругацкий, Аркадий", "Аркадий Стругацкий"
// and "Стругацкий Аркадий" all collapse to the same key.
func AuthorKey(authors string) string {
	words := strings.Fields(NormalizeText(authors))
	sort.Strings(words)
	return strings.Join(words, " ")
}

// DedupHash builds the stable cross-torrent identity of a work.
//
// The key is the normalized title plus the order-insensitive author key. File
// size, archive name, extension, series, series number and language are
// deliberately excluded: the same work can be packaged differently, and INPX
// catalogs fill series/lang while plain folder torrents cannot, so including
// them would split one work into several cards.
func DedupHash(title, authors, series string, seriesNo int, lang string) string {
	key := NormalizeText(title) + "|" + AuthorKey(authors)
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

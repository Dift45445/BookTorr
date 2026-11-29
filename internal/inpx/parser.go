package inpx

import (
	"archive/zip"
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"

	"booktorr/internal/db"
)

// DefaultFields is the standard Flibusta/Librusec field order.
var DefaultFields = []string{
	"AUTHOR", "GENRE", "TITLE", "SERIES", "SERNO", "FILE", "SIZE", "LIBID", "DEL", "EXT", "DATE", "LANG", "LIBRATE", "KEYWORDS",
}

// fieldIndex maps field name -> index in a parsed line.
type fieldIndex struct {
	author   int
	genre    int
	title    int
	series   int
	seriesNo int
	file     int
	size     int
	libID    int
	del      int
	ext      int
	date     int
	lang     int
	libRate  int
	keywords int
}

func buildFieldIndex(fields []string) fieldIndex {
	idx := func(name string) int {
		for i, f := range fields {
			if f == name {
				return i
			}
		}
		return -1
	}
	return fieldIndex{
		author:   idx("AUTHOR"),
		genre:    idx("GENRE"),
		title:    idx("TITLE"),
		series:   idx("SERIES"),
		seriesNo: idx("SERNO"),
		file:     idx("FILE"),
		size:     idx("SIZE"),
		libID:    idx("LIBID"),
		del:      idx("DEL"),
		ext:      idx("EXT"),
		date:     idx("DATE"),
		lang:     idx("LANG"),
		libRate:  idx("LIBRATE"),
		keywords: idx("KEYWORDS"),
	}
}

func safeGet(parts []string, i int) string {
	if i < 0 || i >= len(parts) {
		return ""
	}
	return parts[i]
}

// Parser parses an .inpx file (ZIP archive containing structure.info + *.inp files).
type Parser struct {
	BatchSize  int // default 5000
	OnProgress func(inpName string, parsed, total int)
}

// Result is the output of parsing one .inp entry.
type Result struct {
	ArchiveName string // corresponds to X.zip
	Books       []db.BookInsert
}

// Parse reads the .inpx zip from r (size bytes) and returns a slice of Results,
// one per .inp file found inside.
func (p *Parser) Parse(r io.ReaderAt, size int64) ([]Result, error) {
	var results []Result
	err := p.ParseEach(r, size, func(archiveName string, books []db.BookInsert) error {
		results = append(results, Result{
			ArchiveName: archiveName,
			Books:       books,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return results, nil
}

// ParseEach streams an .inpx archive. For every .inp file found inside it
// invokes fn with the archive base name (X for X.inp, matching X.zip) and a
// batch of parsed books. Batches are limited to Parser.BatchSize entries so the
// caller can insert them into SQLite without holding the whole library in
// memory.
func (p *Parser) ParseEach(r io.ReaderAt, size int64, fn func(archiveName string, books []db.BookInsert) error) error {
	if p.BatchSize <= 0 {
		p.BatchSize = 5000
	}

	zr, err := zip.NewReader(r, size)
	if err != nil {
		return fmt.Errorf("inpx: open zip: %w", err)
	}

	// Read structure.info if present.
	fields := DefaultFields
	for _, f := range zr.File {
		if strings.EqualFold(f.Name, "structure.info") {
			rc, err := f.Open()
			if err != nil {
				return fmt.Errorf("inpx: open structure.info: %w", err)
			}
			raw, _ := io.ReadAll(rc)
			rc.Close()
			parsed := parseStructureInfo(string(raw))
			if len(parsed) > 0 {
				fields = parsed
			}
			break
		}
	}

	fi := buildFieldIndex(fields)

	for _, f := range zr.File {
		if !strings.HasSuffix(strings.ToLower(f.Name), ".inp") {
			continue
		}
		archiveName := strings.TrimSuffix(strings.TrimSuffix(f.Name, ".inp"), ".INP")
		// Normalize to just the base name without extension
		if idx := strings.LastIndexAny(archiveName, `/\`); idx >= 0 {
			archiveName = archiveName[idx+1:]
		}

		if err := parseInpEach(f, archiveName, fi, p.BatchSize, fn); err != nil {
			return fmt.Errorf("inpx: parse %s: %w", f.Name, err)
		}
	}
	return nil
}

// ParseBytes is a convenience wrapper for in-memory bytes.
func (p *Parser) ParseBytes(data []byte) ([]Result, error) {
	r := bytes.NewReader(data)
	return p.Parse(r, int64(len(data)))
}

// parseStructureInfo parses the structure.info content.
// Format: "FIELD1;FIELD2;...;"
func parseStructureInfo(raw string) []string {
	raw = strings.TrimSpace(raw)
	parts := strings.Split(raw, ";")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, strings.ToUpper(p))
		}
	}
	return out
}

const fieldSep = '\x04'

func parseInpEach(zf *zip.File, archiveName string, fi fieldIndex, batchSize int, fn func(string, []db.BookInsert) error) error {
	rc, err := zf.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	if batchSize <= 0 {
		batchSize = 5000
	}

	batch := make([]db.BookInsert, 0, batchSize)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := fn(archiveName, batch); err != nil {
			return err
		}
		batch = make([]db.BookInsert, 0, batchSize)
		return nil
	}

	sc := bufio.NewScanner(rc)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)

	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}
		parts := strings.Split(line, string([]byte{fieldSep}))

		// Skip deleted books
		delVal := strings.TrimSpace(safeGet(parts, fi.del))
		if delVal == "1" {
			continue
		}

		title := strings.TrimSpace(safeGet(parts, fi.title))
		if title == "" {
			continue
		}

		rawAuthor := safeGet(parts, fi.author)
		authors := normalizeAuthors(rawAuthor)

		serno := 0
		if s := strings.TrimSpace(safeGet(parts, fi.seriesNo)); s != "" {
			serno, _ = strconv.Atoi(s)
		}
		var fileSize int64
		if s := strings.TrimSpace(safeGet(parts, fi.size)); s != "" {
			fileSize, _ = strconv.ParseInt(s, 10, 64)
		}
		libRate := 0
		if s := strings.TrimSpace(safeGet(parts, fi.libRate)); s != "" {
			libRate, _ = strconv.Atoi(s)
		}
		series := strings.TrimSpace(safeGet(parts, fi.series))
		date := strings.TrimSpace(safeGet(parts, fi.date))
		ext := strings.ToLower(strings.TrimSpace(safeGet(parts, fi.ext)))
		lang := strings.TrimSpace(safeGet(parts, fi.lang))

		batch = append(batch, db.BookInsert{
			DedupHash:   db.DedupHash(title, authors, series, serno, lang, ext),
			ArchiveName: archiveName,
			FileName:    strings.TrimSpace(safeGet(parts, fi.file)),
			Ext:         ext,
			Title:       title,
			Authors:     authors,
			Series:      series,
			SeriesNo:    serno,
			Genre:       strings.TrimSpace(safeGet(parts, fi.genre)),
			Lang:        lang,
			Year:        db.YearFromDate(date),
			FileSize:    fileSize,
			LibID:       strings.TrimSpace(safeGet(parts, fi.libID)),
			LibRate:     libRate,
			Date:        date,
			Keywords:    strings.TrimSpace(safeGet(parts, fi.keywords)),
		})
		if len(batch) >= batchSize {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return flush()
}

// normalizeAuthors converts "Иванов,Иван,Иванович:Петров,Пётр," to "Иванов Иван Иванович, Петров Пётр"
func normalizeAuthors(raw string) string {
	rawAuthors := strings.Split(raw, ":")
	var result []string
	for _, a := range rawAuthors {
		parts := strings.Split(a, ",")
		// parts: [Lastname, Firstname, Middlename]
		var nameParts []string
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				nameParts = append(nameParts, p)
			}
		}
		if len(nameParts) > 0 {
			result = append(result, strings.Join(nameParts, " "))
		}
	}
	return strings.Join(result, ", ")
}

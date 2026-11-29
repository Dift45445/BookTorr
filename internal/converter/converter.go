// Package converter turns FictionBook 2 files into self-contained EPUB 2
// containers using only the Go standard library.
package converter

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"hash/crc32"
	"html"
	"io"
	"mime"
	"net/http"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

var (
	xmlEncodingRe = regexp.MustCompile(`(?i)encoding\s*=\s*["']([^"']+)["']`)
	tagRe         = regexp.MustCompile(`(?s)<[^>]*>`)
	spaceRe       = regexp.MustCompile(`\s+`)
)

type fb2Author struct {
	FirstName  string `xml:"first-name"`
	MiddleName string `xml:"middle-name"`
	LastName   string `xml:"last-name"`
	Nickname   string `xml:"nickname"`
}

type fb2Document struct {
	XMLName     xml.Name `xml:"FictionBook"`
	Description struct {
		TitleInfo struct {
			BookTitle  string      `xml:"book-title"`
			Lang       string      `xml:"lang"`
			Authors    []fb2Author `xml:"author"`
			Annotation struct {
				InnerXML string `xml:",innerxml"`
			} `xml:"annotation"`
			Coverpage struct {
				Image struct {
					Href string `xml:"href,attr"`
				} `xml:"image"`
			} `xml:"coverpage"`
		} `xml:"title-info"`
	} `xml:"description"`
	Bodies []struct {
		Name     string `xml:"name,attr"`
		InnerXML string `xml:",innerxml"`
	} `xml:"body"`
	Binaries []struct {
		ID          string `xml:"id,attr"`
		ContentType string `xml:"content-type,attr"`
		Data        string `xml:",chardata"`
	} `xml:"binary"`
}

type bookData struct {
	Title       string
	Authors     string
	Lang        string
	Description string
	Cover       []byte
	CoverMIME   string
	Chapters    []chapter
	TOC         []tocEntry
	UID         string
}

type chapter struct {
	Title string
	Body  string
}

type tocEntry struct {
	Title    string
	Fragment string
	Chapter  int
}

type sectionResult struct {
	Chapter chapter
	Entries []tocEntry
}

// ConvertFB2 converts a FictionBook 2 document into EPUB bytes.
func ConvertFB2(data []byte) ([]byte, error) {
	decoded, err := decodeXMLText(data)
	if err != nil {
		return nil, err
	}
	var doc fb2Document
	dec := xml.NewDecoder(bytes.NewReader(decoded))
	dec.Strict = false
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("converter: decode fb2: %w", err)
	}

	ti := doc.Description.TitleInfo
	book := bookData{
		Title:       strings.TrimSpace(ti.BookTitle),
		Authors:     joinAuthors(ti.Authors),
		Lang:        strings.TrimSpace(ti.Lang),
		Description: cleanText(ti.Annotation.InnerXML),
	}
	if book.Title == "" {
		book.Title = "Untitled"
	}
	if book.Authors == "" {
		book.Authors = "Unknown"
	}
	if book.Lang == "" {
		book.Lang = "ru"
	}
	book.Cover, book.CoverMIME = findCover(ti.Coverpage.Image.Href, doc.Binaries)

	body := ""
	for _, b := range doc.Bodies {
		if strings.TrimSpace(b.Name) == "" {
			body = b.InnerXML
			break
		}
	}
	if body == "" && len(doc.Bodies) > 0 {
		body = doc.Bodies[0].InnerXML
	}
	chapters, toc, err := parseBody([]byte(body))
	if err != nil {
		return nil, err
	}
	if len(chapters) == 0 {
		chapters = []chapter{{Title: book.Title, Body: fmt.Sprintf("<h1 id=\"top\">%s</h1>\n<p></p>\n", escape(book.Title))}}
		toc = []tocEntry{{Title: book.Title, Fragment: "#top"}}
	}
	book.Chapters = chapters
	book.TOC = toc
	sum := sha256.Sum256(data)
	book.UID = fmt.Sprintf("urn:booktorr:%x", sum[:12])
	return buildEPUB(book)
}

// ConvertFile converts an FB2 file on disk into an EPUB file.
func ConvertFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	out, err := ConvertFB2(data)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, out, 0o644)
}

func parseBody(raw []byte) ([]chapter, []tocEntry, error) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = false
	var chapters []chapter
	var toc []tocEntry
	var preamble strings.Builder
	seq := 0
	flush := func() {
		body := strings.TrimSpace(preamble.String())
		if body == "" {
			return
		}
		n := len(chapters) + 1
		title := fmt.Sprintf("Глава %d", n)
		chapters = append(chapters, chapter{
			Title: title,
			Body:  fmt.Sprintf("<h1 id=\"top-%d\">%s</h1>\n%s", n, escape(title), body),
		})
		toc = append(toc, tocEntry{Title: title, Fragment: fmt.Sprintf("#top-%d", n), Chapter: n - 1})
		preamble.Reset()
	}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("converter: parse fb2 body: %w", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "section":
			flush()
			result, err := parseSection(dec, start, 1, &seq)
			if err != nil {
				return nil, nil, err
			}
			chapterIndex := len(chapters)
			chapters = append(chapters, result.Chapter)
			for _, entry := range result.Entries {
				entry.Chapter = chapterIndex
				toc = append(toc, entry)
			}
		case "title":
			if _, err := readTitle(dec, start); err != nil {
				return nil, nil, err
			}
		default:
			if err := renderElement(dec, start, 1, &preamble); err != nil {
				return nil, nil, err
			}
		}
	}
	flush()
	return chapters, toc, nil
}

func parseSection(dec *xml.Decoder, start xml.StartElement, level int, seq *int) (sectionResult, error) {
	anchor := fmt.Sprintf("sec-%d", *seq)
	*seq++
	title := ""
	var body strings.Builder
	var entries []tocEntry
	for {
		tok, err := dec.Token()
		if err != nil {
			return sectionResult{}, fmt.Errorf("converter: parse section: %w", err)
		}
		switch t := tok.(type) {
		case xml.EndElement:
			if t.Name.Local == "section" {
				if title == "" {
					title = fmt.Sprintf("Раздел %d", *seq)
				}
				heading := fmt.Sprintf("<h%d id=\"%s\">%s</h%d>\n",
					minInt(level, 3), anchor, escape(title), minInt(level, 3))
				entries = append([]tocEntry{{Title: title, Fragment: "#" + anchor}}, entries...)
				return sectionResult{
					Chapter: chapter{Title: title, Body: heading + body.String()},
					Entries: entries,
				}, nil
			}
		case xml.StartElement:
			switch t.Name.Local {
			case "title":
				title, err = readTitle(dec, t)
				if err != nil {
					return sectionResult{}, err
				}
			case "section":
				sub, err := parseSection(dec, t, level+1, seq)
				if err != nil {
					return sectionResult{}, err
				}
				body.WriteString(sub.Chapter.Body)
				entries = append(entries, sub.Entries...)
			default:
				if err := renderElement(dec, t, level, &body); err != nil {
					return sectionResult{}, err
				}
			}
		}
	}
}

func renderElement(dec *xml.Decoder, start xml.StartElement, level int, b *strings.Builder) error {
	switch start.Name.Local {
	case "p":
		b.WriteString("<p>")
		if err := renderChildren(dec, start, level, b); err != nil {
			return err
		}
		b.WriteString("</p>\n")
	case "empty-line":
		b.WriteString("<p class=\"empty-line\">&#160;</p>\n")
		return skipElement(dec, start)
	case "subtitle":
		b.WriteString("<h3>")
		if err := renderChildren(dec, start, level, b); err != nil {
			return err
		}
		b.WriteString("</h3>\n")
	case "epigraph", "cite":
		b.WriteString("<blockquote>")
		if err := renderChildren(dec, start, level, b); err != nil {
			return err
		}
		b.WriteString("</blockquote>\n")
	case "poem":
		b.WriteString("<div class=\"poem\">")
		if err := renderChildren(dec, start, level, b); err != nil {
			return err
		}
		b.WriteString("</div>\n")
	case "stanza":
		b.WriteString("<div class=\"stanza\">")
		if err := renderChildren(dec, start, level, b); err != nil {
			return err
		}
		b.WriteString("</div>\n")
	case "v":
		b.WriteString("<p class=\"verse\">")
		if err := renderChildren(dec, start, level, b); err != nil {
			return err
		}
		b.WriteString("</p>\n")
	case "text-author":
		b.WriteString("<p class=\"text-author\">")
		if err := renderChildren(dec, start, level, b); err != nil {
			return err
		}
		b.WriteString("</p>\n")
	case "strong", "emphasis", "strikethrough", "sub", "sup", "code", "style":
		tag := map[string]string{
			"strong": "strong", "emphasis": "em", "strikethrough": "s",
			"sub": "sub", "sup": "sup", "code": "code", "style": "span",
		}[start.Name.Local]
		b.WriteString("<" + tag + ">")
		if err := renderChildren(dec, start, level, b); err != nil {
			return err
		}
		b.WriteString("</" + tag + ">")
	case "a":
		href := attr(start, "href")
		if href == "" {
			if err := renderChildren(dec, start, level, b); err != nil {
				return err
			}
			return nil
		}
		b.WriteString(`<a href="` + escape(href) + `">`)
		if err := renderChildren(dec, start, level, b); err != nil {
			return err
		}
		b.WriteString("</a>")
	case "table", "tr", "td", "th":
		b.WriteString("<" + start.Name.Local + ">")
		if err := renderChildren(dec, start, level, b); err != nil {
			return err
		}
		b.WriteString("</" + start.Name.Local + ">")
	case "image":
		return skipElement(dec, start)
	default:
		if err := renderChildren(dec, start, level, b); err != nil {
			return err
		}
	}
	return nil
}

func renderChildren(dec *xml.Decoder, start xml.StartElement, level int, b *strings.Builder) error {
	for {
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("converter: render %s: %w", start.Name.Local, err)
		}
		switch t := tok.(type) {
		case xml.EndElement:
			if t.Name.Local == start.Name.Local {
				return nil
			}
		case xml.StartElement:
			if err := renderElement(dec, t, level, b); err != nil {
				return err
			}
		case xml.CharData:
			if err := xml.EscapeText(b, t); err != nil {
				return err
			}
		}
	}
}

func skipElement(dec *xml.Decoder, start xml.StartElement) error {
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		}
	}
	return nil
}

func readTitle(dec *xml.Decoder, start xml.StartElement) (string, error) {
	var b strings.Builder
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return "", fmt.Errorf("converter: read title: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			b.Write(t)
		}
	}
	return strings.TrimSpace(spaceRe.ReplaceAllString(b.String(), " ")), nil
}

func findCover(href string, binaries []struct {
	ID          string `xml:"id,attr"`
	ContentType string `xml:"content-type,attr"`
	Data        string `xml:",chardata"`
}) ([]byte, string) {
	href = strings.TrimPrefix(strings.TrimSpace(href), "#")
	if href == "" {
		return nil, ""
	}
	for _, bin := range binaries {
		if !strings.EqualFold(strings.TrimSpace(bin.ID), href) {
			continue
		}
		raw := strings.Join(strings.Fields(bin.Data), "")
		data, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || len(data) == 0 {
			return nil, ""
		}
		mimeType := strings.TrimSpace(bin.ContentType)
		if mimeType == "" {
			mimeType = http.DetectContentType(data)
		}
		return data, mimeType
	}
	return nil, ""
}

func joinAuthors(authors []fb2Author) string {
	var out []string
	for _, a := range authors {
		var parts []string
		for _, p := range []string{a.LastName, a.FirstName, a.MiddleName} {
			if p = strings.TrimSpace(p); p != "" {
				parts = append(parts, p)
			}
		}
		if len(parts) == 0 {
			if nick := strings.TrimSpace(a.Nickname); nick != "" {
				parts = append(parts, nick)
			}
		}
		if len(parts) > 0 {
			out = append(out, strings.Join(parts, " "))
		}
	}
	return strings.Join(out, ", ")
}

func cleanText(s string) string {
	s = tagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
}

func attr(start xml.StartElement, name string) string {
	for _, a := range start.Attr {
		if strings.EqualFold(a.Name.Local, name) {
			return a.Value
		}
	}
	return ""
}

func escape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func decodeXMLText(data []byte) ([]byte, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	enc := ""
	if m := xmlEncodingRe.FindSubmatch(data); len(m) == 2 {
		enc = strings.ToLower(strings.TrimSpace(string(m[1])))
	}
	switch enc {
	case "", "utf-8", "utf8":
		if utf8.Valid(data) {
			return data, nil
		}
		out, err := charmap.Windows1251.NewDecoder().Bytes(data)
		if err != nil {
			return nil, fmt.Errorf("converter: decode windows-1251: %w", err)
		}
		return normalizeDeclaration(out), nil
	case "windows-1251", "cp1251", "win-1251":
		out, err := charmap.Windows1251.NewDecoder().Bytes(data)
		if err != nil {
			return nil, fmt.Errorf("converter: decode windows-1251: %w", err)
		}
		return normalizeDeclaration(out), nil
	case "koi8-r", "koi8r":
		out, err := charmap.KOI8R.NewDecoder().Bytes(data)
		if err != nil {
			return nil, fmt.Errorf("converter: decode koi8-r: %w", err)
		}
		return normalizeDeclaration(out), nil
	case "iso-8859-1", "latin1":
		out, err := charmap.ISO8859_1.NewDecoder().Bytes(data)
		if err != nil {
			return nil, fmt.Errorf("converter: decode latin1: %w", err)
		}
		return normalizeDeclaration(out), nil
	default:
		if utf8.Valid(data) {
			return data, nil
		}
		return nil, fmt.Errorf("converter: unsupported encoding %q", enc)
	}
}

func normalizeDeclaration(data []byte) []byte {
	return xmlEncodingRe.ReplaceAll(data, []byte(`encoding="utf-8"`))
}

func buildEPUB(book bookData) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mimeData := []byte("application/epub+zip")
	mimeHeader := &zip.FileHeader{
		Name:               "mimetype",
		Method:             zip.Store,
		CRC32:              crc32.ChecksumIEEE(mimeData),
		CompressedSize64:   uint64(len(mimeData)),
		UncompressedSize64: uint64(len(mimeData)),
	}
	mw, err := zw.CreateRaw(mimeHeader)
	if err != nil {
		return nil, err
	}
	if _, err := mw.Write(mimeData); err != nil {
		return nil, err
	}

	add := func(name, content string) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, content)
		return err
	}

	if err := add("META-INF/container.xml", `<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`); err != nil {
		return nil, err
	}
	if err := add("OEBPS/style.css", `body { font-family: serif; line-height: 1.5; margin: 1em; }
h1, h2, h3 { font-family: sans-serif; }
p { margin: 0.6em 0; text-indent: 1.2em; }
p.empty-line { text-indent: 0; height: 1em; }
p.verse { text-indent: 0; margin-left: 2em; }
p.text-author { text-indent: 0; text-align: right; font-style: italic; }
blockquote { margin: 1em 2em; }
.cover { text-align: center; margin: 0; padding: 0; }
.cover img { max-width: 100%; height: auto; }
`); err != nil {
		return nil, err
	}

	coverName := ""
	coverMIME := ""
	if len(book.Cover) > 0 {
		ext := coverExt(book.CoverMIME)
		coverName = "cover" + ext
		coverMIME = strings.TrimSpace(strings.Split(book.CoverMIME, ";")[0])
		if coverMIME == "" {
			coverMIME = mime.TypeByExtension(ext)
		}
		if coverMIME == "" {
			coverMIME = "image/jpeg"
		}
		w, err := zw.Create("OEBPS/" + coverName)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(book.Cover); err != nil {
			return nil, err
		}
		if err := add("OEBPS/cover.xhtml", xhtmlDocument("Cover", `<div class="cover"><img src="`+coverName+`" alt="Cover"/></div>`)); err != nil {
			return nil, err
		}
	}

	manifest := []string{
		`<item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/>`,
		`<item id="css" href="style.css" media-type="text/css"/>`,
	}
	spine := []string{}
	if coverName != "" {
		manifest = append(manifest,
			`<item id="cover-image" href="`+coverName+`" media-type="`+escape(coverMIME)+`"/>`,
			`<item id="cover" href="cover.xhtml" media-type="application/xhtml+xml"/>`)
		spine = append(spine, `<itemref idref="cover" linear="no"/>`)
	}
	for i, ch := range book.Chapters {
		name := fmt.Sprintf("chap%d.xhtml", i+1)
		manifest = append(manifest, fmt.Sprintf(`<item id="chap%d" href="%s" media-type="application/xhtml+xml"/>`, i+1, name))
		if err := add("OEBPS/"+name, xhtmlDocument(ch.Title, ch.Body)); err != nil {
			return nil, err
		}
		spine = append(spine, fmt.Sprintf(`<itemref idref="chap%d"/>`, i+1))
	}
	if err := add("OEBPS/toc.ncx", buildNCX(book)); err != nil {
		return nil, err
	}

	description := ""
	if book.Description != "" {
		description = "\n    <dc:description>" + escape(book.Description) + "</dc:description>"
	}
	coverMeta := ""
	guide := ""
	if coverName != "" {
		coverMeta = "\n    <meta name=\"cover\" content=\"cover-image\"/>"
		guide = "\n  <guide>\n    <reference type=\"cover\" title=\"Cover\" href=\"cover.xhtml\"/>\n  </guide>"
	}
	opf := `<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://www.idpf.org/2007/opf" unique-identifier="bookid" version="2.0">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf">
    <dc:title>` + escape(book.Title) + `</dc:title>
    <dc:creator opf:role="aut">` + escape(book.Authors) + `</dc:creator>
    <dc:language>` + escape(book.Lang) + `</dc:language>
    <dc:identifier id="bookid">` + escape(book.UID) + `</dc:identifier>` + description + coverMeta + `
  </metadata>
  <manifest>
    ` + strings.Join(manifest, "\n    ") + `
  </manifest>
  <spine toc="ncx">
    ` + strings.Join(spine, "\n    ") + `
  </spine>` + guide + `
</package>`
	if err := add("OEBPS/content.opf", opf); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func buildNCX(book bookData) string {
	var nav strings.Builder
	order := 1
	if len(book.Cover) > 0 {
		nav.WriteString(fmt.Sprintf(`<navPoint id="nav-cover" playOrder="%d"><navLabel><text>Cover</text></navLabel><content src="cover.xhtml"/></navPoint>`+"\n", order))
		order++
	}
	for i, entry := range book.TOC {
		fragment := entry.Fragment
		if fragment == "" {
			fragment = fmt.Sprintf("#top-%d", i+1)
		}
		if strings.HasPrefix(fragment, "#") {
			fragment = fmt.Sprintf("chap%d.xhtml%s", entry.Chapter+1, fragment)
		}
		nav.WriteString(fmt.Sprintf(`<navPoint id="nav-%d" playOrder="%d"><navLabel><text>%s</text></navLabel><content src="%s"/></navPoint>`+"\n",
			i+1, order, escape(entry.Title), escape(fragment)))
		order++
	}
	return `<?xml version="1.0" encoding="utf-8"?>
<ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1">
  <head>
    <meta name="dtb:uid" content="` + escape(book.UID) + `"/>
    <meta name="dtb:depth" content="1"/>
    <meta name="dtb:totalPageCount" content="0"/>
    <meta name="dtb:maxPageNumber" content="0"/>
  </head>
  <docTitle><text>` + escape(book.Title) + `</text></docTitle>
  <navMap>
    ` + nav.String() + `
  </navMap>
</ncx>`
}

func xhtmlDocument(title, body string) string {
	return `<?xml version="1.0" encoding="utf-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml">
<head><title>` + escape(title) + `</title><link rel="stylesheet" type="text/css" href="style.css"/></head>
<body>
` + body + `
</body>
</html>`
}

func coverExt(mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0])) {
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/svg+xml":
		return ".svg"
	case "image/webp":
		return ".webp"
	default:
		return ".jpg"
	}
}

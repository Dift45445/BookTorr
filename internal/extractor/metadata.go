package extractor

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/bodgit/sevenzip"
	"golang.org/x/text/encoding/charmap"
)

// Metadata is book information extracted from an FB2 or EPUB file.
type Metadata struct {
	Title       string
	Authors     string
	Annotation  string
	Publisher   string
	City        string
	PubYear     string
	ISBN        string
	Translators string
	Cover       []byte
	CoverMIME   string
}

var (
	xmlEncodingRe = regexp.MustCompile(`(?i)encoding\s*=\s*["']([^"']+)["']`)
	htmlTagRe     = regexp.MustCompile(`(?s)<[^>]*>`)
	spaceRe       = regexp.MustCompile(`[ \t\r\f\v]+`)
)

// ExtractCoverFromArchiveReader extracts only the cover image from a ZIP or 7z
// archive without writing the whole book to disk. It mirrors the entry
// selection of ExtractBookFromArchiveReader but keeps the work in memory.
func ExtractCoverFromArchiveReader(archive io.ReaderAt, size int64, archiveName, fileName, ext string) ([]byte, error) {
	ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	if ext == "" {
		return nil, errors.New("cover: empty book extension")
	}
	if archive == nil || size <= 0 {
		return nil, errors.New("cover: empty archive")
	}

	zr, err := zip.NewReader(archive, size)
	if err == nil {
		entry := findBookEntry(zr, fileName, ext)
		if entry == nil {
			return nil, fmt.Errorf("cover: %q (*.%s) not found in zip", fileName, ext)
		}
		rc, err := entry.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		data, err := io.ReadAll(rc)
		if err != nil {
			return nil, err
		}
		return coverFromBookBytes(data, ext)
	}

	zr7, err := sevenzip.NewReader(archive, size)
	if err == nil {
		entry := find7zBookEntry(zr7, fileName, ext)
		if entry == nil {
			return nil, fmt.Errorf("cover: %q (*.%s) not found in 7z", fileName, ext)
		}
		rc, err := entry.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		data, err := io.ReadAll(rc)
		if err != nil {
			return nil, err
		}
		return coverFromBookBytes(data, ext)
	}

	return nil, fmt.Errorf("cover: unsupported archive format")
}

// coverFromBookBytes parses cover bytes from an already-read fb2/epub document.
func coverFromBookBytes(data []byte, ext string) ([]byte, error) {
	switch ext {
	case "fb2":
		meta, err := ParseFB2(data)
		if err != nil {
			return nil, err
		}
		return meta.Cover, nil
	case "epub":
		meta, err := ParseEPUB(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, err
		}
		return meta.Cover, nil
	default:
		return nil, nil
	}
}

var (
	fb2CoverpageRe = regexp.MustCompile(`(?is)<coverpage\b[^>]*>.*?</coverpage>`)
	fb2HrefRe      = regexp.MustCompile(`(?i)\b(?:l|xlink)?:?\bhref\s*=\s*["']([^"']+)["']`)
)

// fb2CoverHref extracts the cover image reference from raw FB2 data, tolerant
// to l:href / xlink:href / href attribute spellings, leading "#" and case.
func fb2CoverHref(data []byte) string {
	m := fb2CoverpageRe.Find(data)
	if m == nil {
		return ""
	}
	href := fb2HrefRe.FindSubmatch(m)
	if len(href) < 2 {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSpace(string(href[1])), "#")
}

// ParseFB2 extracts metadata and the cover from FB2 data. Both UTF-8 and
// windows-1251 (and a few other legacy single-byte encodings) are supported.
func ParseFB2(data []byte) (*Metadata, error) {
	decoded, err := decodeXMLText(data)
	if err != nil {
		return nil, err
	}

	var doc fb2Document
	dec := xml.NewDecoder(bytes.NewReader(decoded))
	dec.Strict = false
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("fb2: decode xml: %w", err)
	}

	ti := doc.Description.TitleInfo
	meta := &Metadata{
		Title:       strings.TrimSpace(ti.BookTitle),
		Authors:     joinFB2Authors(ti.Authors),
		Translators: joinFB2Authors(ti.Translators),
		Publisher:   strings.TrimSpace(doc.Description.PublishInfo.Publisher),
		City:        strings.TrimSpace(doc.Description.PublishInfo.City),
		PubYear:     strings.TrimSpace(doc.Description.PublishInfo.Year),
		ISBN:        strings.TrimSpace(doc.Description.PublishInfo.ISBN),
	}
	if len(ti.Annotation.P) > 0 {
		meta.Annotation = strings.Join(cleanTextParts(ti.Annotation.P), "\n\n")
	} else if ti.Annotation.InnerXML != "" {
		meta.Annotation = stripTags(ti.Annotation.InnerXML)
	}

	href := strings.TrimSpace(ti.Coverpage.Image.Href)
	if href == "" {
		href = fb2CoverHref(decoded)
	}
	href = strings.TrimPrefix(href, "#")
	if href != "" {
		for _, bin := range doc.Binaries {
			if !strings.EqualFold(strings.TrimSpace(bin.ID), href) {
				continue
			}
			raw := strings.Join(strings.Fields(bin.Data), "")
			cover, err := base64.StdEncoding.DecodeString(raw)
			if err == nil && len(cover) > 0 {
				meta.Cover = cover
				meta.CoverMIME = strings.TrimSpace(bin.ContentType)
				if meta.CoverMIME == "" {
					meta.CoverMIME = http.DetectContentType(cover)
				}
			}
			break
		}
	}
	if len(meta.Cover) == 0 {
		for _, bin := range doc.Binaries {
			ct := strings.ToLower(strings.TrimSpace(bin.ContentType))
			if !strings.HasPrefix(ct, "image/") {
				continue
			}
			raw := strings.Join(strings.Fields(bin.Data), "")
			cover, err := base64.StdEncoding.DecodeString(raw)
			if err == nil && len(cover) > 0 {
				meta.Cover = cover
				meta.CoverMIME = ct
				break
			}
		}
	}
	return meta, nil
}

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
			Authors     []fb2Author `xml:"author"`
			Translators []fb2Author `xml:"translator"`
			BookTitle   string      `xml:"book-title"`
			Annotation  struct {
				P        []string `xml:"p"`
				InnerXML string   `xml:",innerxml"`
			} `xml:"annotation"`
			Coverpage struct {
				Image struct {
					Href string `xml:"href,attr"`
				} `xml:"image"`
			} `xml:"coverpage"`
		} `xml:"title-info"`
		PublishInfo struct {
			Publisher string `xml:"publisher"`
			City      string `xml:"city"`
			Year      string `xml:"year"`
			ISBN      string `xml:"isbn"`
		} `xml:"publish-info"`
	} `xml:"description"`
	Binaries []struct {
		ID          string `xml:"id,attr"`
		ContentType string `xml:"content-type,attr"`
		Data        string `xml:",chardata"`
	} `xml:"binary"`
}

func joinFB2Authors(authors []fb2Author) string {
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

func cleanTextParts(parts []string) []string {
	var out []string
	for _, p := range parts {
		p = stripTags(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ParseEPUB extracts metadata and the cover image from an EPUB container.
func ParseEPUB(r io.ReaderAt, size int64) (*Metadata, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("epub: open zip: %w", err)
	}

	opfPath, err := epubOPFPath(zr)
	if err != nil {
		return nil, err
	}
	opfFile := findZipFile(zr, opfPath)
	if opfFile == nil {
		return nil, fmt.Errorf("epub: package document %q not found", opfPath)
	}
	opfData, err := readZipFile(opfFile)
	if err != nil {
		return nil, err
	}

	var pkg opfPackage
	dec := xml.NewDecoder(bytes.NewReader(opfData))
	dec.Strict = false
	if err := dec.Decode(&pkg); err != nil {
		return nil, fmt.Errorf("epub: decode opf: %w", err)
	}

	meta := &Metadata{
		Title:      strings.TrimSpace(pkg.Metadata.Title),
		Authors:    strings.Join(cleanTextParts(pkg.Metadata.Creators), ", "),
		Annotation: stripTags(pkg.Metadata.Description),
	}

	coverID := ""
	for _, m := range pkg.Metadata.Meta {
		if strings.EqualFold(strings.TrimSpace(m.Name), "cover") {
			coverID = strings.TrimSpace(m.Content)
			break
		}
	}

	baseDir := path.Dir(opfPath)
	var coverHref, coverMIME string
	for _, item := range pkg.Manifest.Items {
		if coverID != "" && item.ID == coverID {
			coverHref, coverMIME = item.Href, item.MediaType
			break
		}
		if coverHref == "" && strings.Contains(item.Properties, "cover-image") {
			coverHref, coverMIME = item.Href, item.MediaType
		}
	}
	if coverHref != "" {
		coverPath := resolveZipPath(baseDir, coverHref)
		if f := findZipFile(zr, coverPath); f != nil {
			if data, err := readZipFile(f); err == nil && len(data) > 0 {
				meta.Cover = data
				meta.CoverMIME = coverMIME
				if meta.CoverMIME == "" {
					meta.CoverMIME = http.DetectContentType(data)
				}
			}
		}
	}
	return meta, nil
}

type opfPackage struct {
	Metadata struct {
		Title       string   `xml:"title"`
		Creators    []string `xml:"creator"`
		Description string   `xml:"description"`
		Meta        []struct {
			Name    string `xml:"name,attr"`
			Content string `xml:"content,attr"`
		} `xml:"meta"`
	} `xml:"metadata"`
	Manifest struct {
		Items []struct {
			ID         string `xml:"id,attr"`
			Href       string `xml:"href,attr"`
			MediaType  string `xml:"media-type,attr"`
			Properties string `xml:"properties,attr"`
		} `xml:"item"`
	} `xml:"manifest"`
}

func epubOPFPath(zr *zip.Reader) (string, error) {
	container := findZipFile(zr, "META-INF/container.xml")
	if container == nil {
		return "", fmt.Errorf("epub: META-INF/container.xml not found")
	}
	data, err := readZipFile(container)
	if err != nil {
		return "", err
	}
	var c struct {
		Rootfiles []struct {
			FullPath string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if err := xml.Unmarshal(data, &c); err != nil {
		return "", fmt.Errorf("epub: decode container.xml: %w", err)
	}
	if len(c.Rootfiles) == 0 || c.Rootfiles[0].FullPath == "" {
		return "", fmt.Errorf("epub: no rootfile in container.xml")
	}
	return c.Rootfiles[0].FullPath, nil
}

func findZipFile(zr *zip.Reader, name string) *zip.File {
	clean := strings.TrimPrefix(path.Clean("/"+filepathToSlash(name)), "/")
	for _, f := range zr.File {
		if strings.EqualFold(filepathToSlash(f.Name), clean) {
			return f
		}
	}
	return nil
}

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

func resolveZipPath(baseDir, href string) string {
	if baseDir == "." || baseDir == "" {
		return path.Clean(href)
	}
	return path.Join(baseDir, href)
}

func filepathToSlash(p string) string {
	return strings.ReplaceAll(p, `\`, "/")
}

// decodeXMLText converts legacy single-byte XML documents to UTF-8.
func decodeXMLText(data []byte) ([]byte, error) {
	// Strip a UTF-8 BOM if present.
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
		// No declaration and not valid UTF-8: assume windows-1251.
		out, err := charmap.Windows1251.NewDecoder().Bytes(data)
		if err != nil {
			return nil, fmt.Errorf("fb2: decode windows-1251: %w", err)
		}
		return out, nil
	case "windows-1251", "cp1251", "win-1251":
		out, err := charmap.Windows1251.NewDecoder().Bytes(data)
		if err != nil {
			return nil, fmt.Errorf("fb2: decode windows-1251: %w", err)
		}
		return normalizeDeclarationEncoding(out), nil
	case "koi8-r", "koi8r":
		out, err := charmap.KOI8R.NewDecoder().Bytes(data)
		if err != nil {
			return nil, fmt.Errorf("fb2: decode koi8-r: %w", err)
		}
		return normalizeDeclarationEncoding(out), nil
	case "iso-8859-1", "latin1":
		out, err := charmap.ISO8859_1.NewDecoder().Bytes(data)
		if err != nil {
			return nil, fmt.Errorf("fb2: decode latin1: %w", err)
		}
		return normalizeDeclarationEncoding(out), nil
	default:
		if utf8.Valid(data) {
			return data, nil
		}
		return nil, fmt.Errorf("fb2: unsupported encoding %q", enc)
	}
}

// normalizeDeclarationEncoding rewrites the XML declaration after transcoding
// to UTF-8, so that encoding/xml does not try to decode it a second time.
func normalizeDeclarationEncoding(data []byte) []byte {
	return xmlEncodingRe.ReplaceAll(data, []byte(`encoding="utf-8"`))
}

// stripTags removes markup and normalizes whitespace.
func stripTags(s string) string {
	s = htmlTagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\r", "")
	s = spaceRe.ReplaceAllString(s, " ")
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	var out []string
	for _, l := range lines {
		if l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

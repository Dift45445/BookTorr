// Package booktext extracts chapter titles and plain text from FB2 and EPUB
// files for the MCP tools.
package booktext

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"os"
	"path"
	"regexp"
	"strings"

	"booktorr/internal/converter"
)

type Chapter struct {
	Index int    `json:"index"`
	Title string `json:"title"`
	Text  string `json:"text,omitempty"`
}

var (
	tagRe       = regexp.MustCompile(`(?s)<[^>]*>`)
	spaceRe     = regexp.MustCompile(`[ \t\r\f\v]+`)
	paragraphRe = regexp.MustCompile(`(?i)<br\s*/?>|</p>|</div>|</blockquote>|</h[1-6]>`)
)

func ParseFile(filePath, ext string) ([]Chapter, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	if ext == "" {
		ext = strings.ToLower(strings.TrimPrefix(path.Ext(filePath), "."))
	}
	switch ext {
	case "fb2":
		epub, err := converter.ConvertFB2(data)
		if err != nil {
			return nil, err
		}
		return ParseEPUB(epub)
	case "epub":
		return ParseEPUB(data)
	default:
		return nil, fmt.Errorf("booktext: unsupported format %q", ext)
	}
}

func ParseEPUB(data []byte) ([]Chapter, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("booktext: open epub: %w", err)
	}
	containerData, err := readZip(zr, "META-INF/container.xml")
	if err != nil {
		return nil, err
	}
	var container struct {
		Rootfiles []struct {
			FullPath string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if err := xml.Unmarshal(containerData, &container); err != nil {
		return nil, fmt.Errorf("booktext: parse container: %w", err)
	}
	if len(container.Rootfiles) == 0 || strings.TrimSpace(container.Rootfiles[0].FullPath) == "" {
		return nil, fmt.Errorf("booktext: no OPF rootfile")
	}
	opfPath := path.Clean(container.Rootfiles[0].FullPath)
	opfData, err := readZip(zr, opfPath)
	if err != nil {
		return nil, err
	}
	var opf struct {
		Manifest struct {
			Items []struct {
				ID         string `xml:"id,attr"`
				Href       string `xml:"href,attr"`
				MediaType  string `xml:"media-type,attr"`
				Properties string `xml:"properties,attr"`
			} `xml:"item"`
		} `xml:"manifest"`
		Spine struct {
			ItemRefs []struct {
				IDRef  string `xml:"idref,attr"`
				Linear string `xml:"linear,attr"`
			} `xml:"itemref"`
		} `xml:"spine"`
	}
	if err := xml.Unmarshal(opfData, &opf); err != nil {
		return nil, fmt.Errorf("booktext: parse OPF: %w", err)
	}
	manifest := make(map[string]string)
	for _, item := range opf.Manifest.Items {
		if strings.Contains(strings.ToLower(item.MediaType), "xhtml") ||
			strings.HasSuffix(strings.ToLower(item.Href), ".xhtml") ||
			strings.HasSuffix(strings.ToLower(item.Href), ".html") {
			manifest[item.ID] = path.Join(path.Dir(opfPath), item.Href)
		}
	}
	tocTitles := map[string]string{}
	if ncxData, err := readZip(zr, path.Join(path.Dir(opfPath), "toc.ncx")); err == nil {
		tocTitles = parseNCX(ncxData, path.Dir(opfPath))
	}

	var chapters []Chapter
	for _, ref := range opf.Spine.ItemRefs {
		href, ok := manifest[ref.IDRef]
		if !ok {
			continue
		}
		href = path.Clean(href)
		body, err := readZip(zr, href)
		if err != nil {
			continue
		}
		title := tocTitles[href]
		if title == "" {
			title = extractTitle(body)
		}
		text := htmlText(body)
		if strings.TrimSpace(text) == "" {
			continue
		}
		if title == "" {
			title = fmt.Sprintf("Chapter %d", len(chapters)+1)
		}
		chapters = append(chapters, Chapter{
			Index: len(chapters) + 1,
			Title: title,
			Text:  text,
		})
	}
	if len(chapters) == 0 {
		return nil, fmt.Errorf("booktext: no readable chapters")
	}
	return chapters, nil
}

func parseNCX(data []byte, baseDir string) map[string]string {
	type navPoint struct {
		Label struct {
			Text string `xml:"text"`
		} `xml:"navLabel"`
		Content struct {
			Src string `xml:"src,attr"`
		} `xml:"content"`
		Children []navPoint `xml:"navPoint"`
	}
	var ncx struct {
		NavMap struct {
			Points []navPoint `xml:"navPoint"`
		} `xml:"navMap"`
	}
	if err := xml.Unmarshal(data, &ncx); err != nil {
		return nil
	}
	out := make(map[string]string)
	var walk func([]navPoint)
	walk = func(points []navPoint) {
		for _, p := range points {
			src := strings.TrimSpace(p.Content.Src)
			if src != "" {
				src = strings.SplitN(src, "#", 2)[0]
				file := path.Clean(path.Join(baseDir, src))
				title := strings.TrimSpace(spaceRe.ReplaceAllString(p.Label.Text, " "))
				if title != "" {
					if _, exists := out[file]; !exists {
						out[file] = title
					}
				}
			}
			walk(p.Children)
		}
	}
	walk(ncx.NavMap.Points)
	return out
}

func extractTitle(data []byte) string {
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`(?is)<h1[^>]*>(.*?)</h1>`),
		regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`),
	} {
		if m := re.FindSubmatch(data); len(m) == 2 {
			title := strings.TrimSpace(html.UnescapeString(tagRe.ReplaceAllString(string(m[1]), " ")))
			if title != "" && !strings.EqualFold(title, "Cover") {
				return title
			}
		}
	}
	return ""
}

func htmlText(data []byte) string {
	s := paragraphRe.ReplaceAllString(string(data), "\n")
	s = tagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(spaceRe.ReplaceAllString(line, " "))
		if line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

func readZip(zr *zip.Reader, name string) ([]byte, error) {
	name = path.Clean(name)
	for _, f := range zr.File {
		if path.Clean(f.Name) != name {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer r.Close()
		return io.ReadAll(r)
	}
	return nil, fmt.Errorf("booktext: %s not found", name)
}

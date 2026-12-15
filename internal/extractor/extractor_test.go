package extractor

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

func fb2XML(encoding, title string, cover []byte) string {
	coverpage := ""
	binary := ""
	if cover != nil {
		coverpage = `
      <coverpage><image l:href="#cover.jpg"/></coverpage>`
		binary = fmt.Sprintf(`
  <binary id="cover.jpg" content-type="image/jpeg">%s</binary>`,
			base64.StdEncoding.EncodeToString(cover))
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="%s"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0" xmlns:l="http://www.w3.org/1999/xlink">
  <description>
    <title-info>
      <author>
        <first-name>Лев</first-name>
        <middle-name>Николаевич</middle-name>
        <last-name>Толстой</last-name>
      </author>
      <author>
        <nickname>Брат</nickname>
      </author>
      <book-title>%s</book-title>
      <annotation><p>Первая строка.</p><p>Вторая строка.</p></annotation>%s
    </title-info>
  </description>
  <body><section><p>Текст книги.</p></section></body>%s
</FictionBook>`, encoding, title, coverpage, binary)
}

func TestParseFB2UTF8(t *testing.T) {
	cover := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x01, 0x02, 0x03}
	meta, err := ParseFB2([]byte(fb2XML("utf-8", "Война и мир", cover)))
	if err != nil {
		t.Fatalf("ParseFB2: %v", err)
	}
	if meta.Title != "Война и мир" {
		t.Errorf("title = %q", meta.Title)
	}
	if !strings.Contains(meta.Authors, "Толстой Лев Николаевич") {
		t.Errorf("authors = %q", meta.Authors)
	}
	if !strings.Contains(meta.Authors, "Брат") {
		t.Errorf("nickname author missing: %q", meta.Authors)
	}
	if !strings.Contains(meta.Annotation, "Первая строка.") || !strings.Contains(meta.Annotation, "Вторая строка.") {
		t.Errorf("annotation = %q", meta.Annotation)
	}
	if !bytes.Equal(meta.Cover, cover) {
		t.Errorf("cover mismatch: %v", meta.Cover)
	}
	if meta.CoverMIME != "image/jpeg" {
		t.Errorf("cover mime = %q", meta.CoverMIME)
	}
}

func TestParseFB2PublishInfoAndTranslator(t *testing.T) {
	data := []byte(`<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0">
  <description>
    <title-info>
      <author><first-name>John</first-name><last-name>Doe</last-name></author>
      <translator><first-name>Jane</first-name><last-name>Roe</last-name></translator>
      <book-title>Enriched</book-title>
    </title-info>
    <publish-info>
      <publisher>Publisher</publisher>
      <city>City</city>
      <year>2024</year>
      <isbn>978-1-2345-6789-0</isbn>
    </publish-info>
  </description>
  <body><section><p>text</p></section></body>
</FictionBook>`)
	meta, err := ParseFB2(data)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Publisher != "Publisher" || meta.City != "City" ||
		meta.PubYear != "2024" || meta.ISBN != "978-1-2345-6789-0" {
		t.Fatalf("publish info = %+v", meta)
	}
	if meta.Translators != "Roe Jane" {
		t.Fatalf("translators = %q", meta.Translators)
	}
}

func TestParseFB2CP1251(t *testing.T) {
	utf8XML := fb2XML("windows-1251", "Преступление и наказание", nil)
	cp1251, err := charmap.Windows1251.NewEncoder().Bytes([]byte(utf8XML))
	if err != nil {
		t.Fatal(err)
	}
	meta, err := ParseFB2(cp1251)
	if err != nil {
		t.Fatalf("ParseFB2 cp1251: %v", err)
	}
	if meta.Title != "Преступление и наказание" {
		t.Errorf("title = %q", meta.Title)
	}
	if !strings.Contains(meta.Authors, "Толстой") {
		t.Errorf("authors = %q", meta.Authors)
	}
	if strings.Contains(meta.Title, "Ð") {
		t.Errorf("mojibake detected: %q", meta.Title)
	}
}

func TestParseFB2WithoutEncodingDeclaration(t *testing.T) {
	utf8XML := fb2XML("utf-8", "Книга без декларации", nil)
	utf8XML = strings.Replace(utf8XML, ` encoding="utf-8"`, "", 1)
	meta, err := ParseFB2([]byte(utf8XML))
	if err != nil {
		t.Fatalf("ParseFB2: %v", err)
	}
	if meta.Title != "Книга без декларации" {
		t.Errorf("title = %q", meta.Title)
	}
}

func buildEPUB(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	must := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprint(w, content); err != nil {
			t.Fatal(err)
		}
	}
	must("mimetype", "application/epub+zip")
	must("META-INF/container.xml", `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`)
	must("OEBPS/content.opf", `<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:title>Преступление и наказание</dc:title>
    <dc:creator>Фёдор Достоевский</dc:creator>
    <dc:description>&lt;p&gt;Роман о студенте.&lt;/p&gt;</dc:description>
    <meta name="cover" content="cover-img"/>
  </metadata>
  <manifest>
    <item id="cover-img" href="cover.jpg" media-type="image/jpeg"/>
    <item id="text" href="text.xhtml" media-type="application/xhtml+xml"/>
  </manifest>
  <spine><itemref idref="text"/></spine>
</package>`)
	must("OEBPS/text.xhtml", `<html><body><p>Hello</p></body></html>`)
	cover := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0xAA, 0xBB}
	w, err := zw.Create("OEBPS/cover.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(cover); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParseEPUB(t *testing.T) {
	data := buildEPUB(t)
	meta, err := ParseEPUB(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("ParseEPUB: %v", err)
	}
	if meta.Title != "Преступление и наказание" {
		t.Errorf("title = %q", meta.Title)
	}
	if !strings.Contains(meta.Authors, "Достоевский") {
		t.Errorf("authors = %q", meta.Authors)
	}
	if !strings.Contains(meta.Annotation, "Роман о студенте.") {
		t.Errorf("annotation = %q", meta.Annotation)
	}
	if len(meta.Cover) != 6 {
		t.Errorf("cover length = %d", len(meta.Cover))
	}
}

func TestExtractBookFromZipCP1251(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "f.fb2-000001-000010.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)

	cp1251, err := charmap.Windows1251.NewEncoder().Bytes([]byte(fb2XML("windows-1251", "Нужная книга", nil)))
	if err != nil {
		t.Fatal(err)
	}
	w, err := zw.Create("12345.fb2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(cp1251); err != nil {
		t.Fatal(err)
	}
	w, err = zw.Create("99999.fb2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprint(w, fb2XML("utf-8", "Другая книга", nil)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(dir, "shelf", "1_Нужная книга.fb2")
	meta, err := ExtractBookFromZip(zipPath, "12345", "fb2", dst)
	if err != nil {
		t.Fatalf("ExtractBookFromZip: %v", err)
	}
	if meta == nil || meta.Title != "Нужная книга" {
		t.Errorf("wrong metadata: %+v", meta)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, cp1251) {
		t.Error("extracted file differs from the zip entry")
	}
}

func find7z(t *testing.T) string {
	t.Helper()
	for _, candidate := range []string{`C:\Program Files\7-Zip\7z.exe`, "7z", "7za"} {
		if p, err := exec.LookPath(candidate); err == nil {
			return p
		}
	}
	t.Skip("7z executable not found")
	return ""
}

func TestExtractBookFrom7z(t *testing.T) {
	sevenZip := find7z(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "531325.fb2")
	content := []byte(fb2XML("utf-8", "Семь раз", nil))
	if err := os.WriteFile(source, content, 0o644); err != nil {
		t.Fatal(err)
	}

	archiveName := "f.fb2-529887-532451.7z"
	archive := filepath.Join(dir, archiveName)
	cmd := exec.Command(sevenZip, "a", "-t7z", "-mx=1", archiveName, "531325.fb2")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create 7z: %v\n%s", err, out)
	}

	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(dir, "shelf", "531325.fb2")
	meta, err := ExtractBookFromArchiveReader(f, info.Size(), archive, "531325", "fb2", dst)
	if err != nil {
		t.Fatalf("ExtractBookFromArchiveReader: %v", err)
	}
	if meta == nil || meta.Title != "Семь раз" {
		t.Fatalf("wrong metadata: %+v", meta)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Fatal("extracted file differs from the 7z entry")
	}
}

func TestExtractDirectFB2Zip(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "book.fb2.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("book.fb2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprint(w, fb2XML("utf-8", "Прямая книга", nil)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(dir, "shelf", "2_Прямая книга.fb2")
	meta, err := ExtractBookFromZip(zipPath, "", "fb2", dst)
	if err != nil {
		t.Fatalf("ExtractBookFromZip: %v", err)
	}
	if meta == nil || meta.Title != "Прямая книга" {
		t.Errorf("wrong metadata: %+v", meta)
	}
}

func TestCopyBookFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.fb2")
	if err := os.WriteFile(src, []byte(fb2XML("utf-8", "Копия", nil)), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "out", "copy.fb2")
	meta, err := CopyBookFile(src, dst)
	if err != nil {
		t.Fatalf("CopyBookFile: %v", err)
	}
	if meta == nil || meta.Title != "Копия" {
		t.Errorf("wrong metadata: %+v", meta)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatal(err)
	}
}

func TestSanitizeFilename(t *testing.T) {
	cases := map[string]string{
		`Автор: "Книга" / часть?`: "Автор_ _Книга_ _ часть_",
		"..":                      "book",
		"  .hidden.  ":            "hidden",
	}
	for in, want := range cases {
		if got := SanitizeFilename(in); got != want {
			t.Errorf("SanitizeFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMIMEForExt(t *testing.T) {
	if got := MIMEForExt(".fb2"); got != "application/x-fictionbook+xml" {
		t.Errorf("fb2 mime = %q", got)
	}
	if got := MIMEForExt("epub"); got != "application/epub+zip" {
		t.Errorf("epub mime = %q", got)
	}
	if got := MIMEForExt("azw3"); got != "application/vnd.amazon.ebook" {
		t.Errorf("azw3 mime = %q", got)
	}
	if got := MIMEForExt(".mobi"); got != "application/x-mobipocket-ebook" {
		t.Errorf("mobi mime = %q", got)
	}
	if got := MIMEForExt("djvu"); got != "image/vnd.djvu" {
		t.Errorf("djvu mime = %q", got)
	}
	if got := MIMEForExt("azw3"); got != "application/vnd.amazon.ebook" {
		t.Errorf("azw3 mime = %q", got)
	}
	if got := IsDownloadOnlyExt("azw3"); !got {
		t.Errorf("azw3 should be download-only")
	}
	if got := IsDownloadOnlyExt("mobi"); !got {
		t.Errorf("mobi should be download-only")
	}
	if got := IsDownloadOnlyExt("djvu"); !got {
		t.Errorf("djvu should be download-only")
	}
	if got := IsDownloadOnlyExt("fb2"); got {
		t.Errorf("fb2 should not be download-only")
	}
	if got := IsDownloadOnlyExt("epub"); got {
		t.Errorf("epub should not be download-only")
	}
}

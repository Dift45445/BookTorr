package converter

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"testing"
)

const testCoverPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

func TestConvertFB2CyrillicCoverAndTOC(t *testing.T) {
	fb2 := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0" xmlns:l="http://www.w3.org/1999/xlink">
  <description>
    <title-info>
      <author><first-name>Иван</first-name><last-name>Иванов</last-name></author>
      <book-title>Тестовая книга</book-title>
      <lang>ru</lang>
      <annotation><p>Краткое описание.</p></annotation>
      <coverpage><image l:href="#cover.png"/></coverpage>
    </title-info>
  </description>
  <body>
    <section>
      <title><p>Глава первая</p></title>
      <p>Привет, мир!</p>
      <p>Это <strong>тест</strong>.</p>
    </section>
    <section>
      <title><p>Глава вторая</p></title>
      <p>Конец.</p>
    </section>
  </body>
  <binary id="cover.png" content-type="image/png">%s</binary>
</FictionBook>`, testCoverPNG)

	data, err := ConvertFB2([]byte(fb2))
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) < 7 {
		t.Fatalf("epub entries = %d", len(zr.File))
	}
	if zr.File[0].Name != "mimetype" || zr.File[0].Method != zip.Store {
		t.Fatalf("first entry = %s method=%d", zr.File[0].Name, zr.File[0].Method)
	}
	if zr.File[0].Flags&0x8 != 0 || len(zr.File[0].Extra) != 0 {
		t.Fatalf("mimetype entry has descriptor/extra: flags=%x extra=%x", zr.File[0].Flags, zr.File[0].Extra)
	}
	if got := readZip(t, zr, "mimetype"); got != "application/epub+zip" {
		t.Fatalf("mimetype = %q", got)
	}
	for _, name := range []string{
		"META-INF/container.xml", "OEBPS/content.opf", "OEBPS/toc.ncx",
		"OEBPS/cover.xhtml", "OEBPS/cover.png", "OEBPS/chap1.xhtml", "OEBPS/chap2.xhtml",
	} {
		if findZip(zr, name) == nil {
			t.Errorf("missing %s", name)
		}
	}

	opf := readZip(t, zr, "OEBPS/content.opf")
	for _, want := range []string{
		"<dc:title>Тестовая книга</dc:title>",
		"<dc:creator opf:role=\"aut\">Иванов Иван</dc:creator>",
		"<dc:language>ru</dc:language>",
		`id="cover-image" href="cover.png" media-type="image/png"`,
	} {
		if !strings.Contains(opf, want) {
			t.Errorf("opf missing %q", want)
		}
	}
	ncx := readZip(t, zr, "OEBPS/toc.ncx")
	for _, want := range []string{
		"<text>Глава первая</text>", `src="chap1.xhtml#sec-0"`,
		"<text>Глава вторая</text>", `src="chap2.xhtml#sec-1"`,
	} {
		if !strings.Contains(ncx, want) {
			t.Errorf("ncx missing %q", want)
		}
	}

	ch1 := readZip(t, zr, "OEBPS/chap1.xhtml")
	for _, want := range []string{
		`<h1 id="sec-0">Глава первая</h1>`,
		"Привет, мир!", "<strong>тест</strong>",
	} {
		if !strings.Contains(ch1, want) {
			t.Errorf("chapter missing %q", want)
		}
	}
	cover := []byte(readZip(t, zr, "OEBPS/cover.png"))
	wantCover, _ := base64.StdEncoding.DecodeString(testCoverPNG)
	if !bytes.Equal(cover, wantCover) {
		t.Errorf("cover bytes differ: %d != %d", len(cover), len(wantCover))
	}

	for _, name := range []string{
		"META-INF/container.xml", "OEBPS/content.opf", "OEBPS/toc.ncx",
		"OEBPS/cover.xhtml", "OEBPS/chap1.xhtml", "OEBPS/chap2.xhtml",
	} {
		content := readZip(t, zr, name)
		dec := xml.NewDecoder(strings.NewReader(content))
		for {
			_, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Errorf("%s is not valid XML: %v", name, err)
				break
			}
		}
	}
}

func TestConvertFB2WithoutCover(t *testing.T) {
	data, err := ConvertFB2([]byte(`<FictionBook><description><title-info>
<book-title>No Cover</book-title></title-info>
</description><body><p>Text</p></body></FictionBook>`))
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if findZip(zr, "OEBPS/cover.xhtml") != nil {
		t.Fatal("unexpected cover.xhtml")
	}
	opf := readZip(t, zr, "OEBPS/content.opf")
	if strings.Contains(opf, `name="cover"`) || strings.Contains(opf, "<guide>") {
		t.Fatalf("cover metadata present without cover:\n%s", opf)
	}
}

func readZip(t *testing.T, zr *zip.Reader, name string) string {
	t.Helper()
	f := findZip(zr, name)
	if f == nil {
		t.Fatalf("missing %s", name)
	}
	r, err := f.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func findZip(zr *zip.Reader, name string) *zip.File {
	for _, f := range zr.File {
		if f.Name == name {
			return f
		}
	}
	return nil
}

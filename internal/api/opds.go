package api

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"booktorr/internal/db"
)

const (
	opdsNavType  = "application/atom+xml;profile=opds-catalog;kind=navigation"
	opdsAcqType  = "application/atom+xml;profile=opds-catalog;kind=acquisition"
	opdsRelAcq   = "http://opds-spec.org/acquisition"
	opdsRelImg   = "http://opds-spec.org/image"
	opdsRelThumb = "http://opds-spec.org/thumbnail"
)

type opdsLink struct {
	Rel   string `xml:"rel,attr,omitempty"`
	Href  string `xml:"href,attr"`
	Type  string `xml:"type,attr,omitempty"`
	Title string `xml:"title,attr,omitempty"`
}

type opdsAuthor struct {
	Name string `xml:"name"`
}

type opdsCategory struct {
	Term  string `xml:"term,attr"`
	Label string `xml:"label,attr,omitempty"`
}

type opdsContent struct {
	Type string `xml:"type,attr,omitempty"`
	Text string `xml:",chardata"`
}

type opdsEntry struct {
	Title    string         `xml:"title"`
	ID       string         `xml:"id"`
	Updated  string         `xml:"updated"`
	Author   *opdsAuthor    `xml:"author,omitempty"`
	Summary  string         `xml:"summary,omitempty"`
	Content  *opdsContent   `xml:"content,omitempty"`
	Links    []opdsLink     `xml:"link"`
	Category []opdsCategory `xml:"category,omitempty"`
}

type opdsFeed struct {
	XMLName xml.Name    `xml:"feed"`
	Xmlns   string      `xml:"xmlns,attr"`
	ID      string      `xml:"id"`
	Title   string      `xml:"title"`
	Updated string      `xml:"updated"`
	Author  *opdsAuthor `xml:"author"`
	Links   []opdsLink  `xml:"link"`
	Entries []opdsEntry `xml:"entry"`
}

func (s *Server) handleOPDSRoot(w http.ResponseWriter, r *http.Request) {
	base := requestBaseURL(r)
	entries := []opdsEntry{
		opdsNavEntry("Моя полка", base+"/opds/shelf", "Скачанные книги и офлайн-аудио"),
		opdsNavEntry("Все книги", base+"/opds/books", "Весь проиндексированный каталог"),
		opdsNavEntry("Аудиокниги", base+"/opds/audio", "Аудиокниги и радиоспектакли"),
		opdsNavEntry("По раздачам", base+"/opds/torrents", "Каталог по торрент-раздачам"),
		opdsNavEntry("Жанры", base+"/opds/genres", "Книги по жанрам"),
		opdsNavEntry("Авторы", base+"/opds/authors", "Книги по авторам"),
		opdsNavEntry("Серии", base+"/opds/series", "Книги по сериям"),
		opdsNavEntry("Поиск", base+"/opds/search", "Поиск книг по названию и автору"),
	}
	feed := opdsFeed{
		Xmlns: "http://www.w3.org/2005/Atom", ID: "tag:booktorr,root",
		Title: "BookTorr", Updated: nowRFC3339(), Author: &opdsAuthor{Name: "BookTorr"},
		Entries: entries,
		Links: []opdsLink{
			{Rel: "self", Href: base + "/opds", Type: opdsNavType},
			{Rel: "start", Href: base + "/opds", Type: opdsNavType},
			// Readers look for a direct search endpoint, so advertise both the
			// OpenSearch description and a ready-to-use Atom template.
			{Rel: "search", Href: base + "/opds/search?q={searchTerms}", Type: opdsAcqType},
			{Rel: "search", Href: base + "/opds/opensearch.xml", Type: "application/opensearchdescription+xml"},
		},
	}
	writeOPDS(w, opdsNavType, feed)
}

func (s *Server) handleOPDSOpenSearch(w http.ResponseWriter, r *http.Request) {
	base := requestBaseURL(r)
	w.Header().Set("Content-Type", "application/opensearchdescription+xml; charset=utf-8")
	fmt.Fprint(w, xml.Header)
	fmt.Fprintf(w, `<OpenSearchDescription xmlns="http://a9.com/-/spec/opensearch/1.1/">
  <ShortName>BookTorr</ShortName>
  <Description>Поиск книг в каталоге BookTorr</Description>
  <InputEncoding>UTF-8</InputEncoding>
  <OutputEncoding>UTF-8</OutputEncoding>
  <Url type="%s" template="%s/opds/search?q={searchTerms}"/>
</OpenSearchDescription>`, opdsAcqType, xmlEscape(base))
}

func (s *Server) handleOPDSSearch(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	// Different readers use different parameter names for the same query.
	q := strings.TrimSpace(qs.Get("q"))
	if q == "" {
		q = strings.TrimSpace(qs.Get("searchTerms"))
	}
	if q == "" {
		q = strings.TrimSpace(qs.Get("search"))
	}
	page := parseIntDefault(qs.Get("page"), 1)

	if q == "" {
		// An empty query is a valid request from readers that open the search
		// screen first: return an empty acquisition feed instead of everything.
		s.writeOPDSAcquisition(w, r, "Поиск", "/opds/search", nil, 0, page)
		return
	}

	books, total, err := s.DB.SearchBooksAdvanced(db.SearchParams{
		Query: q, Page: page, PageSize: 50, Sort: "relevance",
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeOPDSAcquisition(w, r, "Поиск: "+q, "/opds/search?q="+url.QueryEscape(q), books, total, page)
}

func (s *Server) handleOPDSShelf(w http.ResponseWriter, r *http.Request) {
	items, err := s.DB.ListShelf()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	base := requestBaseURL(r)
	feed := s.newOPDSFeed("Моя полка", base+"/opds/shelf", opdsAcqType)
	for i := range items {
		item := &items[i]
		s.attachLiveSources(&item.Book)
		entry := s.bookOPDSEntry(item.Book, base)
		if item.Annotation != "" {
			entry.Summary = item.Annotation
		}
		if item.HasCover {
			entry.Links = append(entry.Links, opdsLink{
				Rel: opdsRelImg, Href: fmt.Sprintf("%s/api/shelf/%d/cover", base, item.ID),
				Type: "image/jpeg", Title: "Обложка",
			})
			entry.Links = append(entry.Links, opdsLink{
				Rel: opdsRelThumb, Href: fmt.Sprintf("%s/api/shelf/%d/cover", base, item.ID),
				Type: "image/jpeg", Title: "Обложка",
			})
		}
		feed.Entries = append(feed.Entries, entry)
	}
	feed.Links = append(feed.Links,
		opdsLink{Rel: "self", Href: base + "/opds/shelf", Type: opdsAcqType},
		opdsLink{Rel: "start", Href: base + "/opds", Type: opdsNavType},
	)
	writeOPDS(w, opdsAcqType, feed)
}

func (s *Server) handleOPDSBooks(w http.ResponseWriter, r *http.Request) {
	page := parseIntDefault(r.URL.Query().Get("page"), 1)
	books, total, err := s.DB.SearchBooksAdvanced(db.SearchParams{Page: page, PageSize: 50})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeOPDSAcquisition(w, r, "Все книги", "/opds/books", books, total, page)
}

func (s *Server) handleOPDSAudio(w http.ResponseWriter, r *http.Request) {
	page := parseIntDefault(r.URL.Query().Get("page"), 1)
	books, total, err := s.DB.SearchBooksAdvanced(db.SearchParams{
		Page: page, PageSize: 50, ContentType: "audio",
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeOPDSAcquisition(w, r, "Аудиокниги", "/opds/audio", books, total, page)
}

func (s *Server) handleOPDSTorrents(w http.ResponseWriter, r *http.Request) {
	items, err := s.DB.ListTorrents()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	base := requestBaseURL(r)
	feed := s.newOPDSFeed("Раздачи", base+"/opds/torrents", opdsNavType)
	for _, t := range items {
		title := strings.TrimSpace(t.Source)
		if title == "" {
			title = t.InfoHash
		}
		feed.Entries = append(feed.Entries, opdsEntry{
			Title: title, ID: "tag:booktorr,torrent:" + t.InfoHash,
			Updated: nowRFC3339(), Content: &opdsContent{Type: "text", Text: fmt.Sprintf("Книг: %d", t.BookCount)},
			Links: []opdsLink{{
				Rel: "subsection", Href: base + "/opds/torrents/" + url.PathEscape(t.InfoHash),
				Type: opdsAcqType, Title: title,
			}},
		})
	}
	feed.Links = append(feed.Links,
		opdsLink{Rel: "self", Href: base + "/opds/torrents", Type: opdsNavType},
		opdsLink{Rel: "start", Href: base + "/opds", Type: opdsNavType},
	)
	writeOPDS(w, opdsNavType, feed)
}

func (s *Server) handleOPDSTorrent(w http.ResponseWriter, r *http.Request) {
	hash := strings.TrimSpace(r.PathValue("hash"))
	page := parseIntDefault(r.URL.Query().Get("page"), 1)
	books, total, err := s.DB.SearchBooksAdvanced(db.SearchParams{
		TorrentHash: hash, Page: page, PageSize: 50,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeOPDSAcquisition(w, r, "Раздача "+hash, "/opds/torrents/"+url.PathEscape(hash), books, total, page)
}

func (s *Server) handleOPDSGenres(w http.ResponseWriter, r *http.Request) {
	items, err := s.DB.ListGenres("", 500)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	base := requestBaseURL(r)
	feed := s.newOPDSFeed("Жанры", base+"/opds/genres", opdsNavType)
	for _, item := range items {
		label := genreDisplayName(item.Name)
		feed.Entries = append(feed.Entries, opdsEntry{
			Title: label, ID: "tag:booktorr,genre:" + item.Name,
			Updated: nowRFC3339(), Content: &opdsContent{Type: "text", Text: fmt.Sprintf("Книг: %d", item.Count)},
			Links: []opdsLink{{
				Rel: "subsection", Href: base + "/opds/genres/" + url.PathEscape(item.Name),
				Type: opdsAcqType, Title: label,
			}},
		})
	}
	feed.Links = append(feed.Links,
		opdsLink{Rel: "self", Href: base + "/opds/genres", Type: opdsNavType},
		opdsLink{Rel: "start", Href: base + "/opds", Type: opdsNavType},
	)
	writeOPDS(w, opdsNavType, feed)
}

func (s *Server) handleOPDSGenre(w http.ResponseWriter, r *http.Request) {
	code := strings.TrimSpace(r.PathValue("code"))
	page := parseIntDefault(r.URL.Query().Get("page"), 1)
	books, total, err := s.DB.SearchBooksAdvanced(db.SearchParams{
		Genre: code, Page: page, PageSize: 50,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeOPDSAcquisition(w, r, "Жанр: "+genreDisplayName(code), "/opds/genres/"+url.PathEscape(code), books, total, page)
}

func (s *Server) handleOPDSAuthors(w http.ResponseWriter, r *http.Request) {
	items, err := s.DB.ListAuthors("", 500)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	base := requestBaseURL(r)
	feed := s.newOPDSFeed("Авторы", base+"/opds/authors", opdsNavType)
	for _, item := range items {
		feed.Entries = append(feed.Entries, opdsEntry{
			Title: item.Name, ID: "tag:booktorr,author:" + item.Name,
			Updated: nowRFC3339(), Content: &opdsContent{Type: "text", Text: fmt.Sprintf("Книг: %d", item.Count)},
			Links: []opdsLink{{
				Rel: "subsection", Href: base + "/opds/authors/" + url.PathEscape(item.Name),
				Type: opdsAcqType, Title: item.Name,
			}},
		})
	}
	feed.Links = append(feed.Links,
		opdsLink{Rel: "self", Href: base + "/opds/authors", Type: opdsNavType},
		opdsLink{Rel: "start", Href: base + "/opds", Type: opdsNavType},
	)
	writeOPDS(w, opdsNavType, feed)
}

func (s *Server) handleOPDSAuthor(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	page := parseIntDefault(r.URL.Query().Get("page"), 1)
	books, total, err := s.DB.SearchBooksAdvanced(db.SearchParams{
		Author: name, Page: page, PageSize: 50,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeOPDSAcquisition(w, r, "Автор: "+name, "/opds/authors/"+url.PathEscape(name), books, total, page)
}

func (s *Server) handleOPDSSeries(w http.ResponseWriter, r *http.Request) {
	items, err := s.DB.ListSeries("", 500)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	base := requestBaseURL(r)
	feed := s.newOPDSFeed("Серии", base+"/opds/series", opdsNavType)
	for _, item := range items {
		feed.Entries = append(feed.Entries, opdsEntry{
			Title: item.Name, ID: "tag:booktorr,series:" + item.Name,
			Updated: nowRFC3339(), Content: &opdsContent{Type: "text", Text: fmt.Sprintf("Книг: %d", item.Count)},
			Links: []opdsLink{{
				Rel: "subsection", Href: base + "/opds/series/" + url.PathEscape(item.Name),
				Type: opdsAcqType, Title: item.Name,
			}},
		})
	}
	feed.Links = append(feed.Links,
		opdsLink{Rel: "self", Href: base + "/opds/series", Type: opdsNavType},
		opdsLink{Rel: "start", Href: base + "/opds", Type: opdsNavType},
	)
	writeOPDS(w, opdsNavType, feed)
}

func (s *Server) handleOPDSSeriesBooks(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	page := parseIntDefault(r.URL.Query().Get("page"), 1)
	books, total, err := s.DB.SearchBooksAdvanced(db.SearchParams{
		Series: name, Page: page, PageSize: 50,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeOPDSAcquisition(w, r, "Серия: "+name, "/opds/series/"+url.PathEscape(name), books, total, page)
}

func (s *Server) writeOPDSAcquisition(w http.ResponseWriter, r *http.Request, title, selfPath string, books []db.Book, total, page int) {
	base := requestBaseURL(r)
	feed := s.newOPDSFeed(title, base+selfPath, opdsAcqType)
	for i := range books {
		s.attachLiveSources(&books[i])
		feed.Entries = append(feed.Entries, s.bookOPDSEntry(books[i], base))
	}
	feed.Links = append(feed.Links,
		opdsLink{Rel: "self", Href: base + selfPath, Type: opdsAcqType},
		opdsLink{Rel: "start", Href: base + "/opds", Type: opdsNavType},
		opdsLink{Rel: "search", Href: base + "/opds/opensearch.xml", Type: "application/opensearchdescription+xml"},
	)
	if page > 1 {
		feed.Links = append(feed.Links, opdsLink{
			Rel: "previous", Href: pageURL(base, selfPath, page-1), Type: opdsAcqType,
		})
	}
	if page*50 < total {
		feed.Links = append(feed.Links, opdsLink{
			Rel: "next", Href: pageURL(base, selfPath, page+1), Type: opdsAcqType,
		})
	}
	writeOPDS(w, opdsAcqType, feed)
}

func (s *Server) newOPDSFeed(title, self, kind string) opdsFeed {
	return opdsFeed{
		Xmlns: "http://www.w3.org/2005/Atom", ID: "tag:booktorr," + self,
		Title: title, Updated: nowRFC3339(), Author: &opdsAuthor{Name: "BookTorr"},
		Links: []opdsLink{{Rel: "self", Href: self, Type: kind}},
	}
}

func (s *Server) bookOPDSEntry(book db.Book, base string) opdsEntry {
	authorName := strings.TrimSpace(strings.SplitN(book.Authors, ",", 2)[0])
	if authorName == "" {
		authorName = "Автор неизвестен"
	}
	entry := opdsEntry{
		Title: book.Title, ID: fmt.Sprintf("tag:booktorr,book:%d", book.ID),
		Updated: nowRFC3339(), Author: &opdsAuthor{Name: authorName},
		Summary: strings.TrimSpace(strings.Join([]string{book.Authors, book.Series}, " · ")),
	}
	if book.CreatedAt != "" {
		entry.Updated = book.CreatedAt
	}

	// One <entry> per dedup card: emit one acquisition link per unique format
	// the card actually carries (text formats first, then audio). Each link
	// pins the chosen source_id so the client downloads exactly that copy.
	seen := map[string]bool{}
	var links []opdsLink
	addLink := func(rel, href, typ, title string) {
		if seen[typ] {
			return
		}
		seen[typ] = true
		links = append(links, opdsLink{Rel: rel, Href: href, Type: typ, Title: title})
	}
	for _, src := range book.Sources {
		ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(src.Ext), "."))
		if isAudioBookExt(ext) {
			addLink(opdsRelAcq, fmt.Sprintf("%s/api/books/%d/playlist.m3u8?source_id=%d", base, book.ID, src.ID),
				"audio/x-mpegurl", "Аудиокнига (плейлист)")
			continue
		}
		if ext == "" {
			continue
		}
		addLink(opdsRelAcq, fmt.Sprintf("%s/api/books/%d/download?source_id=%d", base, book.ID, src.ID),
			opdsMIME(ext), strings.ToUpper(ext))
		if ext == "fb2" {
			addLink(opdsRelAcq, fmt.Sprintf("%s/api/books/%d/download?source_id=%d&format=epub", base, book.ID, src.ID),
				"application/epub+zip", "EPUB (конвертация)")
		}
	}
	if len(links) == 0 {
		// Backward compatibility for cards without live sources (pre-index or
		// OPDS feeds that did not attach them): the single ext-based link.
		ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(book.Ext), "."))
		if ext == "audio" {
			links = append(links, opdsLink{
				Rel: opdsRelAcq, Href: fmt.Sprintf("%s/api/books/%d/playlist.m3u8", base, book.ID),
				Type: "audio/x-mpegurl", Title: "Аудиокнига (плейлист)",
			})
		} else if ext != "" {
			links = append(links, opdsLink{
				Rel: opdsRelAcq, Href: fmt.Sprintf("%s/api/books/%d/download", base, book.ID),
				Type: opdsMIME(ext), Title: strings.ToUpper(ext),
			})
			if ext == "fb2" {
				links = append(links, opdsLink{
					Rel: opdsRelAcq, Href: fmt.Sprintf("%s/api/books/%d/download?format=epub", base, book.ID),
					Type: "application/epub+zip", Title: "EPUB (конвертация)",
				})
			}
		}
	}
	entry.Links = append(entry.Links, links...)

	hasAudio := strings.EqualFold(book.Ext, "audio")
	for _, src := range book.Sources {
		if isAudioBookExt(src.Ext) {
			hasAudio = true
			break
		}
	}
	if hasAudio && len(links) > 0 && !seen["audio/x-mpegurl"] {
		entry.Links = append(entry.Links, opdsLink{
			Rel: opdsRelAcq, Href: fmt.Sprintf("%s/api/books/%d/playlist.m3u8", base, book.ID),
			Type: "audio/x-mpegurl", Title: "Аудиоверсия",
		})
	}
	if book.OnShelf {
		if item, err := s.DB.GetShelfItemByBookID(book.ID); err == nil && item.HasCover {
			entry.Links = append(entry.Links, opdsLink{
				Rel: opdsRelImg, Href: fmt.Sprintf("%s/api/shelf/%d/cover", base, item.ID),
				Type: "image/jpeg", Title: "Обложка",
			})
			entry.Links = append(entry.Links, opdsLink{
				Rel: opdsRelThumb, Href: fmt.Sprintf("%s/api/shelf/%d/cover", base, item.ID),
				Type: "image/jpeg", Title: "Обложка",
			})
		}
	}
	for _, code := range db.SplitGenres(book.Genre) {
		entry.Category = append(entry.Category, opdsCategory{Term: code, Label: genreDisplayName(code)})
	}
	if book.Series != "" {
		entry.Category = append(entry.Category, opdsCategory{Term: "series:" + book.Series, Label: book.Series})
	}
	return entry
}

func opdsNavEntry(title, href, description string) opdsEntry {
	return opdsEntry{
		Title: title, ID: "tag:booktorr,nav:" + href, Updated: nowRFC3339(),
		Content: &opdsContent{Type: "text", Text: description},
		Links:   []opdsLink{{Rel: "subsection", Href: href, Type: opdsNavType, Title: title}},
	}
}

func writeOPDS(w http.ResponseWriter, kind string, feed opdsFeed) {
	data, err := xml.MarshalIndent(feed, "", "  ")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", kind+"; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(xml.Header))
	_, _ = w.Write(data)
}

func opdsMIME(ext string) string {
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "fb2":
		return "application/fb2+zip"
	case "epub":
		return "application/epub+zip"
	case "pdf":
		return "application/pdf"
	case "djvu":
		return "image/vnd.djvu"
	case "azw3":
		return "application/vnd.amazon.ebook"
	case "mobi":
		return "application/x-mobipocket-ebook"
	case "txt":
		return "text/plain"
	case "rtf":
		return "application/rtf"
	default:
		return "application/octet-stream"
	}
}

func pageURL(base, path string, page int) string {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return fmt.Sprintf("%s%s%spage=%d", base, path, sep, page)
}

func nowRFC3339() string { return time.Now().UTC().Format(time.RFC3339) }

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func genreDisplayName(code string) string {
	labels := map[string]string{
		"sf": "Научная фантастика", "sf_history": "Историческая фантастика",
		"sf_action": "Боевая фантастика", "sf_epic": "Эпическая фантастика",
		"detective": "Детективы", "prose": "Проза", "classic": "Классика",
		"fantasy": "Фэнтези", "love": "Любовные романы", "adventure": "Приключения",
		"history": "История", "science": "Наука", "psychology": "Психология",
		"child": "Детские книги", "humor": "Юмор", "poetry": "Поэзия",
	}
	if label, ok := labels[code]; ok {
		return label
	}
	return code
}

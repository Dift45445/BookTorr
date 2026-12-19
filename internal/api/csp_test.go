package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"booktorr/internal/db"
	"booktorr/internal/events"
	"booktorr/internal/torrent"
	"booktorr/web"
)

func TestWebUISecurityHeaders(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	srv := httptest.NewServer(NewServer(database, nil, nil, events.New(), web.FS(), t.TempDir()).Handler())
	defer srv.Close()

	client := &http.Client{}

	// The Web UI document gets the CSP header, which blob/srcdoc reader
	// iframes inherit, plus the minimal hardening headers.
	resp, err := client.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %s, want 200", resp.Status)
	}
	if !strings.Contains(string(body), `id="root"`) {
		t.Fatalf("GET / body does not look like the Web UI index.html")
	}
	if got := resp.Header.Get("Content-Security-Policy"); got != webUISecurityPolicy {
		t.Fatalf("GET / Content-Security-Policy = %q, want %q", got, webUISecurityPolicy)
	}
	for _, directive := range []string{
		"default-src 'self'",
		"script-src 'self' 'wasm-unsafe-eval'",
		"style-src 'self' 'unsafe-inline' blob:",
		"img-src 'self' data: blob: http: https:",
		"connect-src 'self' blob: data: http: https:",
		"media-src 'self' blob:",
		"frame-src 'self' blob: data:",
		"worker-src 'self' blob:",
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'self'",
	} {
		if !strings.Contains(webUISecurityPolicy, directive) {
			t.Errorf("CSP %q is missing directive %q", webUISecurityPolicy, directive)
		}
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("GET / X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := resp.Header.Get("Referrer-Policy"); got != "same-origin" {
		t.Errorf("GET / Referrer-Policy = %q, want same-origin", got)
	}

	// Static assets and the /index.html redirect carry the same headers.
	for _, path := range []string{"/index.html", "/favicon.png"} {
		req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		assetResp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		assetResp.Body.Close()
		if assetResp.StatusCode != http.StatusOK {
			t.Errorf("GET %s status = %s, want 200", path, assetResp.Status)
		}
		if got := assetResp.Header.Get("Content-Security-Policy"); got != webUISecurityPolicy {
			t.Errorf("GET %s Content-Security-Policy = %q, want policy", path, got)
		}
		if got := assetResp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("GET %s X-Content-Type-Options = %q, want nosniff", path, got)
		}
	}

	// The API keeps working and is left untouched by the Web UI headers.
	apiResp, err := client.Get(srv.URL + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	apiResp.Body.Close()
	if apiResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/health status = %s, want 200", apiResp.Status)
	}
	if got := apiResp.Header.Get("Content-Security-Policy"); got != "" {
		t.Errorf("GET /api/health Content-Security-Policy = %q, want empty", got)
	}

	// Even when the UI sits behind HTTP Basic auth, the headers are present on
	// both the 401 challenge and the authenticated document.
	for key, value := range map[string]string{
		settingAuthEnabled: "true",
		settingAuthUser:    "reader",
		settingAuthPass:    "secret",
		settingAuthLocal:   "true",
	} {
		if err := database.SetSetting(key, value); err != nil {
			t.Fatal(err)
		}
	}
	challengeResp, err := client.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	challengeResp.Body.Close()
	if challengeResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET / status = %s, want 401", challengeResp.Status)
	}
	if got := challengeResp.Header.Get("Content-Security-Policy"); got != webUISecurityPolicy {
		t.Errorf("401 Content-Security-Policy = %q, want policy", got)
	}
	if got := challengeResp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("401 X-Content-Type-Options = %q, want nosniff", got)
	}

	authReq, err := http.NewRequest(http.MethodGet, srv.URL+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	authReq.SetBasicAuth("reader", "secret")
	authResp, err := client.Do(authReq)
	if err != nil {
		t.Fatal(err)
	}
	authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK {
		t.Fatalf("authenticated GET / status = %s, want 200", authResp.Status)
	}
	if got := authResp.Header.Get("Content-Security-Policy"); got != webUISecurityPolicy {
		t.Errorf("authenticated GET / Content-Security-Policy = %q, want policy", got)
	}
}

type staticShelfFetcher struct{ item *db.ShelfItem }

func (f staticShelfFetcher) FetchWithProgress(_ context.Context, _ int64, _ torrent.ProgressFunc) (*db.ShelfItem, error) {
	it := *f.item
	return &it, nil
}

// TestBookDownloadRangeHeadAndTokenAuth locks in the download transport
// guarantees the in-browser reader relies on: Range/206 with length and
// Accept-Ranges headers, HEAD via the GET route, CORS exposure of range
// headers, and query-token auth limited to /download.
func TestBookDownloadRangeHeadAndTokenAuth(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	torrentID, err := database.InsertTorrent("eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", "magnet:?xt=urn:btih:eeee", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.BatchInsertBooks(torrentID, []db.BookInsert{{
		DedupHash:   "reader-pdf",
		ArchiveName: "books.zip",
		FileName:    "reader.pdf",
		Ext:         "pdf",
		Title:       "Reader PDF",
		Authors:     "Author",
		FileSize:    1024,
	}}); err != nil {
		t.Fatal(err)
	}
	var bookID int64
	if err := database.QueryRow(`SELECT id FROM books WHERE title='Reader PDF'`).Scan(&bookID); err != nil {
		t.Fatal(err)
	}

	payload := make([]byte, 1024)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	bookPath := filepath.Join(t.TempDir(), "reader.pdf")
	if err := os.WriteFile(bookPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	dataDir := t.TempDir()
	broker := events.New()
	apiSrv := NewServer(database, nil, nil, broker, web.FS(), dataDir)
	apiSrv.fetches = newFetchCoordinator(staticShelfFetcher{item: &db.ShelfItem{
		BookID:    bookID,
		LocalPath: bookPath,
		Book: db.Book{
			ID: bookID, Title: "Reader PDF", Authors: "Author", Ext: "pdf", FileSize: int64(len(payload)),
		},
	}}, broker)
	ts := httptest.NewServer(apiSrv.Handler())
	defer ts.Close()

	client := &http.Client{}
	downloadURL := fmt.Sprintf("%s/api/books/%d/download", ts.URL, bookID)

	// Range request: pdf.js/djvu readers seek with Range and expect 206.
	rangeReq, err := http.NewRequest(http.MethodGet, downloadURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	rangeReq.Header.Set("Range", "bytes=100-199")
	rangeResp, err := client.Do(rangeReq)
	if err != nil {
		t.Fatal(err)
	}
	rangeBody, _ := io.ReadAll(rangeResp.Body)
	rangeResp.Body.Close()
	if rangeResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("Range GET status = %s, want 206", rangeResp.Status)
	}
	if !bytes.Equal(rangeBody, payload[100:200]) {
		t.Fatalf("Range GET body = %d bytes, want payload[100:200]", len(rangeBody))
	}
	for header, want := range map[string]string{
		"Content-Range":  "bytes 100-199/1024",
		"Content-Length": "100",
		"Accept-Ranges":  "bytes",
	} {
		if got := rangeResp.Header.Get(header); got != want {
			t.Errorf("Range GET %s = %q, want %q", header, got, want)
		}
	}
	if ct := rangeResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/pdf") {
		t.Errorf("Range GET Content-Type = %q, want application/pdf", ct)
	}
	if cd := rangeResp.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
		t.Errorf("Range GET Content-Disposition = %q, want attachment", cd)
	}
	if got := rangeResp.Header.Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Range GET Access-Control-Allow-Origin = %q, want *", got)
	}
	exposed := rangeResp.Header.Get("Access-Control-Expose-Headers")
	for _, header := range []string{"Content-Length", "Content-Range", "Content-Disposition", "Accept-Ranges"} {
		if !strings.Contains(exposed, header) {
			t.Errorf("Access-Control-Expose-Headers = %q, missing %q", exposed, header)
		}
	}

	// HEAD is routed to the GET handler by Go's ServeMux; ServeContent sends
	// headers and Content-Length without a body.
	headResp, err := client.Head(downloadURL)
	if err != nil {
		t.Fatal(err)
	}
	headBody, _ := io.ReadAll(headResp.Body)
	headResp.Body.Close()
	if headResp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD download status = %s, want 200", headResp.Status)
	}
	if len(headBody) != 0 {
		t.Errorf("HEAD download body = %d bytes, want 0", len(headBody))
	}
	if got := headResp.Header.Get("Content-Length"); got != "1024" {
		t.Errorf("HEAD download Content-Length = %q, want 1024", got)
	}
	if got := headResp.Header.Get("Accept-Ranges"); got != "bytes" {
		t.Errorf("HEAD download Accept-Ranges = %q, want bytes", got)
	}

	// CORS preflight from the Web UI (Authorization + Range headers).
	optReq, err := http.NewRequest(http.MethodOptions, downloadURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	optReq.Header.Set("Access-Control-Request-Method", "GET")
	optReq.Header.Set("Access-Control-Request-Headers", "authorization, range")
	optResp, err := client.Do(optReq)
	if err != nil {
		t.Fatal(err)
	}
	optResp.Body.Close()
	if optResp.StatusCode != http.StatusNoContent {
		t.Fatalf("OPTIONS download status = %s, want 204", optResp.Status)
	}
	allowed := optResp.Header.Get("Access-Control-Allow-Headers")
	for _, header := range []string{"Authorization", "Range"} {
		if !strings.Contains(allowed, header) {
			t.Errorf("Access-Control-Allow-Headers = %q, missing %q", allowed, header)
		}
	}

	// With auth enabled, the playlist/download query token is accepted on
	// /api/books/{id}/download and rejected when absent.
	for key, value := range map[string]string{
		settingAuthEnabled: "true",
		settingAuthUser:    "reader",
		settingAuthPass:    "secret",
		settingAuthLocal:   "true",
		settingAuthToken:   "reader-token",
	} {
		if err := database.SetSetting(key, value); err != nil {
			t.Fatal(err)
		}
	}
	noAuthResp, err := client.Get(downloadURL)
	if err != nil {
		t.Fatal(err)
	}
	noAuthResp.Body.Close()
	if noAuthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated download status = %s, want 401", noAuthResp.Status)
	}

	tokenReq, err := http.NewRequest(http.MethodGet, downloadURL+"?token=reader-token", nil)
	if err != nil {
		t.Fatal(err)
	}
	tokenReq.Header.Set("Range", "bytes=0-9")
	tokenResp, err := client.Do(tokenReq)
	if err != nil {
		t.Fatal(err)
	}
	tokenBody, _ := io.ReadAll(tokenResp.Body)
	tokenResp.Body.Close()
	if tokenResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("token Range download status = %s, want 206", tokenResp.Status)
	}
	if !bytes.Equal(tokenBody, payload[:10]) {
		t.Fatalf("token Range download body = %v, want %v", tokenBody, payload[:10])
	}
}

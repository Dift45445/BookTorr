package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"booktorr/internal/db"
	"booktorr/internal/extractor"
)

const mcpTestFB2 = `<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0">
  <description><title-info>
    <author><first-name>Иван</first-name><last-name>Иванов</last-name></author>
    <book-title>Тестовая книга</book-title><lang>ru</lang>
    <annotation><p>Аннотация для MCP.</p></annotation>
  </title-info></description>
  <body>
    <section><title><p>Глава первая</p></title><p>Начало.</p></section>
    <section><title><p>Глава вторая</p></title><p>Конец.</p></section>
  </body>
</FictionBook>`

func TestMCPTools(t *testing.T) {
	srv, bookID := newTestServer(t)
	ctx := context.Background()

	initResp := srv.Handle(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	if initResp == nil || !bytes.Contains(initResp, []byte(`"protocolVersion"`)) {
		t.Fatalf("initialize response: %s", initResp)
	}
	if srv.Handle(ctx, []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)) != nil {
		t.Fatal("notification should not produce a response")
	}

	listResp := srv.Handle(ctx, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	var list struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(listResp, &list); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range list.Result.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{"search_books", "get_book_metadata", "get_book_toc", "read_book_chapter"} {
		if !names[want] {
			t.Errorf("missing tool %s", want)
		}
	}

	search := callTool(t, srv, "search_books", map[string]any{"query": "Тестовая"})
	if search["total"].(float64) != 1 {
		t.Fatalf("search result: %+v", search)
	}
	meta := callTool(t, srv, "get_book_metadata", map[string]any{"book_id": bookID})
	if meta["annotation"] != "Аннотация для MCP." {
		t.Fatalf("metadata annotation: %+v", meta)
	}
	toc := callTool(t, srv, "get_book_toc", map[string]any{"book_id": bookID})
	chapters := toc["chapters"].([]any)
	if len(chapters) != 2 {
		t.Fatalf("toc: %+v", toc)
	}
	chapter := callTool(t, srv, "read_book_chapter", map[string]any{"book_id": bookID, "chapter": 2})
	if !strings.Contains(chapter["text"].(string), "Конец.") {
		t.Fatalf("chapter text: %+v", chapter)
	}
}

func TestMCPStdioAndHTTPSSE(t *testing.T) {
	srv, _ := newTestServer(t)
	ctx := context.Background()
	input := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n"
	var output bytes.Buffer
	if err := srv.ServeStdio(ctx, strings.NewReader(input), &output); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("stdio responses = %d: %q", len(lines), output.String())
	}

	httpSrv := httptest.NewServer(http.HandlerFunc(srv.HandleHTTP))
	defer httpSrv.Close()
	resp, err := http.Get(httpSrv.URL + "/api/mcp")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)
	endpoint := readSSEData(t, reader)
	if !strings.HasPrefix(endpoint, "/api/mcp?session=") {
		t.Fatalf("endpoint = %q", endpoint)
	}
	req, _ := http.NewRequest(http.MethodPost, httpSrv.URL+endpoint,
		strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"ping"}`))
	req.Header.Set("Content-Type", "application/json")
	postResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	postResp.Body.Close()
	if postResp.StatusCode != http.StatusAccepted {
		t.Fatalf("post status = %s", postResp.Status)
	}
	message := readSSEData(t, reader)
	if !bytes.Contains([]byte(message), []byte(`"result"`)) {
		t.Fatalf("sse message = %q", message)
	}
}

func TestMCPRootTorrentFilterIncludesChildren(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	childHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	rootID, err := database.InsertTorrent(rootHash, "root.torrent", 0)
	if err != nil {
		t.Fatalf("root torrent: %v", err)
	}
	childID, err := database.InsertTorrent(childHash, "child.torrent", rootID)
	if err != nil {
		t.Fatalf("child torrent: %v", err)
	}
	if _, err := database.Exec(`
		INSERT INTO books(id,dedup_hash,title,authors,series) VALUES
		  (1,'root-book','Root Book','Root Author','Root Series'),
		  (2,'child-book','Child Book','Child Author','Child Series');
		INSERT INTO book_sources(book_id,torrent_id,file_name,ext,file_size) VALUES
		  (1,?,'root.fb2','fb2',100),
		  (2,?,'child.fb2','fb2',100);
		INSERT INTO genres_dict(id,code) VALUES (1,'sf'),(2,'det');
		INSERT INTO book_genres(book_id,genre_id) VALUES (1,1),(2,2);
		INSERT INTO series_dict(id,name) VALUES (1,'Root Series'),(2,'Child Series');
		INSERT INTO book_series(book_id,series_id,ser_no) VALUES (1,1,1),(2,2,1)`,
		rootID, childID); err != nil {
		t.Fatalf("seed catalog: %v", err)
	}

	srv := New(database, nil, nil)
	search := callTool(t, srv, "search_books", map[string]any{"torrent_hash": rootHash})
	if total, _ := search["total"].(float64); total != 2 {
		t.Fatalf("search_books root total = %v, want 2: %+v", search["total"], search)
	}
	searchTitles := map[string]bool{}
	for _, item := range search["books"].([]any) {
		searchTitles[fmt.Sprint(item.(map[string]any)["title"])] = true
	}
	for _, title := range []string{"Root Book", "Child Book"} {
		if !searchTitles[title] {
			t.Errorf("search_books root filter missing %q: %+v", title, searchTitles)
		}
	}

	cases := []struct {
		section string
		names   []string
	}{
		{"genres", []string{"sf", "det"}},
		{"authors", []string{"Root Author", "Child Author"}},
		{"series", []string{"Root Series", "Child Series"}},
	}
	for _, tc := range cases {
		res := callTool(t, srv, "browse_catalog", map[string]any{
			"section": tc.section, "torrent_hash": rootHash,
		})
		got := map[string]bool{}
		for _, item := range res["items"].([]any) {
			got[fmt.Sprint(item.(map[string]any)["name"])] = true
		}
		for _, name := range tc.names {
			if !got[name] {
				t.Errorf("browse_catalog %s root filter missing %q: %+v", tc.section, name, got)
			}
		}
	}
}

func newTestServer(t *testing.T) (*Server, int64) {
	t.Helper()
	base := t.TempDir()
	database, err := db.Open(filepath.Join(base, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	torrentID, err := database.InsertTorrent("mcp-test-hash", "test", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.BatchInsertBooks(torrentID, []db.BookInsert{{
		Title: "Тестовая книга", Authors: "Иванов Иван", Ext: "fb2", Lang: "ru",
	}}); err != nil {
		t.Fatal(err)
	}
	books, total, err := database.SearchBooks("Тестовая", "", "", 1, 10)
	if err != nil || total != 1 {
		t.Fatalf("seed search: total=%d err=%v", total, err)
	}
	bookID := books[0].ID
	fb2Path := filepath.Join(base, "book.fb2")
	if err := os.WriteFile(fb2Path, []byte(mcpTestFB2), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := database.AddToShelf(bookID, fb2Path, nil, "Аннотация для MCP."); err != nil {
		t.Fatal(err)
	}
	shelf, err := extractor.NewService(database, nil, filepath.Join(base, "shelf"))
	if err != nil {
		t.Fatal(err)
	}
	return New(database, nil, shelf), bookID
}

func callTool(t *testing.T, srv *Server, name string, args any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 10, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp := srv.Handle(context.Background(), raw)
	var out struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error any `json:"error"`
	}
	if err := json.Unmarshal(resp, &out); err != nil {
		t.Fatalf("decode response %s: %v", resp, err)
	}
	if out.Error != nil || out.Result.IsError {
		t.Fatalf("tool %s error: %s", name, resp)
	}
	if len(out.Result.Content) == 0 {
		t.Fatalf("tool %s returned no content", name)
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(out.Result.Content[0].Text), &value); err != nil {
		t.Fatalf("tool %s content: %v (%s)", name, err, out.Result.Content[0].Text)
	}
	return value
}

func readSSEData(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		line = strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(line, "data: ") {
			return strings.TrimPrefix(line, "data: ")
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "event: ") {
			continue
		}
		if strings.HasPrefix(line, ": ") {
			continue
		}
		t.Fatalf("unexpected SSE line %q", line)
	}
}

func TestBookMapSources(t *testing.T) {
	m := bookMap(db.Book{ID: 1, Title: "T", Sources: []db.BookSource{{ID: 2, TorrentName: "torrent", Ext: "fb2"}}})
	if m["title"] != "T" || len(m["sources"].([]map[string]any)) != 1 {
		t.Fatalf("bookMap: %+v", m)
	}
	if got := fmt.Sprint(m["sources"].([]map[string]any)[0]["ext"]); got != "fb2" {
		t.Fatalf("source ext = %s", got)
	}
}

package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"booktorr/internal/db"
	"booktorr/internal/events"
	"booktorr/internal/extractor"
)

func TestCollectionTranslationsAPI(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	mustExec := func(query string, args ...any) {
		t.Helper()
		if _, err := database.Exec(query, args...); err != nil {
			t.Fatalf("exec %q: %v", query, err)
		}
	}
	const rosman = "Гарри Поттер (перевод Росмэн)"
	const folk = "Гарри Поттер (народный перевод)"
	mustExec(`INSERT INTO torrents(id,info_hash,source,status) VALUES
		(1,'abababababababababababababababababababab','magnet:?xt=urn:btih:abab','INDEXED')`)
	mustExec(`INSERT INTO series_dict(id,name) VALUES (1,?),(2,?)`, rosman, folk)
	mustExec(`INSERT INTO books(id,dedup_hash,title,authors,series,lang,year) VALUES
		(1,'t1','Книга 1','Автор',?,'ru',2000),
		(2,'t2','Книга 2','Автор',?,'ru',2001)`, rosman, folk)
	mustExec(`INSERT INTO book_sources(book_id,torrent_id,file_name,ext,file_size) VALUES
		(1,1,'one.fb2','fb2',100),(2,1,'two.fb2','fb2',200)`)
	mustExec(`INSERT INTO book_series(book_id,series_id,ser_no) VALUES
		(1,1,1),(2,1,2),(2,2,2)`)

	srv := httptest.NewServer(NewServer(database, nil, nil, events.New(), nil, t.TempDir()).Handler())
	defer srv.Close()

	var list struct {
		Collections []db.Collection `json:"collections"`
	}
	if status := doJSONRequest(t, http.MethodGet,
		srv.URL+"/api/collections?series="+url.QueryEscape(rosman), nil, &list); status != http.StatusOK {
		t.Fatalf("GET /api/collections status = %d", status)
	}
	if len(list.Collections) != 1 || list.Collections[0].ID != 1 {
		t.Fatalf("series collections = %+v, want only Rosman", list.Collections)
	}

	var resp struct {
		Books []struct {
			ID            int64  `json:"id"`
			Series        string `json:"series"`
			SeriesNo      int    `json:"series_no"`
			PrimarySeries string `json:"primary_series"`
			Translation   string `json:"translation"`
		} `json:"books"`
		Total int `json:"total"`
	}
	if status := doJSONRequest(t, http.MethodGet,
		srv.URL+"/api/collections/1/books?sort=collection&page_size=50", nil, &resp); status != http.StatusOK {
		t.Fatalf("GET collection books status = %d", status)
	}
	if resp.Total != 2 || len(resp.Books) != 2 {
		t.Fatalf("collection books: total=%d len=%d", resp.Total, len(resp.Books))
	}
	if resp.Books[0].Translation != db.TranslationPrimary {
		t.Fatalf("book[0] translation = %q", resp.Books[0].Translation)
	}
	second := resp.Books[1]
	if second.Series != rosman || second.SeriesNo != 2 || second.PrimarySeries != folk ||
		second.Translation != db.TranslationUnverified {
		t.Fatalf("merged book = %+v", second)
	}

	// The series tag search itself returns the merged work in the opened
	// translation context rather than in the canonical folk series.
	var search struct {
		Books []struct {
			ID            int64  `json:"id"`
			Series        string `json:"series"`
			SeriesNo      int    `json:"series_no"`
			PrimarySeries string `json:"primary_series"`
		} `json:"books"`
		Total int `json:"total"`
	}
	if status := doJSONRequest(t, http.MethodGet,
		srv.URL+"/api/books?series="+url.QueryEscape(rosman)+"&sort=series_asc&page_size=20", nil, &search); status != http.StatusOK {
		t.Fatalf("GET /api/books?series status = %d", status)
	}
	if search.Total != 2 || len(search.Books) != 2 {
		t.Fatalf("series search total=%d len=%d", search.Total, len(search.Books))
	}
	if search.Books[1].Series != rosman || search.Books[1].PrimarySeries != folk {
		t.Fatalf("series search merged book = %+v", search.Books[1])
	}

	// Sanity check that the collection id used above is the Rosman series.
	var name string
	if err := database.QueryRow(`SELECT name FROM series_dict WHERE id=1`).Scan(&name); err != nil || name != rosman {
		t.Fatalf("series 1 = %q (%v)", name, err)
	}
}

func TestCollectionFetchAddsShelfCollection(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	mustExec := func(query string, args ...any) {
		t.Helper()
		if _, err := database.Exec(query, args...); err != nil {
			t.Fatalf("exec %q: %v", query, err)
		}
	}
	mustExec(`INSERT INTO torrents(id,info_hash,source,status) VALUES
		(1,'cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd','magnet:?xt=urn:btih:cdcd','INDEXED')`)
	mustExec(`INSERT INTO series_dict(id,name) VALUES (1,'Цикл для полки')`)
	mustExec(`INSERT INTO books(id,dedup_hash,title,authors,series,lang,year) VALUES
		(1,'c1','Книга цикла','Автор','Цикл для полки','ru',2020)`)
	mustExec(`INSERT INTO book_sources(book_id,torrent_id,file_name,ext,file_size) VALUES
		(1,1,'one.fb2','fb2',100)`)
	mustExec(`INSERT INTO book_series(book_id,series_id,ser_no) VALUES (1,1,1)`)
	if err := database.AddToShelf(1, "one.fb2", nil, ""); err != nil {
		t.Fatal(err)
	}

	shelfSvc, err := extractor.NewService(database, nil, filepath.Join(t.TempDir(), "books"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewServer(database, nil, shelfSvc, events.New(), nil, t.TempDir()).Handler())
	defer srv.Close()

	var started struct {
		JobID                  string `json:"job_id"`
		Total                  int    `json:"total"`
		ShelfCollectionID      int64  `json:"shelf_collection_id"`
		ShelfCollectionCreated bool   `json:"shelf_collection_created"`
	}
	if status := doJSONRequest(t, http.MethodPost,
		srv.URL+"/api/collections/1/fetch", map[string]any{"add_to_shelf": true}, &started); status != http.StatusAccepted {
		t.Fatalf("POST collection fetch status = %d", status)
	}
	if started.JobID == "" || started.Total != 1 || started.ShelfCollectionID == 0 || !started.ShelfCollectionCreated {
		t.Fatalf("started = %+v", started)
	}

	var shelfCollections struct {
		Collections []db.ShelfCollection `json:"collections"`
	}
	if status := doJSONRequest(t, http.MethodGet, srv.URL+"/api/shelf-collections", nil, &shelfCollections); status != http.StatusOK {
		t.Fatalf("GET shelf collections status = %d", status)
	}
	if len(shelfCollections.Collections) != 1 {
		t.Fatalf("shelf collections = %+v", shelfCollections.Collections)
	}
	created := shelfCollections.Collections[0]
	if created.ID != started.ShelfCollectionID || created.Name != "Цикл для полки" || created.Kind != "static" ||
		len(created.BookIDs) != 1 || created.BookIDs[0] != 1 {
		t.Fatalf("created shelf collection = %+v", created)
	}

	// Repeating the action reuses the collection instead of duplicating it.
	var repeated struct {
		JobID                  string `json:"job_id"`
		ShelfCollectionID      int64  `json:"shelf_collection_id"`
		ShelfCollectionCreated bool   `json:"shelf_collection_created"`
	}
	if status := doJSONRequest(t, http.MethodPost,
		srv.URL+"/api/collections/1/fetch", map[string]any{"add_to_shelf": true}, &repeated); status != http.StatusAccepted {
		t.Fatalf("repeated POST collection fetch status = %d", status)
	}
	if repeated.ShelfCollectionID != started.ShelfCollectionID || repeated.ShelfCollectionCreated {
		t.Fatalf("repeated = %+v, want existing collection %d", repeated, started.ShelfCollectionID)
	}
	if status := doJSONRequest(t, http.MethodGet, srv.URL+"/api/shelf-collections", nil, &shelfCollections); status != http.StatusOK {
		t.Fatalf("GET shelf collections status = %d", status)
	}
	if len(shelfCollections.Collections) != 1 {
		t.Fatalf("duplicate shelf collections: %+v", shelfCollections.Collections)
	}

	// Wait for the on-shelf book job to finish before closing the database.
	for i := 0; i < 50; i++ {
		var job struct {
			Status string `json:"status"`
		}
		if status := doJSONRequest(t, http.MethodGet,
			srv.URL+"/api/collection-fetch/"+repeated.JobID, nil, &job); status == http.StatusOK && job.Status != "running" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("collection fetch job did not finish")
}

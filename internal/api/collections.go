package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"booktorr/internal/db"
)

func parseSearchParams(qs url.Values) db.SearchParams {
	page := parseIntDefault(qs.Get("page"), 1)
	if page < 1 {
		page = 1
	}
	pageSize := parseIntDefault(qs.Get("page_size"), 24)
	if pageSize < 1 {
		pageSize = 24
	}
	if pageSize > 100 {
		pageSize = 100
	}
	params := db.SearchParams{
		Query: qs.Get("q"), Author: qs.Get("author"), Title: qs.Get("title"),
		Series: qs.Get("series"), Genre: qs.Get("genre"), Lang: qs.Get("lang"),
		Ext: qs.Get("ext"), Year: parseIntDefault(qs.Get("year"), 0),
		MinRate: parseIntDefault(qs.Get("min_rate"), 0), Page: page, PageSize: pageSize,
		TorrentHash: qs.Get("torrent"), ContentType: qs.Get("type"), Sort: qs.Get("sort"),
	}
	if id, err := strconv.ParseInt(qs.Get("torrent_id"), 10, 64); err == nil {
		params.TorrentID = id
	}
	if id, err := strconv.ParseInt(qs.Get("series_id"), 10, 64); err == nil {
		params.SeriesID = id
	}
	switch strings.ToLower(qs.Get("favorite")) {
	case "1", "true", "yes":
		params.FavoriteOnly = true
	}
	return params
}

func (s *Server) handleCollections(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	params := parseSearchParams(qs)
	total := parseIntDefault(qs.Get("total"), 0)
	limit := parseIntDefault(qs.Get("limit"), 6)
	collections, err := s.DB.SearchCollections(params, total, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if collections == nil {
		collections = []db.Collection{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"collections": collections})
}

// handleSeriesByName looks up a series collection by its exact name. It is
// used when the user taps the cycle/series tag on a shelf book card.
func (s *Server) handleSeriesByName(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	collection, err := s.DB.FindSeriesCollectionByName(name)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "series not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, collection)
}

func (s *Server) handleCollectionBooks(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid collection id")
		return
	}
	qs := r.URL.Query()
	page := parseIntDefault(qs.Get("page"), 1)
	if page < 1 {
		page = 1
	}
	pageSize := parseIntDefault(qs.Get("page_size"), 50)
	if pageSize < 1 {
		pageSize = 50
	}
	if pageSize > 100 {
		pageSize = 100
	}
	sortKey := strings.TrimSpace(qs.Get("sort"))
	if sortKey == "" {
		sortKey = "collection"
	}
	params := db.SearchParams{
		Query: qs.Get("q"), Lang: qs.Get("lang"), ContentType: qs.Get("type"),
		Sort: sortKey, Page: page, PageSize: pageSize, SeriesID: id,
	}
	books, total, err := s.DB.SearchBooksAdvanced(params)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	collection, err := s.DB.GetCollection(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "collection not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	ids := make([]int64, len(books))
	for i := range books {
		ids[i] = books[i].ID
	}
	seriesCounts, _ := s.DB.BookSeriesCounts(ids)
	editionsByBook, _ := s.DB.ListBookEditionsBatch(ids)
	translations, _ := s.DB.CollectionBookTranslations(id, ids)
	out := make([]bookJSON, 0, len(books))
	for i := range books {
		s.attachLiveSources(&books[i])
		item := toBookJSON(books[i], false)
		item.SeriesCount = seriesCounts[books[i].ID]
		item.Editions = toEditionJSON(editionsByBook[books[i].ID])
		item.Translation = translations[books[i].ID]
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"books":      out,
		"total":      total,
		"page":       page,
		"page_size":  pageSize,
		"collection": collection,
	})
}

func toEditionJSON(editions []db.Edition) []editionJSON {
	if len(editions) == 0 {
		return nil
	}
	out := make([]editionJSON, 0, len(editions))
	for _, edition := range editions {
		out = append(out, editionJSON{
			ID:                edition.ID,
			BookID:            edition.BookID,
			SeriesID:          edition.SeriesID,
			Series:            edition.Series,
			SeriesNo:          edition.SeriesNo,
			Lang:              edition.Lang,
			Title:             edition.Title,
			Legacy:            edition.Legacy,
			SourceCount:       edition.SourceCount,
			PreferredSourceID: edition.PreferredSourceID,
		})
	}
	return out
}

type collectionFetchItem struct {
	BookID          int64 `json:"book_id"`
	EditionID       int64 `json:"edition_id"`
	AllowUnverified bool  `json:"allow_unverified,omitempty"`
}

type collectionFetchRequest struct {
	BookIDs    []int64               `json:"book_ids"`
	Items      []collectionFetchItem `json:"items"`
	AddToShelf bool                  `json:"add_to_shelf"`
}

func (s *Server) handleCollectionFetch(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid collection id")
		return
	}
	if s.Shelf == nil {
		writeError(w, http.StatusServiceUnavailable, "shelf service is not configured")
		return
	}
	var req collectionFetchRequest
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)
	}
	all, err := s.DB.CollectionBookIDs(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(all) == 0 {
		writeError(w, http.StatusNotFound, "collection is empty")
		return
	}
	allowed := make(map[int64]bool, len(all))
	for _, bookID := range all {
		allowed[bookID] = true
	}
	seen := make(map[int64]bool, len(all))
	items := make([]collectionFetchItem, 0, len(all))
	switch {
	case len(req.Items) > 0:
		for _, item := range req.Items {
			if !allowed[item.BookID] || seen[item.BookID] {
				continue
			}
			if item.EditionID > 0 {
				bookID, editionErr := s.DB.EditionBookID(item.EditionID)
				if editionErr != nil || bookID != item.BookID {
					writeError(w, http.StatusBadRequest, "edition does not belong to the selected book")
					return
				}
			}
			seen[item.BookID] = true
			items = append(items, item)
		}
	case len(req.BookIDs) > 0:
		for _, bookID := range req.BookIDs {
			if allowed[bookID] && !seen[bookID] {
				seen[bookID] = true
				items = append(items, collectionFetchItem{BookID: bookID})
			}
		}
	default:
		for _, bookID := range all {
			items = append(items, collectionFetchItem{BookID: bookID})
		}
	}
	if len(items) == 0 {
		writeError(w, http.StatusBadRequest, "no books from this collection were selected")
		return
	}
	// When the caller did not pin an edition, use the edition that belongs to
	// the collection the user opened. For the Rosman collection this selects
	// the Rosman source, not an arbitrary translation.
	for i := range items {
		if items[i].EditionID != 0 {
			continue
		}
		if editionID, editionErr := s.DB.EditionIDForSeries(items[i].BookID, id); editionErr == nil && editionID > 0 {
			items[i].EditionID = editionID
		}
	}
	// The single "Add collection" action both downloads the books and mirrors
	// the series as a shelf collection, so the user does not have to assemble
	// it separately after the download finishes.
	shelfCollectionID := int64(0)
	shelfCollectionCreated := false
	if req.AddToShelf {
		collection, collectionErr := s.DB.GetCollection(id)
		if collectionErr != nil {
			writeError(w, http.StatusInternalServerError, collectionErr.Error())
			return
		}
		shelfCollectionID, shelfCollectionCreated, err = s.DB.EnsureShelfCollection(collection.Name, all)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	job := s.startCollectionFetch(id, items)
	response := map[string]any{
		"job_id": job.id,
		"total":  len(items),
	}
	if shelfCollectionID > 0 {
		response["shelf_collection_id"] = shelfCollectionID
		response["shelf_collection_created"] = shelfCollectionCreated
	}
	writeJSON(w, http.StatusAccepted, response)
}

func (s *Server) handleCollectionFetchStatus(w http.ResponseWriter, r *http.Request) {
	job := s.collectionFetches.get(r.PathValue("job"))
	if job == nil {
		writeError(w, http.StatusNotFound, "fetch job not found")
		return
	}
	writeJSON(w, http.StatusOK, job.snapshot())
}

func (s *Server) handleCollectionFetchCancel(w http.ResponseWriter, r *http.Request) {
	job := s.collectionFetches.get(r.PathValue("job"))
	if job == nil {
		writeError(w, http.StatusNotFound, "fetch job not found")
		return
	}
	job.cancel()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- collection fetch jobs ----

type collectionFetchStatus struct {
	JobID         string `json:"job_id"`
	CollectionID  int64  `json:"collection_id"`
	Status        string `json:"status"`
	Total         int    `json:"total"`
	Done          int    `json:"done"`
	Added         int    `json:"added"`
	Skipped       int    `json:"skipped"`
	Ambiguous     int    `json:"ambiguous"`
	Failed        int    `json:"failed"`
	CurrentBookID int64  `json:"current_book_id,omitempty"`
	CurrentTitle  string `json:"current_title,omitempty"`
	Error         string `json:"error,omitempty"`
}

type collectionFetchJob struct {
	id     string
	cancel context.CancelFunc

	mu     sync.RWMutex
	status collectionFetchStatus
}

func (j *collectionFetchJob) snapshot() collectionFetchStatus {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.status
}

func (j *collectionFetchJob) update(fn func(*collectionFetchStatus)) {
	j.mu.Lock()
	fn(&j.status)
	j.mu.Unlock()
}

type collectionFetchStore struct {
	mu   sync.Mutex
	jobs map[string]*collectionFetchJob
}

func newCollectionFetchStore() *collectionFetchStore {
	return &collectionFetchStore{jobs: make(map[string]*collectionFetchJob)}
}

func (s *collectionFetchStore) add(job *collectionFetchJob) {
	s.mu.Lock()
	if len(s.jobs) >= 64 {
		for id, existing := range s.jobs {
			if existing.snapshot().Status != "running" {
				delete(s.jobs, id)
			}
		}
	}
	s.jobs[job.id] = job
	s.mu.Unlock()
}

func (s *collectionFetchStore) hasActive() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, job := range s.jobs {
		if job != nil && job.snapshot().Status == "running" {
			return true
		}
	}
	return false
}

func (s *collectionFetchStore) get(id string) *collectionFetchJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jobs[id]
}

func (s *Server) startCollectionFetch(collectionID int64, items []collectionFetchItem) *collectionFetchJob {
	ctx, cancel := context.WithCancel(context.Background())
	job := &collectionFetchJob{
		id:     newCollectionFetchID(),
		cancel: cancel,
		status: collectionFetchStatus{
			JobID:        "",
			CollectionID: collectionID,
			Status:       "running",
			Total:        len(items),
		},
	}
	job.status.JobID = job.id
	s.collectionFetches.add(job)
	go s.runCollectionFetch(ctx, job, items)
	return job
}

func (s *Server) runCollectionFetch(ctx context.Context, job *collectionFetchJob, items []collectionFetchItem) {
	defer job.cancel()
	collectionID := job.snapshot().CollectionID
	bookIDs := make([]int64, len(items))
	for i := range items {
		bookIDs[i] = items[i].BookID
	}
	translations, translationErr := s.DB.CollectionBookTranslations(collectionID, bookIDs)
	if translationErr != nil {
		translations = nil
	}

	skipAmbiguous := func() {
		job.update(func(st *collectionFetchStatus) {
			st.Done++
			st.Skipped++
			st.Ambiguous++
		})
		s.publishCollectionFetch(job)
	}

	for _, item := range items {
		bookID := item.BookID
		if ctx.Err() != nil {
			job.update(func(st *collectionFetchStatus) {
				st.Status = "cancelled"
				st.CurrentBookID = 0
				st.CurrentTitle = ""
			})
			s.publishCollectionFetch(job)
			return
		}
		title := ""
		if book, err := s.DB.GetBook(bookID); err == nil {
			title = book.Title
		}
		job.update(func(st *collectionFetchStatus) {
			st.CurrentBookID = bookID
			st.CurrentTitle = title
		})
		s.publishCollectionFetch(job)

		if _, err := s.DB.GetShelfItemByBookID(bookID); err == nil {
			job.update(func(st *collectionFetchStatus) {
				st.Done++
				st.Skipped++
			})
			s.publishCollectionFetch(job)
			continue
		}

		editionID := item.EditionID
		if editionID == 0 {
			switch translations[bookID] {
			case db.TranslationExact:
				// The collection has a mapped edition with a source; pin it
				// even if the caller did not send an explicit choice.
				if pinned, err := s.DB.EditionIDForSeries(bookID, collectionID); err == nil {
					editionID = pinned
				}
			case db.TranslationMissing:
				// Editions exist, but none belongs to this collection: there
				// is genuinely no source for this translation yet.
				skipAmbiguous()
				continue
			case db.TranslationUnverified:
				// Legacy merged work: the preferred physical source may be a
				// different translation. Only fetch it when the user picked
				// this book explicitly in the dialog.
				if !item.AllowUnverified {
					skipAmbiguous()
					continue
				}
			}
		}

		if editionID > 0 {
			source, sourceErr := s.DB.EditionSource(editionID)
			if sourceErr != nil {
				job.update(func(st *collectionFetchStatus) {
					st.Done++
					st.Failed++
					st.Error = "edition has no available source"
				})
				s.publishCollectionFetch(job)
				continue
			}
			_, fetchErr := s.Shelf.FetchSourceWithProgress(ctx, bookID, source.ID, nil)
			job.update(func(st *collectionFetchStatus) {
				st.Done++
				if fetchErr != nil {
					st.Failed++
					st.Error = fetchErr.Error()
				} else {
					st.Added++
				}
			})
			s.publishCollectionFetch(job)
			if ctx.Err() != nil {
				job.update(func(st *collectionFetchStatus) {
					st.Status = "cancelled"
					st.CurrentBookID = 0
					st.CurrentTitle = ""
				})
				s.publishCollectionFetch(job)
				return
			}
			continue
		}

		if translations == nil {
			// Fallback for databases without the editions layer: a work with
			// mapped editions whose sources are not in this collection has no
			// safe source. A legacy merged work is only fetched when the user
			// explicitly allowed the uncertain translation.
			editionCount, _ := s.DB.BookEditionCount(bookID)
			seriesCount, countErr := s.DB.BookSeriesCount(bookID)
			if editionCount > 0 || (countErr == nil && seriesCount > 1 && !item.AllowUnverified) {
				skipAmbiguous()
				continue
			}
		}

		_, err := s.fetches.wait(ctx, bookID)
		job.update(func(st *collectionFetchStatus) {
			st.Done++
			if err != nil {
				st.Failed++
				st.Error = err.Error()
			} else {
				st.Added++
			}
		})
		s.publishCollectionFetch(job)
		if ctx.Err() != nil {
			job.update(func(st *collectionFetchStatus) {
				st.Status = "cancelled"
				st.CurrentBookID = 0
				st.CurrentTitle = ""
			})
			s.publishCollectionFetch(job)
			return
		}
	}
	job.update(func(st *collectionFetchStatus) {
		st.Status = "done"
		st.CurrentBookID = 0
		st.CurrentTitle = ""
	})
	s.publishCollectionFetch(job)
}

func (s *Server) publishCollectionFetch(job *collectionFetchJob) {
	if s.Broker != nil {
		s.Broker.Publish("collection-fetch", job.snapshot())
	}
}

func newCollectionFetchID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	return hex.EncodeToString(b[:])
}

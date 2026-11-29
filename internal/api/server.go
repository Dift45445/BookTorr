// Package api exposes the BookTorr REST API and the embedded Web UI.
package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/anacrolix/torrent/metainfo"

	"booktorr/internal/converter"
	"booktorr/internal/db"
	"booktorr/internal/events"
	"booktorr/internal/extractor"
	"booktorr/internal/mcp"
	"booktorr/internal/torrent"
)

// Server holds the HTTP dependencies.
type Server struct {
	DB      *db.DB
	Mgr     *torrent.Manager
	Shelf   *extractor.Service
	Broker  *events.Broker
	MCP     *mcp.Server
	WebFS   fs.FS
	DataDir string

	// ListenPort and OPDSOnly are filled by the command-line entry point.
	ListenPort int
	OPDSOnly   bool

	fetches   *fetchCoordinator
	audioJobs *audioJobStore
}

// NewServer creates an API server.
func NewServer(database *db.DB, mgr *torrent.Manager, shelf *extractor.Service, broker *events.Broker, webFS fs.FS, dataDir string) *Server {
	s := &Server{
		DB: database, Mgr: mgr, Shelf: shelf, Broker: broker,
		MCP: mcp.New(database, mgr, shelf), WebFS: webFS, DataDir: dataDir,
		ListenPort: 8090,
	}
	s.fetches = newFetchCoordinator(shelf, broker)
	s.audioJobs = newAudioJobStore()
	return s
}

// Handler returns the fully wired HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	mux.HandleFunc("PUT /api/settings", s.handleUpdateSettings)
	mux.HandleFunc("GET /opds", s.handleOPDSRoot)
	mux.HandleFunc("GET /opds/", s.handleOPDSRoot)
	mux.HandleFunc("GET /opds/opensearch.xml", s.handleOPDSOpenSearch)
	mux.HandleFunc("GET /opds/search", s.handleOPDSSearch)
	mux.HandleFunc("GET /opds/shelf", s.handleOPDSShelf)
	mux.HandleFunc("GET /opds/books", s.handleOPDSBooks)
	mux.HandleFunc("GET /opds/audio", s.handleOPDSAudio)
	mux.HandleFunc("GET /opds/torrents", s.handleOPDSTorrents)
	mux.HandleFunc("GET /opds/torrents/{hash}", s.handleOPDSTorrent)
	mux.HandleFunc("GET /opds/genres", s.handleOPDSGenres)
	mux.HandleFunc("GET /opds/genres/{code}", s.handleOPDSGenre)
	mux.HandleFunc("GET /opds/authors", s.handleOPDSAuthors)
	mux.HandleFunc("GET /opds/authors/{name}", s.handleOPDSAuthor)
	mux.HandleFunc("GET /opds/series", s.handleOPDSSeries)
	mux.HandleFunc("GET /opds/series/{name}", s.handleOPDSSeriesBooks)

	if s.OPDSOnly {
		mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/opds", http.StatusFound)
		})
		mux.HandleFunc("GET /api/books/{id}/download", s.handleDownloadBook)
		mux.HandleFunc("GET /api/books/{id}/playlist.m3u8", s.handleBookPlaylist)
		mux.HandleFunc("GET /api/books/{id}/audio/{idx}/{file}", s.handleStreamAudio)
		mux.HandleFunc("GET /api/books/{id}/audio/{idx}", s.handleStreamAudio)
		mux.HandleFunc("GET /api/books/{id}/cover", s.handleBookCover)
		mux.HandleFunc("GET /api/books/{id}/cover.jpg", s.handleBookCover)
		mux.HandleFunc("GET /api/shelf/{id}/cover", s.handleShelfCover)
		mux.HandleFunc("GET /api/speedtest", s.handleSpeedtest)
		return recoverMiddleware(corsMiddleware(s.authMiddleware(mux)))
	}

	mux.HandleFunc("GET /api/torrents", s.handleListTorrents)
	mux.HandleFunc("POST /api/torrents", s.handleAddTorrent)
	mux.HandleFunc("POST /api/torrents/{hash}/replace", s.handleReplaceTorrent)
	mux.HandleFunc("DELETE /api/torrents/{hash}", s.handleDeleteTorrent)
	mux.HandleFunc("PUT /api/torrents/{hash}/priority", s.handleSetTorrentPriority)
	mux.HandleFunc("POST /api/torrents/{hash}/inpx", s.handleAttachINPX)
	mux.HandleFunc("POST /api/torrents/network-pause", s.handleNetworkPause)
	mux.HandleFunc("GET /api/catalog", s.handleCatalog)
	mux.HandleFunc("GET /api/catalog/authors", s.handleCatalogAuthors)
	mux.HandleFunc("GET /api/catalog/series", s.handleCatalogSeries)
	mux.HandleFunc("GET /api/catalog/genres", s.handleCatalogGenres)
	mux.HandleFunc("POST /api/maintenance/vacuum", s.handleVacuum)
	mux.HandleFunc("POST /api/maintenance/clear-cache", s.handleClearCache)
	mux.HandleFunc("GET /api/books/search", s.handleSearch)
	mux.HandleFunc("GET /api/books", s.handleSearch)
	mux.HandleFunc("GET /api/books/{id}", s.handleGetBook)
	mux.HandleFunc("PUT /api/books/{id}/meta", s.handleUpdateBookMeta)
	mux.HandleFunc("POST /api/books/{id}/fetch", s.handleFetchBook)
	mux.HandleFunc("GET /api/books/{id}/download", s.handleDownloadBook)
	mux.HandleFunc("GET /api/books/{id}/playlist.m3u8", s.handleBookPlaylist)
	mux.HandleFunc("GET /api/books/{id}/audio/{idx}/{file}", s.handleStreamAudio)
	mux.HandleFunc("GET /api/books/{id}/audio/{idx}", s.handleStreamAudio)
	mux.HandleFunc("POST /api/books/{id}/open-local", s.handleOpenLocal)
	mux.HandleFunc("GET /api/favorites", s.handleFavorites)
	mux.HandleFunc("GET /api/search-presets", s.handleListPresets)
	mux.HandleFunc("POST /api/search-presets", s.handleSavePreset)
	mux.HandleFunc("DELETE /api/search-presets/{id}", s.handleDeletePreset)
	mux.HandleFunc("GET /api/authors", s.handleListFavoriteAuthors)
	mux.HandleFunc("POST /api/authors", s.handleAddFavoriteAuthor)
	mux.HandleFunc("DELETE /api/authors/{name}", s.handleDeleteFavoriteAuthor)
	mux.HandleFunc("GET /api/authors/new-releases", s.handleNewReleases)
	mux.HandleFunc("GET /api/user/export", s.handleExportUserData)
	mux.HandleFunc("POST /api/user/import", s.handleImportUserData)
	mux.HandleFunc("GET /api/shelf", s.handleListShelf)
	mux.HandleFunc("GET /api/shelf/export", s.handleExportShelf)
	mux.HandleFunc("POST /api/shelf/import", s.handleImportShelf)
	mux.HandleFunc("POST /api/shelf/open-folder", s.handleOpenShelfFolder)
	mux.HandleFunc("DELETE /api/shelf/{id}", s.handleDeleteShelf)
	mux.HandleFunc("POST /api/shelf/{book_id}/download-audio", s.handleDownloadAudio)
	mux.HandleFunc("DELETE /api/shelf/{book_id}/download-audio", s.handleDeleteAudio)
	mux.HandleFunc("GET /api/shelf/{book_id}/audio-status", s.handleAudioStatus)
	mux.HandleFunc("GET /api/books/{id}/cover", s.handleBookCover)
	mux.HandleFunc("GET /api/books/{id}/cover.jpg", s.handleBookCover)
	mux.HandleFunc("GET /api/shelf/{id}/cover", s.handleShelfCover)
	mux.HandleFunc("GET /api/speedtest", s.handleSpeedtest)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("GET /api/mcp", s.handleMCP)
	mux.HandleFunc("POST /api/mcp", s.handleMCP)

	if s.WebFS != nil {
		mux.Handle("GET /", http.FileServer(http.FS(s.WebFS)))
	} else {
		mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})
	}

	return recoverMiddleware(corsMiddleware(s.authMiddleware(mux)))
}

// corsMiddleware allows the Web UI to talk to a remote BookTorr instance. The
// Android WebView and desktop browsers send a preflight OPTIONS request that
// carries no Authorization header, so OPTIONS must be answered here вЂ” before
// authMiddleware вЂ” otherwise the remote mode fails with 401.
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Range")
		w.Header().Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Content-Disposition, Accept-Ranges")
		w.Header().Set("Access-Control-Max-Age", "86400")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isLocalRequest reports whether the request came from this machine. Used to
// keep desktop-only actions (opening a folder in the file manager) local.
func isLocalRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil {
		return false
	}
	return ip.IsLoopback()
}

func recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("booktorr: panic serving %s %s: %v\n%s", r.Method, r.URL.Path, rec, debug.Stack())
				writeError(w, http.StatusInternalServerError, "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("booktorr: encode response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	cacheBytes := int64(0)
	pieceBytes := int64(0)
	if s.Mgr != nil {
		cacheBytes = s.Mgr.CacheSizeOnDisk()
		pieceBytes = s.Mgr.CacheSize()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "ok",
		"cache_bytes": cacheBytes,
		"piece_bytes": pieceBytes,
		"db_bytes":    fileSize(filepath.Join(s.DataDir, "booktorr.db")),
		"time":        time.Now().UTC(),
	})
}

// handleSpeedtest streams a fixed amount of zero bytes for the connection
// test in Settings. It never allocates the whole payload in RAM.
func (s *Server) handleSpeedtest(w http.ResponseWriter, r *http.Request) {
	const (
		defaultBytes = 8 << 20
		maxBytes     = 32 << 20
		chunkBytes   = 64 << 10
	)
	size := int64(defaultBytes)
	if raw := strings.TrimSpace(r.URL.Query().Get("bytes")); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			size = parsed
		}
	}
	if size > maxBytes {
		size = maxBytes
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	buf := make([]byte, chunkBytes)
	for remaining := size; remaining > 0; {
		n := int64(len(buf))
		if remaining < n {
			n = remaining
		}
		if _, err := w.Write(buf[:n]); err != nil {
			return
		}
		remaining -= n
	}
}

type networkPauseRequest struct {
	Paused bool `json:"paused"`
}

func (s *Server) handleNetworkPause(w http.ResponseWriter, r *http.Request) {
	if s.Mgr == nil {
		writeError(w, http.StatusServiceUnavailable, "torrent manager is not configured")
		return
	}
	var req networkPauseRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	s.Mgr.SetNetworkPaused(req.Paused)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paused": req.Paused})
}

func (s *Server) handleClearCache(w http.ResponseWriter, r *http.Request) {
	var freed int64
	if s.Mgr != nil {
		freed = s.Mgr.ClearCache()
	}
	debug.FreeOSMemory()
	cacheBytes := int64(0)
	if s.Mgr != nil {
		cacheBytes = s.Mgr.CacheSizeOnDisk()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"freed_bytes": freed,
		"cache_bytes": cacheBytes,
		"db_bytes":    fileSize(filepath.Join(s.DataDir, "booktorr.db")),
	})
}

// ---- torrents ----

type addTorrentRequest struct {
	Magnet  string `json:"magnet"`
	Torrent string `json:"torrent"` // base64-encoded .torrent
}

type torrentSource struct {
	Magnet string
	Data   []byte
}

func readTorrentSource(w http.ResponseWriter, r *http.Request) (torrentSource, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<20)
	ct := r.Header.Get("Content-Type")

	switch {
	case strings.HasPrefix(ct, "multipart/form-data"):
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			return torrentSource{}, fmt.Errorf("invalid multipart form: %w", err)
		}
		if magnet := strings.TrimSpace(r.FormValue("magnet")); magnet != "" {
			return parseMagnetSource(magnet)
		}
		file, _, ferr := r.FormFile("file")
		if ferr != nil {
			file, _, ferr = r.FormFile("torrent")
		}
		if ferr != nil {
			return torrentSource{}, errors.New("no magnet or .torrent file supplied")
		}
		defer file.Close()
		data, err := io.ReadAll(file)
		if err != nil {
			return torrentSource{}, fmt.Errorf("read torrent: %w", err)
		}
		return parseTorrentSource(data)

	case strings.HasPrefix(ct, "application/json"):
		var req addTorrentRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return torrentSource{}, fmt.Errorf("invalid json: %w", err)
		}
		if magnet := strings.TrimSpace(req.Magnet); magnet != "" {
			return parseMagnetSource(magnet)
		}
		data, err := decodeBase64(req.Torrent)
		if err != nil || len(data) == 0 {
			return torrentSource{}, errors.New("no magnet or torrent in request")
		}
		return parseTorrentSource(data)

	default:
		data, err := io.ReadAll(r.Body)
		if err != nil {
			return torrentSource{}, fmt.Errorf("read body: %w", err)
		}
		text := strings.TrimSpace(string(data))
		if strings.HasPrefix(text, "magnet:") {
			return parseMagnetSource(text)
		}
		return parseTorrentSource(data)
	}
}

func parseMagnetSource(uri string) (torrentSource, error) {
	m, err := metainfo.ParseMagnetUri(uri)
	if err != nil {
		return torrentSource{}, fmt.Errorf("invalid magnet: %w", err)
	}
	if m.InfoHash.HexString() == strings.Repeat("0", 40) {
		return torrentSource{}, errors.New("magnet has no info hash")
	}
	return torrentSource{Magnet: uri}, nil
}

func parseTorrentSource(data []byte) (torrentSource, error) {
	if len(data) == 0 {
		return torrentSource{}, errors.New("empty .torrent file")
	}
	mi, err := metainfo.Load(bytes.NewReader(data))
	if err != nil {
		return torrentSource{}, fmt.Errorf("invalid .torrent file: %w", err)
	}
	if mi.HashInfoBytes().HexString() == strings.Repeat("0", 40) {
		return torrentSource{}, errors.New("invalid .torrent info hash")
	}
	return torrentSource{Data: data}, nil
}

func (s *Server) handleAddTorrent(w http.ResponseWriter, r *http.Request) {
	if s.Mgr == nil {
		writeError(w, http.StatusServiceUnavailable, "torrent manager is not configured")
		return
	}
	src, err := readTorrentSource(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var hash string
	if src.Magnet != "" {
		hash, err = s.Mgr.AddMagnet(src.Magnet)
	} else {
		hash, err = s.Mgr.AddTorrentBytes(src.Data)
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.DB.InvalidateCatalogCache()
	writeJSON(w, http.StatusAccepted, map[string]string{"info_hash": hash, "status": "accepted"})
}

func (s *Server) handleReplaceTorrent(w http.ResponseWriter, r *http.Request) {
	if s.Mgr == nil {
		writeError(w, http.StatusServiceUnavailable, "torrent manager is not configured")
		return
	}
	oldHash := strings.ToLower(strings.TrimSpace(r.PathValue("hash")))
	if !validInfoHash(oldHash) {
		writeError(w, http.StatusBadRequest, "invalid info hash")
		return
	}
	src, err := readTorrentSource(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	result, err := s.Mgr.Replace(oldHash, src.Magnet, src.Data)
	if err != nil {
		switch {
		case errors.Is(err, torrent.ErrTorrentNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, torrent.ErrTorrentExists), errors.Is(err, torrent.ErrTorrentBusy):
			writeError(w, http.StatusConflict, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":            true,
		"status":        "accepted",
		"old_info_hash": result.OldHash,
		"info_hash":     result.NewHash,
		"reindexed":     result.Reindexed,
		"books":         result.Books,
	})
}

func decodeBase64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("empty")
	}
	if idx := strings.Index(s, "base64,"); idx >= 0 {
		s = s[idx+len("base64,"):]
	}
	return base64.StdEncoding.DecodeString(s)
}

func (s *Server) handleListTorrents(w http.ResponseWriter, r *http.Request) {
	if s.Mgr == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"torrents": []torrent.Info{}, "cache_bytes": 0, "piece_bytes": 0, "db_bytes": 0,
		})
		return
	}
	list := s.Mgr.List()
	if list == nil {
		list = []torrent.Info{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"torrents":    list,
		"cache_bytes": s.Mgr.CacheSizeOnDisk(),
		"piece_bytes": s.Mgr.CacheSize(),
		"db_bytes":    fileSize(filepath.Join(s.DataDir, "booktorr.db")),
	})
}

func (s *Server) handleDeleteTorrent(w http.ResponseWriter, r *http.Request) {
	hash := r.PathValue("hash")
	keep := false
	switch strings.ToLower(r.URL.Query().Get("keep_shelf")) {
	case "1", "true", "yes":
		keep = true
	}
	if err := s.Mgr.Delete(hash, keep); err != nil {
		if errors.Is(err, torrent.ErrTorrentNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSetTorrentPriority(w http.ResponseWriter, r *http.Request) {
	if s.Mgr == nil {
		writeError(w, http.StatusServiceUnavailable, "torrent manager is not configured")
		return
	}
	hash := r.PathValue("hash")
	if !validInfoHash(hash) {
		writeError(w, http.StatusBadRequest, "invalid info hash")
		return
	}
	var req struct {
		Priority int `json:"priority"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if err := s.Mgr.SetPriority(hash, req.Priority); err != nil {
		if errors.Is(err, torrent.ErrTorrentNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "priority": req.Priority})
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	limit := parseIntDefault(qs.Get("limit"), 500)
	view, err := s.DB.CatalogView(qs.Get("torrent"), qs.Get("prefix"), qs.Get("q"), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tab := strings.ToLower(strings.TrimSpace(qs.Get("tab")))
	switch tab {
	case "", "genres", "authors", "series":
	default:
		tab = "genres"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"torrent": strings.ToLower(strings.TrimSpace(qs.Get("torrent"))),
		"tab":     tab,
		"genres":  view.Genres,
		"authors": view.Authors,
		"series":  view.Series,
		"langs":   view.Langs,
		"exts":    view.Exts,
	})
}

func (s *Server) handleCatalogAuthors(w http.ResponseWriter, r *http.Request) {
	s.writeCatalog(w, r, s.DB.ListAuthors)
}

func (s *Server) handleCatalogSeries(w http.ResponseWriter, r *http.Request) {
	s.writeCatalog(w, r, s.DB.ListSeries)
}

func (s *Server) handleCatalogGenres(w http.ResponseWriter, r *http.Request) {
	s.writeCatalog(w, r, s.DB.ListGenres)
}

func (s *Server) writeCatalog(w http.ResponseWriter, r *http.Request, list func(string, int) ([]db.CatalogFacet, error)) {
	limit := parseIntDefault(r.URL.Query().Get("limit"), 50)
	if limit > 500 {
		limit = 500
	}
	items, err := list(r.URL.Query().Get("q"), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []db.CatalogFacet{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleVacuum(w http.ResponseWriter, r *http.Request) {
	path := filepath.Join(s.DataDir, "booktorr.db")
	before := fileSize(path)
	if err := s.DB.Vacuum(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	after := fileSize(path)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "before_bytes": before, "after_bytes": after,
	})
}

func fileSize(path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return st.Size()
}

func (s *Server) handleAttachINPX(w http.ResponseWriter, r *http.Request) {
	hash := r.PathValue("hash")
	if !validInfoHash(hash) {
		writeError(w, http.StatusBadRequest, "invalid info hash")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<30)

	var (
		rx   io.ReaderAt
		size int64
	)

	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(64 << 20); err != nil {
			writeError(w, http.StatusBadRequest, "invalid multipart form: "+err.Error())
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "file field is required")
			return
		}
		defer file.Close()
		tmpPath := filepath.Join(s.DataDir, "inpx", hash+".inpx")
		if err := os.MkdirAll(filepath.Dir(tmpPath), 0o755); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		f, err := os.Create(tmpPath)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		n, cerr := io.Copy(f, file)
		if cerr != nil {
			f.Close()
			writeError(w, http.StatusBadRequest, "save inpx: "+cerr.Error())
			return
		}
		if err := f.Close(); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		opened, err := os.Open(tmpPath)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		defer opened.Close()
		rx, size = opened, n
	} else {
		tmpPath := filepath.Join(s.DataDir, "inpx", hash+".inpx")
		if err := os.MkdirAll(filepath.Dir(tmpPath), 0o755); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		f, err := os.Create(tmpPath)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		n, cerr := io.Copy(f, r.Body)
		if cerr != nil {
			f.Close()
			writeError(w, http.StatusBadRequest, "save inpx: "+cerr.Error())
			return
		}
		if err := f.Close(); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		opened, err := os.Open(tmpPath)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		defer opened.Close()
		rx, size = opened, n
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
	defer cancel()
	n, err := s.Mgr.AttachINPX(ctx, hash, rx, size)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "books": n})
}

// ---- books ----

type sourceJSON struct {
	SourceID    int64  `json:"source_id"`
	TorrentID   int64  `json:"torrent_id"`
	TorrentHash string `json:"torrent_hash"`
	TorrentName string `json:"torrent_name"`
	ArchiveName string `json:"archive_name,omitempty"`
	FileName    string `json:"file_name,omitempty"`
	Ext         string `json:"ext"`
	FileSize    int64  `json:"file_size"`
	LibID       string `json:"lib_id,omitempty"`
	LibRate     int    `json:"lib_rate"`
	Priority    int    `json:"priority"`
	Peers       int    `json:"peers"`
	Cached      bool   `json:"cached"`
}

type audioTrackJSON struct {
	Index    int    `json:"index"`
	Title    string `json:"title"`
	FileName string `json:"file_name"`
	Ext      string `json:"ext"`
	Size     int64  `json:"size"`
}

type fileJSON struct {
	SourceID    int64  `json:"source_id"`
	FileName    string `json:"file_name"`
	ArchiveName string `json:"archive_name,omitempty"`
	Ext         string `json:"ext"`
	Size        int64  `json:"size"`
}

func isAudioBookExt(ext string) bool {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), ".")) {
	case "mp3", "m4b", "m4a", "ogg", "opus", "flac", "audio":
		return true
	default:
		return false
	}
}

type bookJSON struct {
	ID              int64            `json:"id"`
	TorrentID       int64            `json:"torrent_id"`
	ArchiveName     string           `json:"archive_name"`
	FileName        string           `json:"file_name"`
	Ext             string           `json:"ext"`
	Title           string           `json:"title"`
	Authors         string           `json:"authors"`
	Series          string           `json:"series"`
	SeriesNo        int              `json:"series_no"`
	Genre           string           `json:"genre"`
	Lang            string           `json:"lang"`
	Year            int              `json:"year"`
	FileSize        int64            `json:"file_size"`
	LibID           string           `json:"lib_id"`
	LibRate         int              `json:"lib_rate"`
	Date            string           `json:"date"`
	Keywords        string           `json:"keywords"`
	OnShelf         bool             `json:"on_shelf"`
	IsFavorite      bool             `json:"is_favorite"`
	UserRating      int              `json:"user_rating"`
	ReadingProgress int              `json:"reading_progress"`
	Review          string           `json:"review"`
	CustomTags      string           `json:"custom_tags"`
	CreatedAt       string           `json:"created_at,omitempty"`
	HasAudio        bool             `json:"has_audio"`
	Sources         []sourceJSON     `json:"sources"`
	Files           []fileJSON       `json:"files"`
	Tracks          []audioTrackJSON `json:"tracks,omitempty"`
}

func toSourceJSON(src db.BookSource) sourceJSON {
	return sourceJSON{
		SourceID: src.ID, TorrentID: src.TorrentID, TorrentHash: src.TorrentHash,
		TorrentName: src.TorrentName, ArchiveName: src.ArchiveName, FileName: src.FileName,
		Ext: src.Ext, FileSize: src.FileSize, LibID: src.LibID, LibRate: src.LibRate,
		Priority: src.Priority, Peers: src.Peers, Cached: src.Cached,
	}
}

func toBookJSON(b db.Book) bookJSON {
	out := bookJSON{
		ID: b.ID, TorrentID: b.TorrentID, ArchiveName: b.ArchiveName, FileName: b.FileName,
		Ext: b.Ext, Title: b.Title, Authors: b.Authors, Series: b.Series, SeriesNo: b.SeriesNo,
		Genre: b.Genre, Lang: b.Lang, Year: b.Year, FileSize: b.FileSize, LibID: b.LibID,
		LibRate: b.LibRate, Date: b.Date, Keywords: b.Keywords, OnShelf: b.OnShelf,
		IsFavorite: b.IsFavorite, UserRating: b.UserRating, ReadingProgress: b.ReadingProgress,
		Review: b.Review, CustomTags: b.CustomTags, CreatedAt: b.CreatedAt,
	}
	out.Sources = make([]sourceJSON, 0, len(b.Sources))
	out.Files = make([]fileJSON, 0)
	for _, src := range b.Sources {
		out.Sources = append(out.Sources, toSourceJSON(src))
		if isAudioBookExt(src.Ext) {
			out.HasAudio = true
			continue
		}
		if src.ArchiveName != "" {
			// Archive-backed sources are extracted through the main download
			// path and cannot be fetched by source_id directly.
			continue
		}
		out.Files = append(out.Files, fileJSON{
			SourceID: src.ID, FileName: src.FileName, ArchiveName: src.ArchiveName,
			Ext: src.Ext, Size: src.FileSize,
		})
	}
	if len(b.Tracks) > 0 {
		out.HasAudio = true
		out.Tracks = make([]audioTrackJSON, 0, len(b.Tracks))
		for _, track := range b.Tracks {
			out.Tracks = append(out.Tracks, audioTrackJSON{
				Index: track.Index, Title: track.Title, FileName: track.FileName,
				Ext: track.Ext, Size: track.Size,
			})
		}
	}
	return out
}

func (s *Server) attachLiveSources(b *db.Book) {
	if s.Mgr != nil {
		if sources, err := s.Mgr.ListBookSources(b.ID, ""); err == nil {
			b.Sources = sources
		}
	}
	hasAudio := strings.EqualFold(b.Ext, "audio")
	for _, src := range b.Sources {
		if isAudioBookExt(src.Ext) {
			hasAudio = true
			break
		}
	}
	if hasAudio {
		if tracks, err := s.DB.GetBookAudioTracks(b.ID); err == nil {
			b.Tracks = tracks
		}
	}
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	page := parseIntDefault(qs.Get("page"), 1)
	pageSize := parseIntDefault(qs.Get("page_size"), 24)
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
	switch strings.ToLower(qs.Get("favorite")) {
	case "1", "true", "yes":
		params.FavoriteOnly = true
	}

	books, total, err := s.DB.SearchBooksAdvanced(params)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]bookJSON, 0, len(books))
	for i := range books {
		s.attachLiveSources(&books[i])
		out = append(out, toBookJSON(books[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"books":     out,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

type bookMetaRequest struct {
	IsFavorite      *bool   `json:"is_favorite"`
	UserRating      *int    `json:"user_rating"`
	ReadingProgress *int    `json:"reading_progress"`
	Review          *string `json:"review"`
	CustomTags      *string `json:"custom_tags"`
}

func (s *Server) handleUpdateBookMeta(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid book id")
		return
	}
	book, err := s.DB.GetBook(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "book not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var req bookMetaRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	meta, err := s.DB.GetUserBookMeta(book.DedupHash)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.IsFavorite != nil {
		meta.IsFavorite = *req.IsFavorite
	}
	if req.UserRating != nil {
		meta.UserRating = *req.UserRating
	}
	if req.ReadingProgress != nil {
		meta.ReadingProgress = *req.ReadingProgress
	}
	if req.Review != nil {
		meta.Review = *req.Review
	}
	if req.CustomTags != nil {
		meta.CustomTags = *req.CustomTags
	}
	if err := s.DB.UpsertUserBookMeta(*meta); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "meta": meta})
}

func (s *Server) handleFavorites(w http.ResponseWriter, r *http.Request) {
	page := parseIntDefault(r.URL.Query().Get("page"), 1)
	pageSize := parseIntDefault(r.URL.Query().Get("page_size"), 24)
	if pageSize > 100 {
		pageSize = 100
	}
	books, total, err := s.DB.SearchBooksAdvanced(db.SearchParams{
		FavoriteOnly: true, Page: page, PageSize: pageSize,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]bookJSON, 0, len(books))
	for i := range books {
		s.attachLiveSources(&books[i])
		out = append(out, toBookJSON(books[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"books": out, "total": total, "page": page, "page_size": pageSize,
	})
}

func (s *Server) handleListPresets(w http.ResponseWriter, r *http.Request) {
	presets, err := s.DB.ListSearchPresets()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"presets": presets})
}

type savePresetRequest struct {
	Name    string          `json:"name"`
	Query   string          `json:"query"`
	Filters json.RawMessage `json:"filters"`
}

func (s *Server) handleSavePreset(w http.ResponseWriter, r *http.Request) {
	var req savePresetRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	filters := strings.TrimSpace(string(req.Filters))
	if filters == "" || filters == "null" {
		filters = "{}"
	}
	id, err := s.DB.SaveSearchPreset(req.Name, req.Query, filters)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleDeletePreset(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid preset id")
		return
	}
	if err := s.DB.DeleteSearchPreset(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListFavoriteAuthors(w http.ResponseWriter, r *http.Request) {
	authors, err := s.DB.ListFavoriteAuthors()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"authors": authors})
}

func (s *Server) handleAddFavoriteAuthor(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AuthorName string `json:"author_name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if err := s.DB.AddFavoriteAuthor(req.AuthorName); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteFavoriteAuthor(w http.ResponseWriter, r *http.Request) {
	if err := s.DB.RemoveFavoriteAuthor(r.PathValue("name")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleNewReleases(w http.ResponseWriter, r *http.Request) {
	limit := parseIntDefault(r.URL.Query().Get("limit"), 20)
	books, err := s.DB.NewReleases(limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.DB.MarkFavoriteAuthorsChecked()
	out := make([]bookJSON, 0, len(books))
	for i := range books {
		s.attachLiveSources(&books[i])
		out = append(out, toBookJSON(books[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"books": out})
}

func (s *Server) handleExportUserData(w http.ResponseWriter, r *http.Request) {
	data, err := s.DB.ExportUserData()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="booktorr-user-data.json"`)
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleImportUserData(w http.ResponseWriter, r *http.Request) {
	var data db.UserDataExport
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20)).Decode(&data); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if err := s.DB.ImportUserData(&data); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "books": len(data.Books), "presets": len(data.Presets),
		"favorite_authors": len(data.FavoriteAuthors),
	})
}

func (s *Server) handleGetBook(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid book id")
		return
	}
	book, err := s.DB.GetBook(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "book not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.attachLiveSources(book)
	resp := map[string]any{"book": toBookJSON(*book)}
	if item, err := s.DB.GetShelfItemByBookID(id); err == nil {
		resp["shelf"] = toShelfJSON(*item)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFetchBook(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid book id")
		return
	}
	item, err := s.fetches.wait(r.Context(), id)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "book not found")
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "download timed out")
			return
		}
		writeError(w, http.StatusInternalServerError, sourceErrorMessage(err))
		return
	}
	s.notifyShelfChange(item.BookID)
	writeJSON(w, http.StatusOK, toShelfJSON(*item))
}

func (s *Server) handleDownloadBook(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid book id")
		return
	}
	if s.Mgr != nil {
		defer func() { go s.Mgr.EvictCache() }()
	}
	format := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("format")), "."))
	sourceID, _ := strconv.ParseInt(r.URL.Query().Get("source_id"), 10, 64)

	if sourceID == 0 && format == "epub" {
		book, err := s.DB.GetBook(id)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "book not found")
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if bookExt := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(book.Ext), ".")); bookExt != "fb2" {
			writeError(w, http.StatusBadRequest, "Конвертация в EPUB поддерживается только для формата FB2. Скачайте файл в оригинальном формате")
			return
		}
	}

	if sourceID > 0 {
		sources, err := s.DB.ListSources(id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		var src *db.BookSource
		for i := range sources {
			if sources[i].ID == sourceID {
				src = &sources[i]
				break
			}
		}
		if src == nil {
			writeError(w, http.StatusNotFound, "book source not found")
			return
		}
		srcExt := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(src.Ext), "."))
		if format == "epub" && srcExt != "fb2" {
			writeError(w, http.StatusBadRequest, "Конвертация в EPUB поддерживается только для формата FB2. Скачайте файл в оригинальном формате")
			return
		}
		if src.ArchiveName != "" {
			writeError(w, http.StatusBadRequest, "источник находится внутри архива; используйте обычное скачивание книги")
			return
		}
		if s.Mgr == nil {
			writeError(w, http.StatusServiceUnavailable, "torrent manager is not configured")
			return
		}
		path, err := s.Mgr.EnsureFileDownloaded(r.Context(), src.TorrentHash, src.FileName)
		if err != nil {
			if r.Context().Err() != nil {
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.serveBookDownload(w, r, path, filepath.Base(src.FileName), src.Ext, format)
		return
	}

	// OPDS readers often close the connection right after starting a download.
	// Detach the extraction from the request context so the book still lands on
	// the shelf and the Web UI sees it on the next refresh.
	fetchCtx := context.WithoutCancel(r.Context())
	item, err := s.fetches.wait(fetchCtx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "book not found")
			return
		}
		if r.Context().Err() != nil {
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.notifyShelfChange(item.BookID)
	s.serveBookDownload(w, r, item.LocalPath, extractor.DownloadName(&item.Book), item.Book.Ext, format)
}

// notifyShelfChange tells connected Web UIs that a book was added to the shelf,
// which keeps OPDS downloads and the browser in sync.
func (s *Server) notifyShelfChange(bookID int64) {
	if s.Broker == nil {
		return
	}
	s.Broker.Publish("catalog", map[string]any{"reason": "shelf", "book_id": bookID})
}

// sourceErrorMessage turns low-level torrent errors into an actionable hint.
// "source stalled" almost always means the swarm has no peers yet, which is
// confusing when shown verbatim in the UI or a reader.
func sourceErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	const noPeers = "РЅРµС‚ РґРѕСЃС‚СѓРїРЅС‹С… РїРёСЂРѕРІ РґР»СЏ СЌС‚РѕР№ СЂР°Р·РґР°С‡Рё: РІРєР»СЋС‡РёС‚Рµ СЂР°Р·РґР°С‡Сѓ РІ РєР»РёРµРЅС‚Рµ РёР»Рё РїРѕРґРѕР¶РґРёС‚Рµ, РїРѕРєР° РїРѕСЏРІСЏС‚СЃСЏ СЃРёРґС‹"
	if errors.Is(err, torrent.ErrSourceStalled) {
		return noPeers
	}
	if errors.Is(err, torrent.ErrTorrentNotFound) {
		return "СЂР°Р·РґР°С‡Р° РЅРµ Р·Р°РіСЂСѓР¶РµРЅР°: РґРѕР±Р°РІСЊС‚Рµ РµС‘ Р·Р°РЅРѕРІРѕ РЅР° РІРєР»Р°РґРєРµ В«РўРѕСЂСЂРµРЅС‚С‹В»"
	}
	if errors.Is(err, torrent.ErrFileNotFound) {
		return "С„Р°Р№Р» РєРЅРёРіРё РЅРµ РЅР°Р№РґРµРЅ РІ СЂР°Р·РґР°С‡Рµ: РІРѕР·РјРѕР¶РЅРѕ, СЂР°Р·РґР°С‡Р° Р±С‹Р»Р° Р·Р°РјРµРЅРµРЅР°"
	}
	// WithBookArchive aggregates per-source failures into one string, so the
	// sentinel is no longer wrapped; match the text to keep the hint useful.
	if strings.Contains(err.Error(), torrent.ErrSourceStalled.Error()) {
		return noPeers
	}
	return err.Error()
}

// serveBookDownload streams a local book file, optionally converting FB2 to EPUB.
func (s *Server) serveBookDownload(w http.ResponseWriter, r *http.Request, sourcePath, name, ext, format string) {
	bookExt := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	if format == "epub" {
		if bookExt != "fb2" {
			writeError(w, http.StatusBadRequest, "Конвертация в EPUB поддерживается только для формата FB2. Скачайте файл в оригинальном формате")
			return
		}
		tmp, err := os.CreateTemp("", "booktorr-convert-*.epub")
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		tmpPath := tmp.Name()
		if err := tmp.Close(); err != nil {
			os.Remove(tmpPath)
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		defer os.Remove(tmpPath)
		if err := converter.ConvertFile(sourcePath, tmpPath); err != nil {
			writeError(w, http.StatusInternalServerError, "convert fb2 to epub: "+err.Error())
			return
		}
		sourcePath = tmpPath
		name = strings.TrimSuffix(name, "."+bookExt) + ".epub"
	} else if format != "" && format != bookExt {
		writeError(w, http.StatusBadRequest, "unsupported format conversion: "+bookExt+" -> "+format)
		return
	}

	contentType := extractor.MIMEForExt(ext)
	if format == "epub" {
		contentType = "application/epub+zip"
	}
	f, err := os.Open(sourcePath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": name})
	if disposition == "" {
		disposition = `attachment; filename="book.bin"`
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", disposition)
	http.ServeContent(w, r, name, st.ModTime(), f)
}

func (s *Server) handleStreamAudio(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid book id")
		return
	}
	trackIdx, err := strconv.Atoi(r.PathValue("idx"))
	if err != nil || trackIdx < 0 {
		writeError(w, http.StatusNotFound, "audio track not found")
		return
	}
	if _, err := s.DB.GetBook(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "book not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tracks, err := s.DB.GetBookAudioTracks(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if trackIdx >= len(tracks) {
		writeError(w, http.StatusNotFound, "audio track not found")
		return
	}
	track := tracks[trackIdx]
	if offline := s.offlineAudioPath(id, trackIdx); offline != "" {
		f, err := os.Open(offline)
		if err == nil {
			defer f.Close()
			if info, statErr := f.Stat(); statErr == nil {
				w.Header().Set("Content-Type", audioContentType(track.Ext))
				http.ServeContent(w, r, filepath.Base(offline), info.ModTime(), f)
				return
			}
		}
	}
	if s.Mgr == nil {
		writeError(w, http.StatusServiceUnavailable, "torrent manager is not configured")
		return
	}
	prefetch := func() {
		if trackIdx+1 >= len(tracks) {
			return
		}
		next := tracks[trackIdx+1]
		go s.Mgr.PrefetchAudioTrack(context.Background(), next.TorrentHash, next.FileName, 2<<20)
	}
	stream, err := s.Mgr.OpenAudioTrack(r.Context(), track.TorrentHash, track.FileName, prefetch)
	if err != nil {
		if errors.Is(err, torrent.ErrTorrentNotFound) || errors.Is(err, torrent.ErrFileNotFound) {
			writeError(w, http.StatusNotFound, "audio track source not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer stream.Close()

	w.Header().Set("Content-Type", audioContentType(track.Ext))
	http.ServeContent(w, r, filepath.Base(track.FileName), time.Time{}, stream)
}

func (s *Server) handleBookPlaylist(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid book id")
		return
	}
	if _, err := s.DB.GetBook(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "book not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tracks, err := s.DB.GetBookAudioTracks(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(tracks) == 0 {
		writeError(w, http.StatusNotFound, "audiobook tracks not found")
		return
	}

	baseURL := requestBaseURL(r)
	tokenQuery := ""
	if cfg := s.authConfig(); cfg.Enabled && cfg.Token != "" {
		tokenQuery = "?token=" + url.QueryEscape(cfg.Token)
	}
	w.Header().Set("Content-Type", "audio/x-mpegurl; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"book-%d.m3u8\"", id))
	fmt.Fprintln(w, "#EXTM3U")
	for i, track := range tracks {
		title := strings.TrimSpace(track.Title)
		if title == "" {
			title = fmt.Sprintf("Р“Р»Р°РІР° %d", i+1)
		}
		title = strings.NewReplacer("\r", " ", "\n", " ").Replace(title)
		fmt.Fprintf(w, "#EXTINF:-1,Р“Р»Р°РІР° %d - %s\n%s/api/books/%d/audio/%d/stream.%s%s\n",
			i+1, title, baseURL, id, i, strings.ToLower(track.Ext), tokenQuery)
	}
}

func requestBaseURL(r *http.Request) string {
	scheme := firstForwardedValue(r.Header.Get("X-Forwarded-Proto"))
	if scheme == "" {
		scheme = "http"
		if r.TLS != nil {
			scheme = "https"
		}
	}
	host := firstForwardedValue(r.Header.Get("X-Forwarded-Host"))
	if host == "" {
		host = r.Host
	}
	return scheme + "://" + host
}

func firstForwardedValue(v string) string {
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

func audioContentType(ext string) string {
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "mp3":
		return "audio/mpeg"
	case "m4b", "m4a":
		return "audio/mp4"
	case "ogg", "opus":
		return "audio/ogg"
	case "flac":
		return "audio/flac"
	default:
		return "application/octet-stream"
	}
}

func (s *Server) handleOpenLocal(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid book id")
		return
	}
	// Opening a book may take a while for a fresh archive; keep the download
	// alive even if the browser gives up waiting.
	item, err := s.fetches.wait(context.WithoutCancel(r.Context()), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "book not found")
			return
		}
		if r.Context().Err() != nil {
			return
		}
		writeError(w, http.StatusInternalServerError, sourceErrorMessage(err))
		return
	}
	s.notifyShelfChange(item.BookID)
	if err := extractor.OpenInSystemReader(item.LocalPath); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": item.LocalPath})
}

// ---- shelf ----

type shelfJSON struct {
	ID          int64     `json:"id"`
	BookID      int64     `json:"book_id"`
	LocalPath   string    `json:"local_path"`
	Annotation  string    `json:"annotation"`
	Publisher   string    `json:"publisher,omitempty"`
	City        string    `json:"city,omitempty"`
	PubYear     string    `json:"pub_year,omitempty"`
	ISBN        string    `json:"isbn,omitempty"`
	Translators string    `json:"translators,omitempty"`
	HasCover    bool      `json:"has_cover"`
	CoverURL    string    `json:"cover_url,omitempty"`
	AddedAt     time.Time `json:"added_at"`
	Book        bookJSON  `json:"book"`

	AudioStatus   string  `json:"audio_status,omitempty"`
	AudioProgress float64 `json:"audio_progress,omitempty"`
	AudioDone     int64   `json:"audio_done_bytes,omitempty"`
	AudioTotal    int64   `json:"audio_total_bytes,omitempty"`
	OfflineAudio  bool    `json:"offline_audio"`
}

func toShelfJSON(it db.ShelfItem) shelfJSON {
	out := shelfJSON{
		ID: it.ID, BookID: it.BookID, LocalPath: it.LocalPath,
		Annotation: it.Annotation, Publisher: it.Publisher, City: it.City,
		PubYear: it.PubYear, ISBN: it.ISBN, Translators: it.Translators,
		HasCover: it.HasCover, AddedAt: it.AddedAt,
		Book: toBookJSON(it.Book),
	}
	// The cover endpoint extracts covers on demand (disk cache, my_books file,
	// audio folder, lazy torrent), so always advertise the stable book URL.
	out.CoverURL = fmt.Sprintf("/api/books/%d/cover", it.BookID)
	return out
}

func (s *Server) handleListShelf(w http.ResponseWriter, r *http.Request) {
	items, err := s.DB.ListShelf()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]shelfJSON, 0, len(items))
	for i := range items {
		s.attachLiveSources(&items[i].Book)
		item := toShelfJSON(items[i])
		status := s.audioStatus(item.BookID)
		item.AudioStatus = status.Status
		item.AudioProgress = status.Progress
		item.AudioDone = status.DoneBytes
		item.AudioTotal = status.TotalBytes
		item.OfflineAudio = status.Status == "ready"
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleDeleteShelf(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid shelf id")
		return
	}
	items, err := s.DB.ListShelf()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, it := range items {
		if it.ID != id {
			continue
		}
		if err := s.DB.DeleteShelfItem(it.BookID); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		switch strings.ToLower(r.URL.Query().Get("delete_file")) {
		case "1", "true", "yes":
			_ = os.Remove(it.LocalPath)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	writeError(w, http.StatusNotFound, "shelf item not found")
}


func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	if s.MCP == nil {
		writeError(w, http.StatusServiceUnavailable, "MCP server is not configured")
		return
	}
	s.MCP.HandleHTTP(w, r)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	ch, cancel := s.Broker.Subscribe()
	defer cancel()

	if _, err := fmt.Fprint(w, "retry: 2000\n: connected\n\n"); err != nil {
		return
	}
	flusher.Flush()

	send := func(ev events.Event) bool {
		data, err := json.Marshal(ev.Data)
		if err != nil {
			return true
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, data); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	if !send(events.Event{Type: "torrents", Data: s.Mgr.List()}) {
		return
	}

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if !send(ev) {
				return
			}
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func validInfoHash(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range s {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}

func parseIntDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return def
	}
	return n
}

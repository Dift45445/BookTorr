package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"booktorr/internal/db"
	"booktorr/internal/torrent"
)

const (
	settingCacheLimit     = "cache_limit_mb"
	settingStreamCache    = "stream_cache_mode"
	settingStreamRAMLimit = "stream_ram_limit_mb"
	settingAuthEnabled    = "auth_enabled"
	settingAuthUser       = "auth_user"
	settingAuthPass       = "auth_pass"
	settingAuthLocal      = "auth_local"
	settingAuthToken      = "auth_token"
	settingConnection     = "connection_mode"
	settingRemoteURL      = "remote_url"
	settingRemoteUser     = "remote_user"
	settingRemotePass     = "remote_pass"
	settingTorrentPort    = "torrent_bt_port"
	settingTorrentUPnP    = "torrent_bt_upnp"
	defaultCacheLimitMB   = 512
	defaultTorrentPort    = 42069
	authRealm             = `Basic realm="BookTorr"`
)

type authConfig struct {
	Enabled   bool
	User      string
	Pass      string
	Token     string
	LocalAuth bool
}

func (s *Server) authConfig() authConfig {
	values, err := s.DB.GetSettings()
	if err != nil {
		return authConfig{}
	}
	return authConfig{
		Enabled:   truthy(values[settingAuthEnabled]),
		User:      values[settingAuthUser],
		Pass:      values[settingAuthPass],
		Token:     values[settingAuthToken],
		LocalAuth: authLocalEnabled(values),
	}
}

// authLocalEnabled keeps the historical behaviour (auth even on loopback)
// unless the user explicitly disables it.
func authLocalEnabled(values db.Settings) bool {
	raw, ok := values[settingAuthLocal]
	if !ok || strings.TrimSpace(raw) == "" {
		return true
	}
	return truthy(raw)
}

func newAuthToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// tokenAuthPath limits query-token access to media endpoints so a leaked
// playlist token cannot be used to change settings or delete data.
func tokenAuthPath(path string) bool {
	if path == "/api/events" {
		return true
	}
	if strings.HasPrefix(path, "/api/shelf/") && strings.HasSuffix(path, "/cover") {
		return true
	}
	if !strings.HasPrefix(path, "/api/books/") {
		return false
	}
	switch {
	case strings.HasSuffix(path, "/download"),
		strings.HasSuffix(path, "/playlist.m3u8"),
		strings.HasSuffix(path, "/cover"),
		strings.HasSuffix(path, "/cover.jpg"),
		strings.Contains(path, "/audio/"):
		return true
	default:
		return false
	}
}

func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on", "enabled":
		return true
	default:
		return false
	}
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions || r.URL.Path == "/api/health" {
			next.ServeHTTP(w, r)
			return
		}
		// The Android foreground service controls torrent transfer over the
		// loopback interface. It cannot know the Basic password, so these
		// local-only control endpoints are trusted for loopback callers.
		if (r.URL.Path == "/api/torrents/network-pause" ||
			r.URL.Path == "/api/power" ||
			r.URL.Path == "/api/power/watch") && isLocalRequest(r) {
			next.ServeHTTP(w, r)
			return
		}
		cfg := s.authConfig()
		if !cfg.Enabled {
			next.ServeHTTP(w, r)
			return
		}
		if !cfg.LocalAuth && isLocalRequest(r) {
			next.ServeHTTP(w, r)
			return
		}
		user, pass, ok := r.BasicAuth()
		basicOK := ok &&
			subtle.ConstantTimeCompare([]byte(user), []byte(cfg.User)) == 1 &&
			subtle.ConstantTimeCompare([]byte(pass), []byte(cfg.Pass)) == 1
		token := strings.TrimSpace(r.URL.Query().Get("token"))
		tokenOK := token != "" && cfg.Token != "" && tokenAuthPath(r.URL.Path) &&
			subtle.ConstantTimeCompare([]byte(token), []byte(cfg.Token)) == 1
		if !basicOK && !tokenOK {
			w.Header().Set("WWW-Authenticate", authRealm)
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type settingsResponse struct {
	CacheLimitMB        int64    `json:"cache_limit_mb"`
	StreamCacheMode     string   `json:"stream_cache_mode"`
	StreamRAMBytes      int64    `json:"stream_ram_bytes"`
	StreamRAMLimitBytes int64    `json:"stream_ram_limit_bytes"`
	StreamRAMLimitMinMB int64    `json:"stream_ram_limit_min_mb"`
	StreamRAMLimitMaxMB int64    `json:"stream_ram_limit_max_mb"`
	AuthEnabled         bool     `json:"auth_enabled"`
	AuthUser            string   `json:"auth_user"`
	AuthPass            string   `json:"auth_pass"`
	AuthLocal           bool     `json:"auth_local"`
	AuthToken           string   `json:"auth_token,omitempty"`
	ConnectionMode      string   `json:"connection_mode"`
	RemoteURL           string   `json:"remote_url"`
	RemoteUser          string   `json:"remote_user"`
	RemotePass          string   `json:"remote_pass"`
	HostMode            bool     `json:"host_mode"`
	InstanceID          string   `json:"instance_id"`
	ConnectedClients    int      `json:"connected_clients"`
	ListenPort          int      `json:"listen_port"`
	LanIPs              []string `json:"lan_ips"`
	AppURLs             []string `json:"app_urls"`
	OPDSURLs            []string `json:"opds_urls"`
	DBBytes             int64    `json:"db_bytes"`
	CacheBytes          int64    `json:"cache_bytes"`
	ShelfBytes          int64    `json:"shelf_bytes"`
	CoversBytes         int64    `json:"covers_bytes"`
	DataBytes           int64    `json:"data_bytes"`
	BooksDir            string   `json:"books_dir"`
	CoversDir           string   `json:"covers_dir"`
	DefaultBooksDir     string   `json:"default_books_dir"`
	DefaultCoversDir    string   `json:"default_covers_dir"`
	DiskFreeBytes       uint64   `json:"disk_free_bytes"`
	DiskTotalBytes      uint64   `json:"disk_total_bytes"`
	TorrentPort         int64    `json:"torrent_bt_port"`
	TorrentUPnP         bool     `json:"torrent_bt_upnp"`
	OPDSOnly            bool     `json:"opds_only"`
}

func (s *Server) settingsResponse() settingsResponse {
	values, _ := s.DB.GetSettings()
	cacheMB, _ := strconv.ParseInt(strings.TrimSpace(values[settingCacheLimit]), 10, 64)
	if cacheMB <= 0 {
		cacheMB = defaultCacheLimitMB
	}
	port := s.ListenPort
	if port <= 0 {
		port = 8090
	}
	btPort := int64(defaultTorrentPort)
	if raw := strings.TrimSpace(values[settingTorrentPort]); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed >= 0 && parsed <= 65535 {
			btPort = parsed
		}
	}
	streamMode := torrent.DefaultStreamCacheMode
	if raw := strings.TrimSpace(values[settingStreamCache]); raw != "" {
		streamMode = torrent.NormalizeStreamCacheMode(raw)
	}
	streamRAMMB := torrent.StreamRAMCacheMinMB
	if raw := strings.TrimSpace(values[settingStreamRAMLimit]); raw != "" {
		if parsed, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil {
			streamRAMMB = torrent.NormalizeRAMCacheLimitMB(parsed)
		}
	}
	streamRAMLimit := streamRAMMB << 20
	if s.Mgr != nil {
		streamRAMLimit = s.Mgr.RAMCacheLimitBytes()
	}
	diskFree, diskTotal := diskSpace(s.DataDir)
	booksDir := s.booksDir()
	coversDir := s.coversDir()
	resp := settingsResponse{
		CacheLimitMB:        cacheMB,
		StreamCacheMode:     streamMode,
		StreamRAMLimitBytes: streamRAMLimit,
		StreamRAMLimitMinMB: torrent.StreamRAMCacheMinMB,
		StreamRAMLimitMaxMB: torrent.StreamRAMCacheMaxMB(),
		AuthEnabled:         truthy(values[settingAuthEnabled]),
		AuthUser:            values[settingAuthUser],
		AuthPass:            values[settingAuthPass],
		AuthLocal:           authLocalEnabled(values),
		ConnectionMode:      strings.TrimSpace(values[settingConnection]),
		RemoteURL:           values[settingRemoteURL],
		RemoteUser:          values[settingRemoteUser],
		RemotePass:          values[settingRemotePass],
		HostMode:            s.HostModeEnabled(),
		InstanceID:          s.InstanceID(),
		ConnectedClients:    s.ConnectedClients(),
		ListenPort:          port,
		LanIPs:              LocalIPs(),
		AppURLs:             AppURLs(port),
		OPDSURLs:            OPDSURLs(port),
		DBBytes:             dbFilesSize(s.DataDir),
		ShelfBytes:          shelfBooksSize(booksDir),
		CoversBytes:         dirSize(coversDir),
		BooksDir:            booksDir,
		CoversDir:           coversDir,
		DefaultBooksDir:     s.defaultBooksDir(),
		DefaultCoversDir:    s.defaultCoversDir(),
		DiskFreeBytes:       diskFree,
		DiskTotalBytes:      diskTotal,
		TorrentPort:         btPort,
		TorrentUPnP:         truthy(values[settingTorrentUPnP]),
		OPDSOnly:            s.OPDSOnly,
	}
	if resp.ConnectionMode == "" {
		resp.ConnectionMode = "local"
	}
	if resp.AuthEnabled {
		token := values[settingAuthToken]
		if token == "" {
			if generated, err := newAuthToken(); err == nil {
				if err := s.DB.SetSetting(settingAuthToken, generated); err == nil {
					token = generated
				}
			}
		}
		resp.AuthToken = token
	}
	if resp.LanIPs == nil {
		resp.LanIPs = []string{}
	}
	if s.Mgr != nil {
		resp.CacheBytes = s.Mgr.CacheSizeOnDisk()
		resp.StreamRAMBytes = s.Mgr.RAMCacheBytes()
	}
	resp.DataBytes = resp.DBBytes + resp.CacheBytes + resp.ShelfBytes + resp.CoversBytes
	return resp
}

// dbFilesSize counts the SQLite database together with its WAL/SHM/journal
// sidecars so the storage breakdown reflects the real disk usage.
func dbFilesSize(dataDir string) int64 {
	var total int64
	for _, name := range []string{"booktorr.db", "booktorr.db-wal", "booktorr.db-shm", "booktorr.db-journal"} {
		total += fileSize(filepath.Join(dataDir, name))
	}
	return total
}

// shelfBooksSize counts downloaded shelf files (books and offline audio) but
// not temporary extraction caches such as source_* files or *.tmp folders.
func shelfBooksSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d == nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p == root {
				return nil
			}
			if strings.HasSuffix(name, ".tmp") || strings.HasSuffix(name, ".part") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "source_") ||
			strings.HasSuffix(name, ".tmp") || strings.HasSuffix(name, ".part") {
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.settingsResponse())
}

type settingsRequest struct {
	CacheLimitMB     *int64  `json:"cache_limit_mb"`
	StreamCacheMode  *string `json:"stream_cache_mode"`
	StreamRAMLimitMB *int64  `json:"stream_ram_limit_mb"`
	AuthEnabled      *bool   `json:"auth_enabled"`
	AuthUser         *string `json:"auth_user"`
	AuthPass         *string `json:"auth_pass"`
	AuthLocal        *bool   `json:"auth_local"`
	ConnectionMode   *string `json:"connection_mode"`
	RemoteURL        *string `json:"remote_url"`
	RemoteUser       *string `json:"remote_user"`
	RemotePass       *string `json:"remote_pass"`
	HostMode         *bool   `json:"host_mode"`
	TorrentPort      *int64  `json:"torrent_bt_port"`
	TorrentUPnP      *bool   `json:"torrent_bt_upnp"`
	BooksDir         *string `json:"books_dir"`
	CoversDir        *string `json:"covers_dir"`
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req settingsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid settings JSON")
		return
	}
	current, err := s.DB.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	updates := db.Settings{}
	if req.CacheLimitMB != nil {
		mb := *req.CacheLimitMB
		if mb < 0 || mb > 65536 {
			writeError(w, http.StatusBadRequest, "cache_limit_mb must be between 0 and 65536")
			return
		}
		updates[settingCacheLimit] = strconv.FormatInt(mb, 10)
	}
	if req.StreamCacheMode != nil {
		mode := strings.ToLower(strings.TrimSpace(*req.StreamCacheMode))
		if mode != torrent.StreamCacheModeRAM && mode != torrent.StreamCacheModeDisk {
			writeError(w, http.StatusBadRequest, "stream_cache_mode must be ram or disk")
			return
		}
		updates[settingStreamCache] = mode
	}
	if req.StreamRAMLimitMB != nil {
		mb := *req.StreamRAMLimitMB
		maxMB := torrent.StreamRAMCacheMaxMB()
		if mb < torrent.StreamRAMCacheMinMB || mb > maxMB {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("stream_ram_limit_mb must be between %d and %d", torrent.StreamRAMCacheMinMB, maxMB))
			return
		}
		updates[settingStreamRAMLimit] = strconv.FormatInt(mb, 10)
	}
	if req.AuthEnabled != nil {
		updates[settingAuthEnabled] = strconv.FormatBool(*req.AuthEnabled)
	}
	if req.AuthUser != nil {
		updates[settingAuthUser] = strings.TrimSpace(*req.AuthUser)
	}
	if req.AuthPass != nil {
		updates[settingAuthPass] = *req.AuthPass
	}
	if req.AuthLocal != nil {
		updates[settingAuthLocal] = strconv.FormatBool(*req.AuthLocal)
	}
	if req.ConnectionMode != nil {
		mode := strings.ToLower(strings.TrimSpace(*req.ConnectionMode))
		if mode != "local" && mode != "remote" {
			writeError(w, http.StatusBadRequest, "connection_mode must be local or remote")
			return
		}
		updates[settingConnection] = mode
	}
	if req.RemoteURL != nil {
		url := strings.TrimSpace(*req.RemoteURL)
		if url != "" && !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
			writeError(w, http.StatusBadRequest, "remote_url must start with http:// or https://")
			return
		}
		updates[settingRemoteURL] = url
	}
	if req.RemoteUser != nil {
		updates[settingRemoteUser] = strings.TrimSpace(*req.RemoteUser)
	}
	if req.RemotePass != nil {
		updates[settingRemotePass] = *req.RemotePass
	}
	if req.HostMode != nil {
		updates[settingHostMode] = strconv.FormatBool(*req.HostMode)
	}
	if req.TorrentPort != nil {
		port := *req.TorrentPort
		if port < 0 || port > 65535 {
			writeError(w, http.StatusBadRequest, "torrent_bt_port must be between 0 and 65535")
			return
		}
		updates[settingTorrentPort] = strconv.FormatInt(port, 10)
	}
	if req.TorrentUPnP != nil {
		updates[settingTorrentUPnP] = strconv.FormatBool(*req.TorrentUPnP)
	}

	currentBooks := s.booksDir()
	currentCovers := s.coversDir()
	newBooks, newCovers := currentBooks, currentCovers
	storeBooks, storeCovers := "", ""
	if req.BooksDir != nil {
		raw := strings.TrimSpace(*req.BooksDir)
		if raw == "" {
			newBooks = filepath.Clean(s.defaultBooksDir())
			storeBooks = ""
		} else {
			cleaned, err := cleanDirSetting(raw)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			newBooks = cleaned
			if samePath(newBooks, s.defaultBooksDir()) {
				storeBooks = ""
			} else {
				storeBooks = newBooks
			}
		}
		updates[settingBooksDir] = storeBooks
	}
	if req.CoversDir != nil {
		raw := strings.TrimSpace(*req.CoversDir)
		if raw == "" {
			newCovers = filepath.Clean(s.defaultCoversDir())
			storeCovers = ""
		} else {
			cleaned, err := cleanDirSetting(raw)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			newCovers = cleaned
			if samePath(newCovers, s.defaultCoversDir()) {
				storeCovers = ""
			} else {
				storeCovers = newCovers
			}
		}
		updates[settingCoversDir] = storeCovers
	}
	if pathWithin(newBooks, newCovers) || pathWithin(newCovers, newBooks) {
		writeError(w, http.StatusBadRequest, "Папки книг и обложек не должны совпадать или вкладываться друг в друга")
		return
	}
	booksChanged := !samePath(newBooks, currentBooks)
	coversChanged := !samePath(newCovers, currentCovers)
	if booksChanged && s.audioJobs != nil && s.audioJobs.hasActive() {
		writeError(w, http.StatusConflict, "Дождитесь окончания загрузки аудиокниг перед сменой папки книг")
		return
	}
	if booksChanged && pathWithin(newBooks, currentBooks) {
		writeError(w, http.StatusBadRequest, "Новая папка книг не может находиться внутри текущей папки")
		return
	}
	if coversChanged && pathWithin(newCovers, currentCovers) {
		writeError(w, http.StatusBadRequest, "Новая папка обложек не может находиться внутри текущей папки")
		return
	}
	if booksChanged {
		if err := ensureWritableDir(newBooks); err != nil {
			writeError(w, http.StatusBadRequest, "Нет доступа для записи в папку книг: "+err.Error())
			return
		}
	}
	if coversChanged {
		if err := ensureWritableDir(newCovers); err != nil {
			writeError(w, http.StatusBadRequest, "Нет доступа для записи в папку обложек: "+err.Error())
			return
		}
	}

	merged := db.Settings{}
	for k, v := range current {
		merged[k] = v
	}
	for k, v := range updates {
		merged[k] = v
	}
	if truthy(merged[settingAuthEnabled]) &&
		(strings.TrimSpace(merged[settingAuthUser]) == "" || merged[settingAuthPass] == "") {
		writeError(w, http.StatusBadRequest, "auth_user and auth_pass are required when authentication is enabled")
		return
	}
	if truthy(merged[settingAuthEnabled]) {
		credentialsChanged := merged[settingAuthUser] != current[settingAuthUser] ||
			merged[settingAuthPass] != current[settingAuthPass]
		if strings.TrimSpace(merged[settingAuthToken]) == "" || credentialsChanged {
			token, err := newAuthToken()
			if err != nil {
				writeError(w, http.StatusInternalServerError, "cannot generate auth token")
				return
			}
			updates[settingAuthToken] = token
			merged[settingAuthToken] = token
		}
	}
	var movedBooks, movedCovers []movedFile
	if booksChanged {
		moved, err := relocateDir(currentBooks, newBooks)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Не удалось перенести папку книг: "+err.Error())
			return
		}
		movedBooks = moved
		if err := s.DB.RewriteShelfPathPrefix(currentBooks, newBooks); err != nil {
			reverseMovedFiles(movedBooks)
			writeError(w, http.StatusInternalServerError, "Не удалось обновить пути книг: "+err.Error())
			return
		}
	}
	if coversChanged {
		moved, err := relocateDir(currentCovers, newCovers)
		if err != nil {
			if booksChanged {
				_ = s.DB.RewriteShelfPathPrefix(newBooks, currentBooks)
				reverseMovedFiles(movedBooks)
			}
			writeError(w, http.StatusInternalServerError, "Не удалось перенести папку обложек: "+err.Error())
			return
		}
		movedCovers = moved
	}
	if err := s.DB.SetSettings(updates); err != nil {
		if coversChanged && len(movedCovers) > 0 {
			reverseMovedFiles(movedCovers)
		}
		if booksChanged {
			_ = s.DB.RewriteShelfPathPrefix(newBooks, currentBooks)
			if len(movedBooks) > 0 {
				reverseMovedFiles(movedBooks)
			}
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.BooksDir != nil {
		s.storageMu.Lock()
		s.booksDirOverride = storeBooks
		if s.Shelf != nil {
			s.Shelf.BooksDir = newBooks
		}
		s.storageMu.Unlock()
	}
	if req.CoversDir != nil {
		s.storageMu.Lock()
		s.coversDirOverride = storeCovers
		s.storageMu.Unlock()
	}
	if req.CacheLimitMB != nil && s.Mgr != nil {
		s.Mgr.SetCacheLimitMB(*req.CacheLimitMB)
	}
	if req.StreamCacheMode != nil && s.Mgr != nil {
		s.Mgr.SetStreamCacheMode(strings.ToLower(strings.TrimSpace(*req.StreamCacheMode)))
	}
	if req.StreamRAMLimitMB != nil && s.Mgr != nil {
		s.Mgr.SetRAMCacheLimitMB(*req.StreamRAMLimitMB)
	}
	writeJSON(w, http.StatusOK, s.settingsResponse())
}

// ApplyStartupSettings applies -cache-mb and -auth before the HTTP listener
// starts. Empty values keep the settings already stored in the database.
func (s *Server) ApplyStartupSettings(cacheMB int, auth string) error {
	updates := db.Settings{}
	if cacheMB > 0 {
		updates[settingCacheLimit] = strconv.Itoa(cacheMB)
	}
	auth = strings.TrimSpace(auth)
	switch {
	case auth == "":
	case strings.EqualFold(auth, "off"), strings.EqualFold(auth, "none"), strings.EqualFold(auth, "disabled"):
		updates[settingAuthEnabled] = "false"
	case strings.Contains(auth, ":"):
		user, pass, _ := strings.Cut(auth, ":")
		if strings.TrimSpace(user) == "" || pass == "" {
			return errors.New("auth must be user:pass or off")
		}
		updates[settingAuthEnabled] = "true"
		updates[settingAuthUser] = strings.TrimSpace(user)
		updates[settingAuthPass] = pass
	default:
		return errors.New("auth must be user:pass or off")
	}
	if len(updates) == 0 {
		return nil
	}
	if err := s.DB.SetSettings(updates); err != nil {
		return err
	}
	if cacheMB > 0 && s.Mgr != nil {
		s.Mgr.SetCacheLimitMB(int64(cacheMB))
	}
	return nil
}

func dirSize(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

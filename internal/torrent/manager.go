// Package torrent wraps github.com/anacrolix/torrent with the BookTorr
// selective-download logic: after metadata arrives every file priority is
// reset to zero, and only explicitly requested files are downloaded.
package torrent

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	at "github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"golang.org/x/time/rate"

	"booktorr/internal/db"
	"booktorr/internal/events"
	"booktorr/internal/inpx"
)

var (
	// ErrTorrentNotFound is returned when the info hash is unknown.
	ErrTorrentNotFound = errors.New("torrent not found")
	// ErrFileNotFound is returned when a path does not exist in a torrent.
	ErrFileNotFound = errors.New("file not found in torrent")
	// ErrSourceStalled means a source did not deliver pieces in time.
	ErrSourceStalled = errors.New("source stalled")
	// ErrTorrentExists means the replacement already exists as a torrent.
	ErrTorrentExists = errors.New("torrent already exists")
	// ErrTorrentBusy means a torrent is currently fetching metadata or indexing.
	ErrTorrentBusy = errors.New("torrent is busy")
	// ErrCacheLimit means the configured hard cache cap cannot be satisfied.
	ErrCacheLimit = errors.New("cache limit exceeded")
)

// IndexFailure reports a terminal indexing error for a replacement torrent.
type IndexFailure struct {
	Hash    string
	Status  db.TorrentStatus
	Message string
}

func (e *IndexFailure) Error() string {
	msg := e.Message
	if msg == "" {
		msg = string(e.Status)
	}
	return fmt.Sprintf("torrent %s indexing failed (%s): %s", e.Hash, e.Status, msg)
}

// ReplaceResult describes a completed torrent replacement.
type ReplaceResult struct {
	OldHash   string `json:"old_info_hash"`
	NewHash   string `json:"info_hash"`
	Reindexed bool   `json:"reindexed"`
	Books     int    `json:"books"`
}

// TorrentFile is one file inside a .torrent, used by the preview heuristic.
type TorrentFile struct {
	Path string
	Size int64
}

// PreviewResult summarises how a new .torrent matches an existing root.
type PreviewResult struct {
	OldCoverage      float64  `json:"old_coverage"`
	NewCoverage      float64  `json:"new_coverage"`
	AbsorbedChildren []string `json:"absorbed_children"`
	Recommendation   string   `json:"recommendation"` // replace | attach | ambiguous
	OldFiles         []TorrentFile
	NewFiles         []TorrentFile
	AddedFiles       []TorrentFile
	AddedBytes       int64 `json:"added_bytes"`
}

// BookExtensions lists extensions indexed in "direct files" mode.
var BookExtensions = map[string]bool{
	"fb2": true, "epub": true, "pdf": true, "djvu": true, "azw3": true, "mobi": true,
	"txt": true, "rtf": true,
	"mp3": true, "m4b": true, "m4a": true, "ogg": true, "opus": true, "flac": true,
}

// skipFileExtensions are never indexed as books, neither as direct files nor
// inside archives (.html/.htm/.jpg/.png/.nfo carry no book content).
var skipFileExtensions = map[string]bool{
	"html": true, "htm": true, "jpg": true, "jpeg": true, "png": true, "nfo": true,
}

// AudioExtensions lists track formats grouped into one audiobook per folder.
var AudioExtensions = map[string]bool{
	"mp3": true, "m4b": true, "m4a": true, "ogg": true, "opus": true, "flac": true,
}

func isAudioExt(ext string) bool {
	return AudioExtensions[strings.TrimPrefix(strings.ToLower(ext), ".")]
}

// ProgressFunc reports the number of bytes downloaded for the current source.
type ProgressFunc func(done, total int64)

// Config controls the torrent manager.
type Config struct {
	// DataDir stores the database, torrent files and book shelf.
	DataDir string
	// CacheDir stores raw torrent payload (partial seeding cache).
	CacheDir string
	// ListenPort is the BitTorrent listen port. 0 picks a random one.
	ListenPort int
	// EnableUPnP asks the router to forward the BitTorrent port. Off by
	// default: many routers return errors and the log noise is confusing.
	EnableUPnP bool
	// ClientConfig allows tests to inject a custom anacrolix config.
	ClientConfig *at.ClientConfig
	// Broker receives progress events for the Web UI.
	Broker *events.Broker
	// GotInfoTimeout limits how long we wait for magnet metadata.
	GotInfoTimeout time.Duration
	// FailoverTimeout is how long a source may make no progress before the
	// manager switches to the next source of the same book.
	FailoverTimeout time.Duration
	// UploadLimitKB caps peer upload (seeding) in KiB/s. 0 means unlimited.
	UploadLimitKB int
	// AfterReattachHook, when set, runs after the old root's children have
	// been reattached and before the old root is deleted. Tests use it to
	// interleave auto-import with the replace window; production never sets it.
	AfterReattachHook func(oldHash string)
}

// Manager owns the torrent client and the indexing pipeline.
type Manager struct {
	db          *db.DB
	client      *at.Client
	storage     storage.ClientImplCloser
	streamCache *streamRAMCache
	cfg         Config
	broker      *events.Broker
	torrents    map[string]*managed
	replacing   map[string]bool
	mu          sync.RWMutex
	// importMu serializes INPX parsing and catalog writes. SQLite has a
	// single writer; allowing two torrents to index at once causes
	// SQLITE_BUSY and interleaved progress updates.
	importMu      sync.Mutex
	cleanupCtx    context.Context
	cleanupCancel context.CancelFunc
	stop          chan struct{}
	wg            sync.WaitGroup
	// cleanupWG tracks background catalog cleanups so the delete handler can
	// wait for orphan rows to be removed before compacting the database.
	cleanupWG sync.WaitGroup

	// cacheLimit is the soft cap for real bytes allocated by torrent_cache.
	cacheLimitMu sync.RWMutex
	cacheLimit   int64
	// activeMu protects activeReaders. A file with active readers is never
	// evicted, otherwise a running extraction or audio stream would lose data.
	activeMu      sync.Mutex
	activeReaders map[string]int

	// networkPaused is set by the Android "Only Wi-Fi" mode. It stops data
	// transfer without stopping the HTTP server or dropping metadata.
	networkPaused bool

	// activityMu protects the last observed transfer timestamp/sample used by
	// the Android foreground service to hold wake locks only while work is
	// actually happening.
	activityMu        sync.Mutex
	lastActivity      time.Time
	lastActivityBytes int64
	hasActivitySample bool
}

type managed struct {
	t          *at.Torrent
	hash       string
	name       string
	storageDir string
	storage    storage.ClientImplCloser

	mu            sync.RWMutex
	status        db.TorrentStatus
	indexMessage  string
	indexProgress float64
}

// New creates the torrent client and restores saved torrents from the DB.
func New(cfg Config, database *db.DB) (*Manager, error) {
	if cfg.GotInfoTimeout <= 0 {
		cfg.GotInfoTimeout = 5 * time.Minute
	}
	if cfg.FailoverTimeout <= 0 {
		cfg.FailoverTimeout = 15 * time.Second
	}
	for _, dir := range []string{cfg.DataDir, cfg.CacheDir, filepath.Join(cfg.DataDir, "torrents")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("torrent: mkdir %s: %w", dir, err)
		}
	}

	clientCfg := cfg.ClientConfig
	if clientCfg == nil {
		clientCfg = at.NewDefaultClientConfig()
		clientCfg.ListenPort = cfg.ListenPort
	}
	clientCfg.DataDir = cfg.CacheDir
	// Partial seeding is a core BookTorr feature.
	clientCfg.Seed = true
	clientCfg.NoDefaultPortForwarding = !cfg.EnableUPnP
	if cfg.UploadLimitKB > 0 {
		clientCfg.UploadRateLimiter = uploadRateLimiter(cfg.UploadLimitKB)
	}
	if clientCfg.DefaultStorage == nil {
		clientCfg.DefaultStorage = storage.NewFile(cfg.CacheDir)
	}

	streamMode := DefaultStreamCacheMode
	if raw, err := database.GetSetting("stream_cache_mode"); err == nil && strings.TrimSpace(raw) != "" {
		streamMode = NormalizeStreamCacheMode(raw)
	}
	streamRAMMB := StreamRAMCacheMinMB
	if raw, err := database.GetSetting("stream_ram_limit_mb"); err == nil && strings.TrimSpace(raw) != "" {
		if parsed, parseErr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); parseErr == nil {
			streamRAMMB = NormalizeRAMCacheLimitMB(parsed)
		}
	}
	streamCache := newStreamRAMCacheConfig(streamMode, streamRAMMB<<20, streamRAMWindowBehind, streamRAMWindowAhead)
	clientCfg.DefaultStorage = wrapStorageClient(clientCfg.DefaultStorage, streamCache)

	client, err := at.NewClient(clientCfg)
	if err != nil {
		return nil, fmt.Errorf("torrent: new client: %w", err)
	}

	cleanupCtx, cleanupCancel := context.WithCancel(context.Background())
	m := &Manager{
		db:            database,
		client:        client,
		streamCache:   streamCache,
		cfg:           cfg,
		broker:        cfg.Broker,
		torrents:      make(map[string]*managed),
		replacing:     make(map[string]bool),
		cleanupCtx:    cleanupCtx,
		cleanupCancel: cleanupCancel,
		stop:          make(chan struct{}),
		cacheLimit:    512 << 20,
		activeReaders: make(map[string]int),
	}
	if closer, ok := clientCfg.DefaultStorage.(storage.ClientImplCloser); ok {
		m.storage = closer
	}

	m.wg.Add(1)
	go m.monitor()

	if err := m.restore(); err != nil {
		client.Close()
		return nil, err
	}

	// Finish cleanup that may have been interrupted by a previous shutdown.
	m.wg.Add(1)
	m.cleanupWG.Add(1)
	go func() {
		defer m.cleanupWG.Done()
		m.cleanupCatalog("startup")
	}()
	return m, nil
}

func uploadRateLimiter(limitKB int) *rate.Limiter {
	if limitKB <= 0 {
		return nil
	}
	bytesPerSec := float64(limitKB) * 1024
	burst := int(bytesPerSec)
	if burst < 32*1024 {
		burst = 32 * 1024
	}
	if burst > 1<<20 {
		burst = 1 << 20
	}
	return rate.NewLimiter(rate.Limit(bytesPerSec), burst)
}

// Close shuts down the client and the background monitor.
func (m *Manager) Close() {
	select {
	case <-m.stop:
	default:
		close(m.stop)
	}
	if m.cleanupCancel != nil {
		m.cleanupCancel()
	}
	m.wg.Wait()
	m.client.Close()
	if m.storage != nil {
		_ = m.storage.Close()
	}
	m.mu.RLock()
	active := make([]*managed, 0, len(m.torrents))
	for _, mh := range m.torrents {
		active = append(active, mh)
	}
	m.mu.RUnlock()
	for _, mh := range active {
		if mh.storage != nil {
			_ = mh.storage.Close()
		}
	}
	if m.streamCache != nil {
		m.streamCache.Close()
	}
}

func (m *Manager) attachStreamTorrent(hash string, t *at.Torrent) {
	if m.streamCache != nil && t != nil {
		m.streamCache.AttachTorrent(hash, t)
	}
}

func (m *Manager) notify(typ string, data any) {
	if m.broker != nil {
		m.broker.Publish(typ, data)
	}
}

// replacementStorageDir isolates a newly added replacement torrent from the
// legacy per-name cache. Without this, a new torrent with the same display
// name could reuse or overwrite the old torrent's files.
func (m *Manager) replacementStorageDir(hash string) string {
	return filepath.Join(m.cfg.CacheDir, ".replace", hash)
}

func (m *Manager) newReplacementStorage(dir string) (storage.ClientImplCloser, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("torrent: create replacement cache: %w", err)
	}
	base := storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir: dir,
		TorrentDirMaker: func(baseDir string, _ *metainfo.Info, _ metainfo.Hash) string {
			return baseDir
		},
		PieceCompletion: storage.NewMapPieceCompletion(),
	})
	return wrapStorageClient(base, m.streamCache), nil
}

// AddPeerClient links a torrent to another local client. It is primarily
// useful for tests and local seeding setups where DHT/trackers are unavailable.
func (m *Manager) AddPeerClient(hash string, cl *at.Client) int {
	mh, err := m.get(hash)
	if err != nil {
		return 0
	}
	return mh.t.AddClientPeer(cl)
}

// AddWebSeed registers a BEP 19 webseed URL for a torrent. The server must
// serve the torrent's file tree from the URL root. It is a reliable fallback
// for environments where local peer-to-peer delivery does not work (Windows).
func (m *Manager) AddWebSeed(hash, url string) error {
	mh, err := m.get(hash)
	if err != nil {
		return err
	}
	mh.t.AddWebSeeds([]string{url})
	return nil
}

// AddMagnet adds a magnet link and starts metadata retrieval in the background.
func (m *Manager) AddMagnet(uri string) (string, error) {
	return m.addMagnet(uri, "")
}

func (m *Manager) addMagnet(uri, storageDir string) (string, error) {
	var store storage.ClientImplCloser
	if storageDir != "" {
		var err error
		store, err = m.newReplacementStorage(storageDir)
		if err != nil {
			return "", err
		}
	}
	cleanup := func() {
		if store != nil {
			_ = store.Close()
		}
		if storageDir != "" {
			_ = os.RemoveAll(storageDir)
		}
	}

	spec, err := at.TorrentSpecFromMagnetUri(uri)
	if err != nil {
		cleanup()
		return "", fmt.Errorf("torrent: add magnet: %w", err)
	}
	if store != nil {
		spec.Storage = store
	}
	t, isNew, err := m.client.AddTorrentSpec(spec)
	if err != nil {
		cleanup()
		return "", fmt.Errorf("torrent: add magnet: %w", err)
	}
	hash := t.InfoHash().HexString()
	if !isNew {
		cleanup()
		return "", fmt.Errorf("%w: %s", ErrTorrentExists, hash)
	}
	m.attachStreamTorrent(hash, t)

	m.mu.Lock()
	mh := &managed{
		t:          t,
		hash:       hash,
		name:       hash,
		storageDir: storageDir,
		storage:    store,
		status:     db.StatusGettingInfo,
	}
	m.torrents[hash] = mh
	m.mu.Unlock()
	m.applyNetworkState(mh)

	if _, err := m.db.InsertTorrent(hash, uri, 0); err != nil {
		m.mu.Lock()
		delete(m.torrents, hash)
		m.mu.Unlock()
		t.Drop()
		cleanup()
		return "", err
	}
	if err := m.db.UpdateTorrentStatus(hash, db.StatusGettingInfo, 0); err != nil {
		return "", err
	}
	m.notifyTorrents()

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.prepare(mh)
		m.maybeDiscover(mh)
	}()
	return hash, nil
}

// AddTorrentBytes adds a .torrent file. The file is persisted so that the
// torrent can be restored after a restart.
func (m *Manager) AddTorrentBytes(data []byte) (string, error) {
	return m.addTorrentBytes(data, "", 0)
}

// AddTorrentBytesParent adds a .torrent file as a child branch of the root
// torrent with id parentID. The parent must be a root (parent_id IS NULL).
func (m *Manager) AddTorrentBytesParent(data []byte, parentID int64) (string, error) {
	return m.addTorrentBytes(data, "", parentID)
}

func (m *Manager) addTorrentBytes(data []byte, storageDir string, parentID int64) (string, error) {
	mi, err := metainfo.Load(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("torrent: load metainfo: %w", err)
	}
	hash := mi.HashInfoBytes().HexString()

	if parentID != 0 {
		parent, err := m.db.GetTorrentByID(parentID)
		if err != nil {
			return "", fmt.Errorf("torrent: parent lookup: %w", err)
		}
		if parent.ParentID != 0 {
			return "", fmt.Errorf("torrent: parent %d is not a root", parentID)
		}
	}

	var store storage.ClientImplCloser
	if storageDir != "" {
		store, err = m.newReplacementStorage(storageDir)
		if err != nil {
			return "", err
		}
	}
	cleanup := func() {
		if store != nil {
			_ = store.Close()
		}
		if storageDir != "" {
			_ = os.RemoveAll(storageDir)
		}
	}

	savedRel := filepath.Join("torrents", hash+".torrent")
	savedAbs := filepath.Join(m.cfg.DataDir, savedRel)
	if err := os.WriteFile(savedAbs, data, 0o644); err != nil {
		cleanup()
		return "", fmt.Errorf("torrent: save file: %w", err)
	}

	spec := at.TorrentSpecFromMetaInfo(mi)
	if store != nil {
		spec.Storage = store
	}
	t, isNew, err := m.client.AddTorrentSpec(spec)
	if err != nil {
		cleanup()
		return "", fmt.Errorf("torrent: add spec: %w", err)
	}
	if !isNew {
		cleanup()
		return "", fmt.Errorf("%w: %s", ErrTorrentExists, hash)
	}
	m.attachStreamTorrent(hash, t)

	m.mu.Lock()
	mh := &managed{
		t:          t,
		hash:       hash,
		name:       hash,
		storageDir: storageDir,
		storage:    store,
		status:     db.StatusGettingInfo,
	}
	m.torrents[hash] = mh
	m.mu.Unlock()
	m.applyNetworkState(mh)

	if _, err := m.db.InsertTorrent(hash, savedRel, parentID); err != nil {
		m.mu.Lock()
		delete(m.torrents, hash)
		m.mu.Unlock()
		t.Drop()
		_ = os.Remove(savedAbs)
		cleanup()
		return "", err
	}
	if err := m.db.UpdateTorrentStatus(hash, db.StatusGettingInfo, 0); err != nil {
		return "", err
	}
	m.notifyTorrents()

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.prepare(mh)
		m.maybeDiscover(mh)
	}()
	return hash, nil
}

// ReplaceRoot replaces a root torrent with a new .torrent. Non-absorbed
// children are reattached to the new root before the old root is deleted, so
// the parent_id cascade cannot remove them. Absorbed children are deleted
// through the full branch path.
func (m *Manager) ReplaceRoot(oldHash string, torrentData []byte, absorbed []string) (ReplaceResult, error) {
	oldHash = strings.ToLower(strings.TrimSpace(oldHash))
	oldRow, err := m.db.GetTorrentByHash(oldHash)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ReplaceResult{}, fmt.Errorf("%w: %s", ErrTorrentNotFound, oldHash)
		}
		return ReplaceResult{}, err
	}
	if oldRow.ParentID != 0 {
		return ReplaceResult{}, fmt.Errorf("torrent: %s is not a root", oldHash)
	}
	if torrentBusy(oldRow.Status) {
		return ReplaceResult{}, fmt.Errorf("%w: %s", ErrTorrentBusy, oldHash)
	}
	if len(torrentData) == 0 {
		return ReplaceResult{}, fmt.Errorf("torrent: replacement requires a .torrent file")
	}

	newHash, err := replacementHash("", torrentData)
	if err != nil {
		return ReplaceResult{}, err
	}

	if newHash == oldHash {
		if err := m.beginReplace(oldHash); err != nil {
			return ReplaceResult{}, err
		}
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			defer m.endReplace(oldHash)
			books := oldRow.BookCount
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			if err := m.reindex(ctx, oldHash); err != nil {
				m.notify("replace", map[string]any{
					"status": "failed", "old_info_hash": oldHash, "info_hash": oldHash, "error": err.Error(),
				})
				return
			}
			if row, err := m.db.GetTorrentByHash(oldHash); err == nil {
				books = row.BookCount
			}
			m.notify("replace", map[string]any{
				"status": "done", "old_info_hash": oldHash, "info_hash": oldHash, "reindexed": true, "books": books,
			})
		}()
		return ReplaceResult{OldHash: oldHash, NewHash: oldHash, Reindexed: true, Books: oldRow.BookCount}, nil
	}

	if _, err := m.db.GetTorrentByHash(newHash); err == nil {
		return ReplaceResult{}, fmt.Errorf("%w: %s", ErrTorrentExists, newHash)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return ReplaceResult{}, err
	}

	if err := m.beginReplace(oldHash); err != nil {
		return ReplaceResult{}, err
	}
	storageDir := m.replacementStorageDir(newHash)
	hash, err := m.addTorrentBytes(torrentData, storageDir, 0)
	if err != nil {
		m.endReplace(oldHash)
		return ReplaceResult{}, err
	}
	if hash != newHash {
		m.endReplace(oldHash)
		_ = m.Delete(hash, true)
		return ReplaceResult{}, fmt.Errorf("torrent: replacement hash mismatch: parsed %s, added %s", newHash, hash)
	}

	result := ReplaceResult{OldHash: oldHash, NewHash: newHash}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer m.endReplace(oldHash)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()

		if err := m.waitIndexed(ctx, hash); err != nil {
			var failure *IndexFailure
			if errors.As(err, &failure) {
				_ = m.Delete(hash, true)
			}
			m.notify("replace", map[string]any{
				"status": "failed", "old_info_hash": oldHash, "info_hash": hash, "error": err.Error(),
			})
			return
		}

		books := 0
		newRootID := int64(0)
		if row, err := m.db.GetTorrentByHash(hash); err == nil {
			books = row.BookCount
			newRootID = row.ID
		}
		if newRootID == 0 {
			m.notify("replace", map[string]any{
				"status": "failed", "old_info_hash": oldHash, "info_hash": hash, "books": books,
				"error": "\u043d\u0435 \u0443\u0434\u0430\u043b\u043e\u0441\u044c \u043f\u043e\u043b\u0443\u0447\u0438\u0442\u044c id \u043d\u043e\u0432\u043e\u0433\u043e \u043a\u043e\u0440\u043d\u044f",
			})
			return
		}

		absorbedSet := make(map[string]bool, len(absorbed))
		for _, a := range absorbed {
			absorbedSet[strings.ToLower(strings.TrimSpace(a))] = true
		}
		children, err := m.db.ListTorrentChildren(oldRow.ID)
		if err != nil {
			m.notify("replace", map[string]any{
				"status": "failed", "old_info_hash": oldHash, "info_hash": hash, "books": books,
				"error": "\u043d\u0435 \u0443\u0434\u0430\u043b\u043e\u0441\u044c \u043f\u0440\u043e\u0447\u0438\u0442\u0430\u0442\u044c \u0434\u043e\u0447\u0435\u0440\u043d\u0438\u0435 \u0432\u0435\u0442\u043a\u0438: " + err.Error(),
			})
			return
		}
		for _, child := range children {
			if absorbedSet[strings.ToLower(child.InfoHash)] {
				if err := m.DeleteBranch(child.InfoHash, true); err != nil {
					m.notify("replace", map[string]any{
						"status": "failed", "old_info_hash": oldHash, "info_hash": hash, "books": books,
						"error": "\u043d\u0435 \u0443\u0434\u0430\u043b\u043e\u0441\u044c \u0443\u0434\u0430\u043b\u0438\u0442\u044c \u043f\u043e\u0433\u043b\u043e\u0449\u0451\u043d\u043d\u0443\u044e \u0432\u0435\u0442\u043a\u0443 " + child.InfoHash + ": " + err.Error(),
					})
					return
				}
			}
		}
		if err := m.db.ReplaceRootReattach(oldRow.ID, newRootID, absorbed); err != nil {
			m.notify("replace", map[string]any{
				"status": "failed", "old_info_hash": oldHash, "info_hash": hash, "books": books,
				"error": "\u043d\u0435 \u0443\u0434\u0430\u043b\u043e\u0441\u044c \u043f\u0435\u0440\u0435\u043f\u0440\u0438\u0432\u044f\u0437\u0430\u0442\u044c \u0432\u0435\u0442\u043a\u0438 \u0438 \u0443\u0434\u0430\u043b\u0438\u0442\u044c \u0441\u0442\u0430\u0440\u044b\u0439 \u043a\u043e\u0440\u0435\u043d\u044c: " + err.Error(),
			})
			return
		}
		if hook := m.cfg.AfterReattachHook; hook != nil {
			hook(oldHash)
		}
		if err := m.Delete(oldHash, true); err != nil {
			m.notify("replace", map[string]any{
				"status": "failed", "old_info_hash": oldHash, "info_hash": hash, "books": books,
				"error": "new torrent is indexed, but the old torrent was not removed: " + err.Error(),
			})
			return
		}
		m.notify("replace", map[string]any{
			"status": "done", "old_info_hash": oldHash, "info_hash": hash, "books": books,
		})
	}()
	return result, nil
}

// Replace adds a new torrent, indexes it, and only then removes the old one.
// The old torrent and its catalog stay untouched unless the new torrent
// reaches INDEXED. A replacement with the same info hash reindexes in place.
func (m *Manager) Replace(oldHash, magnet string, torrentData []byte) (ReplaceResult, error) {
	oldHash = strings.ToLower(strings.TrimSpace(oldHash))
	oldRow, err := m.db.GetTorrentByHash(oldHash)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ReplaceResult{}, fmt.Errorf("%w: %s", ErrTorrentNotFound, oldHash)
		}
		return ReplaceResult{}, err
	}
	if torrentBusy(oldRow.Status) {
		return ReplaceResult{}, fmt.Errorf("%w: %s", ErrTorrentBusy, oldHash)
	}
	if oldRow.ParentID == 0 {
		count, err := m.db.CountTorrentChildren(oldRow.ID)
		if err != nil {
			return ReplaceResult{}, err
		}
		if count > 0 {
			return ReplaceResult{}, fmt.Errorf("torrent: %s has %d branch(es); use the update-apply replace path", oldHash, count)
		}
	}

	newHash, err := replacementHash(magnet, torrentData)
	if err != nil {
		return ReplaceResult{}, err
	}

	if newHash == oldHash {
		if err := m.beginReplace(oldHash); err != nil {
			return ReplaceResult{}, err
		}
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			defer m.endReplace(oldHash)
			books := oldRow.BookCount
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			if err := m.reindex(ctx, oldHash); err != nil {
				m.notify("replace", map[string]any{
					"status": "failed", "old_info_hash": oldHash, "info_hash": oldHash, "error": err.Error(),
				})
				return
			}
			if row, err := m.db.GetTorrentByHash(oldHash); err == nil {
				books = row.BookCount
			}
			m.notify("replace", map[string]any{
				"status": "done", "old_info_hash": oldHash, "info_hash": oldHash, "reindexed": true, "books": books,
			})
		}()
		return ReplaceResult{OldHash: oldHash, NewHash: oldHash, Reindexed: true, Books: oldRow.BookCount}, nil
	}

	if _, err := m.db.GetTorrentByHash(newHash); err == nil {
		return ReplaceResult{}, fmt.Errorf("%w: %s", ErrTorrentExists, newHash)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return ReplaceResult{}, err
	}

	if err := m.beginReplace(oldHash); err != nil {
		return ReplaceResult{}, err
	}
	storageDir := m.replacementStorageDir(newHash)
	var hash string
	if strings.TrimSpace(magnet) != "" {
		hash, err = m.addMagnet(magnet, storageDir)
	} else {
		hash, err = m.addTorrentBytes(torrentData, storageDir, 0)
	}
	if err != nil {
		m.endReplace(oldHash)
		return ReplaceResult{}, err
	}
	if hash != newHash {
		m.endReplace(oldHash)
		_ = m.Delete(hash, true)
		return ReplaceResult{}, fmt.Errorf("torrent: replacement hash mismatch: parsed %s, added %s", newHash, hash)
	}

	result := ReplaceResult{OldHash: oldHash, NewHash: newHash}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer m.endReplace(oldHash)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()

		if err := m.waitIndexed(ctx, hash); err != nil {
			var failure *IndexFailure
			if errors.As(err, &failure) {
				_ = m.Delete(hash, true)
			}
			m.notify("replace", map[string]any{
				"status": "failed", "old_info_hash": oldHash, "info_hash": hash, "error": err.Error(),
			})
			return
		}

		books := 0
		if row, err := m.db.GetTorrentByHash(hash); err == nil {
			books = row.BookCount
		}
		if err := m.Delete(oldHash, true); err != nil {
			m.notify("replace", map[string]any{
				"status": "failed", "old_info_hash": oldHash, "info_hash": hash, "books": books,
				"error": "\u043d\u043e\u0432\u044b\u0439 \u0442\u043e\u0440\u0440\u0435\u043d\u0442 \u043f\u0440\u043e\u0438\u043d\u0434\u0435\u043a\u0441\u0438\u0440\u043e\u0432\u0430\u043d, \u043d\u043e \u0441\u0442\u0430\u0440\u044b\u0439 \u043d\u0435 \u0443\u0434\u0430\u043b\u0451\u043d: " + err.Error(),
			})
			return
		}
		m.notify("replace", map[string]any{
			"status": "done", "old_info_hash": oldHash, "info_hash": hash, "books": books,
		})
	}()
	return result, nil
}

func (m *Manager) beginReplace(hash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.replacing == nil {
		m.replacing = make(map[string]bool)
	}
	if m.replacing[hash] {
		return fmt.Errorf("%w: %s", ErrTorrentBusy, hash)
	}
	m.replacing[hash] = true
	return nil
}

func (m *Manager) endReplace(hash string) {
	m.mu.Lock()
	delete(m.replacing, hash)
	m.mu.Unlock()
}

// IsReplacing reports whether a replace operation currently owns hash. During
// ReplaceRoot the old root's database row is already gone while its .torrent
// file still exists, so auto-import must not resurrect it in that window.
func (m *Manager) IsReplacing(hash string) bool {
	hash = strings.ToLower(strings.TrimSpace(hash))
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.replacing[hash]
}

func replacementHash(magnet string, torrentData []byte) (string, error) {
	if strings.TrimSpace(magnet) != "" {
		spec, err := at.TorrentSpecFromMagnetUri(strings.TrimSpace(magnet))
		if err != nil {
			return "", fmt.Errorf("invalid magnet: %w", err)
		}
		hash := spec.InfoHash.HexString()
		if hash == strings.Repeat("0", 40) {
			return "", errors.New("magnet has no info hash")
		}
		return hash, nil
	}
	if len(torrentData) == 0 {
		return "", errors.New("no magnet or .torrent file supplied")
	}
	mi, err := metainfo.Load(bytes.NewReader(torrentData))
	if err != nil {
		return "", fmt.Errorf("invalid .torrent file: %w", err)
	}
	return mi.HashInfoBytes().HexString(), nil
}

func torrentBusy(status db.TorrentStatus) bool {
	switch status {
	case db.StatusPending, db.StatusGettingInfo, db.StatusIndexing:
		return true
	default:
		return false
	}
}

func (m *Manager) waitIndexed(ctx context.Context, hash string) error {
	mh, err := m.get(hash)
	if err != nil {
		return err
	}
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		mh.mu.RLock()
		status := mh.status
		message := mh.indexMessage
		mh.mu.RUnlock()
		switch status {
		case db.StatusIndexed:
			return nil
		case db.StatusError, db.StatusNeedsExternalINPX:
			return &IndexFailure{Hash: hash, Status: status, Message: message}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-m.stop:
			return errors.New("torrent manager is shutting down")
		case <-ticker.C:
		}
	}
}

// reindex rebuilds the catalog of an already indexed torrent without deleting
// the torrent row. An external .inpx is preferred, then an .inpx inside the
// torrent, then direct book files.
func (m *Manager) reindex(ctx context.Context, hash string) error {
	mh, err := m.get(hash)
	if err != nil {
		return err
	}
	select {
	case <-mh.t.GotInfo():
	case <-ctx.Done():
		return ctx.Err()
	case <-m.stop:
		return errors.New("torrent manager is shutting down")
	}

	extPath := filepath.Join(m.cfg.DataDir, "inpx", hash+".inpx")
	var lastErr error
	if f, openErr := os.Open(extPath); openErr == nil {
		st, statErr := f.Stat()
		if statErr == nil {
			m.setStatus(mh, db.StatusIndexing, "reindexing external .inpx index", 0)
			if _, impErr := m.importINPX(mh, f, st.Size()); impErr == nil {
				_ = f.Close()
				return nil
			} else {
				lastErr = fmt.Errorf("external .inpx: %w", impErr)
				m.setStatus(mh, db.StatusError, lastErr.Error(), 0)
			}
		} else {
			lastErr = statErr
		}
		_ = f.Close()
	} else if !os.IsNotExist(openErr) {
		lastErr = openErr
	}

	for _, f := range mh.t.Files() {
		if strings.EqualFold(filepath.Ext(f.DisplayPath()), ".inpx") {
			return m.indexFromTorrentINPXContext(ctx, mh, f)
		}
	}

	var direct []*at.File
	for _, f := range mh.t.Files() {
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(f.DisplayPath())), ".")
		if skipFileExtensions[ext] {
			continue
		}
		if BookExtensions[ext] || strings.HasSuffix(strings.ToLower(f.DisplayPath()), ".fb2.zip") {
			direct = append(direct, f)
		}
	}
	if len(direct) > 0 {
		if err := m.indexDirectFiles(mh, direct); err != nil {
			m.setStatus(mh, db.StatusError, err.Error(), 0)
			return err
		}
		return nil
	}
	if lastErr != nil {
		return lastErr
	}
	message := "no .inpx or direct book files to reindex"
	m.setStatus(mh, db.StatusError, message, 0)
	return errors.New(message)
}

// maybeDiscover runs auto-discovery only for torrents that are not indexed yet.
func (m *Manager) maybeDiscover(mh *managed) {
	mh.mu.RLock()
	status := mh.status
	mh.mu.RUnlock()
	if status == db.StatusPending {
		m.discover(mh)
	}
}

func (m *Manager) restore() error {
	list, err := m.db.ListTorrents()
	if err != nil {
		return fmt.Errorf("torrent: list saved: %w", err)
	}
	for _, row := range list {
		var (
			t          *at.Torrent
			err        error
			store      storage.ClientImplCloser
			storageDir string
		)
		candidateDir := m.replacementStorageDir(row.InfoHash)
		if st, statErr := os.Stat(candidateDir); statErr == nil && st.IsDir() {
			storageDir = candidateDir
			store, err = m.newReplacementStorage(storageDir)
			if err != nil {
				log.Printf("booktorr: cannot restore torrent %s storage: %v", row.InfoHash, err)
				continue
			}
		}
		if strings.HasPrefix(row.Source, "magnet:") {
			spec, specErr := at.TorrentSpecFromMagnetUri(row.Source)
			if specErr != nil {
				if store != nil {
					_ = store.Close()
				}
				log.Printf("booktorr: cannot restore torrent %s: %v", row.InfoHash, specErr)
				continue
			}
			if store != nil {
				spec.Storage = store
			}
			t, _, err = m.client.AddTorrentSpec(spec)
		} else {
			path := row.Source
			if !filepath.IsAbs(path) {
				path = filepath.Join(m.cfg.DataDir, path)
			}
			mi, loadErr := metainfo.LoadFromFile(path)
			if loadErr != nil {
				if store != nil {
					_ = store.Close()
				}
				log.Printf("booktorr: cannot restore torrent %s: %v", row.InfoHash, loadErr)
				_ = m.db.UpdateTorrentStatus(row.InfoHash, db.StatusError, row.BookCount)
				continue
			}
			spec := at.TorrentSpecFromMetaInfo(mi)
			if store != nil {
				spec.Storage = store
			}
			t, _, err = m.client.AddTorrentSpec(spec)
		}
		if err != nil {
			if store != nil {
				_ = store.Close()
			}
			log.Printf("booktorr: cannot restore torrent %s: %v", row.InfoHash, err)
			continue
		}
		m.attachStreamTorrent(row.InfoHash, t)

		mh := &managed{
			t:             t,
			hash:          row.InfoHash,
			name:          row.InfoHash,
			storageDir:    storageDir,
			storage:       store,
			status:        row.Status,
			indexProgress: 1,
		}
		m.mu.Lock()
		m.torrents[row.InfoHash] = mh
		m.mu.Unlock()

		m.wg.Add(1)
		go func(mh *managed, row *db.Torrent) {
			defer m.wg.Done()
			m.prepare(mh)
			// Only re-index torrents that never finished indexing.
			if row.Status == db.StatusPending || row.Status == db.StatusGettingInfo || row.Status == db.StatusIndexing {
				m.discover(mh)
			}
		}(mh, row)
	}
	return nil
}

// prepare waits for metadata, then drops every file priority to zero.
func (m *Manager) prepare(mh *managed) {
	t := mh.t
	timer := time.NewTimer(m.cfg.GotInfoTimeout)
	defer timer.Stop()

	select {
	case <-t.GotInfo():
	case <-timer.C:
		m.setStatus(mh, db.StatusError, "timeout waiting for torrent metadata", 0)
		return
	case <-m.stop:
		return
	}

	// CRITICAL: nothing is downloaded automatically.
	t.CancelPieces(0, t.NumPieces())
	for _, f := range t.Files() {
		f.SetPriority(at.PiecePriorityNone)
	}

	mh.mu.Lock()
	mh.name = t.Name()
	status := mh.status
	mh.mu.Unlock()

	if status == "" || status == db.StatusGettingInfo || status == db.StatusPending {
		m.setStatus(mh, db.StatusPending, "", 0)
	}
	m.notifyTorrents()
}

// discover implements the 3-mode auto-discovery pipeline.
func (m *Manager) discover(mh *managed) {
	t := mh.t
	files := t.Files()

	// Mode 1: .inpx inside the torrent.
	for _, f := range files {
		if strings.EqualFold(filepath.Ext(f.DisplayPath()), ".inpx") {
			m.indexFromTorrentINPX(mh, f)
			return
		}
	}

	// Mode 2: direct book files.
	var direct []*at.File
	for _, f := range files {
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(f.DisplayPath())), ".")
		if skipFileExtensions[ext] {
			continue
		}
		if BookExtensions[ext] || strings.HasSuffix(strings.ToLower(f.DisplayPath()), ".fb2.zip") {
			direct = append(direct, f)
		}
	}
	if len(direct) > 0 {
		if err := m.indexDirectFiles(mh, direct); err != nil {
			m.setStatus(mh, db.StatusError, err.Error(), 0)
			return
		}
		return
	}

	// Mode 3: archive-only torrent, needs an external .inpx.
	for _, f := range files {
		if strings.EqualFold(filepath.Ext(f.DisplayPath()), ".zip") {
			m.setStatus(mh, db.StatusNeedsExternalINPX, "torrent contains ZIP archives but no .inpx index", 0)
			return
		}
	}

	m.setStatus(mh, db.StatusNeedsExternalINPX, "no indexable files found in torrent", 0)
}

func (m *Manager) indexFromTorrentINPX(mh *managed, f *at.File) {
	_ = m.indexFromTorrentINPXContext(context.Background(), mh, f)
}

func (m *Manager) indexFromTorrentINPXContext(ctx context.Context, mh *managed, f *at.File) error {
	m.setStatus(mh, db.StatusIndexing, "downloading .inpx index", 0)
	if err := m.downloadFile(ctx, mh, f, func(done, total int64) {
		p := 0.0
		if total > 0 {
			p = float64(done) / float64(total)
		}
		m.setProgress(mh, "downloading .inpx index", p)
	}); err != nil {
		m.setStatus(mh, db.StatusError, "inpx download failed: "+err.Error(), 0)
		return err
	}

	path := m.localPathFor(mh, f)
	m.acquireReader(path)
	defer m.releaseReader(path)
	fh, err := os.Open(path)
	if err != nil {
		m.setStatus(mh, db.StatusError, "cannot open downloaded .inpx: "+err.Error(), 0)
		return err
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil {
		m.setStatus(mh, db.StatusError, "cannot stat downloaded .inpx: "+err.Error(), 0)
		return err
	}

	if _, err := m.importINPX(mh, fh, st.Size()); err != nil {
		m.setStatus(mh, db.StatusError, "inpx parsing failed: "+err.Error(), 0)
		return err
	}
	// The catalog is now in SQLite, so the downloaded .inpx is no longer needed.
	// Close it before removal (Windows keeps an open handle locked) and clear
	// the completion flags so the torrent does not claim pieces that are gone.
	// Replacement storage (.replace/<hash>/) keeps its .inpx on purpose: the
	// reindex path re-imports it without re-downloading, so it must survive.
	_ = fh.Close()
	if strings.Contains(filepath.Clean(path), filepath.Join(m.cfg.CacheDir, ".replace")) {
		return nil
	}
	if err := os.Remove(path); err == nil || errors.Is(err, os.ErrNotExist) {
		m.markNotComplete(cacheRef{mh: mh, file: f})
	}
	return nil
}

// AttachINPX parses a user-supplied .inpx file and links it to a torrent.
func (m *Manager) AttachINPX(ctx context.Context, hash string, r io.ReaderAt, size int64) (int, error) {
	mh, err := m.get(hash)
	if err != nil {
		return 0, err
	}
	select {
	case <-mh.t.GotInfo():
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	m.setStatus(mh, db.StatusIndexing, "parsing external .inpx index", 0)
	n, err := m.importINPX(mh, r, size)
	if err != nil {
		m.setStatus(mh, db.StatusError, err.Error(), 0)
		return 0, err
	}
	return n, nil
}

// importINPX streams books into SQLite in batches. The mutex makes indexing
// FIFO: only one .inpx parser writes to the catalog at a time.
func (m *Manager) importINPX(mh *managed, r io.ReaderAt, size int64) (int, error) {
	m.importMu.Lock()
	defer m.importMu.Unlock()

	row, err := m.db.GetTorrentByHash(mh.hash)
	if err != nil {
		return 0, err
	}
	if err := m.db.DeleteBooksByTorrent(row.ID); err != nil {
		return 0, err
	}

	fileMap := make(map[string]string)
	fileRank := make(map[string]int)
	for _, f := range mh.t.Files() {
		base := strings.ToLower(filepath.Base(f.DisplayPath()))
		rank := archiveFileRank(f)
		if oldRank, ok := fileRank[base]; !ok || rank < oldRank {
			fileMap[base] = f.DisplayPath()
			fileRank[base] = rank
		}
	}

	imp, err := m.db.NewBookImporter(row.ID)
	if err != nil {
		return 0, err
	}

	p := &inpx.Parser{BatchSize: 5000}
	total := 0
	err = p.ParseEach(r, size, func(archive string, books []db.BookInsert) error {
		archiveFile := ""
		bestRank := int(^uint(0) >> 1)
		for _, candidate := range []string{archive + ".7z", archive + ".zip", archive} {
			key := strings.ToLower(candidate)
			full, ok := fileMap[key]
			if !ok {
				continue
			}
			if rank := fileRank[key]; rank < bestRank {
				archiveFile = full
				bestRank = rank
			}
		}
		if archiveFile == "" {
			archiveFile = archive + ".zip"
		}
		for i := range books {
			books[i].ArchiveName = archiveFile
		}
		if err := imp.Add(books); err != nil {
			return err
		}
		total += len(books)
		m.setProgress(mh, fmt.Sprintf("indexing: %d books", total), -1)
		return nil
	})
	if err != nil {
		return total, err
	}
	m.setProgress(mh, fmt.Sprintf("merging %d books", total), -1)
	if err := imp.Finalize(); err != nil {
		return total, err
	}
	if err := m.db.FinalizeImport(); err != nil {
		return total, fmt.Errorf("finalize import: %w", err)
	}
	if err := m.db.UpdateTorrentStatus(mh.hash, db.StatusIndexed, total); err != nil {
		return total, err
	}
	if err := m.db.CheckpointWAL(); err != nil {
		return total, fmt.Errorf("checkpoint after index: %w", err)
	}
	mh.mu.Lock()
	mh.status = db.StatusIndexed
	mh.indexMessage = fmt.Sprintf("indexed %d books", total)
	mh.indexProgress = 1
	mh.mu.Unlock()
	m.notify("index", map[string]any{
		"info_hash": mh.hash,
		"status":    db.StatusIndexed,
		"books":     total,
		"progress":  1,
	})
	m.notifyTorrents()
	return total, nil
}

// archiveFileRank prefers a root-level 7z archive over ZIP copies under
// images/ and covers/. It also prefers 7z over ZIP at the same depth.
func archiveFileRank(f *at.File) int {
	if f == nil {
		return 1 << 30
	}
	p := strings.ToLower(filepath.ToSlash(f.Path()))
	rank := strings.Count(p, "/") * 10
	switch filepath.Ext(p) {
	case ".7z":
		return rank
	case ".zip":
		return rank + 1
	default:
		return rank + 2
	}
}

// indexDirectFiles indexes books that are plain files inside the torrent.
func (m *Manager) indexDirectFiles(mh *managed, files []*at.File) error {
	m.importMu.Lock()
	defer m.importMu.Unlock()

	row, err := m.db.GetTorrentByHash(mh.hash)
	if err != nil {
		return err
	}
	if err := m.db.DeleteBooksByTorrent(row.ID); err != nil {
		return err
	}

	imp, err := m.db.NewBookImporter(row.ID)
	if err != nil {
		return err
	}

	batch := make([]db.BookInsert, 0, 1000)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := imp.Add(batch); err != nil {
			return err
		}
		batch = batch[:0]
		return nil
	}

	root := mh.t.Name()
	groups := make(map[string][]*at.File)
	for _, f := range files {
		dir := filepath.Dir(f.DisplayPath())
		groups[dir] = append(groups[dir], f)
	}
	dirs := make([]string, 0, len(groups))
	for dir := range groups {
		dirs = append(dirs, dir)
	}
	sort.SliceStable(dirs, func(i, j int) bool { return db.NaturalLess(dirs[i], dirs[j]) })

	for _, dir := range dirs {
		list := groups[dir]
		var texts, audios []*at.File
		for _, f := range list {
			ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(f.DisplayPath())), ".")
			if isAudioExt(ext) {
				audios = append(audios, f)
				continue
			}
			if _, _, bookExt := parseBookPath(f.DisplayPath(), root); bookExt != "" {
				texts = append(texts, f)
			}
		}
		sort.SliceStable(texts, func(i, j int) bool {
			return db.NaturalLess(texts[i].DisplayPath(), texts[j].DisplayPath())
		})
		sort.SliceStable(audios, func(i, j int) bool {
			return db.NaturalLess(audios[i].DisplayPath(), audios[j].DisplayPath())
		})

		if len(texts) > 0 && len(audios) > 0 {
			// One hybrid card per folder: the reading format wins, audio
			// chapters become sources of the same book so the UI can offer
			// both reading and listening.
			preferred := preferredTextFile(texts, root)
			title, author, _ := parseBookPath(preferred.DisplayPath(), root)
			if title == "" {
				title, author = parseAudioGroup(dir, root, audios)
			}
			// Insert the preferred text source first: bookSelect derives the
			// card's ext from the first source.
			ordered := []*at.File{preferred}
			for _, f := range texts {
				if f != preferred {
					ordered = append(ordered, f)
				}
			}
			texts = ordered
			dedup := db.DedupHash(title, author, "", 0, "")
			for _, f := range texts {
				_, _, ext := parseBookPath(f.DisplayPath(), root)
				batch = append(batch, db.BookInsert{
					DedupHash: dedup, FileName: f.DisplayPath(), Ext: ext,
					Title: title, Authors: author, FileSize: f.Length(),
				})
			}
			for _, f := range audios {
				ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(f.DisplayPath())), ".")
				batch = append(batch, db.BookInsert{
					DedupHash: dedup, FileName: f.DisplayPath(), Ext: ext,
					Title: title, Authors: author, FileSize: f.Length(),
				})
			}
			if len(batch) >= 1000 {
				if err := flush(); err != nil {
					return err
				}
			}
			continue
		}

		if len(audios) > 0 {
			title, author := parseAudioGroup(dir, root, audios)
			dedup := db.DedupHash(title, author, "", 0, "")
			for _, f := range audios {
				display := f.DisplayPath()
				ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(display)), ".")
				batch = append(batch, db.BookInsert{
					DedupHash: dedup, FileName: display, Ext: ext,
					Title: title, Authors: author, FileSize: f.Length(),
				})
			}
			if len(batch) >= 1000 {
				if err := flush(); err != nil {
					return err
				}
			}
			continue
		}

		for _, f := range texts {
			title, author, ext := parseBookPath(f.DisplayPath(), root)
			if title == "" {
				continue
			}
			batch = append(batch, db.BookInsert{
				FileName: f.DisplayPath(), Ext: ext,
				Title: title, Authors: author, FileSize: f.Length(),
			})
			if len(batch) >= 1000 {
				if err := flush(); err != nil {
					return err
				}
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}
	m.setProgress(mh, "merging catalog", -1)
	if err := imp.Finalize(); err != nil {
		return err
	}

	count, err := m.db.BookCountForTorrent(row.ID)
	if err != nil {
		return err
	}
	if err := m.db.UpdateTorrentStatus(mh.hash, db.StatusIndexed, count); err != nil {
		return err
	}
	mh.mu.Lock()
	mh.status = db.StatusIndexed
	mh.indexMessage = fmt.Sprintf("indexed %d books", count)
	mh.indexProgress = 1
	mh.mu.Unlock()
	m.notify("index", map[string]any{
		"info_hash": mh.hash,
		"status":    db.StatusIndexed,
		"books":     count,
		"progress":  1,
	})
	m.notifyTorrents()
	return nil
}

// parseAudioGroup derives one book identity for all tracks in a folder.
func parseAudioGroup(dir, root string, tracks []*at.File) (title, author string) {
	name := ""
	if dir != "." && dir != "" {
		base := filepath.Base(dir)
		if !strings.EqualFold(base, root) {
			name = base
		}
	}
	if name == "" {
		if len(tracks) == 1 {
			name = strings.TrimSuffix(filepath.Base(tracks[0].DisplayPath()), filepath.Ext(tracks[0].DisplayPath()))
		} else {
			name = root
		}
	}
	name = strings.TrimSpace(strings.ReplaceAll(name, "_", " "))
	if idx := strings.Index(name, " - "); idx > 0 {
		author = strings.TrimSpace(name[:idx])
		title = strings.TrimSpace(name[idx+3:])
	} else {
		title = name
	}
	title = stripReaderTag(title)
	if title == "" {
		title = "\u0410\u0443\u0434\u0438\u043e\u043a\u043d\u0438\u0433\u0430"
	}
	return title, author
}

func stripReaderTag(s string) string {
	for {
		start := strings.LastIndex(s, "[")
		end := strings.LastIndex(s, "]")
		if start < 0 || end <= start {
			break
		}
		s = strings.TrimSpace(s[:start] + s[end+1:])
	}
	return strings.TrimSpace(s)
}

// preferredTextFile picks the main reading format for a hybrid folder.
func preferredTextFile(files []*at.File, root string) *at.File {
	priority := map[string]int{"fb2": 0, "epub": 1, "azw3": 2, "mobi": 3, "pdf": 4, "djvu": 5, "txt": 6}
	best := files[0]
	bestRank := 99
	for _, f := range files {
		_, _, ext := parseBookPath(f.DisplayPath(), root)
		rank, ok := priority[ext]
		if !ok {
			rank = 50
		}
		if rank < bestRank {
			best, bestRank = f, rank
		}
	}
	return best
}

// parseBookPath extracts a title, author and extension from a torrent path.
func parseBookPath(display, root string) (title, author, ext string) {
	lower := strings.ToLower(display)
	base := filepath.Base(display)
	ext = strings.TrimPrefix(strings.ToLower(filepath.Ext(base)), ".")
	if strings.HasSuffix(lower, ".fb2.zip") {
		ext = "fb2"
		base = strings.TrimSuffix(base, filepath.Ext(base))
	}
	if !BookExtensions[ext] || skipFileExtensions[ext] {
		return "", "", ""
	}
	base = strings.TrimSuffix(base, filepath.Ext(base))
	base = strings.TrimSpace(strings.ReplaceAll(base, "_", " "))

	if idx := strings.Index(base, " - "); idx > 0 {
		author = strings.TrimSpace(base[:idx])
		title = strings.TrimSpace(base[idx+3:])
		return title, author, ext
	}

	dir := filepath.Dir(display)
	for dir != "." && dir != "/" {
		candidate := filepath.Base(dir)
		if !strings.EqualFold(candidate, root) && candidate != "" {
			author = strings.TrimSpace(strings.ReplaceAll(candidate, "_", " "))
			break
		}
		dir = filepath.Dir(dir)
	}
	return base, author, ext
}

// EnsureFileDownloaded downloads a single file and returns its local path.
func (m *Manager) EnsureFileDownloaded(ctx context.Context, hash, filePath string) (string, error) {
	return m.EnsureFileDownloadedWithProgress(ctx, hash, filePath, nil)
}

// EnsureFileDownloadedWithProgress is EnsureFileDownloaded with a progress
// callback used by the offline audiobook downloader.
func (m *Manager) EnsureFileDownloadedWithProgress(ctx context.Context, hash, filePath string, progress ProgressFunc) (string, error) {
	mh, err := m.get(hash)
	if err != nil {
		return "", err
	}
	f := findFile(mh.t, filePath)
	if f == nil {
		return "", fmt.Errorf("%w: %s", ErrFileNotFound, filePath)
	}
	if f.Length() > largeArchiveThreshold && strings.EqualFold(filepath.Ext(f.Path()), ".zip") {
		return "", fmt.Errorf("torrent: large archive %s requires selective extraction", f.Path())
	}
	m.resetMissingFile(mh, f)
	if err := m.downloadFileStall(ctx, mh, f, progress); err != nil {
		return "", err
	}
	return m.localPathFor(mh, f), nil
}

// SetCacheLimitMB changes the soft cache quota and applies it immediately.
func (m *Manager) SetCacheLimitMB(mb int64) {
	if mb < 0 {
		mb = 0
	}
	m.cacheLimitMu.Lock()
	m.cacheLimit = mb << 20
	m.cacheLimitMu.Unlock()
	m.evictCache(0)
}

// CacheLimitMB returns the current soft cache quota in megabytes.
func (m *Manager) CacheLimitMB() int64 {
	m.cacheLimitMu.RLock()
	defer m.cacheLimitMu.RUnlock()
	return m.cacheLimit >> 20
}

// StreamCacheMode reports where audio streaming pieces are cached: RAM or disk.
func (m *Manager) StreamCacheMode() string {
	if m == nil || m.streamCache == nil {
		return DefaultStreamCacheMode
	}
	return m.streamCache.Mode()
}

// SetStreamCacheMode switches the audio streaming cache immediately for new
// piece writes. Active streams finish their current window and switch on the
// next read/request.
func (m *Manager) SetStreamCacheMode(mode string) {
	if m == nil || m.streamCache == nil {
		return
	}
	m.streamCache.SetMode(mode)
}

// RAMCacheBytes reports allocated RAM cache bytes for audio streaming.
func (m *Manager) RAMCacheBytes() int64 {
	if m == nil || m.streamCache == nil {
		return 0
	}
	return m.streamCache.Bytes()
}

// RAMCacheLimitBytes reports the RAM cache budget in bytes.
func (m *Manager) RAMCacheLimitBytes() int64 {
	if m == nil || m.streamCache == nil {
		return StreamRAMCacheLimit
	}
	return m.streamCache.LimitBytes()
}

// SetRAMCacheLimitMB changes the RAM cache budget for audio streaming.
func (m *Manager) SetRAMCacheLimitMB(mb int64) {
	if m == nil || m.streamCache == nil {
		return
	}
	mb = NormalizeRAMCacheLimitMB(mb)
	m.streamCache.SetLimitBytes(mb << 20)
}

// SetNetworkPaused softly stops or resumes torrent payload transfer. The HTTP
// server, metadata and already cached pieces stay available, which is what the
// Android "Only Wi-Fi" mode needs when the phone moves to mobile data.
func (m *Manager) SetNetworkPaused(paused bool) {
	m.mu.Lock()
	m.networkPaused = paused
	list := make([]*managed, 0, len(m.torrents))
	for _, mh := range m.torrents {
		if mh != nil && mh.t != nil {
			list = append(list, mh)
		}
	}
	m.mu.Unlock()
	for _, mh := range list {
		if paused {
			mh.t.DisallowDataDownload()
		} else {
			mh.t.AllowDataDownload()
		}
	}
	m.notify("network", map[string]any{"paused": paused})
}

// NetworkPaused reports the current soft-pause state.
func (m *Manager) NetworkPaused() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.networkPaused
}

func (m *Manager) applyNetworkState(mh *managed) {
	if mh == nil || mh.t == nil {
		return
	}
	if m.NetworkPaused() {
		mh.t.DisallowDataDownload()
	} else {
		mh.t.AllowDataDownload()
	}
}

const (
	audioReadahead  = int64(16 << 20)
	audioWholeLimit = int64(80 << 20)
)

// OpenAudioTrack opens a seekable torrent stream for one audiobook chapter.
func (m *Manager) OpenAudioTrack(ctx context.Context, hash, filePath string, prefetch func()) (*AudioStream, error) {
	mh, err := m.get(hash)
	if err != nil {
		return nil, err
	}
	f := findFile(mh.t, filePath)
	if f == nil {
		return nil, fmt.Errorf("%w: %s", ErrFileNotFound, filePath)
	}
	streamHash := mh.hash
	if streamHash == "" && mh.t != nil {
		streamHash = mh.t.InfoHash().HexString()
	}
	ramMode := m.streamCache != nil && m.streamCache.Mode() == StreamCacheModeRAM
	if !ramMode {
		if err := m.prepareSparsePart(mh, f); err != nil {
			return nil, err
		}
	}
	key := m.localPathFor(mh, f)
	m.acquireReader(key)
	var streamReg *ramStream
	if m.streamCache != nil {
		streamReg = m.streamCache.RegisterStream(streamHash, f)
	}
	reader, err := NewTorrentFileReaderAt(ctx, f, nil, m.cfg.FailoverTimeout)
	if err != nil {
		if streamReg != nil {
			streamReg.Close()
		}
		m.releaseReader(key)
		return nil, err
	}
	readahead := audioReadahead
	if ramMode {
		// RAM mode keeps the read window bounded so a small chapter does not
		// pull the whole file into memory at once.
		if f.Length() < readahead {
			readahead = f.Length()
		}
	} else if f.Length() < audioWholeLimit {
		readahead = f.Length()
	}
	reader.SetReadahead(readahead)
	stream := NewAudioStream(reader, prefetch)
	if streamReg != nil {
		stream.onPos = streamReg.UpdatePosition
	}
	stream.onClose = func() {
		if streamReg != nil {
			streamReg.Close()
		}
		m.releaseReader(key)
	}
	return stream, nil
}

// PrefetchAudioTrack warms the first n bytes of the next chapter.
func (m *Manager) PrefetchAudioTrack(ctx context.Context, hash, filePath string, n int64) {
	if m.streamCache != nil && m.streamCache.Mode() == StreamCacheModeRAM {
		// Disk-backed prefetch would write payload to flash during RAM
		// streaming; the next chapter will read ahead on its own.
		return
	}
	mh, err := m.get(hash)
	if err != nil {
		return
	}
	f := findFile(mh.t, filePath)
	if f == nil || f.Length() <= 0 || fileComplete(f) {
		return
	}
	if err := m.prepareSparsePart(mh, f); err != nil {
		return
	}
	if n <= 0 || n > f.Length() {
		n = f.Length()
	}
	key := m.localPathFor(mh, f)
	m.acquireReader(key)
	defer m.releaseReader(key)
	reader, err := NewTorrentFileReaderAt(ctx, f, nil, m.cfg.FailoverTimeout)
	if err != nil {
		return
	}
	defer reader.Close()
	reader.SetReadahead(n)
	buf := make([]byte, 64<<10)
	var off int64
	for off < n {
		want := int64(len(buf))
		if n-off < want {
			want = n - off
		}
		read, readErr := reader.ReadAt(buf[:want], off)
		off += int64(read)
		if readErr != nil || read == 0 {
			return
		}
	}
}

// TorrentFiles returns the file list of a managed torrent by info hash.
func (m *Manager) TorrentFiles(hash string) ([]TorrentFile, error) {
	m.mu.RLock()
	mh := m.torrents[strings.ToLower(strings.TrimSpace(hash))]
	m.mu.RUnlock()
	if mh == nil {
		return nil, fmt.Errorf("%w: %s", ErrTorrentNotFound, hash)
	}
	mh.mu.RLock()
	t := mh.t
	mh.mu.RUnlock()
	var out []TorrentFile
	for _, f := range t.Files() {
		out = append(out, TorrentFile{Path: f.Path(), Size: f.Length()})
	}
	return out, nil
}

// ListBookSources returns every physical source of a book, enriched with live
// torrent state. Cached sources are ordered first, then by torrent priority and
// active peers.
func (m *Manager) ListBookSources(bookID int64, ext string) ([]db.BookSource, error) {
	sources, err := m.db.ListSources(bookID)
	if err != nil {
		return nil, err
	}
	ext = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	out := make([]db.BookSource, 0, len(sources))
	for _, src := range sources {
		if ext != "" && !strings.EqualFold(src.Ext, ext) {
			continue
		}
		mh, err := m.get(src.TorrentHash)
		if err == nil {
			if mh.name != "" {
				src.TorrentName = mh.name
			}
			src.Peers = len(mh.t.PeerConns())
			if f := sourceFile(mh.t, src); f != nil {
				src.Cached = fileComplete(f) && m.fileOnDisk(mh, f)
			}
		}
		if src.TorrentName == "" {
			src.TorrentName = src.TorrentHash
		}
		out = append(out, src)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Cached != out[j].Cached {
			return out[i].Cached
		}
		if out[i].Priority != out[j].Priority {
			return out[i].Priority > out[j].Priority
		}
		if out[i].Peers != out[j].Peers {
			return out[i].Peers > out[j].Peers
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// EnsureBookSource downloads a book from the best available source. If a
// torrent stops delivering pieces, the next source is tried automatically.
func (m *Manager) EnsureBookSource(ctx context.Context, bookID int64, ext string) (string, db.BookSource, error) {
	return m.EnsureBookSourceWithProgress(ctx, bookID, ext, nil)
}

// EnsureBookSourceWithProgress is EnsureBookSource with a callback for the
// currently downloaded source file.
func (m *Manager) EnsureBookSourceWithProgress(ctx context.Context, bookID int64, ext string, progress ProgressFunc) (string, db.BookSource, error) {
	sources, err := m.ListBookSources(bookID, ext)
	if err != nil {
		return "", db.BookSource{}, err
	}
	if len(sources) == 0 {
		return "", db.BookSource{}, fmt.Errorf("%w: book %d (*.%s)", ErrFileNotFound, bookID, ext)
	}
	var failures []string
	for _, src := range sources {
		mh, err := m.get(src.TorrentHash)
		if err != nil {
			failures = append(failures, src.TorrentHash+": torrent not loaded")
			continue
		}
		f := sourceFile(mh.t, src)
		if f == nil {
			failures = append(failures, src.TorrentHash+": file missing")
			continue
		}
		if isArchiveSource(src, f) && f.Length() > largeArchiveThreshold {
			failures = append(failures, src.TorrentHash+": large archive requires selective extraction")
			continue
		}
		m.resetMissingFile(mh, f)
		if fileComplete(f) {
			if progress != nil {
				progress(f.Length(), f.Length())
			}
			return m.localPathFor(mh, f), src, nil
		}
		if err := m.downloadFileStall(ctx, mh, f, progress); err != nil {
			failures = append(failures, src.TorrentHash+": "+err.Error())
			if ctx.Err() != nil {
				return "", db.BookSource{}, ctx.Err()
			}
			continue
		}
		return m.localPathFor(mh, f), src, nil
	}
	return "", db.BookSource{}, fmt.Errorf("all %d sources failed: %s", len(sources), strings.Join(failures, "; "))
}

func sourceFile(t *at.Torrent, src db.BookSource) *at.File {
	if src.ArchiveName != "" {
		if f := preferRootArchive(t, src.ArchiveName); f != nil {
			return f
		}
		return findFile(t, src.ArchiveName)
	}
	return findFile(t, src.FileName)
}

// pinStreamDisk forces the file's pieces through the disk cache while an
// explicit download needs a real local file, even when RAM streaming is on.
func (m *Manager) pinStreamDisk(mh *managed, f *at.File) func() {
	if m.streamCache == nil || f == nil {
		return func() {}
	}
	hash := mh.hash
	if hash == "" && mh.t != nil {
		hash = mh.t.InfoHash().HexString()
	}
	return m.streamCache.PinDisk(hash, f.BeginPieceIndex(), f.EndPieceIndex())
}

// downloadFileStall waits for a file but abandons a source that makes no
// progress for FailoverTimeout.
func (m *Manager) downloadFileStall(ctx context.Context, mh *managed, f *at.File, progress ProgressFunc) error {
	releaseDisk := m.pinStreamDisk(mh, f)
	defer releaseDisk()
	if fileComplete(f) {
		if progress != nil {
			progress(f.Length(), f.Length())
		}
		return nil
	}
	if err := m.prepareSparsePart(mh, f); err != nil {
		return err
	}
	key := m.localPathFor(mh, f)
	m.acquireReader(key)
	defer m.releaseReader(key)
	f.Download()
	if progress != nil {
		progress(f.BytesCompleted(), f.Length())
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	lastBytes := f.BytesCompleted()
	lastProgress := time.Now()
	for {
		if fileComplete(f) {
			if progress != nil {
				progress(f.Length(), f.Length())
			}
			return nil
		}
		select {
		case <-ctx.Done():
			f.SetPriority(at.PiecePriorityNone)
			return ctx.Err()
		case <-mh.t.Closed():
			return errors.New("torrent closed")
		case <-m.stop:
			return errors.New("shutting down")
		case <-ticker.C:
			cur := f.BytesCompleted()
			if cur > lastBytes {
				lastBytes = cur
				lastProgress = time.Now()
				if progress != nil {
					progress(cur, f.Length())
				}
				continue
			}
			if time.Since(lastProgress) >= m.cfg.FailoverTimeout {
				f.SetPriority(at.PiecePriorityNone)
				return ErrSourceStalled
			}
		}
	}
}

func (m *Manager) downloadFile(ctx context.Context, mh *managed, f *at.File, progress func(done, total int64)) error {
	releaseDisk := m.pinStreamDisk(mh, f)
	defer releaseDisk()
	if fileComplete(f) {
		if progress != nil {
			progress(f.Length(), f.Length())
		}
		return nil
	}

	if err := m.prepareSparsePart(mh, f); err != nil {
		return err
	}
	key := m.localPathFor(mh, f)
	m.acquireReader(key)
	defer m.releaseReader(key)
	f.Download()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		if fileComplete(f) {
			if progress != nil {
				progress(f.Length(), f.Length())
			}
			return nil
		}
		if progress != nil {
			progress(f.BytesCompleted(), f.Length())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		case <-mh.t.Closed():
			return errors.New("torrent closed")
		case <-m.stop:
			return errors.New("shutting down")
		}
	}
}

func fileComplete(f *at.File) bool {
	if f.Length() == 0 {
		return true
	}
	for _, st := range f.State() {
		if !st.Complete {
			return false
		}
	}
	return true
}

// fileOnDisk reports whether the final (completed) backing file exists.
// A .part file is still being downloaded and must not be treated as complete.
func (m *Manager) fileOnDisk(mh *managed, f *at.File) bool {
	if f == nil {
		return false
	}
	_, err := os.Stat(m.localPathFor(mh, f))
	return err == nil
}

// resetMissingFile clears completion when the torrent believes a file is
// complete but its cache file was evicted. Without this a re-download returns
// a path that no longer exists.
func (m *Manager) resetMissingFile(mh *managed, f *at.File) {
	if fileComplete(f) && !m.fileOnDisk(mh, f) {
		m.markNotComplete(cacheRef{mh: mh, file: f})
	}
}

func findFile(t *at.Torrent, path string) *at.File {
	if t == nil || t.Info() == nil {
		return nil
	}
	clean := filepath.ToSlash(filepath.Clean(path))
	for _, f := range t.Files() {
		if f.DisplayPath() == clean || f.Path() == clean {
			return f
		}
	}
	base := strings.ToLower(filepath.Base(clean))
	for _, f := range t.Files() {
		if strings.ToLower(filepath.Base(f.DisplayPath())) == base {
			return f
		}
	}
	return nil
}

// FindFile is the exported wrapper around the unexported findFile used by the
// api package (cover extraction) without exposing *managed internals.
func FindFile(t *at.Torrent, path string) *at.File {
	return findFile(t, path)
}

// ManagedTorrent returns the live *at.Torrent for a hash, or an error when the
// torrent is not tracked. It is the api package's only way to reach file
// metadata for cover candidates.
func (m *Manager) ManagedTorrent(hash string) (*at.Torrent, error) {
	mh, err := m.get(hash)
	if err != nil {
		return nil, err
	}
	return mh.t, nil
}

// FileComplete reports whether every piece of the named file is already present
// locally, without downloading anything. It is the read-only half of the cover
// lookup path: a complete sibling cover file is read straight off disk.
func (m *Manager) FileComplete(hash, path string) (bool, error) {
	mh, err := m.get(hash)
	if err != nil {
		return false, err
	}
	f := findFile(mh.t, path)
	if f == nil {
		return false, nil
	}
	// Pieces cached only in RAM are not a local file yet: callers such as
	// cover lookup read the final path from disk.
	return fileComplete(f) && m.fileOnDisk(mh, f), nil
}

// FileLocalPath returns the on-disk path of a torrent file by name without
// downloading it. An empty path is returned when the file is not tracked;
// callers must still check os.Stat before reading.
func (m *Manager) FileLocalPath(hash, path string) (string, error) {
	mh, err := m.get(hash)
	if err != nil {
		return "", err
	}
	f := findFile(mh.t, path)
	if f == nil {
		return "", nil
	}
	return m.localPathFor(mh, f), nil
}

func (m *Manager) localPath(f *at.File) string {
	return filepath.Join(m.cfg.CacheDir, filepath.FromSlash(f.Path()))
}

func (m *Manager) localPathFor(mh *managed, f *at.File) string {
	if mh != nil && mh.storageDir != "" {
		return filepath.Join(mh.storageDir, filepath.FromSlash(f.Path()))
	}
	return m.localPath(f)
}

// cacheRef identifies a torrent file backed by a path in torrent_cache.
type cacheRef struct {
	mh   *managed
	file *at.File
}

// cachePathMap maps every tracked cache file path to its torrent file.
func (m *Manager) cachePathMap() map[string]cacheRef {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]cacheRef)
	for _, mh := range m.torrents {
		if mh == nil || mh.t == nil {
			continue
		}
		for _, f := range mh.t.Files() {
			if f == nil {
				continue
			}
			p := m.localPathFor(mh, f)
			out[p] = cacheRef{mh: mh, file: f}
			out[p+".part"] = cacheRef{mh: mh, file: f}
		}
	}
	return out
}

// markNotComplete clears the completion flag of every piece of f. Without this
// anacrolix' bolt database still reports the pieces as complete after the
// backing file was evicted, and later reads fail with EOF.
func (m *Manager) markNotComplete(ref cacheRef) {
	if ref.mh == nil || ref.mh.t == nil || ref.file == nil {
		return
	}
	t := ref.mh.t
	for i := ref.file.BeginPieceIndex(); i < ref.file.EndPieceIndex(); i++ {
		p := t.Piece(i)
		_ = p.Storage().MarkNotComplete()
		p.UpdateCompletion()
		p.SetPriority(at.PiecePriorityNone)
	}
}

// prepareSparsePart pre-creates the .part file as sparse before the torrent
// client writes a piece at a high offset. On NTFS this avoids allocating the
// full logical archive size as zeros.
func (m *Manager) prepareSparsePart(mh *managed, f *at.File) error {
	if f == nil || f.Length() <= 0 {
		return nil
	}
	// A completed file has been promoted to its final name. Creating an empty
	// sparse .part would shadow it: the storage layer prefers .part when it
	// exists, all pieces are already complete, so reads would return zeros.
	if fileComplete(f) && m.fileOnDisk(mh, f) {
		return nil
	}
	path := m.localPathFor(mh, f) + ".part"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return m.prepareCachePart(path, f.Length())
}

// prepareCachePart creates a sparse cache file and keeps the configured cache
// limit hard: stale full-size placeholders are removed instead of being left
// to fill the disk, and a file that cannot be kept sparse is dropped with a
// clear error.
func (m *Manager) prepareCachePart(path string, size int64) error {
	if size <= 0 {
		return nil
	}
	final := strings.TrimSuffix(path, ".part")
	if info, err := os.Stat(final); err == nil && info.Size() == size {
		return nil
	}
	if m.isCachePathActive(path) {
		return nil
	}
	if _, err := os.Stat(path); err == nil {
		actual, sizeErr := actualDiskSize(path)
		if sizeErr == nil {
			// A stale .part preallocated to the full archive size (not sparse)
			// is useless for the hard cap: drop it and recreate it sparse.
			// Do not touch a genuinely partial file: its allocated size is
			// smaller than the logical length.
			if actual >= size && actual > 64<<20 {
				_ = os.Remove(path)
			} else if limit := m.cacheLimitBytes(); limit > 0 && actual > limit {
				_ = os.Remove(path)
			}
		}
	}
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		if info, statErr := os.Stat(final); statErr == nil && info.Size() == size {
			return nil
		}
		err = ensureSparseFile(path, size)
		if err == nil {
			break
		}
		// The torrent client may be promoting .part to the final name at this
		// exact moment. Retry briefly and use the final file if it appeared.
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	if actual, err := actualDiskSize(path); err == nil {
		if limit := m.cacheLimitBytes(); limit > 0 && actual > limit {
			_ = os.Remove(path)
			return fmt.Errorf("%w: %s needs %d bytes, limit %d", ErrCacheLimit, filepath.Base(path), actual, limit)
		}
	}
	return nil
}

// cacheLimitBytes returns the current soft/hard cache cap under the lock.
func (m *Manager) cacheLimitBytes() int64 {
	m.cacheLimitMu.RLock()
	defer m.cacheLimitMu.RUnlock()
	return m.cacheLimit
}

// acquireReader marks a cache file as in use so eviction skips it.
func (m *Manager) acquireReader(path string) {
	m.activeMu.Lock()
	m.activeReaders[path]++
	m.activeMu.Unlock()
}

func (m *Manager) releaseReader(path string) {
	m.activeMu.Lock()
	if n := m.activeReaders[path]; n <= 1 {
		delete(m.activeReaders, path)
	} else {
		m.activeReaders[path] = n - 1
	}
	m.activeMu.Unlock()
	go m.evictCache(0)
}

// isCachePathActive reports whether path, or the .part form of the same cache
// file, has an active reader. acquireReader registers the final path, while an
// incomplete file on disk is called path+".part"; checking only the literal
// path let eviction truncate archives that were being read.
func (m *Manager) isCachePathActive(path string) bool {
	m.activeMu.Lock()
	defer m.activeMu.Unlock()
	if m.activeReaders[path] > 0 {
		return true
	}
	if strings.HasSuffix(path, ".part") {
		return m.activeReaders[strings.TrimSuffix(path, ".part")] > 0
	}
	return m.activeReaders[path+".part"] > 0
}

// CacheSizeOnDisk reports the real allocated size of torrent_cache, which is
// much smaller than the logical archive length for sparse files.
func (m *Manager) CacheSizeOnDisk() int64 {
	var total int64
	filepath.WalkDir(m.cfg.CacheDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		if size, err := actualDiskSize(path); err == nil {
			total += size
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// cacheLogicalSize reports the sum of file lengths in torrent_cache: how much
// torrent data the cache represents. It can be much larger than the space the
// same files occupy on disk because .part files are pre-created sparse.
func (m *Manager) cacheLogicalSize() int64 {
	var total int64
	filepath.WalkDir(m.cfg.CacheDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// ClearCache evicts every inactive torrent cache file. It returns the bytes
// actually freed on disk and the logical amount of torrent data discarded.
// The two differ for sparse .part files: clearing a 2.8 GB placeholder may
// release only the few megabytes that were really allocated.
func (m *Manager) ClearCache() (freed, cleared int64) {
	if m.streamCache != nil {
		m.streamCache.ClearInactive()
	}
	before := m.CacheSizeOnDisk()
	beforeLogical := m.cacheLogicalSize()
	last := before
	for i := 0; i < 5; i++ {
		m.evictCache(-1)
		// Give a just-finished reader a moment to release its handle; the
		// next pass can then truncate the file that was still active.
		time.Sleep(200 * time.Millisecond)
		now := m.CacheSizeOnDisk()
		if now >= last {
			break
		}
		last = now
	}
	after := m.CacheSizeOnDisk()
	afterLogical := m.cacheLogicalSize()
	if after < before {
		freed = before - after
	}
	if afterLogical < beforeLogical {
		cleared = beforeLogical - afterLogical
	}
	return freed, cleared
}

// EvictCache applies the LRU quota immediately. It is safe to call from a
// goroutine after an HTTP response has finished with a cache file.
func (m *Manager) EvictCache() {
	m.evictCache(0)
	if m.streamCache != nil {
		m.streamCache.triggerEvict(false)
	}
}

// cacheEvictionGrace keeps freshly written cache files out of automatic
// eviction, so a piece the torrent client is still writing is never truncated.
const cacheEvictionGrace = 30 * time.Second

// evictCache removes least-recently-used inactive cache files until the real
// allocated size is at or below the target. A negative target evicts all
// inactive files (manual clear).
func (m *Manager) evictCache(target int64) int64 {
	if target == 0 {
		m.cacheLimitMu.RLock()
		target = m.cacheLimit
		m.cacheLimitMu.RUnlock()
	}
	tracked := m.cachePathMap()

	type entry struct {
		path string
		ref  cacheRef
		info os.FileInfo
	}
	var entries []entry
	filepath.WalkDir(m.cfg.CacheDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		ref, ok := tracked[path]
		info, statErr := d.Info()
		if statErr != nil {
			return nil
		}
		if !ok {
			// Manual clear also has to release cache files the manager does
			// not know about (e.g. leftovers from an old index). Keep the
			// torrent client's piece database intact.
			if target < 0 && !strings.EqualFold(filepath.Base(path), ".torrent.bolt.db") {
				entries = append(entries, entry{path: path, info: info})
			}
			return nil
		}
		entries = append(entries, entry{path: path, ref: ref, info: info})
		return nil
	})
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].info.ModTime().Before(entries[j].info.ModTime())
	})

	var current int64
	for _, e := range entries {
		if size, err := actualDiskSize(e.path); err == nil {
			current += size
		} else {
			current += e.info.Size()
		}
	}
	if target >= 0 && current <= target {
		return 0
	}

	var freed int64
	for _, e := range entries {
		if target >= 0 && current <= target {
			break
		}
		if m.isCachePathActive(e.path) {
			continue
		}
		// Automatic eviction must not truncate a file the torrent client is
		// still writing to: that produces "short write" hashing warnings and
		// corrupts the readahead of a concurrent reader.
		if target >= 0 && time.Since(e.info.ModTime()) < cacheEvictionGrace {
			continue
		}
		var size int64
		if s, err := actualDiskSize(e.path); err == nil {
			size = s
		} else {
			size = e.info.Size()
		}
		// Clear completion first: this also renames a promoted file back to
		// .part. Then truncate both forms instead of deleting them, because on
		// Windows deleting a file still held by the torrent client leaves a
		// delete-pending path that later fails with "Access is denied".
		m.markNotComplete(e.ref)
		truncateCacheFile(e.path)
		current -= size
		freed += size
	}
	if freed > 0 {
		m.pruneEmptyDirs()
		log.Printf("booktorr: cache eviction freed %d bytes", freed)
	}
	return freed
}

// truncateCacheFile clears both on-disk forms of a cache file: the given path
// and its .part counterpart. MarkNotComplete can promote a completed read-only
// file back to .part, so the write attribute is cleared as well.
func truncateCacheFile(path string) {
	other := path + ".part"
	if strings.HasSuffix(path, ".part") {
		other = strings.TrimSuffix(path, ".part")
	}
	for _, candidate := range []string{path, other} {
		_ = os.Chmod(candidate, 0o644)
		_ = os.Truncate(candidate, 0)
	}
}

func (m *Manager) pruneEmptyDirs() {
	var dirs []string
	filepath.WalkDir(m.cfg.CacheDir, func(path string, d os.DirEntry, err error) error {
		if err == nil && d != nil && d.IsDir() && path != m.cfg.CacheDir {
			dirs = append(dirs, path)
		}
		return nil
	})
	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
	for _, dir := range dirs {
		_ = os.Remove(dir)
	}
}

func (m *Manager) get(hash string) (*managed, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mh, ok := m.torrents[hash]
	if !ok || mh == nil || mh.t == nil {
		return nil, fmt.Errorf("%w: %s", ErrTorrentNotFound, hash)
	}
	return mh, nil
}

func (m *Manager) setStatus(mh *managed, status db.TorrentStatus, message string, progress float64) {
	mh.mu.Lock()
	mh.status = status
	mh.indexMessage = message
	if progress >= 0 {
		mh.indexProgress = progress
	}
	mh.mu.Unlock()

	if status != db.StatusIndexing {
		_ = m.db.UpdateTorrentStatus(mh.hash, status, -1)
	}
	m.notify("index", map[string]any{
		"info_hash": mh.hash,
		"status":    status,
		"message":   message,
		"progress":  progress,
	})
	m.notifyTorrents()
}

func (m *Manager) setProgress(mh *managed, message string, progress float64) {
	mh.mu.Lock()
	mh.indexMessage = message
	if progress >= 0 {
		mh.indexProgress = progress
	}
	p := mh.indexProgress
	mh.mu.Unlock()
	m.notify("index", map[string]any{
		"info_hash": mh.hash,
		"status":    db.StatusIndexing,
		"message":   message,
		"progress":  p,
	})
}

// SetPriority updates the preferred-source weight of a torrent.
func (m *Manager) SetPriority(hash string, priority int) error {
	if _, err := m.get(hash); err != nil {
		return err
	}
	if priority < 0 {
		priority = 0
	}
	if priority > 100 {
		priority = 100
	}
	if err := m.db.UpdateTorrentPriority(hash, priority); err != nil {
		return err
	}
	m.notifyTorrents()
	return nil
}

// Info is the API-facing torrent description.
type Info struct {
	ID            int64            `json:"id"`
	InfoHash      string           `json:"info_hash"`
	Name          string           `json:"name"`
	Source        string           `json:"source"`
	Status        db.TorrentStatus `json:"status"`
	BookCount     int              `json:"book_count"`
	Length        int64            `json:"length"`
	Completed     int64            `json:"completed"`
	Progress      float64          `json:"progress"`
	Uploaded      int64            `json:"uploaded"`
	Downloaded    int64            `json:"downloaded"`
	Peers         int              `json:"peers"`
	Seeding       bool             `json:"seeding"`
	Priority      int              `json:"priority"`
	ParentID      int64            `json:"parent_id,omitempty"`
	IndexMessage  string           `json:"index_message"`
	IndexProgress float64          `json:"index_progress"`
	AddedAt       time.Time        `json:"added_at"`
	Children      []Info           `json:"children"`
	BranchBooks   int              `json:"branch_books"`
	BranchSize    int64            `json:"branch_size"`
}

// List returns a snapshot of all root torrents (DB rows merged with live stats).
func (m *Manager) List() []Info {
	rows, err := m.db.ListTorrents()
	if err != nil {
		log.Printf("booktorr: list torrents: %v", err)
		return nil
	}
	out := make([]Info, 0, len(rows))
	for _, row := range rows {
		info := Info{
			ID:        row.ID,
			InfoHash:  row.InfoHash,
			Source:    row.Source,
			Status:    row.Status,
			BookCount: row.BookCount,
			Priority:  row.Priority,
			ParentID:  row.ParentID,
			AddedAt:   row.AddedAt,
			Name:      row.InfoHash,
		}
		children, cerr := m.db.ListTorrentChildren(row.ID)
		if cerr == nil {
			info.Children = make([]Info, 0, len(children))
			for _, c := range children {
				info.Children = append(info.Children, Info{
					ID:        c.ID,
					InfoHash:  c.InfoHash,
					Source:    c.Source,
					Status:    c.Status,
					BookCount: c.BookCount,
					Priority:  c.Priority,
					ParentID:  c.ParentID,
					AddedAt:   c.AddedAt,
					Name:      c.InfoHash,
				})
				info.BranchBooks += c.BookCount
			}
		}
		info.BranchBooks += row.BookCount
		m.mu.RLock()
		mh := m.torrents[row.InfoHash]
		childStates := make(map[string]*managed, len(info.Children))
		for _, c := range info.Children {
			if ch := m.torrents[c.InfoHash]; ch != nil {
				childStates[c.InfoHash] = ch
			}
		}
		m.mu.RUnlock()
		for i := range info.Children {
			c := &info.Children[i]
			ch := childStates[c.InfoHash]
			if ch == nil {
				continue
			}
			ch.mu.RLock()
			c.Status = ch.status
			c.IndexMessage = ch.indexMessage
			c.IndexProgress = ch.indexProgress
			if ch.name != "" {
				c.Name = ch.name
			}
			ch.mu.RUnlock()
			t := ch.t
			c.Length = t.Length()
			c.Completed = t.BytesCompleted()
			if c.Length > 0 {
				c.Progress = float64(c.Completed) / float64(c.Length)
			}
			stats := t.Stats()
			c.Uploaded = stats.BytesWrittenData.Int64()
			c.Downloaded = stats.BytesReadUsefulData.Int64()
			c.Peers = len(t.PeerConns())
			c.Seeding = t.Info() != nil && t.Seeding()
			info.BranchSize += c.Length
		}
		if mh != nil {
			mh.mu.RLock()
			info.Status = mh.status
			info.IndexMessage = mh.indexMessage
			info.IndexProgress = mh.indexProgress
			if mh.name != "" {
				info.Name = mh.name
			}
			mh.mu.RUnlock()

			t := mh.t
			info.Length = t.Length()
			info.Completed = t.BytesCompleted()
			if info.Length > 0 {
				info.Progress = float64(info.Completed) / float64(info.Length)
			}
			stats := t.Stats()
			info.Uploaded = stats.BytesWrittenData.Int64()
			info.Downloaded = stats.BytesReadUsefulData.Int64()
			info.Peers = len(t.PeerConns())
			info.Seeding = t.Info() != nil && t.Seeding()
			info.BranchSize += info.Length
		}
		out = append(out, info)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].AddedAt.After(out[j].AddedAt) })
	return out
}

// Get returns one torrent by info hash.
func (m *Manager) Get(hash string) (Info, bool) {
	for _, info := range m.List() {
		if info.InfoHash == hash {
			return info, true
		}
	}
	return Info{}, false
}

// Delete drops a torrent, optionally removing the cached payload and shelf
// files. Books on "My Shelf" can be kept in the catalog when keepShelf is true.
// A root torrent that still has branches refuses to delete: use DeleteRoot so
// each branch is removed through the full path and the database cascade is
// never the only protection. Deleting a torrent whose row is already gone is a
// no-op that still clears runtime objects and stored files, so a replace can
// clean up the old root after ReplaceRootReattach has removed its row.
func (m *Manager) Delete(hash string, keepShelf bool) error {
	// Downloaded books on "My Shelf" are user data. A torrent deletion must
	// never remove them, regardless of the caller's keepShelf argument.
	keepShelf = true
	hash = strings.ToLower(strings.TrimSpace(hash))
	row, err := m.db.GetTorrentByHash(hash)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		row = nil
	}
	if row != nil && row.ParentID == 0 {
		count, err := m.db.CountTorrentChildren(row.ID)
		if err != nil {
			return err
		}
		if count > 0 {
			return fmt.Errorf("torrent: %s has %d branch(es); use the root delete path", hash, count)
		}
	}

	var shelfPaths []string
	if row != nil {
		shelfPaths, err = m.db.DeleteTorrentWithShelf(hash, keepShelf)
		if err != nil {
			return fmt.Errorf("torrent: delete database row: %w", err)
		}
	}

	m.mu.Lock()
	mh := m.torrents[hash]
	delete(m.torrents, hash)
	m.mu.Unlock()

	if mh != nil {
		mh.mu.RLock()
		name := mh.name
		storageDir := mh.storageDir
		mh.mu.RUnlock()
		mh.t.Drop()
		if mh.storage != nil {
			_ = mh.storage.Close()
		}
		if storageDir != "" {
			if isSubDir(m.cfg.CacheDir, storageDir) {
				_ = os.RemoveAll(storageDir)
			}
		} else if name != "" {
			cachePath := filepath.Join(m.cfg.CacheDir, filepath.FromSlash(name))
			if isSubDir(m.cfg.CacheDir, cachePath) && !m.cachePathShared(name) {
				_ = os.RemoveAll(cachePath)
			}
		}
	}

	if row != nil && !strings.HasPrefix(row.Source, "magnet:") {
		path := row.Source
		if !filepath.IsAbs(path) {
			path = filepath.Join(m.cfg.DataDir, path)
		}
		_ = os.Remove(path)
	}
	if row == nil {
		// ReplaceRootReattach has already removed the row, but the manager
		// keeps its own .torrent copy; leaving it would let autoImportTorrents
		// resurrect the deleted root on the next scan.
		_ = os.Remove(filepath.Join(m.cfg.DataDir, "torrents", hash+".torrent"))
	}
	_ = os.Remove(filepath.Join(m.cfg.DataDir, "inpx", hash+".inpx"))
	for _, p := range shelfPaths {
		_ = os.Remove(p)
	}

	m.notifyTorrents()
	m.notify("catalog", map[string]any{"reason": "delete", "info_hash": hash})

	// Catalog cards and dictionary tails are large and not needed for the
	// torrent row to disappear. Clean them in the background so a restart
	// cannot resurrect the deleted torrent while SQLite is busy.
	m.wg.Add(1)
	m.cleanupWG.Add(1)
	go func() {
		defer m.cleanupWG.Done()
		m.cleanupCatalog("delete")
	}()
	return nil
}

// DeleteBranch removes a single child branch fully: its torrent row, book
// sources, orphan books/FTS5, local cache and .torrent file. It does not touch
// the root torrent or other branches.
func (m *Manager) DeleteBranch(hash string, keepShelf bool) error {
	// Shelf downloads survive torrent deletion even if a caller asks to
	// remove them; they are user data, not torrent cache.
	keepShelf = true
	row, err := m.db.GetTorrentByHash(hash)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrTorrentNotFound, hash)
	}
	if row.ParentID == 0 {
		return fmt.Errorf("torrent: %s is not a branch", hash)
	}

	shelfPaths, err := m.db.DeleteTorrentWithShelf(hash, keepShelf)
	if err != nil {
		return fmt.Errorf("torrent: delete branch database row: %w", err)
	}

	m.mu.Lock()
	mh := m.torrents[hash]
	delete(m.torrents, hash)
	m.mu.Unlock()

	if mh != nil {
		mh.mu.RLock()
		name := mh.name
		storageDir := mh.storageDir
		mh.mu.RUnlock()
		mh.t.Drop()
		if mh.storage != nil {
			_ = mh.storage.Close()
		}
		if storageDir != "" {
			if isSubDir(m.cfg.CacheDir, storageDir) {
				_ = os.RemoveAll(storageDir)
			}
		} else if name != "" {
			cachePath := filepath.Join(m.cfg.CacheDir, filepath.FromSlash(name))
			if isSubDir(m.cfg.CacheDir, cachePath) && !m.cachePathShared(name) {
				_ = os.RemoveAll(cachePath)
			}
		}
	}

	if !strings.HasPrefix(row.Source, "magnet:") {
		path := row.Source
		if !filepath.IsAbs(path) {
			path = filepath.Join(m.cfg.DataDir, path)
		}
		_ = os.Remove(path)
	}
	_ = os.Remove(filepath.Join(m.cfg.DataDir, "inpx", hash+".inpx"))
	for _, p := range shelfPaths {
		_ = os.Remove(p)
	}

	m.notifyTorrents()
	m.notify("catalog", map[string]any{"reason": "delete", "info_hash": hash})

	m.wg.Add(1)
	m.cleanupWG.Add(1)
	go func() {
		defer m.cleanupWG.Done()
		m.cleanupCatalog("delete")
	}()
	return nil
}

// DeleteRoot removes a root torrent and all of its branches. Each branch is
// deleted through the full path (book_sources, orphan books/FTS5, cache,
// .torrent) so the deletion does not rely on the parent_id cascade. The
// returned count is the number of deleted child additions.
func (m *Manager) DeleteRoot(hash string, keepShelf bool) (int, error) {
	root, err := m.db.GetTorrentByHash(hash)
	if err != nil {
		return 0, fmt.Errorf("%w: %s", ErrTorrentNotFound, hash)
	}
	if root.ParentID != 0 {
		return 0, fmt.Errorf("torrent: %s is not a root", hash)
	}

	children, err := m.db.ListTorrentChildren(root.ID)
	if err != nil {
		return 0, err
	}

	var deleted int
	for _, child := range children {
		if err := m.DeleteBranch(child.InfoHash, keepShelf); err != nil {
			return deleted, err
		}
		deleted++
	}

	if err := m.Delete(hash, keepShelf); err != nil {
		return deleted, err
	}
	return deleted, nil
}

// cachePathShared reports whether another live torrent still uses the legacy
// per-name cache directory. This prevents deleting a shared payload.
func (m *Manager) cachePathShared(name string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, other := range m.torrents {
		if other == nil {
			continue
		}
		other.mu.RLock()
		otherName := other.name
		otherStorageDir := other.storageDir
		other.mu.RUnlock()
		if otherStorageDir == "" && otherName == name {
			return true
		}
	}
	return false
}

// WaitCleanup waits for background catalog cleanups scheduled by Delete and
// DeleteBranch. The delete handler uses it before VACUUM so orphan rows and
// FTS entries are gone before SQLite compacts the file.
func (m *Manager) WaitCleanup() {
	m.cleanupWG.Wait()
}

func (m *Manager) cleanupCatalog(reason string) {
	defer m.wg.Done()
	m.importMu.Lock()
	err := m.db.CleanupOrphansContext(m.cleanupCtx)
	m.importMu.Unlock()
	if errors.Is(err, context.Canceled) {
		return
	}
	if err != nil {
		log.Printf("booktorr: cleanup orphan catalog (%s): %v", reason, err)
		return
	}
	m.notify("catalog", map[string]any{"reason": reason})
}

func isSubDir(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// CacheSize returns the number of bytes actually completed in torrent pieces.
// It intentionally does not measure sparse files on disk.
func (m *Manager) CacheSize() int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var total int64
	for _, mh := range m.torrents {
		total += mh.t.BytesCompleted()
	}
	return total
}

func (m *Manager) notifyTorrents() {
	if m.broker == nil || !m.broker.HasSubscribers() {
		return
	}
	m.notify("torrents", m.List())
}

func (m *Manager) monitor() {
	defer m.wg.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	// The cache limit is a hard guard, not just a one-shot hint after a read.
	// Re-check periodically so files that were inside the freshness grace
	// window are evicted as soon as they become inactive.
	evictTicker := time.NewTicker(30 * time.Second)
	defer evictTicker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
			m.sampleActivity(time.Now())
			m.notifyTorrents()
		case <-evictTicker.C:
			m.evictCache(0)
		}
	}
}

// sampleActivity records whether torrent traffic or indexing is happening.
// Android uses Active() to acquire wake/wifi locks only during real work.
func (m *Manager) sampleActivity(now time.Time) {
	var total int64
	busy := false
	m.mu.RLock()
	for _, mh := range m.torrents {
		if mh == nil || mh.t == nil {
			continue
		}
		stats := mh.t.Stats()
		total += stats.BytesReadUsefulData.Int64() + stats.BytesWrittenData.Int64()
		mh.mu.RLock()
		status := mh.status
		mh.mu.RUnlock()
		if status == db.StatusGettingInfo || status == db.StatusIndexing {
			busy = true
		}
	}
	m.mu.RUnlock()
	readers := m.hasActiveReaders()

	m.activityMu.Lock()
	if busy || readers || (m.hasActivitySample && total > m.lastActivityBytes) {
		m.lastActivity = now
	}
	m.lastActivityBytes = total
	m.hasActivitySample = true
	m.activityMu.Unlock()
}

func (m *Manager) hasActiveReaders() bool {
	m.activeMu.Lock()
	defer m.activeMu.Unlock()
	for _, count := range m.activeReaders {
		if count > 0 {
			return true
		}
	}
	return false
}

// Active reports whether the manager is currently transferring, indexing or
// streaming data. Idle periods return false so the Android service can release
// its wake locks.
func (m *Manager) Active() bool {
	now := time.Now()
	m.activityMu.Lock()
	active := !m.lastActivity.IsZero() && now.Sub(m.lastActivity) < 3*time.Second
	m.activityMu.Unlock()
	if active {
		return true
	}
	return m.hasActiveReaders()
}

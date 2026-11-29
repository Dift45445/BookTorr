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
	"strings"
	"sync"
	"time"

	at "github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"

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

// BookExtensions lists extensions indexed in "direct files" mode.
var BookExtensions = map[string]bool{
	"fb2": true, "epub": true, "pdf": true, "djvu": true, "mobi": true,
	"txt": true, "rtf": true,
	"mp3": true, "m4b": true, "m4a": true, "ogg": true, "opus": true, "flac": true,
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
}

// Manager owns the torrent client and the indexing pipeline.
type Manager struct {
	db        *db.DB
	client    *at.Client
	storage   storage.ClientImplCloser
	cfg       Config
	broker    *events.Broker
	torrents  map[string]*managed
	replacing map[string]bool
	mu        sync.RWMutex
	// importMu serializes INPX parsing and catalog writes. SQLite has a
	// single writer; allowing two torrents to index at once causes
	// SQLITE_BUSY and interleaved progress updates.
	importMu      sync.Mutex
	cleanupCtx    context.Context
	cleanupCancel context.CancelFunc
	stop          chan struct{}
	wg            sync.WaitGroup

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
	if clientCfg.DefaultStorage == nil {
		clientCfg.DefaultStorage = storage.NewFile(cfg.CacheDir)
	}

	client, err := at.NewClient(clientCfg)
	if err != nil {
		return nil, fmt.Errorf("torrent: new client: %w", err)
	}

	cleanupCtx, cleanupCancel := context.WithCancel(context.Background())
	m := &Manager{
		db:            database,
		client:        client,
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
	go m.cleanupCatalog("startup")
	return m, nil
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
	return storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir: dir,
		TorrentDirMaker: func(baseDir string, _ *metainfo.Info, _ metainfo.Hash) string {
			return baseDir
		},
		PieceCompletion: storage.NewMapPieceCompletion(),
	}), nil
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
	if storageDir != "" && !isNew {
		cleanup()
		return "", fmt.Errorf("%w: %s", ErrTorrentExists, hash)
	}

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

	if _, err := m.db.InsertTorrent(hash, uri); err != nil {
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
	return m.addTorrentBytes(data, "")
}

func (m *Manager) addTorrentBytes(data []byte, storageDir string) (string, error) {
	mi, err := metainfo.Load(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("torrent: load metainfo: %w", err)
	}
	hash := mi.HashInfoBytes().HexString()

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
	if storageDir != "" && !isNew {
		cleanup()
		return "", fmt.Errorf("%w: %s", ErrTorrentExists, hash)
	}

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

	if _, err := m.db.InsertTorrent(hash, savedRel); err != nil {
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
		hash, err = m.addTorrentBytes(torrentData, storageDir)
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
				"error": "новый торрент проиндексирован, но старый не удалён: " + err.Error(),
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
			title, author, preferredExt := parseBookPath(preferred.DisplayPath(), root)
			if title == "" {
				title, author = parseAudioGroup(dir, root, audios)
				preferredExt = "audio"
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
			dedup := db.DedupHash(title, author, "", 0, "", preferredExt)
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
			dedup := db.DedupHash(title, author, "", 0, "", "audio")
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
		title = "Аудиокнига"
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
	priority := map[string]int{"fb2": 0, "epub": 1, "pdf": 2, "djvu": 3, "mobi": 4, "txt": 5}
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
	if !BookExtensions[ext] {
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
	if err := m.prepareSparsePart(mh, f); err != nil {
		return nil, err
	}
	key := m.localPathFor(mh, f)
	m.acquireReader(key)
	reader, err := NewTorrentFileReaderAt(ctx, f, nil, m.cfg.FailoverTimeout)
	if err != nil {
		m.releaseReader(key)
		return nil, err
	}
	readahead := audioReadahead
	if f.Length() < audioWholeLimit {
		readahead = f.Length()
	}
	reader.SetReadahead(readahead)
	stream := NewAudioStream(reader, prefetch)
	stream.onClose = func() { m.releaseReader(key) }
	return stream, nil
}

// PrefetchAudioTrack warms the first n bytes of the next chapter.
func (m *Manager) PrefetchAudioTrack(ctx context.Context, hash, filePath string, n int64) {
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

// downloadFileStall waits for a file but abandons a source that makes no
// progress for FailoverTimeout.
func (m *Manager) downloadFileStall(ctx context.Context, mh *managed, f *at.File, progress ProgressFunc) error {
	if fileComplete(f) {
		if progress != nil {
			progress(f.Length(), f.Length())
		}
		return nil
	}
	if err := m.prepareSparsePart(mh, f); err != nil {
		return err
	}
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
	if fileComplete(f) {
		if progress != nil {
			progress(f.Length(), f.Length())
		}
		return nil
	}

	if err := m.prepareSparsePart(mh, f); err != nil {
		return err
	}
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
	path := m.localPathFor(mh, f) + ".part"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return ensureSparseFile(path, f.Length())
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

// ClearCache evicts every inactive torrent cache file and reports how many
// bytes were freed.
func (m *Manager) ClearCache() int64 {
	return m.evictCache(-1)
}

// EvictCache applies the LRU quota immediately. It is safe to call from a
// goroutine after an HTTP response has finished with a cache file.
func (m *Manager) EvictCache() {
	m.evictCache(0)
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
		if !ok {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil {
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
		// MarkNotComplete promotes a completed read-only file back to .part.
		// Clear the attribute before the next download opens it for writing.
		_ = os.Chmod(e.path, 0o644)
		_ = os.Chmod(e.path+".part", 0o644)
		_ = os.Truncate(e.path, 0)
		_ = os.Truncate(e.path+".part", 0)
		current -= size
		freed += size
	}
	if freed > 0 {
		m.pruneEmptyDirs()
		log.Printf("booktorr: cache eviction freed %d bytes", freed)
	}
	return freed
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
	IndexMessage  string           `json:"index_message"`
	IndexProgress float64          `json:"index_progress"`
	AddedAt       time.Time        `json:"added_at"`
}

// List returns a snapshot of all torrents (DB rows merged with live stats).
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
			AddedAt:   row.AddedAt,
			Name:      row.InfoHash,
		}
		m.mu.RLock()
		mh := m.torrents[row.InfoHash]
		m.mu.RUnlock()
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
func (m *Manager) Delete(hash string, keepShelf bool) error {
	row, err := m.db.GetTorrentByHash(hash)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrTorrentNotFound, hash)
	}

	shelfPaths, err := m.db.DeleteTorrentWithShelf(hash, keepShelf)
	if err != nil {
		return fmt.Errorf("torrent: delete database row: %w", err)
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

	// Catalog cards and dictionary tails are large and not needed for the
	// torrent row to disappear. Clean them in the background so a restart
	// cannot resurrect the deleted torrent while SQLite is busy.
	m.wg.Add(1)
	go m.cleanupCatalog("delete")
	return nil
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
	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
			m.notifyTorrents()
		}
	}
}

// Package update implements the BookTorr self-update contract.
//
// The canonical manifest is a latest.json asset on a GitHub release. A release
// manifest is deliberately small and contains only version metadata, release
// notes and per-platform assets with SHA-256 checksums.
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultManifestURL is the stable GitHub Releases manifest. It can be
	// overridden with -update-url or BOOKTORR_UPDATE_URL for a mirror or a
	// local test manifest.
	DefaultManifestURL = "https://github.com/Dift45445/BookTorr/releases/latest/download/latest.json"
	maxManifestSize    = 2 << 20
	maxDownloadSize    = 512 << 20
)

// Asset describes one downloadable platform artifact.
type Asset struct {
	URL         string `json:"url"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	VersionCode int    `json:"version_code,omitempty"`
}

// Manifest is the latest.json schema.
type Manifest struct {
	Version     string           `json:"version"`
	VersionCode int              `json:"version_code,omitempty"`
	Channel     string           `json:"channel"`
	ReleasedAt  string           `json:"released_at"`
	MinVersion  string           `json:"min_version,omitempty"`
	Notes       string           `json:"notes"`
	Assets      map[string]Asset `json:"assets"`
}

// CheckStatus is the result shown in Settings.
type CheckStatus struct {
	CurrentVersion string `json:"current_version"`
	CurrentChannel string `json:"current_channel"`
	LatestVersion  string `json:"latest_version,omitempty"`
	LatestChannel  string `json:"latest_channel,omitempty"`
	ReleasedAt     string `json:"released_at,omitempty"`
	Notes          string `json:"notes,omitempty"`
	Platform       string `json:"platform"`
	Available      bool   `json:"available"`
	Mandatory      bool   `json:"mandatory,omitempty"`
	Asset          *Asset `json:"asset,omitempty"`
	CheckedAt      string `json:"checked_at,omitempty"`
	Error          string `json:"error,omitempty"`
}

// DownloadStatus tracks the asynchronous download.
type DownloadStatus struct {
	Status    string `json:"status"` // idle | downloading | ready | error
	Version   string `json:"version,omitempty"`
	Done      int64  `json:"done_bytes,omitempty"`
	Total     int64  `json:"total_bytes,omitempty"`
	Path      string `json:"path,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
	Error     string `json:"error,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// Config configures the updater.
type Config struct {
	ManifestURL    string
	DataDir        string
	CurrentVersion string
	CurrentChannel string
	Platform       string
	HTTPClient     *http.Client
}

// Manager owns update checks and the downloaded artifact.
type Manager struct {
	cfg            Config
	client         *http.Client
	downloadClient *http.Client

	mu       sync.Mutex
	last     CheckStatus
	manifest Manifest
	download DownloadStatus
}

// New creates an updater.
func New(cfg Config) *Manager {
	if strings.TrimSpace(cfg.ManifestURL) == "" {
		cfg.ManifestURL = DefaultManifestURL
	}
	if strings.TrimSpace(cfg.CurrentVersion) == "" {
		cfg.CurrentVersion = "dev"
	}
	if strings.TrimSpace(cfg.Platform) == "" {
		cfg.Platform = runtime.GOOS + "-" + runtime.GOARCH
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 25 * time.Second}
	}
	downloadClient := &http.Client{Timeout: 30 * time.Minute}
	if cfg.HTTPClient != nil {
		downloadClient = cfg.HTTPClient
	}
	return &Manager{
		cfg:            cfg,
		client:         client,
		downloadClient: downloadClient,
		download: DownloadStatus{
			Status: "idle",
		},
	}
}

// Config returns a copy of the manager configuration.
func (m *Manager) Config() Config { return m.cfg }

// Check fetches latest.json and compares it with the running version.
func (m *Manager) Check(ctx context.Context) CheckStatus {
	status := CheckStatus{
		CurrentVersion: m.cfg.CurrentVersion,
		CurrentChannel: m.cfg.CurrentChannel,
		Platform:       m.cfg.Platform,
		CheckedAt:      time.Now().UTC().Format(time.RFC3339),
	}
	manifest, err := m.fetchManifest(ctx)
	if err != nil {
		status.Error = err.Error()
		m.mu.Lock()
		m.last = status
		m.mu.Unlock()
		return status
	}
	status.LatestVersion = manifest.Version
	status.LatestChannel = manifest.Channel
	status.ReleasedAt = manifest.ReleasedAt
	status.Notes = manifest.Notes
	status.Mandatory = manifest.MinVersion != "" && compareVersions(m.cfg.CurrentVersion, manifest.MinVersion) < 0
	asset, ok := manifest.Assets[m.cfg.Platform]
	if !ok {
		status.Error = "в манифесте нет сборки для платформы " + m.cfg.Platform
		m.mu.Lock()
		m.last = status
		m.mu.Unlock()
		return status
	}
	if !validSHA256(asset.SHA256) {
		status.Error = "в манифесте некорректный SHA-256 для " + m.cfg.Platform
		m.mu.Lock()
		m.last = status
		m.mu.Unlock()
		return status
	}
	asset.URL = resolveURL(m.cfg.ManifestURL, asset.URL)
	status.Asset = &asset
	status.Available = compareVersions(manifest.Version, m.cfg.CurrentVersion) > 0
	m.mu.Lock()
	m.last = status
	m.manifest = manifest
	m.mu.Unlock()
	return status
}

func (m *Manager) fetchManifest(ctx context.Context) (Manifest, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.cfg.ManifestURL, nil)
	if err != nil {
		return Manifest{}, err
	}
	req.Header.Set("User-Agent", "BookTorr/"+m.cfg.CurrentVersion)
	req.Header.Set("Accept", "application/json")
	resp, err := m.client.Do(req)
	if err != nil {
		return Manifest{}, fmt.Errorf("проверка обновлений: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return Manifest{}, errors.New("манифест обновлений не найден: релиз ещё не опубликован")
	}
	if resp.StatusCode != http.StatusOK {
		return Manifest{}, fmt.Errorf("проверка обновлений: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestSize+1))
	if err != nil {
		return Manifest{}, err
	}
	if len(data) > maxManifestSize {
		return Manifest{}, errors.New("манифест обновления слишком большой")
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("разбор манифеста: %w", err)
	}
	if strings.TrimSpace(manifest.Version) == "" {
		return Manifest{}, errors.New("в манифесте нет версии")
	}
	if manifest.Assets == nil {
		return Manifest{}, errors.New("в манифесте нет списка файлов")
	}
	return manifest, nil
}

// LastStatus returns the last check result.
func (m *Manager) LastStatus() CheckStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.last
}

// DownloadStatus returns the current download state.
func (m *Manager) DownloadStatus() DownloadStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.download
}

// StartDownload begins downloading the asset from the last successful check.
// The download continues after the HTTP request returns.
func (m *Manager) StartDownload() (DownloadStatus, error) {
	m.mu.Lock()
	last := m.last
	current := m.download
	if current.Status == "downloading" || current.Status == "ready" {
		m.mu.Unlock()
		return current, nil
	}
	if !last.Available || last.Asset == nil {
		m.mu.Unlock()
		return current, errors.New("обновление не найдено: сначала проверьте обновления")
	}
	asset := *last.Asset
	version := last.LatestVersion
	status := DownloadStatus{
		Status:    "downloading",
		Version:   version,
		Total:     asset.Size,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	m.download = status
	m.mu.Unlock()

	go m.downloadAsset(context.Background(), version, asset)
	return status, nil
}

func (m *Manager) downloadAsset(ctx context.Context, version string, asset Asset) {
	path, size, hash, err := m.fetchAsset(ctx, version, asset)
	if err != nil {
		m.mu.Lock()
		m.download.Status = "error"
		m.download.Error = err.Error()
		m.download.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		m.mu.Unlock()
		return
	}
	m.mu.Lock()
	m.download.Status = "ready"
	m.download.Version = version
	m.download.Path = path
	m.download.SHA256 = hash
	m.download.Done = size
	m.download.Total = size
	m.download.Error = ""
	m.download.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.mu.Unlock()
}

func (m *Manager) fetchAsset(ctx context.Context, version string, asset Asset) (string, int64, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.URL, nil)
	if err != nil {
		return "", 0, "", err
	}
	req.Header.Set("User-Agent", "BookTorr/"+m.cfg.CurrentVersion)
	resp, err := m.downloadClient.Do(req)
	if err != nil {
		return "", 0, "", fmt.Errorf("скачивание обновления: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, "", fmt.Errorf("скачивание обновления: HTTP %d", resp.StatusCode)
	}
	if asset.Size > maxDownloadSize {
		return "", 0, "", errors.New("файл обновления слишком большой")
	}
	dir := filepath.Join(m.cfg.DataDir, "updates", safeSegment(version))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, "", err
	}
	name := assetName(version, m.cfg.Platform, asset.URL)
	finalPath := filepath.Join(dir, name)
	tmpPath := finalPath + ".part"
	out, err := os.Create(tmpPath)
	if err != nil {
		return "", 0, "", err
	}
	hasher := sha256.New()
	var written int64
	buf := make([]byte, 256<<10)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxDownloadSize {
				out.Close()
				os.Remove(tmpPath)
				return "", 0, "", errors.New("файл обновления слишком большой")
			}
			if _, err := out.Write(buf[:n]); err != nil {
				out.Close()
				os.Remove(tmpPath)
				return "", 0, "", err
			}
			if _, err := hasher.Write(buf[:n]); err != nil {
				out.Close()
				os.Remove(tmpPath)
				return "", 0, "", err
			}
			m.setDownloadProgress(written)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			out.Close()
			os.Remove(tmpPath)
			return "", 0, "", readErr
		}
	}
	if err := out.Close(); err != nil {
		os.Remove(tmpPath)
		return "", 0, "", err
	}
	sum := strings.ToLower(hex.EncodeToString(hasher.Sum(nil)))
	if !strings.EqualFold(sum, asset.SHA256) {
		os.Remove(tmpPath)
		return "", 0, "", fmt.Errorf("SHA-256 не совпал: получен %s", sum)
	}
	if asset.Size > 0 && written != asset.Size {
		os.Remove(tmpPath)
		return "", 0, "", fmt.Errorf("размер не совпал: получен %d, ожидался %d", written, asset.Size)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		os.Remove(tmpPath)
		return "", 0, "", err
	}
	_ = os.Chmod(finalPath, 0o755)
	return finalPath, written, sum, nil
}

func (m *Manager) setDownloadProgress(done int64) {
	m.mu.Lock()
	m.download.Done = done
	m.download.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.mu.Unlock()
}

// ApplyNow installs the downloaded artifact. It is called from a goroutine
// after the HTTP response has been sent. The platform-specific implementation
// is in apply_*.go.
func (m *Manager) ApplyNow() error {
	m.mu.Lock()
	status := m.download
	m.mu.Unlock()
	if status.Status != "ready" || status.Path == "" {
		return errors.New("обновление ещё не скачано")
	}
	return applyDownloaded(status.Path)
}

// ResetDownload clears a failed/ready state after an update was installed or
// the user wants to retry.
func (m *Manager) ResetDownload() {
	m.mu.Lock()
	m.download = DownloadStatus{Status: "idle"}
	m.mu.Unlock()
}

func assetName(version, platform, rawURL string) string {
	ext := strings.ToLower(filepath.Ext(rawURL))
	switch platform {
	case "windows-amd64", "windows-arm64":
		if ext != ".exe" {
			ext = ".exe"
		}
	case "android-arm64":
		if ext != ".apk" {
			ext = ".apk"
		}
	default:
		ext = ""
	}
	return "booktorr-" + safeSegment(version) + "-" + safeSegment(platform) + ext
}

func safeSegment(v string) string {
	v = strings.TrimSpace(v)
	var b strings.Builder
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" {
		return "update"
	}
	return out
}

func resolveURL(base, ref string) string {
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err == nil && u.IsAbs() {
		return ref
	}
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	u, err = url.Parse(ref)
	if err != nil {
		return ref
	}
	return b.ResolveReference(u).String()
}

func validSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// compareVersions compares dotted numeric versions. Pre-release suffixes are
// compared lexically after the numeric part; this is enough for BookTorr
// stable and pre-release channels.
func compareVersions(a, b string) int {
	pa := versionParts(a)
	pb := versionParts(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y string
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x == y {
			continue
		}
		if x == "" {
			return -1
		}
		if y == "" {
			return 1
		}
		if isNumeric(x) && isNumeric(y) {
			xv, _ := strconvAtoi(x)
			yv, _ := strconvAtoi(y)
			if xv < yv {
				return -1
			}
			if xv > yv {
				return 1
			}
			continue
		}
		if x < y {
			return -1
		}
		return 1
	}
	return 0
}

func versionParts(v string) []string {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexByte(v, '-'); i >= 0 {
		v = v[:i]
	}
	return strings.Split(v, ".")
}

func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func strconvAtoi(s string) (int, error) {
	n := 0
	for _, r := range s {
		n = n*10 + int(r-'0')
	}
	return n, nil
}

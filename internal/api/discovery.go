package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"os"
	"strings"
	"time"

	"booktorr/internal/discovery"
)

const (
	// settingHostMode controls whether this BookTorr accepts requests from
	// other devices on the LAN and answers discovery probes. It is off by
	// default; loopback access for the local Web UI is always allowed.
	settingHostMode   = "host_mode"
	settingInstanceID = "instance_id"
)

// HostModeEnabled reports the persisted LAN host mode setting. Fresh installs
// start as LAN hosts so devices can discover each other out of the box; the
// setting is turned off explicitly (for example automatically when this device
// connects to another BookTorr host as a client).
func (s *Server) HostModeEnabled() bool {
	if s == nil || s.DB == nil {
		return false
	}
	raw, err := s.DB.GetSetting(settingHostMode)
	if err != nil || strings.TrimSpace(raw) == "" {
		return true
	}
	return truthy(raw)
}

// AuthRequired reports whether LAN clients must supply Basic Auth credentials.
func (s *Server) AuthRequired() bool {
	return s.authConfig().Enabled
}

// HostName returns the machine name shown in LAN discovery results.
func (s *Server) HostName() string {
	// On Android os.Hostname() is usually "localhost"; the native service
	// passes the human-readable device model in this environment variable.
	if name := strings.TrimSpace(os.Getenv("BOOKTORR_DEVICE_NAME")); name != "" {
		return name
	}
	name, err := os.Hostname()
	name = strings.TrimSpace(name)
	if err != nil || name == "" {
		return "BookTorr"
	}
	return name
}

// InstanceID returns a stable random identifier for this BookTorr data
// directory, used by clients to recognize the currently connected server.
func (s *Server) InstanceID() string {
	if s == nil || s.DB == nil {
		return ""
	}
	if raw, err := s.DB.GetSetting(settingInstanceID); err == nil {
		if id := strings.TrimSpace(raw); id != "" {
			return id
		}
	}
	s.instanceMu.Lock()
	defer s.instanceMu.Unlock()
	if raw, err := s.DB.GetSetting(settingInstanceID); err == nil {
		if id := strings.TrimSpace(raw); id != "" {
			return id
		}
	}
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	id := hex.EncodeToString(buf)
	if err := s.DB.SetSetting(settingInstanceID, id); err != nil {
		return ""
	}
	return id
}

// lanAccessMiddleware rejects requests from other devices unless LAN host
// mode is enabled. Loopback requests (the local Web UI, Android service) are
// always allowed.
func (s *Server) lanAccessMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocalRequest(r) && !s.HostModeEnabled() {
			writeError(w, http.StatusForbidden, "BookTorr LAN host mode is disabled on this device")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleDiscoveryScan(w http.ResponseWriter, r *http.Request) {
	timeout := 1800 * time.Millisecond
	if s.DiscoveryScanTimeout > 0 {
		timeout = s.DiscoveryScanTimeout
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout+500*time.Millisecond)
	defer cancel()
	servers, err := discovery.Scan(ctx, discovery.ScanOptions{Timeout: timeout})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "LAN scan failed: "+err.Error())
		return
	}
	if servers == nil {
		servers = []discovery.Server{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"servers": servers})
}

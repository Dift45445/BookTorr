package api

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const clientHeartbeatTTL = 30 * time.Second

type clientEntry struct {
	lastSeen  time.Time
	addr      string
	userAgent string
}

// clientRegistry tracks Web UI clients that regularly heartbeat the server.
// It is intentionally in-memory: connected clients are a live indicator, and
// clients re-register within a few seconds after a server restart.
type clientRegistry struct {
	mu   sync.Mutex
	seen map[string]clientEntry
	ttl  time.Duration
	now  func() time.Time
}

func newClientRegistry() *clientRegistry {
	return &clientRegistry{
		seen: make(map[string]clientEntry),
		ttl:  clientHeartbeatTTL,
		now:  time.Now,
	}
}

func (c *clientRegistry) pruneLocked(now time.Time) {
	for id, entry := range c.seen {
		if now.Sub(entry.lastSeen) > c.ttl {
			delete(c.seen, id)
		}
	}
}

func (c *clientRegistry) touch(id, addr, userAgent string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.pruneLocked(now)
	id = strings.TrimSpace(id)
	if len(id) > 128 {
		id = id[:128]
	}
	if id == "" {
		id = addr + "|" + userAgent
	}
	c.seen[id] = clientEntry{lastSeen: now, addr: addr, userAgent: userAgent}
	return len(c.seen)
}

func (c *clientRegistry) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked(c.now())
	return len(c.seen)
}

// ConnectedClients returns the number of remote Web UI clients that have sent
// a heartbeat within the last 30 seconds. The server's own loopback UI is not
// counted.
func (s *Server) ConnectedClients() int {
	if s == nil || s.clients == nil {
		return 0
	}
	return s.clients.count()
}

type clientHeartbeatRequest struct {
	ID string `json:"id"`
}

func (s *Server) handleClientHeartbeat(w http.ResponseWriter, r *http.Request) {
	var req clientHeartbeatRequest
	if r.Body != nil {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		if err := decoder.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid heartbeat JSON")
			return
		}
	}
	count := 0
	if s.clients != nil {
		if isLocalRequest(r) {
			// The host's own Web UI is not a connected user.
			count = s.clients.count()
		} else {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				host = r.RemoteAddr
			}
			count = s.clients.touch(req.ID, host, r.UserAgent())
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "connected_clients": count})
}

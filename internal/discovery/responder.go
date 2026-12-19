package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"time"
)

// InfoFunc returns the current server info. It returns ok=false when LAN host
// mode is disabled (for example after the setting was switched off) so the
// responder stays silent without requiring a restart.
type InfoFunc func() (Info, bool)

// Responder answers discovery probes on the local network.
type Responder struct {
	udpPort int
	info    InfoFunc

	mu     sync.Mutex
	conn   *net.UDPConn
	closed bool
	last   map[string]time.Time
}

// NewResponder creates a responder that will listen on udpPort. Pass 0 to let
// the OS pick a free port (used by tests); LocalPort reports the actual port.
func NewResponder(udpPort int, info InfoFunc) *Responder {
	return &Responder{
		udpPort: udpPort,
		info:    info,
		last:    make(map[string]time.Time),
	}
}

// Start binds the UDP socket and begins answering probes until ctx is done or
// Close is called.
func (r *Responder) Start(ctx context.Context) error {
	port := r.udpPort
	if port < 0 {
		port = DefaultPort
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: port})
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.conn = conn
	r.closed = false
	r.mu.Unlock()
	context.AfterFunc(ctx, func() { _ = r.Close() })
	go r.loop(conn)
	return nil
}

// LocalPort returns the bound UDP port, or 0 before Start.
func (r *Responder) LocalPort() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conn == nil {
		return 0
	}
	if addr, ok := r.conn.LocalAddr().(*net.UDPAddr); ok {
		return addr.Port
	}
	return 0
}

// Close stops the responder.
func (r *Responder) Close() error {
	r.mu.Lock()
	if r.closed || r.conn == nil {
		r.closed = true
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	conn := r.conn
	r.conn = nil
	r.mu.Unlock()
	return conn.Close()
}

func (r *Responder) loop(conn *net.UDPConn) {
	buf := make([]byte, maxPacketSize)
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			var opErr *net.OpError
			if errors.As(err, &opErr) && errors.Is(opErr.Err, net.ErrClosed) {
				return
			}
			continue
		}
		if addr == nil || n <= 0 || n >= maxPacketSize {
			continue
		}
		packet := append([]byte(nil), buf[:n]...)
		r.handle(conn, packet, addr)
	}
}

func (r *Responder) handle(conn *net.UDPConn, data []byte, addr *net.UDPAddr) {
	if r.info == nil {
		return
	}
	var probe probePacket
	if err := json.Unmarshal(data, &probe); err != nil {
		return
	}
	if probe.App != App || probe.Protocol != Protocol || probe.Type != TypeProbe {
		return
	}
	if strings.TrimSpace(probe.Nonce) == "" || len(probe.Nonce) > 128 {
		return
	}
	info, ok := r.info()
	if !ok {
		return
	}
	if info.Port < 1 || info.Port > 65535 {
		return
	}
	// Limit replies per source IP so a flood cannot amplify traffic.
	ipKey := addr.IP.String()
	now := time.Now()
	r.mu.Lock()
	if last, exists := r.last[ipKey]; exists && now.Sub(last) < 80*time.Millisecond {
		r.mu.Unlock()
		return
	}
	r.last[ipKey] = now
	if len(r.last) > 256 {
		for ip, seenAt := range r.last {
			if now.Sub(seenAt) > time.Minute {
				delete(r.last, ip)
			}
		}
	}
	r.mu.Unlock()

	reply := serverPacket{
		App:          App,
		Protocol:     Protocol,
		Type:         TypeServer,
		Nonce:        probe.Nonce,
		ID:           strings.TrimSpace(info.ID),
		Name:         strings.TrimSpace(info.Name),
		Port:         info.Port,
		AuthRequired: info.AuthRequired,
		Version:      strings.TrimSpace(info.Version),
		Platform:     strings.ToLower(strings.TrimSpace(info.Platform)),
	}
	if reply.Name == "" {
		reply.Name = "BookTorr"
	}
	if len(reply.Name) > 80 {
		reply.Name = reply.Name[:80]
	}
	payload, err := json.Marshal(reply)
	if err != nil {
		return
	}
	_, _ = conn.WriteToUDP(payload, addr)
}

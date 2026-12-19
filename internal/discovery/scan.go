package discovery

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ScanOptions configures a LAN scan.
type ScanOptions struct {
	// UDPPort is the discovery port (DefaultPort when zero).
	UDPPort int
	// Timeout is how long to wait for replies (1.8s when zero).
	Timeout time.Duration
	// Targets optionally overrides broadcast targets with explicit "ip:port"
	// or bare IP addresses. Intended for tests and diagnostics.
	Targets []string
}

// Scan sends discovery probes to the local network and returns BookTorr
// servers that answered within the timeout.
func Scan(ctx context.Context, opts ScanOptions) ([]Server, error) {
	port := opts.UDPPort
	if port <= 0 {
		port = DefaultPort
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 1800 * time.Millisecond
	}
	targets := resolveTargets(opts.Targets, port)
	if len(targets) == 0 {
		return []Server{}, nil
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stopCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopCancel()

	nonce, err := randomNonce()
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(probePacket{
		App:      App,
		Protocol: Protocol,
		Type:     TypeProbe,
		Nonce:    nonce,
	})
	if err != nil {
		return nil, err
	}

	deadline := time.Now().Add(timeout)
	nextSend := time.Now()
	const sendInterval = 350 * time.Millisecond
	buf := make([]byte, maxPacketSize)
	found := make(map[string]Server)

	for {
		if ctx.Err() != nil {
			break
		}
		now := time.Now()
		if !now.Before(deadline) {
			break
		}
		if !now.Before(nextSend) {
			for _, target := range targets {
				_, _ = conn.WriteToUDP(payload, target)
			}
			nextSend = now.Add(sendInterval)
		}
		readUntil := nextSend
		if readUntil.After(deadline) {
			readUntil = deadline
		}
		if wait := time.Until(readUntil); wait > 0 {
			_ = conn.SetReadDeadline(readUntil)
		} else {
			continue
		}
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			if errors.Is(err, net.ErrClosed) {
				break
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				continue
			}
			continue
		}
		if addr == nil || n <= 0 || n >= maxPacketSize {
			continue
		}
		server, ok := parseServerReply(buf[:n], nonce, addr.IP)
		if !ok {
			continue
		}
		if _, exists := found[server.URL]; !exists {
			found[server.URL] = server
		}
	}

	out := make([]Server, 0, len(found))
	for _, server := range found {
		out = append(out, server)
	}
	sort.Slice(out, func(i, j int) bool {
		ni := strings.ToLower(out[i].Name)
		nj := strings.ToLower(out[j].Name)
		if ni != nj {
			return ni < nj
		}
		return out[i].URL < out[j].URL
	})
	return out, nil
}

func parseServerReply(data []byte, nonce string, sourceIP net.IP) (Server, bool) {
	var reply serverPacket
	if err := json.Unmarshal(data, &reply); err != nil {
		return Server{}, false
	}
	if reply.App != App || reply.Protocol != Protocol || reply.Type != TypeServer {
		return Server{}, false
	}
	if reply.Nonce == "" || reply.Nonce != nonce {
		return Server{}, false
	}
	if reply.Port < 1 || reply.Port > 65535 {
		return Server{}, false
	}
	ip4 := sourceIP.To4()
	if ip4 == nil || ip4.IsUnspecified() || ip4.IsMulticast() {
		return Server{}, false
	}
	name := strings.TrimSpace(reply.Name)
	if name == "" {
		name = "BookTorr"
	}
	host := ip4.String()
	return Server{
		ID:           strings.TrimSpace(reply.ID),
		Name:         name,
		Host:         host,
		Port:         reply.Port,
		URL:          "http://" + net.JoinHostPort(host, strconv.Itoa(reply.Port)),
		AuthRequired: reply.AuthRequired,
		Version:      strings.TrimSpace(reply.Version),
		Platform:     strings.ToLower(strings.TrimSpace(reply.Platform)),
	}, true
}

func resolveTargets(raw []string, port int) []*net.UDPAddr {
	if len(raw) > 0 {
		seen := make(map[string]bool)
		out := make([]*net.UDPAddr, 0, len(raw))
		for _, item := range raw {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			addr, err := resolveTarget(item, port)
			if err != nil || addr == nil {
				continue
			}
			key := addr.String()
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, addr)
		}
		return out
	}
	return broadcastTargets(port)
}

func resolveTarget(raw string, defaultPort int) (*net.UDPAddr, error) {
	if host, portText, err := net.SplitHostPort(raw); err == nil {
		port, convErr := strconv.Atoi(portText)
		if convErr != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("invalid port in %q", raw)
		}
		ip := net.ParseIP(strings.Trim(strings.TrimSpace(host), "[]"))
		if ip == nil || ip.To4() == nil {
			return nil, fmt.Errorf("invalid IPv4 address %q", raw)
		}
		return &net.UDPAddr{IP: ip.To4(), Port: port}, nil
	}
	ip := net.ParseIP(strings.Trim(strings.TrimSpace(raw), "[]"))
	if ip == nil || ip.To4() == nil {
		return nil, fmt.Errorf("invalid IPv4 address %q", raw)
	}
	return &net.UDPAddr{IP: ip.To4(), Port: defaultPort}, nil
}

// broadcastTargets returns 255.255.255.255 plus the directed broadcast address
// of every active IPv4 interface.
func broadcastTargets(port int) []*net.UDPAddr {
	seen := make(map[string]bool)
	out := make([]*net.UDPAddr, 0, 8)
	add := func(ip net.IP) {
		ip4 := ip.To4()
		if ip4 == nil || ip4.IsUnspecified() {
			return
		}
		addr := &net.UDPAddr{IP: ip4, Port: port}
		key := addr.String()
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, addr)
	}
	add(net.IPv4bcast)
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, item := range addrs {
			ipNet, ok := item.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			mask := ipNet.Mask
			if len(mask) == net.IPv6len {
				mask = mask[12:]
			}
			if len(mask) != 4 {
				continue
			}
			broadcast := make(net.IP, 4)
			for i := 0; i < 4; i++ {
				broadcast[i] = ip4[i] | ^mask[i]
			}
			add(broadcast)
		}
	}
	return out
}

func randomNonce() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

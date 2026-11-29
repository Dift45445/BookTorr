//go:build android

package main

import (
	"context"
	"net"
	"os"
	"strings"
	"time"
)

// ensureDNS works around Android images that do not expose /etc/resolv.conf to
// native processes. Go's pure resolver can still reach public DNS servers.
func ensureDNS() {
	if _, err := os.Stat("/etc/resolv.conf"); err == nil {
		return
	}
	servers := []string{"8.8.8.8:53", "1.1.1.1:53"}
	if dns := strings.TrimSpace(os.Getenv("BOOKTORR_DNS")); dns != "" {
		servers = strings.Split(dns, ",")
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			var lastErr error
			for _, server := range servers {
				conn, err := dialer.DialContext(ctx, "udp", strings.TrimSpace(server))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}
}

package api

import (
	"fmt"
	"net"
	"sort"
)

// LocalIPs returns non-loopback IPv4 addresses of this machine.
func LocalIPs() []string {
	var out []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	seen := make(map[string]bool)
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			ip = ip.To4()
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			s := ip.String()
			if seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// AppURLs returns the local UI addresses for a listening port.
func AppURLs(port int) []string {
	if port <= 0 {
		port = 8090
	}
	out := []string{fmt.Sprintf("http://127.0.0.1:%d", port)}
	for _, ip := range LocalIPs() {
		out = append(out, fmt.Sprintf("http://%s:%d", ip, port))
	}
	return out
}

// OPDSURLs returns OPDS catalog addresses for a listening port.
func OPDSURLs(port int) []string {
	out := make([]string, 0)
	for _, u := range AppURLs(port) {
		out = append(out, u+"/opds")
	}
	return out
}

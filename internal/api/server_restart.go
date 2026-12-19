package api

import (
	"net"
	"strconv"
	"strings"
)

// restartArgs drops explicit -host/-addr flags before a UI-triggered restart so
// the persisted host_mode setting decides the bind address (loopback only or
// all interfaces). An explicit port from -addr is preserved as -port.
func restartArgs(args []string) []string {
	out := make([]string, 0, len(args)+2)
	port := ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, value, hasValue := splitRestartFlag(arg)
		switch name {
		case "host":
			if !hasValue && i+1 < len(args) {
				i++
			}
			continue
		case "addr":
			if !hasValue {
				if i+1 >= len(args) {
					continue
				}
				value = args[i+1]
				i++
			}
			if parsed := portFromListenAddr(value); parsed != "" {
				port = parsed
			}
			continue
		case "port":
			if !hasValue {
				if i+1 >= len(args) {
					continue
				}
				value = args[i+1]
				i++
			}
			port = value
			continue
		}
		out = append(out, arg)
	}
	if port != "" {
		out = append(out, "-port", port)
	}
	return out
}

func splitRestartFlag(arg string) (name, value string, hasValue bool) {
	if !strings.HasPrefix(arg, "-") || arg == "-" {
		return "", "", false
	}
	trimmed := strings.TrimLeft(arg, "-")
	if idx := strings.IndexByte(trimmed, '='); idx >= 0 {
		return trimmed[:idx], trimmed[idx+1:], true
	}
	return trimmed, "", false
}

func portFromListenAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	portText := addr
	if strings.Contains(addr, ":") {
		_, p, err := net.SplitHostPort(addr)
		if err != nil {
			idx := strings.LastIndexByte(addr, ':')
			p = addr[idx+1:]
		}
		portText = p
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return ""
	}
	return strconv.Itoa(port)
}

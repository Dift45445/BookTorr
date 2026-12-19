package discovery

import (
	"context"
	"encoding/json"
	"net"
	"strconv"
	"testing"
	"time"
)

func startTestResponder(t *testing.T, info InfoFunc) (*Responder, int) {
	t.Helper()
	responder := NewResponder(0, info)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := responder.Start(ctx); err != nil {
		t.Fatalf("start responder: %v", err)
	}
	t.Cleanup(func() { _ = responder.Close() })
	port := responder.LocalPort()
	if port == 0 {
		t.Fatal("responder did not report a local port")
	}
	return responder, port
}

func TestScanFindsResponder(t *testing.T) {
	_, port := startTestResponder(t, func() (Info, bool) {
		return Info{
			ID:           "srv-1",
			Name:         "Raspberry Pi",
			Port:         8090,
			AuthRequired: true,
			Version:      "1.0.3",
			Platform:     "linux",
		}, true
	})

	servers, err := Scan(context.Background(), ScanOptions{
		Timeout: 700 * time.Millisecond,
		Targets: []string{"127.0.0.1:" + strconv.Itoa(port)},
	})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(servers) != 1 {
		t.Fatalf("servers = %+v, want 1", servers)
	}
	got := servers[0]
	if got.ID != "srv-1" || got.Name != "Raspberry Pi" || got.Port != 8090 ||
		got.Host != "127.0.0.1" || got.URL != "http://127.0.0.1:8090" ||
		!got.AuthRequired || got.Platform != "linux" || got.Version != "1.0.3" {
		t.Fatalf("unexpected server: %+v", got)
	}
}

func TestScanSilentWhenHostModeDisabled(t *testing.T) {
	_, port := startTestResponder(t, func() (Info, bool) {
		return Info{}, false
	})
	servers, err := Scan(context.Background(), ScanOptions{
		Timeout: 500 * time.Millisecond,
		Targets: []string{"127.0.0.1:" + strconv.Itoa(port)},
	})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(servers) != 0 {
		t.Fatalf("servers = %+v, want none when host mode is disabled", servers)
	}
}

func TestResponderIgnoresInvalidPackets(t *testing.T) {
	_, port := startTestResponder(t, func() (Info, bool) {
		return Info{ID: "x", Name: "x", Port: 8090}, true
	})
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	payloads := [][]byte{
		[]byte("not json"),
		[]byte(`{"app":"other","protocol":1,"type":"probe","nonce":"abc"}`),
		[]byte(`{"app":"booktorr","protocol":1,"type":"server","nonce":"abc"}`),
		[]byte(`{"app":"booktorr","protocol":1,"type":"probe"}`),
	}
	for _, payload := range payloads {
		if _, err := conn.Write(payload); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	_ = conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
	buf := make([]byte, 1024)
	if n, err := conn.Read(buf); err == nil {
		t.Fatalf("unexpected reply (%d bytes): %s", n, buf[:n])
	}
}

func TestParseServerReplyRejectsWrongNonceAndPort(t *testing.T) {
	ip := net.IPv4(192, 168, 1, 10)
	raw, _ := json.Marshal(serverPacket{
		App: App, Protocol: Protocol, Type: TypeServer, Nonce: "n1",
		ID: "id", Name: "Host", Port: 8090,
	})
	if _, ok := parseServerReply(raw, "different", ip); ok {
		t.Fatal("reply with a wrong nonce must be rejected")
	}
	got, ok := parseServerReply(raw, "n1", ip)
	if !ok || got.URL != "http://192.168.1.10:8090" {
		t.Fatalf("valid reply = %+v ok=%v", got, ok)
	}
	bad, _ := json.Marshal(serverPacket{
		App: App, Protocol: Protocol, Type: TypeServer, Nonce: "n1", Port: 0,
	})
	if _, ok := parseServerReply(bad, "n1", ip); ok {
		t.Fatal("reply with port 0 must be rejected")
	}
}

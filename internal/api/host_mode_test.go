package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestHostModeDefaultsOnAndCanBeDisabled(t *testing.T) {
	srv, _, _, done := newAuditServer(t)
	defer done()

	resp, body := doJSON(t, "GET", srv.URL+"/api/settings", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: status=%d body=%s", resp.StatusCode, body)
	}
	var settings struct {
		HostMode   bool   `json:"host_mode"`
		InstanceID string `json:"instance_id"`
	}
	if err := json.Unmarshal(body, &settings); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if !settings.HostMode {
		t.Fatal("host_mode must be on by default so LAN scanning works out of the box")
	}
	if settings.InstanceID == "" {
		t.Fatal("instance_id must be generated")
	}

	lanHeaders := map[string]string{"X-Test-Remote-Addr": "192.168.1.50:5555"}

	// A fresh host accepts LAN requests (auth is off by default here).
	resp, body = doJSON(t, "GET", srv.URL+"/api/settings", nil, lanHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("LAN settings with default host mode: status=%d body=%s", resp.StatusCode, body)
	}

	// Disabling host mode closes LAN access for API, scan and UI paths alike.
	resp, body = doJSON(t, "PUT", srv.URL+"/api/settings", map[string]any{"host_mode": false}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("disable host mode: status=%d body=%s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &settings); err != nil {
		t.Fatalf("decode updated settings: %v", err)
	}
	if settings.HostMode {
		t.Fatal("host_mode was not disabled")
	}
	resp, body = doJSON(t, "GET", srv.URL+"/api/settings", nil, lanHeaders)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "LAN host mode") {
		t.Fatalf("LAN settings with host mode off: status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, "POST", srv.URL+"/api/discovery/scan", nil, lanHeaders)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("LAN discovery scan with host mode off: status=%d body=%s", resp.StatusCode, body)
	}
	resp, _ = doJSON(t, "GET", srv.URL+"/", nil, lanHeaders)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("LAN UI with host mode off: status=%d, want 403", resp.StatusCode)
	}

	// Enabling host mode from loopback opens LAN access again.
	resp, body = doJSON(t, "PUT", srv.URL+"/api/settings", map[string]any{"host_mode": true}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("enable host mode: status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = doJSON(t, "GET", srv.URL+"/api/settings", nil, lanHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("LAN settings with host mode re-enabled: status=%d body=%s", resp.StatusCode, body)
	}
}

func TestHostModeLANGetsAuthAndLoopbackBypass(t *testing.T) {
	srv, _, _, done := newAuditServer(t)
	defer done()

	enableAuth(t, srv, "tester", "s3cr3t")
	// Allow loopback without auth and enable LAN hosting using loopback admin.
	resp, body := doJSON(t, "PUT", srv.URL+"/api/settings", map[string]any{
		"auth_local": false,
		"host_mode":  true,
	}, map[string]string{"Authorization": basicHeader("tester", "s3cr3t")})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update settings: status=%d body=%s", resp.StatusCode, body)
	}

	lanHeaders := map[string]string{"X-Test-Remote-Addr": "192.168.1.77:4444"}
	resp, _ = doJSON(t, "GET", srv.URL+"/api/settings", nil, lanHeaders)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("LAN settings without credentials: status=%d, want 401", resp.StatusCode)
	}
	resp, body = doJSON(t, "GET", srv.URL+"/api/settings", nil, map[string]string{
		"X-Test-Remote-Addr": "192.168.1.77:4444",
		"Authorization":      basicHeader("tester", "s3cr3t"),
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("LAN settings with credentials: status=%d body=%s", resp.StatusCode, body)
	}
	// auth_local=false still lets loopback callers through.
	resp, body = doJSON(t, "GET", srv.URL+"/api/settings", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("loopback settings without credentials: status=%d body=%s", resp.StatusCode, body)
	}
}

func TestClientHeartbeatCountsRemoteClients(t *testing.T) {
	srv, _, _, done := newAuditServer(t)
	defer done()

	remote := func(id string) map[string]string {
		return map[string]string{
			"X-Test-Remote-Addr": "192.168.1.60:5555",
		}
	}
	beat := func(id string, headers map[string]string) int {
		resp, body := doJSON(t, "POST", srv.URL+"/api/clients/heartbeat", map[string]any{"id": id}, headers)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("heartbeat %s: status=%d body=%s", id, resp.StatusCode, body)
		}
		var out struct {
			ConnectedClients int `json:"connected_clients"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode heartbeat %s: %v", id, err)
		}
		return out.ConnectedClients
	}

	if got := beat("phone", remote("phone")); got != 1 {
		t.Fatalf("after phone heartbeat = %d, want 1", got)
	}
	if got := beat("tablet", remote("tablet")); got != 2 {
		t.Fatalf("after tablet heartbeat = %d, want 2", got)
	}
	if got := beat("phone", remote("phone")); got != 2 {
		t.Fatalf("duplicate phone heartbeat = %d, want 2", got)
	}
	// The host's own loopback UI heartbeat is not counted as a client.
	if got := beat("host-ui", nil); got != 2 {
		t.Fatalf("loopback heartbeat = %d, want 2", got)
	}
	resp, body := doJSON(t, "GET", srv.URL+"/api/settings", nil, map[string]string{
		"X-Test-Remote-Addr": "192.168.1.60:5555",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: status=%d body=%s", resp.StatusCode, body)
	}
	var settings struct {
		ConnectedClients int `json:"connected_clients"`
	}
	if err := json.Unmarshal(body, &settings); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if settings.ConnectedClients != 2 {
		t.Fatalf("settings connected_clients = %d, want 2", settings.ConnectedClients)
	}
}

func TestDiscoveryScanEndpoint(t *testing.T) {
	srv, _, _, done := newAuditServer(t)
	defer done()

	resp, body := doJSON(t, "POST", srv.URL+"/api/discovery/scan", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("discovery scan: status=%d body=%s", resp.StatusCode, body)
	}
	var out struct {
		Servers []map[string]any `json:"servers"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode scan response: %v", err)
	}
	if out.Servers == nil {
		t.Fatal("servers must be an array, not null")
	}
}

func basicHeader(user, pass string) string {
	req, _ := http.NewRequest("GET", "http://localhost/", nil)
	req.SetBasicAuth(user, pass)
	return req.Header.Get("Authorization")
}

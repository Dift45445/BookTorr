package api

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"booktorr/internal/db"
	"booktorr/internal/events"
)

func TestPowerEndpoints(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "booktorr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Exec(`INSERT OR REPLACE INTO settings(key,value) VALUES
		('auth_enabled','true'),('auth_user','reader'),('auth_pass','secret')`); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewServer(database, nil, nil, events.New(), nil, t.TempDir()).Handler())
	defer srv.Close()

	// Local loopback control endpoints are exempt from Basic Auth so the
	// Android service can watch activity without knowing the password.
	var state struct {
		Active bool `json:"active"`
	}
	if status := doJSONRequest(t, http.MethodGet, srv.URL+"/api/power", nil, &state); status != http.StatusOK {
		t.Fatalf("GET /api/power status = %d, want 200", status)
	}
	if state.Active {
		t.Fatal("idle server reported active power state")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/power/watch", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/power/watch status = %d", resp.StatusCode)
	}
	reader := bufio.NewReader(resp.Body)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(line) != "idle" {
		t.Fatalf("initial power watch line = %q, want idle", line)
	}
}

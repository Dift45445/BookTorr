package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.3", "1.0.3", 0},
		{"1.0.4", "1.0.3", 1},
		{"1.0.3", "1.0.4", -1},
		{"1.10.0", "1.9.9", 1},
		{"v1.0.3", "1.0.3", 0},
	}
	for _, tc := range cases {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Fatalf("compareVersions(%q,%q)=%d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCheckAndDownload(t *testing.T) {
	payload := []byte("new binary")
	sum := sha256.Sum256(payload)
	hash := hex.EncodeToString(sum[:])
	mux := http.NewServeMux()
	var baseURL string
	mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) {
		w.Write(payload)
	})
	mux.HandleFunc("/latest.json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"version":"1.0.4","channel":"stable","released_at":"2026-12-20T00:00:00Z","notes":"test notes","assets":{"test-plat":{"url":"%s/file","size":%d,"sha256":"%s"}}}`, baseURL, len(payload), hash)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	baseURL = srv.URL

	m := New(Config{
		ManifestURL:    srv.URL + "/latest.json",
		DataDir:        t.TempDir(),
		CurrentVersion: "1.0.3",
		CurrentChannel: "stable",
		Platform:       "test-plat",
	})
	status := m.Check(context.Background())
	if status.Error != "" {
		t.Fatal(status.Error)
	}
	if !status.Available || status.LatestVersion != "1.0.4" || status.Notes != "test notes" {
		t.Fatalf("unexpected status: %+v", status)
	}
	if _, err := m.StartDownload(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if m.DownloadStatus().Status == "ready" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	download := m.DownloadStatus()
	if download.Status != "ready" {
		t.Fatalf("download status=%+v", download)
	}
	data, err := os.ReadFile(download.Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(payload) {
		t.Fatalf("downloaded data = %q", data)
	}
	if filepath.Base(download.Path) != "booktorr-1.0.4-test-plat" {
		t.Fatalf("unexpected file name: %s", download.Path)
	}
}

func TestDownloadRejectsBadHash(t *testing.T) {
	payload := []byte("tampered")
	mux := http.NewServeMux()
	var baseURL string
	mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) {
		w.Write(payload)
	})
	mux.HandleFunc("/latest.json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"version":"1.0.4","channel":"stable","notes":"","assets":{"test-plat":{"url":"%s/file","size":%d,"sha256":"%s"}}}`, baseURL, len(payload), "0000000000000000000000000000000000000000000000000000000000000000")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	baseURL = srv.URL
	m := New(Config{
		ManifestURL: srv.URL + "/latest.json", DataDir: t.TempDir(),
		CurrentVersion: "1.0.3", Platform: "test-plat",
	})
	if status := m.Check(context.Background()); status.Error != "" || !status.Available {
		t.Fatalf("check: %+v", status)
	}
	if _, err := m.StartDownload(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if m.DownloadStatus().Status == "error" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if m.DownloadStatus().Status != "error" {
		t.Fatalf("bad hash was accepted: %+v", m.DownloadStatus())
	}
}

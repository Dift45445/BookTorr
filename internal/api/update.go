package api

import (
	"context"
	"log"
	"net/http"
	"os"
	"runtime"
	"time"

	"booktorr/internal/version"
)

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"version":    version.Version,
		"display":    version.Display(),
		"commit":     version.Commit,
		"build_date": version.BuildDate,
		"channel":    version.Channel,
		"platform":   version.Platform(),
	})
}

func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		writeError(w, http.StatusServiceUnavailable, "updater is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, s.Update.Check(ctx))
}

func (s *Server) handleUpdateDownload(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		writeError(w, http.StatusServiceUnavailable, "updater is not configured")
		return
	}
	status, err := s.Update.StartDownload()
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, status)
}

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		writeError(w, http.StatusServiceUnavailable, "updater is not configured")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"check":    s.Update.LastStatus(),
		"download": s.Update.DownloadStatus(),
	})
}

func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		writeError(w, http.StatusServiceUnavailable, "updater is not configured")
		return
	}
	status := s.Update.DownloadStatus()
	if status.Status != "ready" || status.Path == "" {
		writeError(w, http.StatusConflict, "обновление ещё не скачано")
		return
	}
	if runtime.GOOS == "android" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"manual":   true,
			"path":     status.Path,
			"platform": version.Platform(),
		})
		return
	}
	if err := s.DB.CheckpointWAL(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "restarting": true})
	go func() {
		time.Sleep(700 * time.Millisecond)
		if err := s.Update.ApplyNow(); err != nil {
			log.Printf("booktorr: apply update: %v", err)
			return
		}
		if runtime.GOOS == "windows" {
			// apply_windows starts a helper that waits for this process to
			// exit before replacing the executable.
			time.Sleep(1200 * time.Millisecond)
			os.Exit(0)
		}
	}()
}

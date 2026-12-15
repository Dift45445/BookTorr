package api

import (
	"log"
	"net/http"
	"os"
	"time"
)

func (s *Server) handleServerRestart(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		writeError(w, http.StatusForbidden, "restart is available only from the local server")
		return
	}
	if s.DB != nil {
		_ = s.DB.CheckpointWAL()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "restarting": true})
	go func() {
		time.Sleep(500 * time.Millisecond)
		if err := restartProcess(); err != nil {
			log.Printf("booktorr: restart server: %v", err)
		}
	}()
}

func (s *Server) handleServerStop(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		writeError(w, http.StatusForbidden, "stop is available only from the local server")
		return
	}
	if s.DB != nil {
		_ = s.DB.CheckpointWAL()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stopping": true})
	go func() {
		time.Sleep(350 * time.Millisecond)
		os.Exit(0)
	}()
}

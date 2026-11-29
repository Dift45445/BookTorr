package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"booktorr/internal/db"
)

// shelfBackupItem is the portable part of a shelf entry: the work identity and
// the user state that can be merged into another catalog. Book files are not
// included because they are re-downloaded from torrents on demand.
type shelfBackupItem struct {
	DedupHash       string `json:"dedup_hash,omitempty"`
	Title           string `json:"title"`
	Authors         string `json:"authors"`
	IsFavorite      bool   `json:"is_favorite"`
	UserRating      int    `json:"user_rating"`
	ReadingProgress int    `json:"reading_progress"`
	Review          string `json:"review"`
	CustomTags      string `json:"custom_tags"`
}

type shelfBackup struct {
	Version    int               `json:"version"`
	ExportedAt string            `json:"exported_at"`
	Items      []shelfBackupItem `json:"items"`
}

func (s *Server) handleExportShelf(w http.ResponseWriter, r *http.Request) {
	items, err := s.DB.ListShelf()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	backup := shelfBackup{
		Version:    1,
		ExportedAt: time.Now().UTC().Format(time.RFC3339),
		Items:      make([]shelfBackupItem, 0, len(items)),
	}
	for _, item := range items {
		meta, err := s.DB.GetUserBookMeta(item.Book.DedupHash)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		backup.Items = append(backup.Items, shelfBackupItem{
			DedupHash:       item.Book.DedupHash,
			Title:           item.Book.Title,
			Authors:         item.Book.Authors,
			IsFavorite:      meta.IsFavorite,
			UserRating:      meta.UserRating,
			ReadingProgress: meta.ReadingProgress,
			Review:          meta.Review,
			CustomTags:      meta.CustomTags,
		})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="booktorr-shelf.json"`)
	writeJSON(w, http.StatusOK, backup)
}

func (s *Server) handleImportShelf(w http.ResponseWriter, r *http.Request) {
	var backup shelfBackup
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&backup); err != nil {
		writeError(w, http.StatusBadRequest, "invalid shelf JSON")
		return
	}
	imported, skipped := 0, 0
	for _, item := range backup.Items {
		hash := strings.TrimSpace(item.DedupHash)
		if hash != "" {
			if _, err := s.DB.GetBookByDedupHash(hash); err != nil {
				hash = ""
			}
		}
		if hash == "" {
			resolved, err := s.DB.FindDedupHashByTitleAuthors(item.Title, item.Authors)
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					skipped++
					continue
				}
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			hash = resolved
		}
		if hash == "" {
			skipped++
			continue
		}
		if err := s.DB.UpsertUserBookMeta(db.UserBookMeta{
			DedupHash:       hash,
			IsFavorite:      item.IsFavorite,
			UserRating:      item.UserRating,
			ReadingProgress: item.ReadingProgress,
			Review:          item.Review,
			CustomTags:      item.CustomTags,
		}); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		imported++
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"imported": imported,
		"skipped":  skipped,
	})
}

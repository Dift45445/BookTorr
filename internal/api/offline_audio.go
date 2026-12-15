package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"booktorr/internal/db"
)

const audioStatusAbsent = "absent"

type audioJob struct {
	BookID      int64
	Status      string
	Progress    float64
	DoneBytes   int64
	TotalBytes  int64
	Current     int
	TotalTracks int
	Error       string
	UpdatedAt   time.Time
	cancel      context.CancelFunc
}

type audioJobStore struct {
	mu   sync.Mutex
	jobs map[int64]*audioJob
}

func newAudioJobStore() *audioJobStore {
	return &audioJobStore{jobs: make(map[int64]*audioJob)}
}

func (st *audioJobStore) hasActive() bool {
	if st == nil {
		return false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, job := range st.jobs {
		if job != nil && (job.Status == "queued" || job.Status == "downloading") {
			return true
		}
	}
	return false
}

func (st *audioJobStore) get(bookID int64) *audioJob {
	st.mu.Lock()
	defer st.mu.Unlock()
	job := st.jobs[bookID]
	if job == nil {
		return nil
	}
	copy := *job
	return &copy
}

func (st *audioJobStore) put(job *audioJob) {
	st.mu.Lock()
	st.jobs[job.BookID] = job
	st.mu.Unlock()
}

func (st *audioJobStore) remove(bookID int64) *audioJob {
	st.mu.Lock()
	defer st.mu.Unlock()
	job := st.jobs[bookID]
	delete(st.jobs, bookID)
	return job
}

func (st *audioJobStore) update(bookID int64, fn func(*audioJob)) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if job := st.jobs[bookID]; job != nil {
		fn(job)
		job.UpdatedAt = time.Now()
	}
}

type audioStatusJSON struct {
	BookID      int64   `json:"book_id"`
	Status      string  `json:"status"`
	Progress    float64 `json:"progress"`
	DoneBytes   int64   `json:"done_bytes"`
	TotalBytes  int64   `json:"total_bytes"`
	Current     int     `json:"current_track"`
	TotalTracks int     `json:"total_tracks"`
	Error       string  `json:"error,omitempty"`
}

type offlineManifest struct {
	BookID int64    `json:"book_id"`
	Files  []string `json:"files"`
}

func (s *Server) audioDir(bookID int64) string {
	return filepath.Join(s.DataDir, "my_books", fmt.Sprintf("audio_%d", bookID))
}

func (s *Server) audioTempDir(bookID int64) string {
	return filepath.Join(s.DataDir, "my_books", fmt.Sprintf("audio_%d.tmp", bookID))
}

func (s *Server) readAudioManifest(bookID int64) (*offlineManifest, error) {
	data, err := os.ReadFile(filepath.Join(s.audioDir(bookID), "manifest.json"))
	if err != nil {
		return nil, err
	}
	var manifest offlineManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, err
	}
	if manifest.BookID != bookID {
		return nil, errors.New("audio manifest belongs to another book")
	}
	return &manifest, nil
}

func (s *Server) offlineAudioPath(bookID int64, idx int) string {
	manifest, err := s.readAudioManifest(bookID)
	if err != nil || idx < 0 || idx >= len(manifest.Files) {
		return ""
	}
	name := filepath.Base(manifest.Files[idx])
	if name == "" || name == "." || name == ".." {
		return ""
	}
	path := filepath.Join(s.audioDir(bookID), name)
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return path
	}
	return ""
}

func (s *Server) audioStatus(bookID int64) audioStatusJSON {
	if job := s.audioJobs.get(bookID); job != nil {
		return audioStatusJSON{
			BookID: job.BookID, Status: job.Status, Progress: job.Progress,
			DoneBytes: job.DoneBytes, TotalBytes: job.TotalBytes,
			Current: job.Current, TotalTracks: job.TotalTracks, Error: job.Error,
		}
	}
	if manifest, err := s.readAudioManifest(bookID); err == nil && len(manifest.Files) > 0 {
		return audioStatusJSON{
			BookID: bookID, Status: "ready", Progress: 1,
			TotalTracks: len(manifest.Files), Current: len(manifest.Files),
		}
	}
	return audioStatusJSON{BookID: bookID, Status: audioStatusAbsent}
}

func (s *Server) handleAudioStatus(w http.ResponseWriter, r *http.Request) {
	bookID, err := strconv.ParseInt(r.PathValue("book_id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid book id")
		return
	}
	writeJSON(w, http.StatusOK, s.audioStatus(bookID))
}

func (s *Server) handleDownloadAudio(w http.ResponseWriter, r *http.Request) {
	bookID, err := strconv.ParseInt(r.PathValue("book_id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid book id")
		return
	}
	if s.Mgr == nil {
		writeError(w, http.StatusServiceUnavailable, "torrent manager is not configured")
		return
	}
	if _, err := s.DB.GetBook(bookID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "book not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tracks, err := s.DB.GetBookAudioTracks(bookID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(tracks) == 0 {
		writeError(w, http.StatusBadRequest, "book has no audio tracks")
		return
	}
	if job := s.audioJobs.get(bookID); job != nil && (job.Status == "queued" || job.Status == "downloading") {
		writeJSON(w, http.StatusAccepted, s.audioStatus(bookID))
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	job := &audioJob{
		BookID: bookID, Status: "queued", TotalTracks: len(tracks),
		UpdatedAt: time.Now(), cancel: cancel,
	}
	s.audioJobs.put(job)
	go s.runAudioDownload(ctx, job, tracks)
	writeJSON(w, http.StatusAccepted, s.audioStatus(bookID))
}

func (s *Server) runAudioDownload(ctx context.Context, job *audioJob, tracks []db.AudioTrack) {
	bookID := job.BookID
	tempDir := s.audioTempDir(bookID)
	finalDir := s.audioDir(bookID)
	_ = os.RemoveAll(tempDir)
	if err := os.MkdirAll(tempDir, 0o755); err != nil {
		s.finishAudioJob(bookID, "", err)
		return
	}
	s.audioJobs.update(bookID, func(j *audioJob) { j.Status = "downloading" })
	s.publishAudio(bookID)

	var totalBytes int64
	for _, track := range tracks {
		totalBytes += track.Size
	}
	s.audioJobs.update(bookID, func(j *audioJob) { j.TotalBytes = totalBytes })

	var completed int64
	files := make([]string, 0, len(tracks))
	for i, track := range tracks {
		if err := ctx.Err(); err != nil {
			s.finishAudioJob(bookID, tempDir, err)
			return
		}
		s.audioJobs.update(bookID, func(j *audioJob) {
			j.Current = i + 1
			j.DoneBytes = completed
			if totalBytes > 0 {
				j.Progress = float64(completed) / float64(totalBytes)
			}
		})
		s.publishAudio(bookID)

		source, err := s.Mgr.EnsureFileDownloadedWithProgress(ctx, track.TorrentHash, track.FileName,
			func(done, total int64) {
				s.audioJobs.update(bookID, func(j *audioJob) {
					j.DoneBytes = completed + done
					if totalBytes > 0 {
						j.Progress = float64(completed+done) / float64(totalBytes)
					}
				})
			})
		if err != nil {
			s.finishAudioJob(bookID, tempDir, err)
			return
		}
		name := fmt.Sprintf("%03d_%s", i+1, safeAudioName(filepath.Base(track.FileName), track.Ext))
		dest := filepath.Join(tempDir, name)
		if err := copyFile(source, dest); err != nil {
			s.finishAudioJob(bookID, tempDir, err)
			return
		}
		files = append(files, name)
		completed += track.Size
		s.audioJobs.update(bookID, func(j *audioJob) {
			j.DoneBytes = completed
			if totalBytes > 0 {
				j.Progress = float64(completed) / float64(totalBytes)
			}
		})
		s.publishAudio(bookID)
	}

	manifest, err := json.Marshal(offlineManifest{BookID: bookID, Files: files})
	if err != nil {
		s.finishAudioJob(bookID, tempDir, err)
		return
	}
	if err := os.WriteFile(filepath.Join(tempDir, "manifest.json"), manifest, 0o644); err != nil {
		s.finishAudioJob(bookID, tempDir, err)
		return
	}
	if err := ctx.Err(); err != nil {
		_ = os.RemoveAll(tempDir)
		return
	}
	_ = os.RemoveAll(finalDir)
	if err := os.Rename(tempDir, finalDir); err != nil {
		s.finishAudioJob(bookID, tempDir, err)
		return
	}
	s.shelfCoverStep(bookID)
	s.audioJobs.update(bookID, func(j *audioJob) {
		j.Status = "ready"
		j.Progress = 1
		j.Current = len(tracks)
		j.DoneBytes = totalBytes
	})
	s.publishAudio(bookID)
}

func (s *Server) finishAudioJob(bookID int64, tempDir string, err error) {
	if tempDir != "" {
		_ = os.RemoveAll(tempDir)
	}
	message := ""
	if err != nil {
		message = err.Error()
	}
	s.audioJobs.update(bookID, func(j *audioJob) {
		j.Status = "error"
		j.Error = message
	})
	s.publishAudio(bookID)
}

func (s *Server) publishAudio(bookID int64) {
	if s.Broker == nil {
		return
	}
	s.Broker.Publish("audio", s.audioStatus(bookID))
}

func (s *Server) handleDeleteAudio(w http.ResponseWriter, r *http.Request) {
	bookID, err := strconv.ParseInt(r.PathValue("book_id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid book id")
		return
	}
	if job := s.audioJobs.remove(bookID); job != nil && job.cancel != nil {
		job.cancel()
	}
	_ = os.RemoveAll(s.audioDir(bookID))
	_ = os.RemoveAll(s.audioTempDir(bookID))
	s.publishAudio(bookID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": audioStatusAbsent})
}

func (s *Server) handleOpenShelfFolder(w http.ResponseWriter, r *http.Request) {
	dir := filepath.Join(s.DataDir, "my_books")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Opening a file manager only makes sense on the machine that runs the
	// server. Remote browsers (phone, reader) get the path instead.
	if !isLocalRequest(r) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": dir, "opened": false})
		return
	}
	if err := openFolder(dir); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": dir, "opened": true})
}

func openFolder(dir string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", dir)
	case "darwin":
		cmd = exec.Command("open", dir)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func safeAudioName(name, ext string) string {
	name = strings.TrimSpace(filepath.Base(name))
	if name == "" || name == "." || name == ".." {
		name = "track"
	}
	if ext != "" && !strings.HasSuffix(strings.ToLower(name), "."+strings.ToLower(ext)) {
		name += "." + strings.ToLower(ext)
	}
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")
	return replacer.Replace(name)
}

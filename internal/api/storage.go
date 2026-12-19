package api

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	settingBooksDir    = "books_dir"
	settingCoversDir   = "covers_dir"
	defaultBooksSubdir = "my_books"
	// maxUploadCoverSize bounds a user-uploaded cover image.
	maxUploadCoverSize = 10 << 20
)

func (s *Server) defaultBooksDir() string {
	if strings.TrimSpace(s.DataDir) == "" {
		return defaultBooksSubdir
	}
	return filepath.Join(s.DataDir, defaultBooksSubdir)
}

func (s *Server) defaultCoversDir() string {
	if strings.TrimSpace(s.DataDir) == "" {
		return coverCacheDir
	}
	return filepath.Join(s.DataDir, coverCacheDir)
}

// booksDir returns the active directory for downloaded books, offline audio
// and temporary extracted sources. An explicit setting wins; otherwise the
// shelf service directory (set by the entry point) or the default under
// DataDir is used.
func (s *Server) booksDir() string {
	s.storageMu.RLock()
	override := s.booksDirOverride
	s.storageMu.RUnlock()
	if override != "" {
		return override
	}
	if s.Shelf != nil && strings.TrimSpace(s.Shelf.BooksDir) != "" {
		return s.Shelf.BooksDir
	}
	return s.defaultBooksDir()
}

// coversDir returns the active directory where resolved and user-uploaded
// book covers are stored as <bookID>.img.
func (s *Server) coversDir() string {
	s.storageMu.RLock()
	override := s.coversDirOverride
	s.storageMu.RUnlock()
	if override != "" {
		return override
	}
	return s.defaultCoversDir()
}

// initStorageDirs applies saved directory overrides at startup and makes sure
// both storage directories exist on the device.
func (s *Server) initStorageDirs() {
	if s.DB != nil {
		if values, err := s.DB.GetSettings(); err == nil {
			if dir, err := cleanDirSetting(values[settingBooksDir]); err == nil && dir != "" {
				s.booksDirOverride = dir
				if s.Shelf != nil {
					s.Shelf.BooksDir = dir
				}
			}
			if dir, err := cleanDirSetting(values[settingCoversDir]); err == nil && dir != "" {
				s.coversDirOverride = dir
			}
		}
	}
	_ = os.MkdirAll(s.booksDir(), 0o755)
	_ = os.MkdirAll(s.coversDir(), 0o755)
}

// cleanDirSetting validates and normalizes a user-supplied directory path.
// Empty input means "use the default directory".
func cleanDirSetting(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			return "", errors.New("не удалось определить домашнюю папку")
		}
		if raw == "~" {
			raw = home
		} else {
			raw = filepath.Join(home, raw[2:])
		}
	}
	if !filepath.IsAbs(raw) {
		return "", errors.New("укажите абсолютный путь к папке")
	}
	return filepath.Clean(raw), nil
}

func samePath(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// pathWithin reports whether path equals base or lives inside base.
func pathWithin(path, base string) bool {
	rel, err := filepath.Rel(filepath.Clean(base), filepath.Clean(path))
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func ensureWritableDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".booktorr-write-test-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}

type movedFile struct {
	src string
	dst string
}

// relocateDir moves every entry from oldDir into newDir (merging folders) and
// returns the list of moved files so a failed settings update can be rolled
// back.
func relocateDir(oldDir, newDir string) ([]movedFile, error) {
	oldDir = filepath.Clean(oldDir)
	newDir = filepath.Clean(newDir)
	if samePath(oldDir, newDir) {
		return nil, nil
	}
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		return nil, err
	}
	var moved []movedFile
	if err := moveDirContents(oldDir, newDir, &moved); err != nil {
		reverseMovedFiles(moved)
		return nil, err
	}
	return moved, nil
}

func moveDirContents(srcDir, dstDir string, moved *[]movedFile) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		src := filepath.Join(srcDir, entry.Name())
		dst := filepath.Join(dstDir, entry.Name())
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.IsDir() {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
			if err := moveDirContents(src, dst, moved); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if dstInfo, err := os.Lstat(dst); err == nil {
			if dstInfo.IsDir() {
				return fmt.Errorf("в целевой папке уже есть папка %s", entry.Name())
			}
			if err := os.Remove(dst); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := moveFile(src, dst); err != nil {
			return err
		}
		*moved = append(*moved, movedFile{src: src, dst: dst})
	}
	return nil
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyFileForMove(src, dst); err != nil {
		return err
	}
	if err := os.Remove(src); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

func copyFileForMove(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	_ = os.Chtimes(dst, time.Now(), info.ModTime())
	return nil
}

func reverseMovedFiles(moved []movedFile) {
	for i := len(moved) - 1; i >= 0; i-- {
		m := moved[i]
		if err := os.MkdirAll(filepath.Dir(m.src), 0o755); err != nil {
			continue
		}
		if fi, err := os.Lstat(m.src); err == nil && !fi.IsDir() {
			_ = os.Remove(m.src)
		}
		_ = moveFile(m.dst, m.src)
	}
}

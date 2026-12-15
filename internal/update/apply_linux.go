//go:build linux

package update

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// applyDownloaded replaces the running binary and execs the new one. The data
// directory is never touched: only the executable file is replaced.
func applyDownloaded(downloaded string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if err := installBinary(downloaded, exe); err != nil {
		return err
	}
	args := append([]string{exe}, os.Args[1:]...)
	if err := syscall.Exec(exe, args, os.Environ()); err != nil {
		return fmt.Errorf("exec updated binary: %w", err)
	}
	return nil
}

// installBinary copies downloaded next to the target and atomically renames it
// into place. Copying handles the case where data/updates is on another mount.
func installBinary(downloaded, target string) error {
	tmp := target + ".new"
	if err := copyFile(downloaded, tmp); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("replace %s: %w", target, err)
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	return out.Close()
}

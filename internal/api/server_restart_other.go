//go:build !windows

package api

import (
	"os"
	"path/filepath"
	"syscall"
)

func restartProcess() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	args := append([]string{exe}, restartArgs(os.Args[1:])...)
	return syscall.Exec(exe, args, os.Environ())
}

//go:build !windows

package main

import "syscall"

func restartWithClassicIO(exe string, args, env []string, _ bool) error {
	return syscall.Exec(exe, append([]string{exe}, args...), env)
}

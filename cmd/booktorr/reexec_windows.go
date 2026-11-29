//go:build windows

package main

import (
	"os"
	"os/exec"
)

func restartWithClassicIO(exe string, args, env []string, waitForChild bool) error {
	cmd := exec.Command(exe, args...)
	cmd.Env = env
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	if !waitForChild {
		os.Exit(0)
	}
	err := cmd.Wait()
	if err == nil {
		os.Exit(0)
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		os.Exit(exitErr.ExitCode())
	}
	os.Exit(1)
	return nil
}

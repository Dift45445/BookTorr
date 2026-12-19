//go:build windows

package api

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func restartProcess() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	workDir, _ := os.Getwd()
	script := filepath.Join(os.TempDir(), fmt.Sprintf("booktorr-restart-%d.ps1", os.Getpid()))
	args := make([]string, 0, len(os.Args)-1)
	for _, arg := range restartArgs(os.Args[1:]) {
		args = append(args, psQuote(arg))
	}
	argList := "@()"
	if len(args) > 0 {
		argList = "@(" + strings.Join(args, ",") + ")"
	}
	body := "\ufeff" + strings.Join([]string{
		"$ErrorActionPreference = 'Stop'",
		"Start-Sleep -Milliseconds 2000",
		"Start-Process -FilePath " + psQuote(exe) + " -ArgumentList " + argList + " -WorkingDirectory " + psQuote(workDir),
	}, "\r\n")
	if err := os.WriteFile(script, []byte(body), 0o644); err != nil {
		return err
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	// Let the HTTP response reach the browser before this process exits.
	time.Sleep(500 * time.Millisecond)
	os.Exit(0)
	return nil
}

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

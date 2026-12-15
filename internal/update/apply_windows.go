//go:build windows

package update

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// applyDownloaded starts a detached PowerShell helper. The helper waits for
// this process to exit, replaces the executable, and starts it again with the
// same arguments and working directory. Only the executable is replaced.
func applyDownloaded(downloaded string) error {
	if _, err := os.Stat(downloaded); err != nil {
		return fmt.Errorf("downloaded update: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable: %w", err)
	}
	workDir, _ := os.Getwd()
	script := filepath.Join(filepath.Dir(downloaded), fmt.Sprintf("apply-%d.ps1", os.Getpid()))
	args := make([]string, 0, len(os.Args)-1)
	for _, arg := range os.Args[1:] {
		args = append(args, psQuote(arg))
	}
	argList := "@()"
	if len(args) > 0 {
		argList = "@(" + strings.Join(args, ",") + ")"
	}
	body := "\ufeff" + strings.Join([]string{
		"$ErrorActionPreference = 'Stop'",
		"Start-Sleep -Milliseconds 3000",
		"$exe = " + psQuote(exe),
		"$new = " + psQuote(downloaded),
		"$old = $exe + '.old'",
		"if (Test-Path -LiteralPath $old) { Remove-Item -LiteralPath $old -Force -ErrorAction SilentlyContinue }",
		"for ($i = 0; $i -lt 20; $i++) {",
		"  try { Move-Item -LiteralPath $exe -Destination $old -Force; break } catch { Start-Sleep -Milliseconds 500 }",
		"}",
		"Move-Item -LiteralPath $new -Destination $exe -Force",
		"Start-Process -FilePath $exe -ArgumentList " + argList + " -WorkingDirectory " + psQuote(workDir),
		"Start-Sleep -Seconds 2",
		"Remove-Item -LiteralPath $old -Force -ErrorAction SilentlyContinue",
	}, "\r\n")
	if err := os.WriteFile(script, []byte(body), 0o644); err != nil {
		return err
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start update helper: %w", err)
	}
	return nil
}

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

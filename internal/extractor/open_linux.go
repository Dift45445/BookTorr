//go:build linux || freebsd || openbsd || netbsd

package extractor

import (
	"fmt"
	"os/exec"
)

// OpenInSystemReader opens a book in the default reader application.
func OpenInSystemReader(filePath string) error {
	cmd := exec.Command("xdg-open", filePath)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open in system reader: %w", err)
	}
	return cmd.Process.Release()
}

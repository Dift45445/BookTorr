//go:build windows

package extractor

import (
	"fmt"
	"os/exec"
)

// OpenInSystemReader opens a book in the default Windows reader application.
func OpenInSystemReader(filePath string) error {
	cmd := exec.Command("cmd", "/c", "start", "", filePath)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open in system reader: %w", err)
	}
	return cmd.Process.Release()
}

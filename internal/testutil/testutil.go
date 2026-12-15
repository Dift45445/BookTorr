// Package testutil contains helpers shared by test packages.
package testutil

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CleanupStaleTempDirs removes old test directories from the system temp
// directory. Windows keeps file handles of a finished test process open for a
// short while (and sometimes until the process exits), so in-test cleanup can
// fail and leave hundreds of megabytes behind. Removing only entries older
// than olderThan keeps concurrently running test packages safe.
func CleanupStaleTempDirs(prefixes []string, olderThan time.Duration) {
	root := os.TempDir()
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-olderThan)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		matched := false
		for _, prefix := range prefixes {
			if strings.HasPrefix(entry.Name(), prefix) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(root, entry.Name()))
	}
}

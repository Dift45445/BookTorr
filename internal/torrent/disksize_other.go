//go:build !windows

package torrent

import "syscall"

// actualDiskSize returns the number of bytes allocated for path on disk.
// For sparse files this is much smaller than os.Stat().Size().
func actualDiskSize(path string) (int64, error) {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		return 0, err
	}
	return st.Blocks * 512, nil
}

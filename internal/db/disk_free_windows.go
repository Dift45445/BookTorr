//go:build windows

package db

import "golang.org/x/sys/windows"

// diskFree returns the available free bytes on the volume containing path.
func diskFree(path string) (uint64, error) {
	var free uint64
	if err := windows.GetDiskFreeSpaceEx(windows.StringToUTF16Ptr(path), nil, nil, &free); err != nil {
		return 0, err
	}
	return free, nil
}

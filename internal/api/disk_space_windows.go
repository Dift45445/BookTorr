//go:build windows

package api

import "golang.org/x/sys/windows"

func diskSpace(path string) (free, total uint64) {
	var freeBytes, totalBytes, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(
		windows.StringToUTF16Ptr(path),
		&freeBytes,
		&totalBytes,
		&totalFree,
	); err != nil {
		return 0, 0
	}
	return freeBytes, totalBytes
}

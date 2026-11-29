//go:build windows

package torrent

import (
	"syscall"
	"unsafe"
)

var (
	kernel32           = syscall.NewLazyDLL("kernel32.dll")
	procCompressedSize = kernel32.NewProc("GetCompressedFileSizeW")
)

const invalidFileSize = 0xFFFFFFFF

// actualDiskSize returns the number of bytes allocated for path on disk.
// For sparse files this is much smaller than os.Stat().Size(), which reports
// the logical length of the archive.
func actualDiskSize(path string) (int64, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var high uint32
	low, _, _ := procCompressedSize.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&high)),
	)
	if uint32(low) == invalidFileSize {
		if errno := syscall.GetLastError(); errno != syscall.Errno(0) {
			return 0, errno
		}
	}
	return (int64(high) << 32) | int64(uint32(low)), nil
}

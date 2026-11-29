//go:build windows

package torrent

import (
	"fmt"
	"os"
	"syscall"
)

const fsctlSetSparse = 0x000900C4

// ensureSparseFile creates path if needed and marks it sparse before extending
// it to size. Classic anacrolix storage writes at high offsets; without the
// sparse attribute NTFS reserves the whole file and selective extraction can
// fail on a nearly full disk.
func ensureSparseFile(path string, size int64) (err error) {
	if size <= 0 {
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil && os.IsPermission(err) {
		// anacrolix promotes completed files to read-only; MarkNotComplete
		// renames them back to .part and keeps the attribute.
		if chmodErr := os.Chmod(path, 0o644); chmodErr == nil {
			f, err = os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
		}
	}
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}()

	var returned uint32
	if err = syscall.DeviceIoControl(
		syscall.Handle(f.Fd()),
		fsctlSetSparse,
		nil,
		0,
		nil,
		0,
		&returned,
		nil,
	); err != nil {
		return fmt.Errorf("mark sparse: %w", err)
	}

	st, err := f.Stat()
	if err != nil {
		return err
	}
	if st.Size() != size {
		if err = f.Truncate(size); err != nil {
			return err
		}
	}
	return nil
}

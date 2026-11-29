//go:build !windows

package torrent

import "os"

// ensureSparseFile creates path if needed and extends it to size. On Unix,
// extending a file creates holes, so no special flag is required.
func ensureSparseFile(path string, size int64) (err error) {
	if size <= 0 {
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}()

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

//go:build !windows && !linux && !freebsd && !openbsd && !netbsd && !darwin

package extractor

import "errors"

// OpenInSystemReader is not supported on this platform.
func OpenInSystemReader(string) error {
	return errors.New("open in system reader: unsupported platform")
}

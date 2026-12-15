// Package version holds build-time version metadata. The values are normally
// replaced by -ldflags; the defaults keep local `go build` and tests usable.
package version

import (
	"runtime"
	"strings"
)

var (
	Version   = "1.0.3"
	Commit    = "v1.0.3"
	BuildDate = ""
	Channel   = "release"
)

// Platform returns the asset key used by the update manifest.
func Platform() string {
	switch runtime.GOOS {
	case "windows":
		return "windows-" + runtime.GOARCH
	case "linux":
		if runtime.GOARCH == "arm" {
			// The manifest publishes the armv7 build as the generic ARM asset.
			return "linux-armv7"
		}
		return "linux-" + runtime.GOARCH
	case "android":
		return "android-" + runtime.GOARCH
	default:
		return runtime.GOOS + "-" + runtime.GOARCH
	}
}

// Display returns a short human-readable version string.
func Display() string {
	v := strings.TrimSpace(Version)
	if v == "" {
		v = "dev"
	}
	channel := strings.TrimSpace(Channel)
	switch {
	case channel == "" || strings.EqualFold(channel, "stable"):
		return strings.TrimPrefix(v, "v")
	case strings.EqualFold(channel, "release"):
		return "release v" + strings.TrimPrefix(v, "v")
	default:
		return strings.TrimPrefix(v, "v") + " (" + channel + ")"
	}
}

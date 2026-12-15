package version

import "testing"

func TestDisplayReleaseAndPrerelease(t *testing.T) {
	oldVersion, oldChannel := Version, Channel
	defer func() {
		Version, Channel = oldVersion, oldChannel
	}()

	Version, Channel = "1.0.3", "release"
	if got := Display(); got != "release v1.0.3" {
		t.Fatalf("release display = %q", got)
	}
	Version, Channel = "v1.0.3", "release"
	if got := Display(); got != "release v1.0.3" {
		t.Fatalf("v-prefixed release display = %q", got)
	}
	Version, Channel = "1.0.3", "pre-release"
	if got := Display(); got != "1.0.3 (pre-release)" {
		t.Fatalf("pre-release display = %q", got)
	}
	Version, Channel = "1.0.3", "stable"
	if got := Display(); got != "1.0.3" {
		t.Fatalf("stable display = %q", got)
	}
}

#!/usr/bin/env bash
# Builds static BookTorr binaries for Linux.
#
# Usage:
#   scripts/build-linux.sh              # amd64 + arm64
#   scripts/build-linux.sh armv7        # additional 32-bit ARM (Raspberry Pi 2/Zero 2)
#
# CGO is disabled on purpose: modernc.org/sqlite and the BitTorrent stack are
# pure Go, so the result runs on any glibc/musl distro without extra packages.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

dist="${DIST_DIR:-$root/dist}"
mkdir -p "$dist"

tags=(-tags fts5)
ldflags=(-ldflags "-s -w")

build() {
    local goarch="$1" goarm="${2:-}" out="$3"
    echo "building $out (GOARCH=$goarch${goarm:+ GOARM=$goarm})"
    CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" GOARM="${goarm:-}" \
        go build "${tags[@]}" -trimpath "${ldflags[@]}" -o "$dist/$out" ./cmd/booktorr
}

build amd64 "" booktorr-linux-amd64
build arm64 "" booktorr-linux-arm64

for target in "$@"; do
    case "$target" in
        armv7) build arm 7 booktorr-linux-armv7 ;;
        armv6) build arm 6 booktorr-linux-armv6 ;;
        *)
            echo "unknown target: $target" >&2
            exit 2
            ;;
    esac
done

echo
ls -l "$dist"/booktorr-linux-*

































































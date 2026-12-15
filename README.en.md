<div align="center">

<img src="web/static/logo.png" alt="BookTorr Logo" width="96" height="96" />

# BookTorr

Go (SQLite FTS5) · React & Gravity UI · OPDS · MCP · Android APK

[![Release](https://img.shields.io/github/v/release/Dift45445/BookTorr?style=flat-square&color=1E4ED8)](https://github.com/Dift45445/BookTorr/releases/latest)
[![License](https://img.shields.io/badge/license-MIT-18BC8E?style=flat-square)](LICENSE)
[![Go](https://img.shields.io/badge/Go-SQLite%20FTS5-1299C7?style=flat-square)](https://go.dev/)
<a href="https://github.com/gravity-ui"><img src="https://img.shields.io/badge/UI-Gravity%20UI-1E4ED8?style=flat-square" alt="Gravity UI" /></a>
<a href="https://t.me/booktorrent"><img src="https://img.shields.io/badge/Telegram-@booktorrent-26A5E4?style=flat-square&logo=telegram&logoColor=white" alt="Telegram" /></a>
[![Platform](https://img.shields.io/badge/Platform-Windows%20%7C%20Linux%20%7C%20Android-4A6896?style=flat-square)](https://github.com/Dift45445/BookTorr)

<a href="README.md">Русский</a> · <strong>English</strong>

</div>

BookTorr — self-hosted platform that turns e-book and audiobook torrents into a ready-to-use local library — serving added torrent libraries over OPDS, selective book extraction from large archives without full downloads, on-the-fly audiobook streaming, headless mode, MCP support, cross-platform builds for Windows, Linux, and Android.

Simply add a .torrent file of any book library or collection — BookTorr indexes its contents and immediately serves it over OPDS, a web catalog, and MCP. Individual books are fetched on demand straight into e-readers and reading apps without downloading the whole torrent, while audiobooks stream directly to preferred external media players. Running fully locally with no third-party servers, it enables AI-agent automation and deploys across devices — from smartphones and desktops to x64 and ARM home servers.

## Features

- **Catalog & Fast Search** — works with torrent releases, FB2/EPUB files, and INPX indexes. Full-text search (SQLite FTS5) with filters by genre, language, year, format and rating, saved presets and shareable search URLs; series collections with cards.
- **Collections & Cycles** — series collections in the catalog, fetching missing books in a cycle, separating translations and editions, and a single "Add collection" action that also creates a shelf collection.
- **My Shelf** — search across books, annotations and notes, grid/list views, sorting, grouping and long-press drag ordering, regular and smart collections, detailed book cards, and LiveLib CSV import.
- **Audiobooks** — stream audio directly from torrents and local folders without downloading the entire archive first.
- **OPDS Catalog** — built-in `/opds` endpoint for e-readers and reading apps (KOReader, Cool Reader, FBReader, etc.).
- **MCP Server for AI Agents** — read-only library access via HTTP SSE (`/api/mcp`) or stdio (`booktorr -mcp`) for searching, browsing, inspecting metadata/TOC, and reading chapters. A setup guide is downloadable from the web UI and included in [`MCP_GUIDE.md`](MCP_GUIDE.md).
- **App Updates** — check GitHub Releases, view release notes and install only with user confirmation; books, database, cache and settings are preserved.
- **Adaptive UI** — clean interface built with React and Gravity UI for desktop and mobile, with automatic E-Ink display optimization.
- **Android** — standalone app with the Go server embedded: the local server runs only while the app is open by default, background mode is optional, and downloaded books are kept in `Downloads/BookTorr`.

## Quick Start

Get the artifacts from [Releases](https://github.com/Dift45445/BookTorr/releases/latest):

| Platform | File |
|---|---|
| Windows | `booktorr.exe` |
| Linux amd64 | `booktorr-linux-amd64` |
| Linux arm64 | `booktorr-linux-arm64` |
| Linux armv7 (Pi) | `booktorr-linux-armv7` |
| Linux arm (ARMv6) | `booktorr-linux-arm` |
| Android | `booktorr.apk` |

```bash
booktorr.exe -dir C:\data\booktorr -port 8090      # Windows
./booktorr-linux-amd64 -dir /opt/booktorr/data -port 8090   # Linux
```

Open `http://localhost:8090` — catalog, shelf and OPDS are ready. The Android APK ships with the Go server embedded, so the phone becomes a standalone library.

## Command-line flags

| Flag | Default | Description |
| --- | --- | --- |
| `-port` | `8090` | HTTP port for Web UI and API |
| `-host` | `0.0.0.0` | HTTP server interface (accessible from phone and e-reader on LAN) |
| `-addr` | — | Full `host:port` address; overrides `-host`/`-port` |
| `-dir` | `./data` | Data directory (database, cache, shelf, indexes) |
| `-cache-dir` | — | Separate torrent cache directory (default `<dir>/torrent_cache`) |
| `-bt-port` | `42069` | BitTorrent port; `0` — random |
| `-upnp` | `false` | Try UPnP/NAT-PMP port mapping (many routers respond with an error) |
| `-upload-limit` | `0` | Max upload/seeding rate in KiB/s; `0` — unlimited |
| `-open-browser` | `true` | Open browser on start |
| `-opds-only` | `false` | OPDS catalog only without Web UI (headless; also `BOOKTORR_OPDS_ONLY=1`) |
| `-cache-mb` | `0` | Torrent cache limit in MB; `0` — keep saved value |
| `-auth` | — | Basic Auth as `user:pass`; `off` — disable |
| `-update-url` | GitHub Releases `latest.json` | Update manifest source; a mirror can be specified |
| `-mcp` | `false` | Run read-only MCP server over stdio (no HTTP) |

Examples:

```bash
./booktorr -port 9090 -dir /mnt/books/booktorr -open-browser=false
./booktorr -host 127.0.0.1          # access only from this computer
./booktorr -addr 0.0.0.0:8090 -auth reader:secret
./booktorr -opds-only -addr 0.0.0.0:8090   # OPDS only for e-readers
```

## Build from Source

Requires Go 1.25+ and Node.js to build the frontend.

```bash
# 1) frontend: Vite -> web/static (embedded into the binary via go:embed)
cd frontend && npm ci && npm run build && cd ..

# 2) server
go build -tags fts5 -trimpath -ldflags "-s -w" -o dist/booktorr ./cmd/booktorr
```

- Full release build: `powershell -File scripts/build-release.ps1` (Windows, Linux, signed Android APK, SHA-256; pass `-Offline` to work without network).
- Android APK: `powershell -File scripts/build-apk.ps1` (needs `$env:ANDROID_HOME` and `$env:JAVA_HOME`, JDK 17; uses the release keystore when `android/keystore.properties` exists).
- Linux binaries: `powershell -File scripts/build-linux.ps1` / `scripts/build-linux.sh`.
- Quick Go binaries build: `scripts/build-all.bat` (uses `%GOEXE%` or `go` from PATH).

## License

MIT — see [`LICENSE`](LICENSE).

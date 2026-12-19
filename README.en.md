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

BookTorr is a cozy home library for e-books and audiobooks that runs right where you are — on your computer, Raspberry Pi, phone or tablet. Add a book torrent and BookTorr will parse it, organize your catalog and let you read and listen in one app, with no third-party servers or clouds.

No manual unpacking and no waiting for a full download: the book you need is fetched on demand, audiobooks start instantly, and the built-in reader and player make the library comfortable every day. Want to use several devices? Just scan your local network and open the shared library from a phone, tablet or another computer.

## Features

### 📚 Catalog & Search
- **Smart search** — find books by title, author, series and genre; filter by language, year, format and rating, save queries and browse the catalog with ease.
- **Collections & cycles** — collect whole series, fetch missing books and keep editions and translations neatly separated.
- **Living catalog** — beautiful cards with covers, descriptions and detailed book info; switch between grid and list views and pick the download format you need.
- **Only what matters** — All / Text / Audio filter, proper search for titles with accents and quick access to favorites.

### 📖 Built-in Book Reader
- **All BookTorr formats** — FB2, EPUB, PDF, DjVu, TXT, RTF, MOBI and AZW3/KF8 open right inside the app.
- **Reading comfort** — light, sepia, dark and E-Ink themes; font family, size, spacing, margins, page width, columns and Paginated / Scrolled modes.
- **Easy navigation** — table of contents, in-book search with highlights, chapter and page navigation, progress slider.
- **Never lose your place** — the reader remembers the exact position in every book and syncs reading progress with the library.
- **PDF & DjVu** — Fit width and Fit page modes, zoom and lazy page loading.
- **FB2 → EPUB** — one-click conversion for downloads and external readers.

### 🎧 Audiobooks
- **BookTorr Player** — lightweight built-in player enabled by default: compact bar and fullscreen mode, cover, chapters and large comfortable controls.
- **Full control** — pause, ±15/30 second skip, 0.5–3× speed, sleep timer and chapter navigation.
- **Remembers your place** — chapter, time and progress are saved for every book; shelf cards show a beautiful wave progress and the button switches to “Playing”.
- **Offline & background** — download full audiobooks and listen in the background on Android with lock-screen controls; external players are still available.

### 🗂️ My Shelf
- **Your own order** — grid and list views, sorting, grouping, shelf search and long-press drag ordering, regular and smart collections.
- **Custom covers** — upload your own cover for a book or audiobook and see it update across the shelf, catalog and player instantly.
- **Custom folders** — choose where books, audio and covers are stored; BookTorr moves existing files and updates paths automatically.
- **Reading history import** — add your LiveLib reading list to the shelf in one import.

### 🌐 Local Network
- **One server — all devices** — run BookTorr on a computer or Raspberry Pi and open the library from a phone, tablet or another PC.
- **Server discovery** — open Settings, tap Scan network, pick a discovered BookTorr and connect; if authorization is enabled, enter your login and password.
- **Host & client** — a new device starts as a host; after connecting to another server it automatically becomes a client. The “Local server (host)” toggle is always at hand.
- **Shared together** — the host sees how many clients are connected, while a client device shows settings, speed, memory and shelf data from the connected server.

### 📱 Android & Interface
- **Android app** — a full library in your pocket: built-in player and reader, background downloads, books saved to `Downloads/BookTorr`.
- **Modern design** — clean adaptive interface for desktop and mobile, large controls and bottom sheets on phones.
- **E-Ink mode** — the interface automatically adapts to e-readers.

### 🔌 Integrations & Updates
- **OPDS** — connect third-party reading apps (KOReader, Cool Reader, FBReader and more).
- **MCP for AI assistants** — search and read library books via MCP; the guide is included in [`MCP_GUIDE.md`](MCP_GUIDE.md).
- **Auto-updates** — built-in update checks and installation only with your confirmation; books, settings and shelf stay intact.
- **Cross-platform** — Windows, Linux (including Raspberry Pi) and Android.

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

### Local Network

By default BookTorr runs as a LAN host and answers discovery probes (UDP 8097). On another device open **Settings → Connection → BookTorr servers on the local network → Scan network** and pick the discovered server; if authorization is enabled on it, enter the login and password. The connecting device automatically stops being a host and becomes a client, while the host keeps host mode and shows the number of connected clients in settings and in the console line `Подключено клиентов: N`. In client mode settings, speed test, RAM, disk and shelf data belong to the connected host; in self-host mode they belong to the device itself. Disable the host manually with the “Local server (host)” toggle or `-host 127.0.0.1`.

## Command-line flags

| Flag | Default | Description |
| --- | --- | --- |
| `-port` | `8090` | HTTP port for Web UI and API |
| `-host` | `0.0.0.0` | HTTP server interface (LAN host by default; `127.0.0.1` disables host and discovery) |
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

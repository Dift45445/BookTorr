<div align="center">

<img src="web/static/logo.png" alt="Логотип BookTorr" width="96" height="96" />

# BookTorr

Go (SQLite FTS5) · React & Gravity UI · OPDS · MCP · Android APK

[![Release](https://img.shields.io/github/v/release/Dift45445/BookTorr?style=flat-square&color=1E4ED8)](https://github.com/Dift45445/BookTorr/releases/latest)
[![License](https://img.shields.io/badge/license-AGPLv3-18BC8E?style=flat-square)](LICENSE)
[![Go](https://img.shields.io/badge/Go-SQLite%20FTS5-1299C7?style=flat-square)](https://go.dev/)
<a href="https://github.com/gravity-ui"><img src="https://img.shields.io/badge/UI-Gravity%20UI-1E4ED8?style=flat-square" alt="Gravity UI" /></a>
<a href="https://t.me/booktorrent"><img src="https://img.shields.io/badge/Telegram-@booktorrent-26A5E4?style=flat-square&logo=telegram&logoColor=white" alt="Telegram" /></a>
[![Platform](https://img.shields.io/badge/Platform-Windows%20%7C%20Linux%20%7C%20Android-4A6896?style=flat-square)](https://github.com/Dift45445/BookTorr)

<strong>Русский</strong> · <a href="README.en.md">English</a>

</div>

BookTorr — self-hosted платформа, превращающая .torrent-раздачи с электронными и аудиокнигами в готовую локальную библиотеку — раздача добавленных книжных торрентов по протоколу OPDS, выборочное извлечение отдельных книг из больших архивов без полной загрузки, потоковое воспроизведение аудиокниг без скачивания, режим работы без интерфейса, поддержка MCP, кроссплатформенность (Windows, Linux, Android).

Достаточно добавить .torrent-файл библиотеки или книжной подборки — BookTorr проиндексирует содержимое и сразу начнёт отдавать её по OPDS, в веб-каталоге и через MCP. Отдельные книги вытягиваются по запросу прямо в читалки и электронные книги без скачивания всей раздачи, а аудиокниги запускаются потоково в выбранных внешних плеерах. Приложение работает полностью локально без сторонних серверов, подходит для автоматизации через ИИ-агентов и разворачивается на любых устройствах — от смартфонов и ПК до домашних серверов (x64 и ARM).

## Возможности

- **Каталог и быстрый поиск** — работа с торрент-раздачами, файлами FB2/EPUB и базами INPX. Полнотекстовый поиск (SQLite FTS5) мгновенно находит книги по названию, автору, серии, жанру или тексту.
- **Аудиокниги** — потоковое воспроизведение напрямую из торрентов и локальных папок без скачивания всей раздачи целиком.
- **Моя полка** — избранное, любимые авторы и прогресс чтения. Обложки извлекаются локально при первом открытии и кэшируются без фоновой нагрузки.
- **OPDS-каталог** — встроенный `/opds` для подключения читалок (KOReader, Cool Reader, FBReader и др.).
- **MCP-сервер для ИИ-агентов** — доступ к библиотеке в режиме чтения по HTTP SSE (`/api/mcp`) и stdio (`booktorr -mcp`): поиск, обзор каталога, метаданные, оглавление и чтение глав. Готовая инструкция по подключению скачивается прямо из веб-интерфейса и лежит в [`MCP_GUIDE.md`](MCP_GUIDE.md).
- **Адаптивный интерфейс** — минималистичный UI на React и Gravity UI для ПК и смартфонов с автоматической оптимизацией под экраны E-Ink.

## Быстрый старт

Возьмите артефакты из [Releases](https://github.com/Dift45445/BookTorr/releases/latest):

| Платформа | Файл |
|---|---|
| Windows | `booktorr.exe` |
| Linux amd64 | `booktorr-linux-amd64` |
| Linux arm64 | `booktorr-linux-arm64` |
| Linux armv7 (Pi) | `booktorr-linux-armv7` |
| Android | `booktorr.apk` |

```bash
booktorr.exe -dir C:\data\booktorr -port 8090      # Windows
./booktorr-linux-amd64 -dir /opt/booktorr/data -port 8090   # Linux
```

Откройте `http://localhost:8090` — каталог, полка и OPDS готовы. Android APK идёт со встроенным Go-сервером, телефон становится самостоятельной библиотекой.

## Флаги запуска

| Флаг | По умолчанию | Описание |
| --- | --- | --- |
| `-port` | `8090` | HTTP-порт Web UI и API |
| `-host` | `0.0.0.0` | Интерфейс HTTP-сервера (доступен с телефона и читалки в LAN) |
| `-addr` | — | Адрес `host:port` целиком; перекрывает `-host`/`-port` |
| `-dir` | `./data` | Каталог данных (БД, кэш, полка, индексы) |
| `-bt-port` | `42069` | Порт BitTorrent; `0` — случайный |
| `-upnp` | `false` | Пробовать UPnP/NAT-PMP-проброс порта (многие роутеры отвечают ошибкой) |
| `-open-browser` | `true` | Открывать браузер при старте |
| `-opds-only` | `false` | Только OPDS-каталог без Web UI (headless; также `BOOKTORR_OPDS_ONLY=1`) |
| `-cache-mb` | `0` | Лимит кэша торрентов в МБ; `0` — оставить сохранённое значение |
| `-auth` | — | Basic Auth как `user:pass`; `off` — выключить |
| `-update-url` | GitHub Releases `latest.json` | Источник манифеста обновлений; можно указать зеркало |
| `-mcp` | `false` | Запустить read-only MCP-сервер в режиме stdio (без HTTP) |

Примеры:

```bash
./booktorr -port 9090 -dir /mnt/books/booktorr -open-browser=false
./booktorr -host 127.0.0.1          # доступ только с этого компьютера
./booktorr -addr 0.0.0.0:8090 -auth reader:secret
./booktorr -opds-only -addr 0.0.0.0:8090   # только OPDS для читалки
```

## Сборка из исходников

```bash
# 1) фронтенд: Vite -> web/static (эмбедится в бинарник через go:embed)
cd frontend && npm ci && npm run build && cd ..

# 2) сервер
go build -tags fts5 -trimpath -ldflags "-s -w" -o dist/booktorr ./cmd/booktorr
```

- Android APK: `powershell -File scripts/build-apk.ps1` (нужны `$env:ANDROID_HOME` и `$env:JAVA_HOME`, JDK 17).
- Linux-бинарники: `powershell -File scripts/build-linux.ps1` / `scripts/build-linux.sh`.
- Все сборки: `scripts/build-all.bat` (`%GOEXE%`, fallback `go`).

## Лицензия

GNU AGPLv3 — см. [`LICENSE`](LICENSE).

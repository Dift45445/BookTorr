<div align="center">

<img src="web/static/logo.png" alt="Логотип BookTorr" width="96" height="96" />

# BookTorr

Go (SQLite FTS5) · React & Gravity UI · OPDS · MCP · Android APK

[![Release](https://img.shields.io/github/v/release/Dift45445/BookTorr?style=flat-square&color=1E4ED8)](https://github.com/Dift45445/BookTorr/releases/latest)
[![License](https://img.shields.io/badge/license-MIT-18BC8E?style=flat-square)](LICENSE)
[![Go](https://img.shields.io/badge/Go-SQLite%20FTS5-1299C7?style=flat-square)](https://go.dev/)
<a href="https://github.com/gravity-ui"><img src="https://img.shields.io/badge/UI-Gravity%20UI-1E4ED8?style=flat-square" alt="Gravity UI" /></a>
<a href="https://t.me/booktorrent"><img src="https://img.shields.io/badge/Telegram-@booktorrent-26A5E4?style=flat-square&logo=telegram&logoColor=white" alt="Telegram" /></a>
[![Platform](https://img.shields.io/badge/Platform-Windows%20%7C%20Linux%20%7C%20Android-4A6896?style=flat-square)](https://github.com/Dift45445/BookTorr)

<strong>Русский</strong> · <a href="README.en.md">English</a>

</div>

BookTorr — self-hosted платформа, превращающая .torrent-раздачи с электронными и аудиокнигами в готовую локальную библиотеку — раздача добавленных книжных торрентов по протоколу OPDS, выборочное извлечение отдельных книг из больших архивов без полной загрузки, потоковое воспроизведение аудиокниг без скачивания, режим работы без интерфейса, поддержка MCP, кроссплатформенность (Windows, Linux, Android).

Достаточно добавить .torrent-файл библиотеки или книжной подборки — BookTorr проиндексирует содержимое и сразу начнёт отдавать её по OPDS, в веб-каталоге и через MCP. Отдельные книги вытягиваются по запросу прямо в читалки и электронные книги без скачивания всей раздачи, а аудиокниги запускаются потоково в выбранных внешних плеерах. Приложение работает полностью локально без сторонних серверов, подходит для автоматизации через ИИ-агентов и разворачивается на любых устройствах — от смартфонов и ПК до домашних серверов (x64 и ARM).

## Возможности

- **Каталог и быстрый поиск** — работа с торрент-раздачами, файлами FB2/EPUB и базами INPX. Полнотекстовый поиск (SQLite FTS5) с фильтрами по жанру, языку, году, формату и рейтингу, пресетами и сохранением поиска в ссылке; коллекции серий с карточками.
- **Коллекции и циклы** — коллекции серий в каталоге, загрузка недостающих книг цикла, разделение переводов и изданий, единая кнопка «Добавить коллекцию» с созданием коллекции на полке.
- **Моя полка** — поиск по книгам, аннотациям и заметкам, плитки/список, сортировки, группировки и ручной порядок перетаскиванием, обычные и умные коллекции, подробная карточка книги, импорт прочитанного из LiveLib CSV.
- **Аудиокниги** — потоковое воспроизведение напрямую из торрентов и локальных папок без скачивания всей раздачи целиком.
- **OPDS-каталог** — встроенный `/opds` для подключения читалок (KOReader, Cool Reader, FBReader и др.).
- **MCP-сервер для ИИ-агентов** — доступ к библиотеке в режиме чтения по HTTP SSE (`/api/mcp`) и stdio (`booktorr -mcp`): поиск, обзор каталога, метаданные, оглавление и чтение глав. Готовая инструкция по подключению скачивается прямо из веб-интерфейса и лежит в [`MCP_GUIDE.md`](MCP_GUIDE.md).
- **Обновления приложения** — проверка GitHub Releases, просмотр списка изменений и установка только с подтверждением пользователя; книги, база, кэш и настройки не затрагиваются.
- **Адаптивный интерфейс** — минималистичный UI на React и Gravity UI для ПК и смартфонов с автоматической оптимизацией под экраны E-Ink.
- **Android** — отдельное приложение со встроенным Go-сервером: локальный сервер по умолчанию работает только при открытом приложении, фоновый режим включается в настройках, скачанные книги сохраняются в `Downloads/BookTorr`.

## Быстрый старт

Возьмите артефакты из [Releases](https://github.com/Dift45445/BookTorr/releases/latest):

| Платформа | Файл |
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

Откройте `http://localhost:8090` — каталог, полка и OPDS готовы. Android APK идёт со встроенным Go-сервером, телефон становится самостоятельной библиотекой.

## Флаги запуска

| Флаг | По умолчанию | Описание |
| --- | --- | --- |
| `-port` | `8090` | HTTP-порт Web UI и API |
| `-host` | `0.0.0.0` | Интерфейс HTTP-сервера (доступен с телефона и читалки в LAN) |
| `-addr` | — | Адрес `host:port` целиком; перекрывает `-host`/`-port` |
| `-dir` | `./data` | Каталог данных (БД, кэш, полка, индексы) |
| `-cache-dir` | — | Отдельный каталог torrent-кэша (по умолчанию `<dir>/torrent_cache`) |
| `-bt-port` | `42069` | Порт BitTorrent; `0` — случайный |
| `-upnp` | `false` | Пробовать UPnP/NAT-PMP-проброс порта (многие роутеры отвечают ошибкой) |
| `-upload-limit` | `0` | Максимальная скорость отдачи/сидирования в КиБ/с; `0` — без ограничения |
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

Нужен Go 1.25+ и Node.js для сборки фронтенда.

```bash
# 1) фронтенд: Vite -> web/static (эмбедится в бинарник через go:embed)
cd frontend && npm ci && npm run build && cd ..

# 2) сервер
go build -tags fts5 -trimpath -ldflags "-s -w" -o dist/booktorr ./cmd/booktorr
```

- Полная релизная сборка: `powershell -File scripts/build-release.ps1` (Windows, Linux, Android APK с релизной подписью, SHA-256; флаг `-Offline` — без сети).
- Android APK: `powershell -File scripts/build-apk.ps1` (нужны `$env:ANDROID_HOME` и `$env:JAVA_HOME`, JDK 17; при наличии `android/keystore.properties` собирается подписанный release APK).
- Linux-бинарники: `powershell -File scripts/build-linux.ps1` / `scripts/build-linux.sh`.
- Быстрая сборка Go-бинарников: `scripts/build-all.bat` (использует `%GOEXE%` или `go` из PATH).

## Лицензия

MIT — см. [`LICENSE`](LICENSE).

# Подключение BookTorr к MCP-клиентам

BookTorr предоставляет read-only MCP-сервер с пятью инструментами:

| Инструмент | Назначение |
| --- | --- |
| `search_books` | Поиск по каталогу с фильтрами и источниками |
| `browse_catalog` | Жанры, авторы, серии, языки и раздачи в контексте торрента |
| `get_book_metadata` | Метаданные, аннотация и наличие обложки; при необходимости книга скачивается на полку |
| `get_book_toc` | Оглавление FB2/EPUB |
| `read_book_chapter` | Текст главы по номеру или названию |

Есть два транспорта:

- **stdio** — клиент сам запускает `booktorr -mcp` и общается JSON-RPC через stdin/stdout.
- **HTTP SSE** — инструменты доступны по `/api/mcp`, пока запущен обычный веб-сервер BookTorr.

## Пути и предварительные условия

Windows:

- бинарник: `C:\BookTorr\dist\booktorr.exe`
- данные: `C:\BookTorr\dist\data`
- веб-интерфейс: `http://127.0.0.1:8090`

Linux:

- бинарник: `/opt/booktorr/booktorr`
- данные: `/opt/booktorr/data`
- веб-интерфейс: `http://127.0.0.1:8090`

В JSON-конфигах Windows пути записываются с двойными обратными слэшами: `C:\\BookTorr\\...`. Команда и `-dir` должны быть абсолютными.

## Claude Desktop

Claude Desktop лучше подключать через stdio. Конфиг находится здесь:

- Windows: `%APPDATA%\Claude\claude_desktop_config.json`
- macOS: `~/Library/Application Support/Claude/claude_desktop_config.json`

Добавьте сервер:

```json
{
  "mcpServers": {
    "booktorr": {
      "command": "C:\\BookTorr\\dist\\booktorr.exe",
      "args": [
        "-mcp",
        "-dir",
        "C:\\BookTorr\\dist\\data",
        "-bt-port",
        "0"
      ]
    }
  }
}
```

Для Linux:

```json
{
  "mcpServers": {
    "booktorr": {
      "command": "/opt/booktorr/booktorr",
      "args": ["-mcp", "-dir", "/opt/booktorr/data", "-bt-port", "0"]
    }
  }
}
```

Полностью закройте Claude Desktop, включая значок в системном трее, и запустите снова. В новом чате нажмите кнопку инструментов и проверьте, что появился сервер `booktorr`.

Для HTTP-транспорта используйте раздел **Settings → Connectors → Add custom connector** и укажите URL `http://127.0.0.1:8090/api/mcp`, если ваша версия Claude Desktop поддерживает remote MCP. JSON-поле `url` в `claude_desktop_config.json` поддерживается не всеми версиями, поэтому stdio-конфиг выше является универсальным вариантом.

## Cursor

Глобальный конфиг: `%USERPROFILE%\.cursor\mcp.json`.  
Проектный конфиг: `.cursor/mcp.json` в корне проекта.

Stdio-вариант:

```json
{
  "mcpServers": {
    "booktorr": {
      "command": "C:\\BookTorr\\dist\\booktorr.exe",
      "args": [
        "-mcp",
        "-dir",
        "C:\\BookTorr\\dist\\data",
        "-bt-port",
        "0"
      ]
    }
  }
}
```

HTTP-вариант, если BookTorr уже запущен на порту 8090:

```json
{
  "mcpServers": {
    "booktorr": {
      "url": "http://127.0.0.1:8090/api/mcp"
    }
  }
}
```

После сохранения выполните **Reload Window** или перезапустите Cursor. Сервер появится в списке MCP-инструментов.

## OpenCode CLI

OpenCode читает `opencode.json` из проекта или глобальный
`~/.config/opencode/opencode.json`. После изменения конфига OpenCode нужно
полностью перезапустить: конфигурация загружается один раз при старте.

Stdio-вариант:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "booktorr": {
      "type": "local",
      "command": [
        "C:\\BookTorr\\dist\\booktorr.exe",
        "-mcp",
        "-dir",
        "C:\\BookTorr\\dist\\data",
        "-bt-port",
        "0"
      ],
      "enabled": true
    }
  }
}
```

HTTP-вариант:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "booktorr": {
      "type": "remote",
      "url": "http://127.0.0.1:8090/api/mcp",
      "enabled": true
    }
  }
}
```

`command` в OpenCode обязан быть массивом строк. Для Linux замените путь на
`/opt/booktorr/booktorr`, а `-dir` — на `/opt/booktorr/data`.

## HTTP SSE: ручная проверка

`/api/mcp` реализует старый HTTP+SSE транспорт MCP:

1. `GET /api/mcp` открывает поток и присылает событие `endpoint` с адресом
   сессии вида `/api/mcp?session=...`.
2. Клиент отправляет JSON-RPC через `POST` на этот адрес сессии.
3. Ответ приходит событием `message` в SSE-потоке.

Проверка списка инструментов без сессии:

```bash
curl -s -X POST http://127.0.0.1:8090/api/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

Проверка через SSE:

```bash
curl -N http://127.0.0.1:8090/api/mcp
```

Во втором терминале возьмите `session` из события `endpoint` и отправьте запрос:

```bash
curl -s -X POST "http://127.0.0.1:8090/api/mcp?session=ВАШ_ID" \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

Клиент должен поддерживать HTTP+SSE. Если клиент умеет только stdio,
используйте конфигурацию с `-mcp`.

## Проверка stdio вручную

Linux/macOS:

```bash
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}' \
  | /opt/booktorr/booktorr -mcp -dir /opt/booktorr/data -bt-port 0
```

Windows PowerShell:

```powershell
'{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}' |
  & "C:\BookTorr\dist\booktorr.exe" -mcp -dir "C:\BookTorr\dist\data" -bt-port 0
```

В stdout должен появиться JSON-ответ с `serverInfo.name = "booktorr"` и
`serverInfo.version = "1.6.0"`. Служебные сообщения пишутся в stderr.

## Примеры промтов

`search_books`:

> Найди в BookTorr 10 книг автора «Иванов» в жанре `sf`. Покажи `id`, название, формат, серию и список источников.

> Найди книги с «Пикник на обочине» в названии, формат `fb2`, и покажи первые 5 результатов.

> Найди в торренте `abcdef…` только аудиокниги на русском, отсортируй по году и покажи источники.

`search_books` принимает:

- `query`, `author`, `title`, `series`, `genre`, `lang`, `ext`, `year`, `min_rate`;
- `torrent_hash` — ограничить выдачу одной раздачей;
- `content_type` — `all`, `text` или `audio`;
- `sort` — `relevance`, `title_asc`, `year_desc`, `series_asc`;
- `limit` (до 100) и `page`.

`browse_catalog`:

> Покажи жанры в раздаче `abcdef…` с количеством книг. Затем авторов на букву «И».

> Какие серии и языки есть в этом торренте? Дай первые 20.

`browse_catalog` принимает:

- `torrent_hash` — контекст раздачи; пустое значение означает весь каталог;
- `section` — `torrents`, `genres`, `authors`, `series`, `languages` (он же `formats` для расширений);
- `prefix` — первая буква для авторов и серий;
- `query` — подстрока имени;
- `limit` (до 500).

`get_book_metadata`:

> Получи метаданные книги с `book_id` 42: аннотацию, издателя, год, ISBN, переводчиков и наличие обложки.

`get_book_toc`:

> Покажи оглавление книги 42. Если книга ещё не на полке, скачай её и затем верни список глав.

`read_book_chapter`:

> Прочитай главу 3 книги 42 и кратко перескажи её.

> Найди в книге 42 главу с названием «Пролог» и процитируй первый абзац.

## Важные ограничения

- MCP-сервер только читает каталог и книги. Добавление и удаление раздач через него недоступны.
- `get_book_metadata`, `get_book_toc` и `read_book_chapter` могут инициировать скачивание книги из торрента, если её нет на «Моей полке».
- `book_id` берётся из результата `search_books`.
- Для stdio используйте отдельный процесс BookTorr. Не запускайте одновременно веб-сервер и stdio-процесс с одним и тем же `-dir` и `-bt-port`: возможны конфликты за порт и файлы кэша. Если веб-сервер уже работает, предпочтите HTTP-транспорт.
- HTTP-эндпоинт не имеет авторизации. Не открывайте порт 8090 в интернет; для локальной работы используйте `-host 127.0.0.1`.
- Если клиент не видит инструменты, проверьте `tools/list`, путь к бинарнику, абсолютный `-dir` и перезапустите клиент.

## Диагностика

```bash
# Сервер и база доступны
curl http://127.0.0.1:8090/api/health

# Список инструментов по HTTP
curl -s -X POST http://127.0.0.1:8090/api/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

Если stdio-клиент показывает пустой список, запустите бинарник вручную командой
из раздела «Проверка stdio» и убедитесь, что в stdout нет логов, а в stderr нет
ошибок открытия базы или порта.

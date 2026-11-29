import React, {useMemo, useState} from 'react';
import {Box, Button, Card, ClipboardButton, Flex, Label, SegmentedRadioGroup, Text} from '@gravity-ui/uikit';
import {FileArrowDown, LogoMcp} from '@gravity-ui/icons';

const MCP_PATH = '/api/mcp';
const GUIDE_FILENAME = 'booktorr-mcp-guide.md';

const TOOLS = [
  {
    name: 'search_books',
    params: 'query · author · title · series · genre · lang · ext · year · min_rate · limit · page · torrent_hash · content_type · sort',
    description: 'Поиск по каталогу BookTorr: возвращает уникальные карточки книг с доступными источниками.',
  },
  {
    name: 'browse_catalog',
    params: 'torrent_hash · section (torrents|genres|authors|series|languages) · prefix · query · limit',
    description: 'Просмотр фасетов каталога (торренты, жанры, авторы, серии, языки) в рамках одного торрента.',
  },
  {
    name: 'get_book_metadata',
    params: 'book_id (обязательный)',
    description: 'Полные метаданные и аннотация книги; при необходимости докачивает файл из лучшего источника.',
  },
  {
    name: 'get_book_toc',
    params: 'book_id (обязательный)',
    description: 'Оглавление книги: список глав с их номерами и заголовками.',
  },
  {
    name: 'read_book_chapter',
    params: 'book_id (обязательный) · chapter (номер) · title (заголовок)',
    description: 'Текст главы по 1-based индексу или по заголовку.',
  },
] as const;

const TEMPLATE_LABELS = {
  json: 'OpenCode / JSON',
  claude: 'Claude / Cursor',
  python: 'Python',
  curl: 'cURL',
} as const;

type TemplateKey = keyof typeof TEMPLATE_LABELS;

function buildJsonTemplate(origin: string) {
  return JSON.stringify(
    {
      mcpServers: {
        booktorr: {
          url: origin + MCP_PATH,
          transport: 'sse',
        },
      },
    },
    null,
    2,
  );
}

function buildClaudeTemplate(origin: string) {
  return JSON.stringify(
    {
      mcpServers: {
        booktorr: {
          command: 'npx',
          args: ['-y', 'mcp-remote', origin + MCP_PATH],
        },
      },
    },
    null,
    2,
  );
}

function buildPythonTemplate(origin: string) {
  return `import json, urllib.request

url = "${origin + MCP_PATH}"
body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                   "params": {"name": "search_books", "arguments": {"query": "pushkin", "limit": 5}}}).encode()

req = urllib.request.Request(url, data=body, headers={"Content-Type": "application/json"})
with urllib.request.urlopen(req) as resp:
    print(resp.read().decode())`;
}

function buildCurlTemplate(origin: string) {
  return `curl -s -X POST ${origin + MCP_PATH} \\
  -H 'Content-Type: application/json' \\
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_books","arguments":{"query":"pushkin","limit":5}}}'`;
}

function buildAgentGuideMarkdown(origin: string): string {
  const url = origin + MCP_PATH;
  const lines: string[] = [];

  lines.push('# BookTorr MCP — инструкция для ИИ-агента');
  lines.push('');
  lines.push('Назначение: MCP-сервер BookTorr связывает локальную библиотеку BookTorr с ИИ-агентами');
  lines.push('(OpenCode, Cursor, Claude Desktop и другими) по протоколу MCP `2024-11-05`.');
  lines.push('Сервер работает в двух транспортах: HTTP SSE по адресу ниже и stdio через команду');
  lines.push('`booktorr -mcp` (newline-delimited JSON-RPC). Авторизация не требуется — сервер отдаёт');
  lines.push('инструменты без токена (read-only).');
  lines.push('');
  lines.push('## Параметры подключения');
  lines.push('');
  lines.push('- URL: `' + url + '`');
  lines.push('- Транспорт: HTTP SSE (GET = SSE-поток `event: endpoint` → POST `/api/mcp?session=<id>`)');
  lines.push('  и stdio (`booktorr -mcp`).');
  lines.push('- Протокол: `2024-11-05`.');
  lines.push('- Авторизация: отсутствует (без токена/заголовка).');
  lines.push('- Server info: `booktorr` v`1.6.0`.');
  lines.push('');
  lines.push('## Пошаговая инструкция для ИИ-агента');
  lines.push('');
  lines.push('1. Убедитесь, что сервер BookTorr запущен и доступен по `' + origin + '`.');
  lines.push('2. Скачайте этот файл и передайте его своему агенту (OpenCode, Cursor, Claude) —');
  lines.push('   агент сам настроит подключение по блоку ниже.');
  lines.push('3. Попробуйте запрос к библиотеке: `search_books` с `{"query":"pushkin","limit":5}`.');
  lines.push('');
  lines.push('### Готовый конфиг для OpenCode / JSON-клиентов');
  lines.push('');
  lines.push('```json');
  lines.push(buildJsonTemplate(origin));
  lines.push('```');
  lines.push('');
  lines.push('### Готовый конфиг для Claude Desktop / Cursor');
  lines.push('');
  lines.push('```json');
  lines.push(buildClaudeTemplate(origin));
  lines.push('```');
  lines.push('');
  lines.push('### Пример вызова (Python)');
  lines.push('');
  lines.push('```python');
  lines.push(buildPythonTemplate(origin));
  lines.push('```');
  lines.push('');
  lines.push('### Проверка через cURL');
  lines.push('');
  lines.push('```bash');
  lines.push(buildCurlTemplate(origin));
  lines.push('```');
  lines.push('');
  lines.push('## Справочник инструментов');
  lines.push('');
  for (const t of TOOLS) {
    lines.push('### `' + t.name + '`');
    lines.push('');
    lines.push('- Параметры: ' + t.params);
    lines.push('- Описание: ' + t.description);
    lines.push('');
    lines.push('Пример вызова:');
    lines.push('');
    lines.push('```json');
    lines.push(JSON.stringify(
      {jsonrpc: '2.0', id: 1, method: 'tools/call', params: {name: t.name, arguments: {query: 'pushkin', limit: 5}}},
      null,
      2,
    ));
    lines.push('```');
    lines.push('');
  }
  lines.push('## Команда проверки');
  lines.push('');
  lines.push('```bash');
  lines.push(buildCurlTemplate(origin));
  lines.push('```');
  lines.push('');

  return lines.join('\n');
}

export function McpPage() {
  const origin = useMemo(() => (typeof window !== 'undefined' ? window.location.origin : ''), []);
  const [template, setTemplate] = useState<TemplateKey>('json');
  const url = origin + MCP_PATH;

  const templateText = useMemo(() => {
    switch (template) {
      case 'json':
        return buildJsonTemplate(origin);
      case 'claude':
        return buildClaudeTemplate(origin);
      case 'python':
        return buildPythonTemplate(origin);
      case 'curl':
        return buildCurlTemplate(origin);
    }
  }, [origin, template]);

  const guideMarkdown = useMemo(() => buildAgentGuideMarkdown(origin), [origin]);

  const downloadGuide = () => {
    const blob = new Blob([guideMarkdown], {type: 'text/markdown;charset=utf-8'});
    const blobUrl = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = blobUrl;
    a.download = GUIDE_FILENAME;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    URL.revokeObjectURL(blobUrl);
  };

  const copyGuide = async () => {
    try {
      await navigator.clipboard.writeText(guideMarkdown);
    } catch {
      // ignore
    }
  };

  return (
    <Flex direction="column" gap="spacing-6" className="bt-page">
      {/* Шапка */}
      <Flex direction="column" gap="spacing-2">
        <Text variant="header-1">MCP-сервер BookTorr</Text>
        <Text variant="body-2" color="secondary">
          MCP связывает локальную библиотеку BookTorr с ИИ-агентами (OpenCode, Cursor, Claude):
          агент получает read-only доступ к каталогу, метаданным, оглавлению и тексту глав —
          без токена и без изменений в вашей библиотеке.
        </Text>
      </Flex>

      {/* Секция 1 — Быстрый старт */}
      <Card view="outlined">
        <Box style={{padding: 'var(--g-spacing-5)'}}>
          <Flex direction="column" gap="spacing-4">
            <Text variant="subheader-2">Инструкция для автоматического подключения</Text>
            <Text variant="body-1" color="secondary">
              Скачайте <code>{GUIDE_FILENAME}</code> и передайте его своему агенту — агент сам
              настроит подключение по готовым блокам внутри файла.
            </Text>

            <Flex gap="spacing-3" wrap>
              <Button view="action" size="l" onClick={downloadGuide} style={{flexShrink: 0}}>
                <FileArrowDown />
                {' '}Скачать инструкцию (.md)
              </Button>
              <Button view="outlined" size="l" onClick={copyGuide} style={{flexShrink: 0}}>
                Скопировать Markdown
              </Button>
            </Flex>

            <Box style={{borderTop: '1px solid var(--g-color-line-generic)'}} />

            <Flex alignItems="center" justifyContent="space-between" gap="spacing-3" wrap>
              <Flex alignItems="center" gap="spacing-2" wrap>
                <Text variant="code-inline-1" style={{flex: 1, minWidth: 0, overflowWrap: 'anywhere'}}>
                  {url}
                </Text>
                <Box style={{flexShrink: 0}}>
                  <Label theme="info">SSE / stdio</Label>
                </Box>
              </Flex>
              <ClipboardButton text={url} size="m" style={{flexShrink: 0}} />
            </Flex>
          </Flex>
        </Box>
      </Card>

      {/* Секция 2 — 3 шага */}
      <Card view="outlined">
        <Box style={{padding: 'var(--g-spacing-5)'}}>
          <Flex direction="column" gap="spacing-3">
            <Text variant="subheader-2">Как подключить за 3 шага</Text>
            <Text variant="body-1" color="secondary">1. Проверьте, что сервер BookTorr запущен и доступен по {origin}.</Text>
            <Text variant="body-1" color="secondary">2. Передайте <code>{GUIDE_FILENAME}</code> агенту или скопируйте конфиг ниже.</Text>
            <Text variant="body-1" color="secondary">3. Попробуйте запрос к библиотеке: <code>search_books</code> с 1–2 реальными примерами.</Text>
          </Flex>
        </Box>
      </Card>

      {/* Секция 3 — Конфигурации и примеры */}
      <Card view="outlined">
        <Box style={{padding: 'var(--g-spacing-5)'}}>
          <Flex direction="column" gap="spacing-4">
            <Text variant="subheader-2">Готовые конфигурации и примеры</Text>
            <SegmentedRadioGroup
              name="mcp-template"
              value={template}
              width="max"
              size="m"
              options={[
                {value: 'json', content: TEMPLATE_LABELS.json},
                {value: 'claude', content: TEMPLATE_LABELS.claude},
                {value: 'python', content: TEMPLATE_LABELS.python},
                {value: 'curl', content: TEMPLATE_LABELS.curl},
              ]}
              onUpdate={(value) => setTemplate(value as TemplateKey)}
            />

            <Box
              style={{
                background: 'var(--g-color-base-generic)',
                border: '1px solid var(--g-color-line-generic)',
                borderRadius: 'var(--g-border-radius-m)',
                overflow: 'hidden',
              }}
            >
              <Flex alignItems="center" justifyContent="space-between" style={{padding: 'var(--g-spacing-2) var(--g-spacing-3)'}}>
                <Text variant="body-2" color="secondary" style={{flexShrink: 0}}>
                  {TEMPLATE_LABELS[template]}
                </Text>
                <ClipboardButton text={templateText} size="m" hasTooltip tooltipSuccessText="Скопировано" style={{flexShrink: 0}} />
              </Flex>
              <pre
                style={{
                  margin: 0,
                  padding: 'var(--g-spacing-4)',
                  overflowX: 'auto',
                  maxWidth: '100%',
                }}
              >
                <Text variant="code-1" style={{whiteSpace: 'pre', display: 'block'}}>{templateText}</Text>
              </pre>
            </Box>
          </Flex>
        </Box>
      </Card>

      {/* Секция 4 — Возможности агента (Tools) */}
      <Flex direction="column" gap="spacing-3">
        <Text variant="header-2">Доступные инструменты</Text>
        <Card view="outlined" style={{overflow: 'hidden'}}>
          {TOOLS.map((tool, index) => (
            <Box
              key={tool.name}
              style={{
                paddingInline: 'var(--g-spacing-4)',
                paddingBlock: 'var(--g-spacing-3)',
                borderTop: index === 0 ? 'none' : '1px solid var(--g-color-line-generic)',
              }}
            >
              <Flex direction="column" gap="spacing-1">
                <Text variant="code-inline-1" style={{flexShrink: 0}}>
                  {tool.name}
                  {' — '}
                  <Text variant="body-1" color="hint" style={{display: 'inline'}}>{tool.params}</Text>
                </Text>
                <Text variant="body-1" color="secondary" style={{flex: 1, minWidth: 0}}>
                  {tool.description}
                </Text>
              </Flex>
            </Box>
          ))}
        </Card>
      </Flex>
    </Flex>
  );
}

import type {Book, BookSource, ShelfItem, Torrent} from './types';

export function fmtBytes(value: number | null | undefined): string {
  let n = Number(value) || 0;
  if (n < 1024) return n + ' Б';
  const units = ['КБ', 'МБ', 'ГБ', 'ТБ'];
  let i = -1;
  do {
    n /= 1024;
    i++;
  } while (n >= 1024 && i < units.length - 1);
  return (n >= 10 ? n.toFixed(0) : n.toFixed(1)) + ' ' + units[i];
}

export function fmtDate(value: string | null | undefined): string {
  if (!value) return '';
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return '';
  return d.toLocaleDateString('ru-RU', {day: '2-digit', month: 'short', year: 'numeric'});
}

export function plural(n: number, one: string, few: string, many: string): string {
  const mod10 = n % 10;
  const mod100 = n % 100;
  if (mod10 === 1 && mod100 !== 11) return one;
  if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return few;
  return many;
}

export function bookExt(book: Book): string {
  return String(book.ext || '')
    .replace(/^\./, '')
    .toLowerCase();
}

export function bookFormats(book: Book): string[] {
  const order: string[] = [];
  const seen = new Set<string>();
  const push = (ext: string) => {
    const e = ext.replace(/^\./, '').toLowerCase();
    if (!e || seen.has(e)) return;
    seen.add(e);
    order.push(e);
  };
  // Text formats first (the card's default is reading), audio last.
  (book.sources || []).forEach((src) => {
    if (src.ext && !isAudioExt(src.ext)) push(src.ext);
  });
  if (book.ext && !isAudioExt(book.ext)) push(book.ext);
  (book.sources || []).forEach((src) => {
    if (src.ext && isAudioExt(src.ext)) push('audio');
  });
  if (isAudioExt(book.ext)) push('audio');
  return order;
}

export function isAudioExt(ext: string): boolean {
  const clean = ext.replace(/^\./, '').toLowerCase();
  return clean === 'audio' || ['mp3', 'm4b', 'm4a', 'ogg', 'opus', 'flac'].includes(clean);
}

// bookFormatBadge is the compact catalog badge: "EPUB +2" (the count of extra
// formats beyond the first one). Audio is not a download format and is shown
// by its own "♪ Аудио" label, so it is excluded here.
export function bookFormatBadge(book: Book): string {
  const formats = bookFormats(book).filter((f) => !isAudioExt(f));
  if (formats.length === 0) return '';
  if (formats.length === 1) return formats[0].toUpperCase();
  return formats[0].toUpperCase() + ' +' + (formats.length - 1);
}

// bookDefaultSource picks the source_id the UI actions should pin: the first
// text source, or the first audio source when the card has no text formats.
export function bookDefaultSource(book: Book): number {
  const sources = book.sources || [];
  let text: BookSource | undefined;
  let audio: BookSource | undefined;
  for (const src of sources) {
    if (!src.ext) continue;
    if (isAudioExt(src.ext)) {
      if (!audio) audio = src;
    } else if (!text) {
      text = src;
    }
  }
  return (text || audio || sources[0] || {source_id: 0}).source_id;
}

// bookSourceForExt returns the physical source for a requested format. It is
// used by the collection dialog so a row-level format choice matches the file
// that will be fetched.
export function bookSourceForExt(book: Book, ext: string): number {
  const want = String(ext || '').replace(/^\./, '').toLowerCase();
  if (want) {
    const wantAudio = want === 'audio';
    for (const src of book.sources || []) {
      const current = String(src.ext || '').replace(/^\./, '').toLowerCase();
      if (wantAudio ? isAudioExt(current) : current === want) return src.source_id;
    }
  }
  return bookDefaultSource(book);
}

export function hasAudio(book: Book): boolean {
  const ext = bookExt(book);
  return !!book.has_audio || ext === 'audio' || (book.tracks || []).length > 0;
}

export function isAudioOnly(book: Book): boolean {
  return bookExt(book) === 'audio';
}

export function cleanFileName(name: string | null | undefined): string {
  const base = String(name || '').split(/[\\/]/).pop() || '';
  const dot = base.lastIndexOf('.');
  const trimmed = dot > 0 ? base.slice(0, dot) : base;
  return trimmed.length > 42 ? trimmed.slice(0, 40) + '…' : trimmed;
}

export const STATUS_LABELS: Record<string, string> = {
  PENDING: 'В очереди',
  GETTING_INFO: 'Метаданные',
  INDEXING: 'Индексация',
  INDEXED: 'Готово',
  NEEDS_EXTERNAL_INPX: 'Нужен .inpx',
  ERROR: 'Ошибка',
};

export function torrentProgress(t: Torrent): number {
  switch (t.status) {
    case 'INDEXED':
    case 'NEEDS_EXTERNAL_INPX':
      return 100;
    case 'INDEXING':
      return Math.max(4, Math.round((t.index_progress || 0) * 100));
    case 'GETTING_INFO':
      return Math.max(2, Math.round((t.progress || 0) * 100));
    case 'ERROR':
      return 100;
    default:
      return 0;
  }
}

export function offlineAudioLabel(item: ShelfItem): string {
  const status = item.audio_status || 'absent';
  if (status === 'ready') return 'Офлайн-копия готова';
  if (status === 'downloading' || status === 'queued') {
    const pct = Math.round((item.audio_progress || 0) * 100);
    return 'Загрузка аудио: ' + pct + '%';
  }
  if (status === 'error') return 'Ошибка загрузки аудио';
  return '';
}

export function seriesSuffix(book: Book): string {
  return book.series_no ? ' · кн. ' + book.series_no : '';
}

export function authorNames(authors: string): string[] {
  const text = String(authors || '').trim() || 'Автор неизвестен';
  const names = text
    .split(',')
    .map((name) => name.trim())
    .filter(Boolean);
  return names.length ? names : [text];
}

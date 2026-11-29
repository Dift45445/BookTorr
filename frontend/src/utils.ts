import type {Book, ShelfItem, Torrent} from './types';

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
  const formats = new Set<string>();
  if (book.ext) formats.add(bookExt(book));
  (book.sources || []).forEach((src) => {
    if (src.ext) formats.add(String(src.ext).replace(/^\./, '').toLowerCase());
  });
  formats.delete('');
  return Array.from(formats);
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

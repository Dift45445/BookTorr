import type {ReaderSavedPosition} from './types';

export const READER_POSITIONS_STORAGE_KEY = 'booktorr.reader.positions.v1';

type ReaderPositions = Record<string, ReaderSavedPosition>;

function readAll(): ReaderPositions {
  try {
    const raw = window.localStorage.getItem(READER_POSITIONS_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === 'object' ? (parsed as ReaderPositions) : {};
  } catch {
    return {};
  }
}

function writeAll(positions: ReaderPositions): void {
  try {
    window.localStorage.setItem(READER_POSITIONS_STORAGE_KEY, JSON.stringify(positions));
  } catch {
    // Ignore storage quota/private mode errors; progress is still synced as percent.
  }
}

export function getReaderPosition(bookId: number | string): ReaderSavedPosition | null {
  const all = readAll();
  return all[String(bookId)] || null;
}

export function saveReaderPosition(bookId: number | string, position: ReaderSavedPosition): void {
  const all = readAll();
  all[String(bookId)] = {...position, updatedAt: position.updatedAt || Date.now()};
  writeAll(all);
}

export function clearReaderPosition(bookId: number | string): void {
  const all = readAll();
  if (!(String(bookId) in all)) return;
  delete all[String(bookId)];
  writeAll(all);
}

export function readerPercentText(percent: number): string {
  if (!Number.isFinite(percent)) return '0%';
  return Math.max(0, Math.min(100, Math.round(percent))) + '%';
}

export function readerRemainingLabel(minutes?: number): string {
  if (!minutes || !Number.isFinite(minutes) || minutes < 1) return '';
  if (minutes < 60) return 'осталось ~' + Math.round(minutes) + ' мин';
  const hours = Math.floor(minutes / 60);
  const mins = Math.round(minutes % 60);
  return 'осталось ~' + hours + ' ч' + (mins ? ' ' + mins + ' мин' : '');
}

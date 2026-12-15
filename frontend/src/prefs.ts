export type BooksView = 'grid' | 'list';

export const SHELF_COVER_MIN = 0.85;
export const SHELF_COVER_MAX = 1.4;
export const SHELF_COVER_PRESETS = [
  {value: 0.85, label: 'Компакт'},
  {value: 1.0, label: 'Стандарт'},
  {value: 1.35, label: 'Крупно'},
] as const;

export function clampShelfCoverScale(value: unknown): number {
  const n = Number(value);
  if (!Number.isFinite(n)) return 1;
  return Math.min(SHELF_COVER_MAX, Math.max(SHELF_COVER_MIN, Math.round(n * 100) / 100));
}

export interface UIPrefs {
  theme: string;
  covers: boolean;
  torrentsAlpha: boolean;
  stopLocal: boolean;
  book_reader_app: string;
  audio_player_app: string;
  internal_notifications: boolean;
  catalogView: BooksView;
  shelfView: BooksView;
  shelfCoverScale: number;
  autoCheckUpdates: boolean;
}

export const UI_STORAGE_KEY = 'booktorr.ui';
export const DEFAULT_UI: UIPrefs = {
  theme: 'light',
  covers: true,
  torrentsAlpha: false,
  stopLocal: false,
  book_reader_app: '',
  audio_player_app: '',
  internal_notifications: true,
  catalogView: 'grid',
  shelfView: 'grid',
  shelfCoverScale: 1,
  autoCheckUpdates: true,
};

export function uiPrefs(): UIPrefs {
  try {
    const raw = window.localStorage.getItem(UI_STORAGE_KEY);
    const parsed = raw ? JSON.parse(raw) : null;
    return Object.assign({}, DEFAULT_UI, parsed && typeof parsed === 'object' ? parsed : {});
  } catch (err) {
    return Object.assign({}, DEFAULT_UI);
  }
}

export function setUIPrefs(patch: Partial<UIPrefs>): UIPrefs {
  const next = Object.assign({}, uiPrefs(), patch);
  try {
    window.localStorage.setItem(UI_STORAGE_KEY, JSON.stringify(next));
  } catch (err) {
    console.error(err);
  }
  return next;
}

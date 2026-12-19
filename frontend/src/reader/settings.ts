import type {ReaderSettings, ReaderTheme, ReaderThemePalette} from './types';

export const READER_SETTINGS_STORAGE_KEY = 'booktorr.reader.settings.v1';

export const DEFAULT_READER_SETTINGS: ReaderSettings = {
  theme: 'light',
  fontFamily: 'serif',
  fontSize: 20,
  lineHeight: 1.6,
  letterSpacing: 0,
  paragraphIndent: 1.25,
  textAlign: 'justify',
  hyphens: true,
  pageWidth: 680,
  margin: 44,
  gap: 7,
  columns: 1,
  flow: 'paginated',
  fixedFit: 'width',
  fixedZoom: 1,
};

export const READER_THEMES: Record<ReaderTheme, ReaderThemePalette> = {
  light: {
    id: 'light',
    label: 'Светлая',
    mode: 'light',
    background: '#eef2f8',
    paper: '#ffffff',
    ink: '#16213a',
    muted: '#5c708f',
    border: '#d9e3f0',
    panel: '#ffffff',
    panelBorder: '#d9e3f0',
    accent: '#1e4ed8',
    accentContrast: '#ffffff',
    selection: 'rgba(30, 78, 216, 0.18)',
    shadow: 'rgba(15, 33, 77, 0.12)',
  },
  sepia: {
    id: 'sepia',
    label: 'Сепия',
    mode: 'light',
    background: '#e7dcc6',
    paper: '#f6eedc',
    ink: '#3b2f22',
    muted: '#7b6852',
    border: '#d8c7a9',
    panel: '#faf3e5',
    panelBorder: '#d8c7a9',
    accent: '#8a5a2b',
    accentContrast: '#ffffff',
    selection: 'rgba(138, 90, 43, 0.2)',
    shadow: 'rgba(80, 55, 25, 0.16)',
  },
  dark: {
    id: 'dark',
    label: 'Тёмная',
    mode: 'dark',
    background: '#0b0f15',
    paper: '#141a23',
    ink: '#d9e0ea',
    muted: '#8b9ab0',
    border: '#273244',
    panel: '#1a222e',
    panelBorder: '#2a3649',
    accent: '#7aa2ff',
    accentContrast: '#0b0f15',
    selection: 'rgba(122, 162, 255, 0.26)',
    shadow: 'rgba(0, 0, 0, 0.45)',
  },
  eink: {
    id: 'eink',
    label: 'E-Ink',
    mode: 'light',
    background: '#e6e6e1',
    paper: '#f7f7f2',
    ink: '#111111',
    muted: '#555555',
    border: '#c9c9c2',
    panel: '#f1f1ec',
    panelBorder: '#c9c9c2',
    accent: '#222222',
    accentContrast: '#ffffff',
    selection: 'rgba(0, 0, 0, 0.14)',
    shadow: 'rgba(0, 0, 0, 0.18)',
  },
};

function clamp(value: number, min: number, max: number): number {
  if (!Number.isFinite(value)) return min;
  return Math.min(max, Math.max(min, value));
}

export function normalizeReaderSettings(input: Partial<ReaderSettings> | null | undefined): ReaderSettings {
  const raw = input && typeof input === 'object' ? input : {};
  const theme =
    raw.theme && raw.theme in READER_THEMES ? (raw.theme as ReaderTheme) : DEFAULT_READER_SETTINGS.theme;
  const fontFamily =
    raw.fontFamily === 'sans' || raw.fontFamily === 'mono' || raw.fontFamily === 'serif'
      ? raw.fontFamily
      : DEFAULT_READER_SETTINGS.fontFamily;
  const textAlign =
    raw.textAlign === 'start' || raw.textAlign === 'justify'
      ? raw.textAlign
      : DEFAULT_READER_SETTINGS.textAlign;
  const flow =
    raw.flow === 'paginated' || raw.flow === 'scrolled'
      ? raw.flow
      : DEFAULT_READER_SETTINGS.flow;
  const fixedFit =
    raw.fixedFit === 'width' || raw.fixedFit === 'page'
      ? raw.fixedFit
      : DEFAULT_READER_SETTINGS.fixedFit;
  return {
    theme,
    fontFamily,
    fontSize: Math.round(clamp(Number(raw.fontSize ?? DEFAULT_READER_SETTINGS.fontSize), 14, 40)),
    lineHeight: Math.round(clamp(Number(raw.lineHeight ?? DEFAULT_READER_SETTINGS.lineHeight), 1.15, 2.2) * 20) / 20,
    letterSpacing: Math.round(clamp(Number(raw.letterSpacing ?? 0), -0.02, 0.12) * 100) / 100,
    paragraphIndent: Math.round(clamp(Number(raw.paragraphIndent ?? DEFAULT_READER_SETTINGS.paragraphIndent), 0, 3) * 20) / 20,
    textAlign,
    hyphens: raw.hyphens !== false,
    pageWidth: Math.round(clamp(Number(raw.pageWidth ?? DEFAULT_READER_SETTINGS.pageWidth), 420, 1200)),
    margin: Math.round(clamp(Number(raw.margin ?? DEFAULT_READER_SETTINGS.margin), 16, 140)),
    gap: Math.round(clamp(Number(raw.gap ?? DEFAULT_READER_SETTINGS.gap), 2, 16)),
    columns: Number(raw.columns) === 2 ? 2 : 1,
    flow,
    fixedFit,
    fixedZoom: Math.round(clamp(Number(raw.fixedZoom ?? 1), 0.5, 3) * 20) / 20,
  };
}

export function loadReaderSettings(): ReaderSettings {
  try {
    const raw = window.localStorage.getItem(READER_SETTINGS_STORAGE_KEY);
    if (!raw) return {...DEFAULT_READER_SETTINGS};
    return normalizeReaderSettings(JSON.parse(raw));
  } catch {
    return {...DEFAULT_READER_SETTINGS};
  }
}

export function saveReaderSettings(settings: ReaderSettings): void {
  try {
    window.localStorage.setItem(READER_SETTINGS_STORAGE_KEY, JSON.stringify(settings));
  } catch {
    // localStorage can be unavailable in private mode; reader keeps working with in-memory settings.
  }
}

export function readerPalette(theme: ReaderTheme): ReaderThemePalette {
  return READER_THEMES[theme] || READER_THEMES.light;
}

export function readerPaletteCssVars(palette: ReaderThemePalette): Record<string, string> {
  return {
    '--bt-reader-bg': palette.background,
    '--bt-reader-paper': palette.paper,
    '--bt-reader-ink': palette.ink,
    '--bt-reader-muted': palette.muted,
    '--bt-reader-border': palette.border,
    '--bt-reader-panel': palette.panel,
    '--bt-reader-panel-border': palette.panelBorder,
    '--bt-reader-accent': palette.accent,
    '--bt-reader-accent-contrast': palette.accentContrast,
    '--bt-reader-selection': palette.selection,
    '--bt-reader-shadow': palette.shadow,
  };
}

export const READER_FONT_FAMILIES: Record<ReaderSettings['fontFamily'], {label: string; css: string}> = {
  serif: {
    label: 'С засечками',
    css: 'Georgia, "PT Serif", "Times New Roman", "Noto Serif", serif',
  },
  sans: {
    label: 'Без засечек',
    css: '"Segoe UI", Roboto, "Helvetica Neue", Arial, "Noto Sans", sans-serif',
  },
  mono: {
    label: 'Моноширинный',
    css: '"JetBrains Mono", "Cascadia Mono", Consolas, "Roboto Mono", monospace',
  },
};

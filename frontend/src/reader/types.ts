export const READER_FORMATS = ['fb2', 'epub', 'pdf', 'djvu', 'txt', 'mobi', 'azw3', 'rtf'] as const;

export type ReaderFormat = (typeof READER_FORMATS)[number];

export function normalizeReaderFormat(ext?: string | null): ReaderFormat | null {
  const value = String(ext || '')
    .trim()
    .replace(/^\./, '')
    .toLowerCase();
  if (!value) return null;
  if (value === 'fb2.zip' || value === 'fbz') return 'fb2';
  if (value === 'azw') return 'azw3';
  return (READER_FORMATS as readonly string[]).includes(value) ? (value as ReaderFormat) : null;
}

export function readerFormatLabel(format: ReaderFormat): string {
  switch (format) {
    case 'fb2':
      return 'FB2';
    case 'epub':
      return 'EPUB';
    case 'pdf':
      return 'PDF';
    case 'djvu':
      return 'DjVu';
    case 'txt':
      return 'TXT';
    case 'mobi':
      return 'MOBI';
    case 'azw3':
      return 'AZW3';
    case 'rtf':
      return 'RTF';
    default:
      return String(format).toUpperCase();
  }
}

export function isReflowableFormat(format: ReaderFormat): boolean {
  return format !== 'pdf' && format !== 'djvu';
}

export type ReaderTheme = 'light' | 'sepia' | 'dark' | 'eink';
export type ReaderFontFamily = 'serif' | 'sans' | 'mono';
export type ReaderTextAlign = 'start' | 'justify';
export type ReaderFlow = 'paginated' | 'scrolled';

export interface ReaderSettings {
  theme: ReaderTheme;
  fontFamily: ReaderFontFamily;
  fontSize: number;
  lineHeight: number;
  letterSpacing: number;
  paragraphIndent: number;
  textAlign: ReaderTextAlign;
  hyphens: boolean;
  pageWidth: number;
  margin: number;
  gap: number;
  columns: 1 | 2;
  flow: ReaderFlow;
  fixedFit: 'width' | 'page';
  fixedZoom: number;
}

export interface ReaderThemePalette {
  id: ReaderTheme;
  label: string;
  mode: 'light' | 'dark';
  background: string;
  paper: string;
  ink: string;
  muted: string;
  border: string;
  panel: string;
  panelBorder: string;
  accent: string;
  accentContrast: string;
  selection: string;
  shadow: string;
}

export interface ReaderSavedPosition {
  format?: ReaderFormat;
  fraction?: number;
  percent?: number;
  cfi?: string;
  locator?: string;
  page?: number;
  chapterIndex?: number;
  chapterTitle?: string;
  label?: string;
  updatedAt: number;
}

export interface ReaderTocItem {
  id: string;
  label: string;
  href: string;
  depth: number;
  children?: ReaderTocItem[];
}

export interface ReaderBookInfo {
  title: string;
  author: string;
  format: ReaderFormat;
  reflowable: boolean;
  toc: ReaderTocItem[];
  totalPages?: number;
  language?: string;
  description?: string;
  publisher?: string;
  published?: string;
  coverUrl?: string;
  supportsSearch: boolean;
  supportsReflowSettings: boolean;
}

export interface ReaderLocation {
  fraction: number;
  percent: number;
  locator?: string;
  cfi?: string;
  page?: number;
  totalPages?: number;
  chapterIndex?: number;
  chapterTitle?: string;
  chapterLabel?: string;
  label?: string;
  tocHref?: string;
  timeLeftMinutes?: number;
}

export interface ReaderSearchResult {
  id: string;
  excerpt: string;
  chapterTitle?: string;
  locator: string;
  fraction?: number;
  page?: number;
}

export interface ReaderOpenRequest {
  bookId: number;
  sourceId?: number;
  format: ReaderFormat;
  title?: string;
  author?: string;
  fileName?: string;
}

export interface ReaderLoadState {
  phase: 'downloading' | 'parsing' | 'ready' | 'error';
  loaded?: number;
  total?: number;
  message?: string;
}

export interface ReaderEngineHost {
  root: HTMLElement;
  request: ReaderOpenRequest;
  settings: ReaderSettings;
  palette: ReaderThemePalette;
  initialPosition?: ReaderSavedPosition | null;
  reportLoad: (state: ReaderLoadState) => void;
  reportReady: (info: ReaderBookInfo) => void;
  reportLocation: (location: ReaderLocation) => void;
  reportError: (message: string, error?: unknown) => void;
  requestExternalOpen?: (href: string) => void;
}

export interface ReaderEngine {
  readonly format: ReaderFormat;
  readonly reflowable: boolean;
  mount(host: ReaderEngineHost): Promise<void>;
  next: () => Promise<void>;
  prev: () => Promise<void>;
  goTo: (locator: string) => Promise<void>;
  goToFraction: (fraction: number) => Promise<void>;
  applySettings: (settings: ReaderSettings, palette: ReaderThemePalette) => void;
  search?: (
    query: string,
    signal?: AbortSignal,
    onProgress?: (progress: number) => void,
  ) => Promise<ReaderSearchResult[]>;
  clearSearch?: () => void;
  destroy: () => void;
}

export function emptyToc(): ReaderTocItem[] {
  return [];
}

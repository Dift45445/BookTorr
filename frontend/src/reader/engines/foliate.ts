import './engines.css';
import type {
  FoliateBook,
  FoliateRelocateDetail,
  FoliateRenderer,
  FoliateSearchExcerpt,
  FoliateSearchSectionResult,
  FoliateSearchSingleResult,
  FoliateTocItem,
  View as FoliateView,
} from 'foliate-js/view.js';
import {DEFAULT_READER_SETTINGS, READER_FONT_FAMILIES, READER_THEMES} from '../settings';
import type {
  ReaderBookInfo,
  ReaderEngine,
  ReaderEngineHost,
  ReaderFormat,
  ReaderLocation,
  ReaderSavedPosition,
  ReaderSearchResult,
  ReaderSettings,
  ReaderThemePalette,
  ReaderTocItem,
} from '../types';
import {readerFetchBlob} from '../url';
import {applyPaletteVars, clamp01, errorToMessage} from './common';
import {
  isAllowedBinaryMime,
  isSafeExternalLink,
  sanitizeCssText,
  sanitizeDocument,
  sanitizeHtmlString,
  sanitizeMarkup,
} from './sanitize';
import {buildRtfBook} from './rtf-book';
import {buildTxtBook} from './txt-book';

const MAX_SEARCH_RESULTS = 500;
const MAX_DESCRIPTION_CHARS = 1500;

interface FoliateTransformDetail {
  data?: unknown;
  type?: unknown;
  name?: string;
}

// ------------------------------------------------------------------ pure helpers

function pickText(value: unknown): string {
  if (value == null) return '';
  if (typeof value === 'string') return value.replace(/\s+/g, ' ').trim();
  if (typeof value === 'number' || typeof value === 'boolean') return String(value);
  if (Array.isArray(value)) {
    return value
      .map((item) => pickText(item))
      .filter(Boolean)
      .join(', ');
  }
  if (typeof value === 'object') {
    const obj = value as Record<string, unknown>;
    if (obj.name != null) return pickText(obj.name);
    if (obj['@value'] != null) return pickText(obj['@value']);
    if (obj['#text'] != null) return pickText(obj['#text']);
    const keys = Object.keys(obj).filter((key) => key !== 'sortAs' && obj[key] != null);
    if (!keys.length) return typeof obj.sortAs === 'string' ? obj.sortAs.trim() : '';
    const preferred =
      keys.find((key) => /^ru(?:[-_]|$)/i.test(key)) ||
      keys.find((key) => /^en(?:[-_]|$)/i.test(key)) ||
      keys[0];
    return pickText(obj[preferred]);
  }
  return '';
}

function pickAuthor(value: unknown): string {
  if (value == null) return '';
  if (typeof value === 'string') return value.replace(/\s+/g, ' ').trim();
  if (Array.isArray(value)) {
    const seen = new Set<string>();
    const names: string[] = [];
    for (const item of value) {
      const name = pickAuthor(item);
      if (name && !seen.has(name)) {
        seen.add(name);
        names.push(name);
      }
    }
    return names.join(', ');
  }
  if (typeof value === 'object') {
    const obj = value as Record<string, unknown>;
    if (obj.name != null) return pickText(obj.name);
    return pickText(obj);
  }
  return String(value).trim();
}

function stripHtmlToText(html: string, maxLength: number): string {
  const raw = String(html || '').trim();
  if (!raw) return '';
  let text = raw;
  try {
    const doc = new DOMParser().parseFromString(raw, 'text/html');
    text = doc.body?.textContent || '';
  } catch {
    text = raw.replace(/<[^>]*>/g, ' ');
  }
  text = text.replace(/\s+/g, ' ').trim();
  if (text.length > maxLength) text = text.slice(0, maxLength - 1).trimEnd() + '…';
  return text;
}

function mapTocItems(items: FoliateTocItem[] | null | undefined, depth: number, counter: {count: number}): ReaderTocItem[] {
  if (!Array.isArray(items)) return [];
  const result: ReaderTocItem[] = [];
  for (const item of items) {
    if (!item || typeof item !== 'object') continue;
    const href = typeof item.href === 'string' ? item.href : item.href != null ? String(item.href) : '';
    const label = pickText(item.label) || pickText(href) || 'Без названия';
    const node: ReaderTocItem = {
      id: 'toc-' + counter.count++,
      label,
      href,
      depth,
    };
    const children = mapTocItems(item.subitems, depth + 1, counter);
    if (children.length) node.children = children;
    result.push(node);
  }
  return result;
}

function formatExcerpt(excerpt: string | FoliateSearchExcerpt | undefined | null): string {
  if (!excerpt) return '';
  if (typeof excerpt === 'string') return excerpt.replace(/\s+/g, ' ').trim();
  const pre = typeof excerpt.pre === 'string' ? excerpt.pre : '';
  const match = typeof excerpt.match === 'string' ? excerpt.match : '';
  const post = typeof excerpt.post === 'string' ? excerpt.post : '';
  return (pre + match + post).replace(/\s+/g, ' ').trim();
}

function friendlyLoadError(err: unknown, format: ReaderFormat): string {
  const raw = errorToMessage(err);
  if (!raw) return 'Не удалось открыть книгу';
  if (/Failed to fetch|NetworkError|Load failed|network/i.test(raw)) {
    return 'Не удалось загрузить файл книги: ' + raw;
  }
  if (/File type not supported|UnsupportedTypeError/i.test(raw)) {
    return `Не удалось открыть файл: формат ${format.toUpperCase()} не распознан или файл повреждён`;
  }
  if (/File not found|NotFoundError/i.test(raw)) return 'Файл книги пуст или недоступен';
  if (/password|encrypted|DRM/i.test(raw)) return 'Файл защищён паролем или DRM';
  if (/XML parsing error|Failed to load container|No package document/i.test(raw)) {
    return 'Не удалось открыть книгу: файл повреждён или имеет неверную структуру';
  }
  return raw;
}

async function readDataAsText(data: unknown): Promise<string> {
  if (typeof data === 'string') return data;
  if (data instanceof Blob) return await data.text();
  if (data == null) return '';
  if (data instanceof ArrayBuffer) return new TextDecoder('utf-8').decode(data);
  if (ArrayBuffer.isView(data)) return new TextDecoder('utf-8').decode(data as Uint8Array);
  try {
    return String(data);
  } catch {
    return '';
  }
}

/**
 * Build the CSS injected into reflowable book documents. Everything is forced
 * with `!important` so it wins over publisher styles.
 */
function buildReaderCss(settings: ReaderSettings, palette: ReaderThemePalette): string {
  const font = (READER_FONT_FAMILIES[settings.fontFamily] || READER_FONT_FAMILIES.serif).css;
  const paper = palette.paper;
  const ink = palette.ink;
  const accent = palette.accent;
  const border = palette.border;
  const selection = palette.selection;
  const align = settings.textAlign === 'justify' ? 'justify' : 'start';
  const hyphens = settings.hyphens ? 'auto' : 'manual';
  const indent = Math.max(0, Number(settings.paragraphIndent) || 0);
  const letterSpacing = Number(settings.letterSpacing) || 0;
  const lineHeight = Number(settings.lineHeight) || 1.6;
  const fontSize = Number(settings.fontSize) || 20;

  const colorResetTags = [
    'p',
    'div',
    'section',
    'article',
    'aside',
    'header',
    'footer',
    'main',
    'nav',
    'figure',
    'figcaption',
    'li',
    'ul',
    'ol',
    'dl',
    'dt',
    'dd',
    'table',
    'tr',
    'td',
    'th',
    'thead',
    'tbody',
    'h1',
    'h2',
    'h3',
    'h4',
    'h5',
    'h6',
    'pre',
    'blockquote',
    'span',
    'strong',
    'em',
    'b',
    'i',
    'u',
    's',
    'small',
    'sub',
    'sup',
    'cite',
    'q',
  ]
    .map((tag) => 'body ' + tag)
    .join(', ');

  return `
@namespace epub "http://www.idpf.org/2007/ops";
html { background-color: ${paper} !important; color: ${ink} !important; }
body {
  background-color: ${paper} !important;
  color: ${ink} !important;
  font-family: ${font} !important;
  font-size: ${fontSize}px !important;
  line-height: ${lineHeight} !important;
  letter-spacing: ${letterSpacing}em !important;
  text-align: ${align} !important;
  hyphens: ${hyphens} !important;
  -webkit-hyphens: ${hyphens} !important;
  -webkit-text-size-adjust: 100% !important;
  text-size-adjust: 100% !important;
  overflow-wrap: break-word !important;
  word-wrap: break-word !important;
}
${colorResetTags} { color: inherit !important; background-color: transparent !important; }
body p, body li, body dd, body dt, body blockquote {
  text-align: ${align} !important;
  hyphens: ${hyphens} !important;
  -webkit-hyphens: ${hyphens} !important;
}
body p { text-indent: ${indent}em !important; orphans: 1; widows: 1; }
body p:first-child,
body p:first-of-type,
body h1 + p, body h2 + p, body h3 + p, body h4 + p, body h5 + p, body h6 + p,
body header + p, body blockquote + p, body hr + p, body figure + p, body table + p,
body ul + p, body ol + p, body pre + p, body div + p, body br + p, body img + p,
body section > p:first-child, body article > p:first-child, body aside > p:first-child,
body .title + p, body .subtitle + p, body .epigraph + p, body .poem + p, body .text-author + p {
  text-indent: 0 !important;
}
body blockquote {
  margin: 1em 1.2em !important;
  padding-left: 0.8em !important;
  border-left: 3px solid ${border};
}
body blockquote p { text-indent: 0 !important; }
/* Keep intentional formatting for verse, epigraphs, captions and centred titles. */
body .poem p, body .stanza p, body p.stanza, body p.text-author, body .text-author,
body p.epigraph, body .epigraph p { text-indent: 0 !important; }
body .poem p, body .stanza p, body p.stanza { text-align: start !important; }
body .poem .text-author, body p.text-author, body .text-author { text-align: end !important; }
body p.center, body p.centered, body p.subtitle, body p.title, body p[align="center"],
body p[style*="center"], body .center p, body .subtitle p, body .title p, body div[align="center"] p {
  text-align: center !important;
  text-indent: 0 !important;
}
body p[align="right"], body p[style*="right"], body .text-right, body .text-right p { text-align: end !important; }
body h1, body h2, body h3, body h4, body h5, body h6 {
  color: ${ink} !important;
  line-height: 1.25 !important;
  text-indent: 0 !important;
  break-after: avoid;
  page-break-after: avoid;
}
body h1 { font-size: 1.6em !important; }
body h2 { font-size: 1.35em !important; }
body h3 { font-size: 1.18em !important; }
body h4, body h5, body h6 { font-size: 1.05em !important; }
body h1.bt-txt-heading {
  text-align: center !important;
  margin: 0.6em 0 1.1em !important;
  font-weight: 700 !important;
  line-height: 1.25 !important;
}
body a { color: ${accent} !important; text-decoration-color: ${accent} !important; }
body a * { color: ${accent} !important; }
body img, body video { max-width: 100% !important; height: auto !important; }
body svg, body image { max-width: 100% !important; }
body table { max-width: 100% !important; border-collapse: collapse; }
body pre {
  white-space: pre-wrap !important;
  overflow-wrap: break-word !important;
  word-break: break-word !important;
  max-width: 100% !important;
}
body code, body kbd, body samp {
  font-family: "JetBrains Mono", "Cascadia Mono", Consolas, "Roboto Mono", monospace !important;
  font-size: 0.9em !important;
}
body hr { border: 0; border-top: 1px solid ${border}; margin: 1.2em auto; }
body mark { background-color: ${selection} !important; color: inherit !important; }
::selection { background-color: ${selection} !important; color: ${ink} !important; }
body ::selection { background-color: ${selection} !important; color: ${ink} !important; }
`.trim();
}

// ------------------------------------------------------------------ engine

export class FoliateReaderEngine implements ReaderEngine {
  readonly format: ReaderFormat;
  reflowable = true;

  private host: ReaderEngineHost | null = null;
  private settings: ReaderSettings = DEFAULT_READER_SETTINGS;
  private palette: ReaderThemePalette = READER_THEMES.light;

  private container: HTMLDivElement | null = null;
  private view: FoliateView | null = null;
  private book: FoliateBook | null = null;

  private destroyed = false;
  private ready = false;
  private initializing = false;
  private pendingLocation: ReaderLocation | null = null;
  private lastLocation: ReaderLocation | null = null;

  private abortController: AbortController | null = null;
  private dataHandler: ((event: Event) => void) | null = null;
  private sanitizedSectionUrls = new Map<object, string>();
  private customBookDestroy: (() => void) | null = null;

  constructor(format: ReaderFormat) {
    this.format = format;
  }

  // ------------------------------------------------------------------ mount

  async mount(host: ReaderEngineHost): Promise<void> {
    if (this.host) throw new Error('Foliate engine is already mounted');
    this.host = host;
    this.settings = host.settings;
    this.palette = host.palette;
    this.destroyed = false;
    this.abortController = new AbortController();

    const container = document.createElement('div');
    container.className = 'bt-reader-foliate';
    container.dataset.readerEngine = 'foliate';
    container.dataset.format = this.format;
    applyPaletteVars(container, this.palette);
    host.root.append(container);
    this.container = container;

    try {
      const {View, makeBook} = await import('foliate-js/view.js');
      if (this.destroyed) {
        this.teardown();
        return;
      }

      host.reportLoad({phase: 'downloading', loaded: 0, total: 0});
      const blob = await readerFetchBlob(host.request.bookId, host.request.sourceId, {
        signal: this.abortController.signal,
        onProgress: (loaded, total) => {
          if (!this.destroyed) host.reportLoad({phase: 'downloading', loaded, total});
        },
      });
      if (this.destroyed) {
        this.teardown();
        return;
      }

      host.reportLoad({phase: 'parsing'});
      let book: FoliateBook;
      if (this.format === 'txt' || this.format === 'rtf') {
        const buffer = await blob.arrayBuffer();
        if (this.destroyed) {
          this.teardown();
          return;
        }
        const options = {title: host.request.title, author: host.request.author};
        const custom = this.format === 'rtf' ? buildRtfBook(buffer, options) : buildTxtBook(buffer, options);
        this.customBookDestroy = custom.destroy;
        book = custom.book;
      } else {
        const file = await this.makeBookFile(blob);
        if (this.destroyed) {
          this.teardown();
          return;
        }
        book = await makeBook(file);
        if (this.destroyed) {
          try {
            book.destroy?.();
          } catch {
            // ignore
          }
          this.teardown();
          return;
        }
        this.hardenBook(book);
      }
      if (this.destroyed) {
        try {
          book.destroy?.();
        } catch {
          // ignore
        }
        this.teardown();
        return;
      }
      this.book = book;

      const view = document.createElement('foliate-view') as FoliateView;
      view.className = 'bt-reader-foliate-view';
      view.style.display = 'block';
      view.style.width = '100%';
      view.style.height = '100%';
      view.style.minHeight = '0';
      container.append(view);
      this.view = view;

      view.addEventListener('load', this.onViewLoad as EventListener);
      view.addEventListener('relocate', this.onViewRelocate as EventListener);
      view.addEventListener('external-link', this.onExternalLink as EventListener);
      view.addEventListener('error', this.onViewError as EventListener);

      await view.open(book);
      if (this.destroyed) {
        this.teardown();
        return;
      }

      this.reflowable = book.rendition?.layout !== 'pre-paginated';
      container.dataset.layout = this.reflowable ? 'reflowable' : 'fixed';
      this.applyRendererSettings();

      this.initializing = true;
      this.pendingLocation = null;
      try {
        await this.restoreInitialPosition(view, host.initialPosition);
      } catch (err) {
        console.warn('Failed to restore reading position, opening at start', err);
        try {
          await view.goTo(0);
        } catch (err2) {
          console.warn('Failed to navigate to the first section', err2);
        }
      }
      if (this.destroyed) {
        this.teardown();
        return;
      }

      if (!this.pendingLocation && view.lastLocation) {
        this.pendingLocation = this.mapRelocate(view.lastLocation);
      }
      const info = this.buildInfo(book, host);
      const initialLocation = this.pendingLocation;
      this.pendingLocation = null;
      this.initializing = false;
      this.ready = true;

      host.reportLoad({phase: 'ready'});
      host.reportReady(info);
      if (initialLocation) {
        this.lastLocation = initialLocation;
        host.reportLocation(initialLocation);
      } else {
        // Safety net: always give the UI an initial location after ready.
        const fallback: ReaderLocation = {fraction: 0, percent: 0, locator: 'fraction:0'};
        this.lastLocation = fallback;
        host.reportLocation(fallback);
      }
    } catch (err) {
      this.initializing = false;
      if (this.destroyed) {
        this.teardown();
        return;
      }
      const message = friendlyLoadError(err, this.format);
      host.reportLoad({phase: 'error', message});
      host.reportError(message, err);
      this.teardown();
      throw new Error(message);
    }
  }

  private async makeBookFile(blob: Blob): Promise<File> {
    const format = this.format;
    if (format === 'epub') {
      return new File([blob], 'book.epub', {type: 'application/epub+zip'});
    }
    if (format === 'fb2') {
      const zipped = await this.blobStartsWithZip(blob);
      if (zipped) return new File([blob], 'book.fb2.zip', {type: 'application/x-zip-compressed-fb2'});
      return new File([blob], 'book.fb2', {type: 'application/x-fictionbook+xml'});
    }
    if (format === 'mobi') {
      return new File([blob], 'book.mobi', {type: 'application/x-mobipocket-ebook'});
    }
    if (format === 'azw3') {
      return new File([blob], 'book.azw3', {type: 'application/vnd.amazon.ebook'});
    }
    return new File([blob], 'book.' + format, {type: 'application/octet-stream'});
  }

  private async blobStartsWithZip(blob: Blob): Promise<boolean> {
    try {
      const head = new Uint8Array(await blob.slice(0, 4).arrayBuffer());
      return head.length >= 4 && head[0] === 0x50 && head[1] === 0x4b && head[2] === 0x03 && head[3] === 0x04;
    } catch {
      return false;
    }
  }

  // ------------------------------------------------------------------ hardening

  private hardenBook(book: FoliateBook): void {
    const target = book.transformTarget;
    if (target && typeof target.addEventListener === 'function') {
      // EPUB goes through foliate's Loader for every resource (HTML, CSS,
      // SVG, images, fonts, ...). Sanitize HTML/CSS/SVG before the iframe or
      // stylesheet ever sees it, and drop scripts / unknown types.
      const handler = (event: Event): void => this.handleTransformData(event);
      this.dataHandler = handler;
      target.addEventListener('data', handler);
    }
    // FB2 and MOBI/AZW3 books produced by foliate don't expose transformTarget;
    // wrap their section loading so markup is sanitized before rendering.
    if (this.format === 'fb2' || this.format === 'mobi' || this.format === 'azw3') {
      this.wrapBookSections(book);
    }
  }

  private handleTransformData(event: Event): void {
    const detail = (event as CustomEvent<FoliateTransformDetail | undefined>).detail;
    if (!detail) return;
    const rawType = typeof detail.type === 'string' ? detail.type : '';
    const type = rawType.split(';')[0].trim().toLowerCase();
    if (!type) {
      detail.type = 'application/octet-stream';
      detail.data = Promise.resolve('');
      return;
    }

    if (type === 'text/html') {
      detail.data = Promise.resolve(detail.data)
        .then(async (data) => sanitizeHtmlString(await readDataAsText(data)))
        .catch(() => '');
      return;
    }

    if (type === 'application/xhtml+xml' || type === 'image/svg+xml') {
      const resultPromise = Promise.resolve(detail.data)
        .then(async (data) => {
          const text = await readDataAsText(data);
          if (!text) return {markup: '', mime: type};
          const clean = sanitizeMarkup(text);
          if (type === 'image/svg+xml') {
            return {markup: clean.markup, mime: clean.mime === 'image/svg+xml' ? 'image/svg+xml' : 'text/html'};
          }
          return {markup: clean.markup, mime: clean.mime === 'text/html' ? 'text/html' : 'application/xhtml+xml'};
        })
        .catch(() => ({markup: '', mime: 'text/html'}));
      // Loader awaits both `detail.data` and `detail.type` before creating the
      // blob URL, so the MIME can follow the sanitizer's HTML fallback.
      detail.data = resultPromise.then((result) => result.markup);
      detail.type = resultPromise.then((result) => result.mime) as unknown as string;
      return;
    }

    if (type === 'text/css') {
      detail.data = Promise.resolve(detail.data)
        .then(async (data) => sanitizeCssText(await readDataAsText(data)))
        .catch(() => '');
      return;
    }

    if (isAllowedBinaryMime(type)) {
      // Raster images, fonts, audio and video are passed through untouched.
      return;
    }

    // Scripts and unknown resource types are neutralized.
    detail.type = 'application/octet-stream';
    detail.data = Promise.resolve('');
  }

  private wrapBookSections(book: FoliateBook): void {
    if (!Array.isArray(book.sections)) return;
    for (const section of book.sections) {
      if (!section || typeof section !== 'object') continue;
      if (typeof section.load === 'function') {
        const originalLoad = section.load.bind(section);
        section.load = async (): Promise<string> => {
          const src = await originalLoad();
          if (typeof src !== 'string' || !src) return src;
          const cached = this.sanitizedSectionUrls.get(section);
          if (cached) return cached;
          const res = await fetch(src);
          const raw = await res.text();
          const clean = sanitizeMarkup(raw);
          const url = URL.createObjectURL(new Blob([clean.markup], {type: clean.mime}));
          this.sanitizedSectionUrls.set(section, url);
          return url;
        };
      }
      if (typeof section.createDocument === 'function') {
        const originalCreate = section.createDocument.bind(section);
        section.createDocument = async (): Promise<Document> => {
          const doc = await originalCreate();
          try {
            sanitizeDocument(doc);
          } catch {
            // ignore
          }
          return doc;
        };
      }
    }
  }

  // ------------------------------------------------------------------ view events

  private onViewLoad = (event: Event): void => {
    try {
      const detail = (event as CustomEvent<{doc?: Document} | undefined>).detail;
      const doc = detail?.doc;
      if (doc) sanitizeDocument(doc);
    } catch (err) {
      console.warn('Failed to sanitize loaded document', err);
    }
  };

  private onViewRelocate = (event: Event): void => {
    if (this.destroyed) return;
    const detail = (event as CustomEvent<FoliateRelocateDetail | undefined>).detail;
    const location = this.mapRelocate(detail);
    if (!location) return;
    if (this.initializing) {
      this.pendingLocation = location;
      return;
    }
    if (!this.ready) return;
    this.lastLocation = location;
    this.host?.reportLocation(location);
  };

  private onExternalLink = (event: Event): void => {
    const ev = event as CustomEvent<{href?: string} | undefined>;
    // Always prevent foliate's default window.open fallback; external links
    // are routed through the host only when they are http(s)/mailto.
    ev.preventDefault();
    if (this.destroyed) return;
    const href = String(ev.detail?.href ?? '').trim();
    if (!href || !isSafeExternalLink(href)) return;
    const opener = this.host?.requestExternalOpen;
    if (!opener) return;
    try {
      opener(href);
    } catch (err) {
      console.warn('External link handler failed', err);
    }
  };

  private onViewError = (event: Event): void => {
    if (this.destroyed) return;
    const detail = (event as CustomEvent<unknown>).detail;
    let message = '';
    if (typeof detail === 'string') message = detail;
    else if (detail && typeof detail === 'object' && 'message' in detail) {
      message = String((detail as {message?: unknown}).message || '');
    }
    if (message) this.host?.reportError(message, detail);
  };

  // ------------------------------------------------------------------ location

  private mapRelocate(detail: FoliateRelocateDetail | undefined | null): ReaderLocation | null {
    if (!detail) return null;
    const view = this.view;
    const book = this.book;
    const sectionIndex =
      typeof detail.section?.current === 'number'
        ? detail.section.current
        : typeof detail.index === 'number'
          ? detail.index
          : 0;
    const sectionTotal =
      typeof detail.section?.total === 'number' && detail.section.total > 0
        ? detail.section.total
        : book?.sections?.length || 0;

    let fraction = Number(detail.fraction);
    if (view?.isFixedLayout) {
      // The fixed-layout renderer reports the section-start fraction; map the
      // current section linearly so the first page is 0% and the last is 100%.
      fraction = sectionTotal > 1 ? clamp01(sectionIndex / (sectionTotal - 1)) : 0;
    }
    if (!Number.isFinite(fraction)) {
      fraction = sectionTotal > 0 ? clamp01(sectionIndex / sectionTotal) : 0;
    }
    fraction = clamp01(fraction);

    const cfi = typeof detail.cfi === 'string' && detail.cfi ? detail.cfi : undefined;
    const tocLabel = detail.tocItem?.label ? pickText(detail.tocItem.label) : '';
    const tocHref = detail.tocItem?.href ? String(detail.tocItem.href) : undefined;
    const time = Number(detail.time?.total);

    return {
      fraction,
      percent: Math.round(fraction * 100),
      locator: cfi || `fraction:${fraction}`,
      cfi,
      chapterIndex: sectionIndex,
      chapterTitle: tocLabel || undefined,
      chapterLabel: tocLabel || undefined,
      label: tocLabel || undefined,
      tocHref,
      timeLeftMinutes: Number.isFinite(time) && time > 0 ? Math.round(time) : undefined,
    };
  }

  private async restoreInitialPosition(view: FoliateView, position?: ReaderSavedPosition | null): Promise<void> {
    const sectionsCount = Array.isArray(this.book?.sections) ? this.book.sections.length : 0;
    // resolveNavigation() returns an object even for a syntactically valid CFI
    // pointing at a non-existent section, and the renderer then silently does
    // nothing; treat those as unresolvable so we can fall back.
    const isUsableTarget = (resolved: unknown): boolean => {
      if (!resolved || typeof resolved !== 'object') return false;
      const index = (resolved as {index?: unknown}).index;
      return (
        typeof index === 'number' &&
        Number.isInteger(index) &&
        index >= 0 &&
        (sectionsCount === 0 || index < sectionsCount)
      );
    };

    if (position) {
      const cfi = typeof position.cfi === 'string' && position.cfi.trim() ? position.cfi.trim() : '';
      const locator = typeof position.locator === 'string' ? position.locator.trim() : '';
      const cfiLike = cfi || (locator && /^epubcfi\(/i.test(locator) ? locator : '');

      if (cfiLike) {
        let resolved: unknown;
        try {
          resolved = view.resolveNavigation(cfiLike);
        } catch {
          resolved = undefined;
        }
        if (isUsableTarget(resolved)) {
          await view.init({lastLocation: cfiLike});
          return;
        }
      }

      if (typeof position.fraction === 'number' && Number.isFinite(position.fraction)) {
        const fraction = clamp01(position.fraction);
        let resolved: unknown;
        try {
          resolved = view.resolveNavigation({fraction});
        } catch {
          resolved = undefined;
        }
        if (isUsableTarget(resolved)) {
          await view.init({lastLocation: {fraction}});
          return;
        }
      }
    }
    // Default: go to the first page of the first section.
    await view.init({});
  }

  // ------------------------------------------------------------------ book info

  private buildInfo(book: FoliateBook, host: ReaderEngineHost): ReaderBookInfo {
    const meta = (book.metadata || {}) as Record<string, unknown>;
    const fallbackName = (host.request.fileName || '').replace(/\.[a-z0-9]+$/i, '').trim();
    const title = pickText(meta.title) || (host.request.title || '').trim() || fallbackName || 'Книга';
    const author = pickAuthor(meta.author) || (host.request.author || '').trim();
    const languageRaw = pickText(meta.language);
    const language = languageRaw ? languageRaw.split(/[,;]/)[0].trim() || undefined : undefined;
    const descriptionRaw = pickText(meta.description);
    const description = descriptionRaw ? stripHtmlToText(descriptionRaw, MAX_DESCRIPTION_CHARS) : '';
    const publisher = pickText(meta.publisher) || undefined;
    const published = pickText(meta.published) || undefined;
    const toc = mapTocItems(book.toc, 0, {count: 0});
    const reflowable = book.rendition?.layout !== 'pre-paginated';
    const supportsSearch = Array.isArray(book.sections) && book.sections.some((s) => typeof s.createDocument === 'function');

    return {
      title,
      author,
      format: this.format,
      reflowable,
      toc,
      language,
      description: description || undefined,
      publisher,
      published,
      supportsSearch,
      supportsReflowSettings: reflowable,
    };
  }

  // ------------------------------------------------------------------ settings

  applySettings(settings: ReaderSettings, palette: ReaderThemePalette): void {
    this.settings = settings;
    this.palette = palette;
    if (this.container) applyPaletteVars(this.container, palette);
    if (!this.view || !this.book || this.destroyed) return;
    this.applyRendererSettings();
  }

  private applyRendererSettings(): void {
    const view = this.view;
    const book = this.book;
    if (!view || !book) return;
    const renderer = view.renderer as FoliateRenderer | undefined;
    if (!renderer) return;
    const settings = this.settings;
    const palette = this.palette;
    const fixed = book.rendition?.layout === 'pre-paginated' || view.isFixedLayout;

    if (fixed) {
      // Fixed-layout EPUB: only zoom/fit applies; publisher styles stay intact.
      const zoom = settings.fixedFit === 'page' ? 'fit-page' : 'fit-width';
      try {
        if (renderer.getAttribute('zoom') !== zoom) renderer.setAttribute('zoom', zoom);
      } catch (err) {
        console.warn('Failed to apply fixed-layout zoom', err);
      }
      return;
    }

    const setAttr = (name: string, value: string): void => {
      if (renderer.getAttribute(name) !== value) renderer.setAttribute(name, value);
    };
    try {
      setAttr('max-inline-size', `${Math.round(settings.pageWidth)}px`);
      setAttr('max-column-count', String(settings.columns === 2 ? 2 : 1));
      setAttr('margin', `${Math.round(settings.margin)}px`);
      setAttr('gap', `${Math.round(settings.gap)}%`);
      setAttr('flow', settings.flow === 'scrolled' ? 'scrolled' : 'paginated');
    } catch (err) {
      console.warn('Failed to apply renderer attributes', err);
    }

    const css = buildReaderCss(settings, palette);
    if (typeof renderer.setStyles === 'function') {
      try {
        renderer.setStyles([css, css]);
      } catch (err) {
        console.warn('Failed to apply reader styles', err);
      }
    }
  }

  // ------------------------------------------------------------------ navigation

  async next(): Promise<void> {
    const view = this.view;
    if (!this.ready || !view || this.destroyed) return;
    try {
      await view.next();
    } catch (err) {
      this.handleNavigationError(err);
    }
  }

  async prev(): Promise<void> {
    const view = this.view;
    if (!this.ready || !view || this.destroyed) return;
    try {
      await view.prev();
    } catch (err) {
      this.handleNavigationError(err);
    }
  }

  async goTo(locator: string): Promise<void> {
    const view = this.view;
    if (!this.ready || !view || this.destroyed) return;
    const target = String(locator ?? '').trim();
    if (!target) return;
    if (target.startsWith('fraction:')) {
      const fraction = Number(target.slice(9));
      if (Number.isFinite(fraction)) await this.goToFraction(fraction);
      return;
    }
    try {
      await view.goTo(target);
    } catch (err) {
      this.handleNavigationError(err);
    }
  }

  async goToFraction(fraction: number): Promise<void> {
    const view = this.view;
    if (!this.ready || !view || this.destroyed) return;
    const value = Number(fraction);
    if (!Number.isFinite(value)) return;
    const target = clamp01(value);
    try {
      const probe = view.resolveNavigation({fraction: target});
      if (probe) {
        await view.goToFraction(target);
        return;
      }
    } catch (err) {
      console.warn('goToFraction failed, using section fallback', err);
    }
    try {
      const total = this.book?.sections?.length || 0;
      if (total > 0) await view.goTo(Math.min(total - 1, Math.floor(target * total)));
    } catch (err) {
      this.handleNavigationError(err);
    }
  }

  private handleNavigationError(err: unknown): void {
    if (this.destroyed) return;
    console.warn('Reader navigation failed', err);
    this.host?.reportError('Не удалось перейти к указанному месту в книге', err);
  }

  // ------------------------------------------------------------------ search

  async search(
    query: string,
    signal?: AbortSignal,
    onProgress?: (progress: number) => void,
  ): Promise<ReaderSearchResult[]> {
    const view = this.view;
    const q = String(query ?? '').trim();
    if (!view || !this.ready || this.destroyed || !q) return [];
    const results: ReaderSearchResult[] = [];
    let id = 0;

    try {
      const iter = view.search({query: q});
      for await (const item of iter) {
        if (signal?.aborted || this.destroyed) break;
        if (item === 'done') break;
        if (!item || typeof item !== 'object') continue;

        if ('progress' in item && typeof (item as {progress?: unknown}).progress === 'number') {
          onProgress?.(clamp01(Number((item as {progress: number}).progress)));
          continue;
        }

        if ('subitems' in item) {
          const sectionResult = item as FoliateSearchSectionResult;
          const label = pickText(sectionResult.label);
          const subitems = Array.isArray(sectionResult.subitems) ? sectionResult.subitems : [];
          for (const sub of subitems) {
            if (signal?.aborted || this.destroyed) break;
            if (!sub || typeof sub.cfi !== 'string' || !sub.cfi) continue;
            results.push({
              id: 'foliate-search-' + id++,
              excerpt: formatExcerpt(sub.excerpt),
              chapterTitle: label || undefined,
              locator: sub.cfi,
            });
            if (results.length >= MAX_SEARCH_RESULTS) break;
          }
          if (results.length >= MAX_SEARCH_RESULTS) break;
          continue;
        }

        if ('cfi' in item) {
          const single = item as FoliateSearchSingleResult;
          if (typeof single.cfi === 'string' && single.cfi) {
            results.push({
              id: 'foliate-search-' + id++,
              excerpt: formatExcerpt(single.excerpt),
              locator: single.cfi,
            });
            if (results.length >= MAX_SEARCH_RESULTS) break;
          }
        }
      }
      onProgress?.(1);
    } catch (err) {
      if (!signal?.aborted && !this.destroyed) {
        console.warn('E-book search failed', err);
        this.host?.reportError('Не удалось выполнить поиск по книге', err);
      }
    }

    if (signal?.aborted) this.clearSearch();
    return results;
  }

  clearSearch(): void {
    try {
      this.view?.clearSearch?.();
    } catch {
      // ignore
    }
  }

  // ------------------------------------------------------------------ teardown

  destroy(): void {
    if (this.destroyed) return;
    this.destroyed = true;
    this.teardown();
  }

  private teardown(): void {
    try {
      this.abortController?.abort();
    } catch {
      // ignore
    }
    this.abortController = null;

    const view = this.view;
    const book = this.book;
    this.view = null;
    this.book = null;

    if (view) {
      view.removeEventListener('load', this.onViewLoad as EventListener);
      view.removeEventListener('relocate', this.onViewRelocate as EventListener);
      view.removeEventListener('external-link', this.onExternalLink as EventListener);
      view.removeEventListener('error', this.onViewError as EventListener);
      try {
        view.close();
      } catch (err) {
        console.warn('Failed to close foliate view', err);
      }
    }

    if (book) {
      const target = book.transformTarget;
      if (target && this.dataHandler) {
        try {
          target.removeEventListener('data', this.dataHandler);
        } catch {
          // ignore
        }
      }
      try {
        book.destroy?.();
      } catch (err) {
        console.warn('Failed to destroy book resources', err);
      }
    }
    this.dataHandler = null;

    for (const url of this.sanitizedSectionUrls.values()) {
      try {
        URL.revokeObjectURL(url);
      } catch {
        // ignore
      }
    }
    this.sanitizedSectionUrls.clear();

    try {
      this.customBookDestroy?.();
    } catch {
      // ignore
    }
    this.customBookDestroy = null;

    this.container?.remove();
    this.container = null;

    this.ready = false;
    this.initializing = false;
    this.pendingLocation = null;
    this.lastLocation = null;
  }
}

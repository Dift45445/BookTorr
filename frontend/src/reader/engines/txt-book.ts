// Plain-text book adapter: decodes TXT bytes (BOM / UTF-8 / UTF-16 /
// windows-1251 fallback), detects chapter headings and exposes a foliate-js
// compatible `book` object whose sections are safe, escaped XHTML documents.

import type {FoliateBook, FoliateResolvedNavigation, FoliateSection, FoliateTocItem} from 'foliate-js/view.js';
import {escapeHtml} from './sanitize';

export interface TxtBookOptions {
  title?: string;
  author?: string;
}

export interface TxtBookResult {
  book: FoliateBook;
  destroy: () => void;
  textLength: number;
}

const MAX_SECTION_CHARS = 48_000;
const MAX_HEADINGS = 20_000;

/** Decode raw text bytes with BOM detection and legacy-encoding fallback. */
export function decodeBookText(buffer: ArrayBuffer): string {
  const bytes = new Uint8Array(buffer);
  if (!bytes.length) return '';

  if (bytes.length >= 3 && bytes[0] === 0xef && bytes[1] === 0xbb && bytes[2] === 0xbf) {
    try {
      return new TextDecoder('utf-8').decode(bytes.subarray(3));
    } catch {
      // fall through to generic decoding
    }
  }
  if (bytes.length >= 2 && bytes[0] === 0xff && bytes[1] === 0xfe) {
    try {
      return new TextDecoder('utf-16le').decode(bytes.subarray(2));
    } catch {
      // fall through
    }
  }
  if (bytes.length >= 2 && bytes[0] === 0xfe && bytes[1] === 0xff) {
    try {
      return new TextDecoder('utf-16be').decode(bytes.subarray(2));
    } catch {
      // fall through
    }
  }

  // UTF-16 without BOM: zero bytes concentrate on one side of the code units.
  const sample = Math.min(bytes.length, 8192);
  let evenZeros = 0;
  let oddZeros = 0;
  for (let i = 0; i + 1 < sample; i += 2) {
    if (bytes[i] === 0) evenZeros++;
    if (bytes[i + 1] === 0) oddZeros++;
  }
  const pairs = Math.max(1, Math.floor(sample / 2));
  if (bytes.length % 2 === 0 && Math.max(evenZeros, oddZeros) / pairs > 0.25) {
    const encoding = evenZeros > oddZeros ? 'utf-16be' : 'utf-16le';
    try {
      return new TextDecoder(encoding).decode(bytes);
    } catch {
      // fall through
    }
  }

  try {
    return new TextDecoder('utf-8', {fatal: true}).decode(bytes);
  } catch {
    // Not valid UTF-8; try the most common Russian legacy encoding.
  }
  try {
    return new TextDecoder('windows-1251').decode(bytes);
  } catch {
    return new TextDecoder('utf-8').decode(bytes);
  }
}

function normalizeBookText(raw: string): string {
  return raw
    .replace(/^\uFEFF/, '')
    .replace(/\r\n?/g, '\n')
    .replace(/\u0000/g, '')
    .replace(/\u00a0/g, ' ')
    .replace(/[\t\f\v]+/g, ' ')
    .replace(/[ ]+\n/g, '\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim();
}

// Note: `\b` is ASCII-only in JS regexes, so Cyrillic keywords need an
// explicit negative lookahead instead of a word boundary.
const KEYWORD_HEADING_RE =
  /^(глава|часть|книга|том|пролог|эпилог|интерлюдия|chapter|part|book|prologue|epilogue|interlude)(?![A-Za-zА-Яа-яЁё])(.*)$/i;

const ORDINAL_WORD_RE =
  /^(?:перв|втор|трет|четв[её]рт|пят|шест|седьм|восьм|девят|десят|одиннадцат|двенадцат|тринадцат|четырнадцат|пятнадцат|шестнадцат|семнадцат|восемнадцат|девятнадцат|двадцат|тридцат|сороков|пятидесят|сот|тысячн|последн|final|last|first|second|third|fourth|fifth|sixth|seventh|eighth|ninth|tenth|eleventh|twelfth|one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|new)/i;

function isKeywordHeading(trimmed: string): boolean {
  const match = KEYWORD_HEADING_RE.exec(trimmed);
  if (!match) return false;
  const rest = match[2].trim();
  if (!rest) return true; // "Пролог", "Глава"
  if (/^[0-9]/.test(rest)) return true; // "Глава 12", "Chapter 3. Title"
  if (/^[.:;\-—–)]/.test(rest)) return true; // "Глава: Название", "Chapter — Title"
  const firstToken = rest.split(/\s+/)[0] || '';
  const bareToken = firstToken.replace(/[.:;,!?]+$/g, '');
  if (/^[IVXLCDM]+$/.test(bareToken)) return true; // "Part II", "Chapter IV."
  if (ORDINAL_WORD_RE.test(bareToken)) return true; // "Глава первая", "Chapter One"
  if (/^[A-ZА-ЯЁ][A-Za-zА-Яа-яЁё-]{1,30}$/.test(bareToken)) {
    // Title-like line starting with a capitalised word; reject sentence-like lines.
    const words = rest.split(/\s+/);
    return words.length <= 9 && !/[,;:]$/.test(rest);
  }
  return false;
}

function isNumberedHeading(trimmed: string, nextBlank: boolean): boolean {
  if (!nextBlank) return false;
  if (/^[IVXLCDM]{1,7}[.)]?$/.test(trimmed)) return true; // "IV", "XII."
  if (/^[IVXLCDM]{1,7}[.)]\s+\S/.test(trimmed) && trimmed.length <= 90) return true; // "IV. Title"
  const match = /^(\d{1,3}(?:\.\d{1,3})?)[.)]?\s+(.+)$/.exec(trimmed);
  if (!match) return false;
  if (trimmed.length > 85) return false;
  const rest = match[2].trim();
  const words = rest.split(/\s+/);
  if (words.length > 9) return false;
  if (/[.!?…,;]$/.test(rest)) return false;
  if (!/^[A-ZА-ЯЁ]/.test(rest)) return false;
  return true;
}

function isHeadingLine(trimmed: string, prevBlank: boolean, nextBlank: boolean): boolean {
  if (!trimmed || !prevBlank || trimmed.length > 90) return false;
  return isKeywordHeading(trimmed) || isNumberedHeading(trimmed, nextBlank);
}

interface RawChapter {
  heading: string;
  body: string;
}

function splitIntoRawChapters(text: string): {chapters: RawChapter[]; hasHeadings: boolean} {
  const lines = text.split('\n');
  const chapters: RawChapter[] = [];
  let heading = '';
  let buf: string[] = [];
  let hasHeadings = false;
  let acceptedHeadings = 0;

  const flush = (): void => {
    const body = buf.join('\n').trim();
    if (heading || body) chapters.push({heading, body});
    buf = [];
  };

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const trimmed = line.trim();
    const prevBlank = i === 0 || !lines[i - 1].trim();
    const nextBlank = i + 1 >= lines.length || !lines[i + 1].trim();
    if (acceptedHeadings < MAX_HEADINGS && isHeadingLine(trimmed, prevBlank, nextBlank)) {
      flush();
      heading = trimmed.replace(/\s+/g, ' ');
      hasHeadings = true;
      acceptedHeadings++;
      continue;
    }
    buf.push(line);
  }
  flush();
  return {chapters, hasHeadings};
}

/** Split long text into chunks at paragraph (or sentence/word) boundaries. */
function splitLongText(text: string, maxChars: number): string[] {
  const trimmed = text.trim();
  if (!trimmed) return [];
  const paragraphs = trimmed.split(/\n{2,}/);
  const chunks: string[] = [];
  let current = '';

  const pushCurrent = (): void => {
    const value = current.trim();
    if (value) chunks.push(value);
    current = '';
  };

  for (const para of paragraphs) {
    if (para.length > maxChars) {
      pushCurrent();
      let rest = para.trim();
      while (rest.length > maxChars) {
        let cut = rest.lastIndexOf('\n', maxChars);
        if (cut < maxChars * 0.4) cut = rest.lastIndexOf('. ', maxChars);
        if (cut < maxChars * 0.4) cut = rest.lastIndexOf(' ', maxChars);
        if (cut < maxChars * 0.2) cut = maxChars;
        const piece = rest.slice(0, cut + 1).trim();
        if (piece) chunks.push(piece);
        rest = rest.slice(cut + 1).trimStart();
      }
      if (rest) current = rest;
      continue;
    }
    if (current && current.length + para.length + 2 > maxChars) pushCurrent();
    current = current ? current + '\n\n' + para : para;
  }
  pushCurrent();
  return chunks;
}

interface SectionDraft {
  heading: string;
  tocLabel: string | null;
  body: string;
}

function buildSectionDrafts(chapters: RawChapter[], hasHeadings: boolean, fallbackTitle: string): SectionDraft[] {
  const drafts: SectionDraft[] = [];

  if (!hasHeadings) {
    const full = chapters
      .map((chapter) => chapter.body)
      .join('\n\n')
      .trim();
    const chunks = splitLongText(full, MAX_SECTION_CHARS);
    if (!chunks.length) {
      drafts.push({heading: '', tocLabel: fallbackTitle || 'Начало', body: ''});
      return drafts;
    }
    if (chunks.length === 1) {
      drafts.push({heading: '', tocLabel: fallbackTitle || 'Начало', body: chunks[0]});
      return drafts;
    }
    chunks.forEach((chunk, index) => {
      const label = `Часть ${index + 1}`;
      drafts.push({heading: label, tocLabel: label, body: chunk});
    });
    return drafts;
  }

  for (const chapter of chapters) {
    if (!chapter.heading) {
      // Text before the first detected heading.
      const pieces = splitLongText(chapter.body, MAX_SECTION_CHARS);
      pieces.forEach((piece, index) => {
        drafts.push({heading: '', tocLabel: index === 0 ? 'Начало' : null, body: piece});
      });
      continue;
    }
    const pieces = splitLongText(chapter.body, MAX_SECTION_CHARS);
    if (!pieces.length) {
      drafts.push({heading: chapter.heading, tocLabel: chapter.heading, body: ''});
      continue;
    }
    pieces.forEach((piece, index) => {
      drafts.push({
        heading: index === 0 ? chapter.heading : '',
        tocLabel: index === 0 ? chapter.heading : null,
        body: piece,
      });
    });
  }

  if (!drafts.length) drafts.push({heading: '', tocLabel: fallbackTitle || 'Начало', body: ''});
  return drafts;
}

function paragraphsToHtml(body: string): string {
  const blocks = body.split(/\n{2,}/);
  const out: string[] = [];
  for (const block of blocks) {
    const trimmedBlock = block.trim();
    if (!trimmedBlock) continue;
    const lines = trimmedBlock.split('\n').map((line) => line.trim());
    const inner = lines.map((line) => escapeHtml(line)).join('<br/>');
    out.push(`<p>${inner}</p>`);
  }
  return out.join('\n');
}

function detectLanguage(text: string): string {
  const sample = text.slice(0, 20000);
  let cyrillic = 0;
  let latin = 0;
  for (const ch of sample) {
    const code = ch.codePointAt(0) || 0;
    if (code >= 0x0400 && code <= 0x04ff) cyrillic++;
    else if ((code >= 0x41 && code <= 0x5a) || (code >= 0x61 && code <= 0x7a)) latin++;
  }
  if (cyrillic > 20 && cyrillic >= latin * 0.5) return 'ru';
  if (latin > 20) return 'en';
  return 'ru';
}

function makeSectionHtml(markup: string, title: string, lang: string): string {
  return [
    '<!DOCTYPE html>',
    `<html xmlns="http://www.w3.org/1999/xhtml" lang="${escapeHtml(lang)}" xml:lang="${escapeHtml(lang)}">`,
    '<head>',
    '<meta charset="utf-8"/>',
    `<title>${escapeHtml(title)}</title>`,
    '</head>',
    '<body>',
    markup,
    '</body>',
    '</html>',
  ].join('\n');
}

/**
 * Build a foliate-js compatible book object from plain-text bytes.
 * All text is HTML-escaped; no raw markup from the file is ever emitted.
 */
export function buildTxtBook(buffer: ArrayBuffer, options: TxtBookOptions = {}): TxtBookResult {
  const decoded = normalizeBookText(decodeBookText(buffer));
  const {chapters, hasHeadings} = splitIntoRawChapters(decoded);
  const fallbackTitle = (options.title || '').trim();
  const drafts = buildSectionDrafts(chapters, hasHeadings, fallbackTitle);
  const lang = detectLanguage(decoded);
  const firstHeading = drafts.find((draft) => draft.heading)?.heading || '';
  const title = fallbackTitle || firstHeading || 'Текст';
  const author = (options.author || '').trim();

  const sections: FoliateSection[] = [];
  const toc: FoliateTocItem[] = [];
  const urls = new Set<string>();

  drafts.forEach((draft, index) => {
    const id = 's' + index;
    const headingHtml = draft.heading
      ? `<h1 class="bt-txt-heading" id="h${index}">${escapeHtml(draft.heading)}</h1>`
      : '';
    const bodyHtml = paragraphsToHtml(draft.body);
    const markup = [headingHtml, bodyHtml].filter(Boolean).join('\n') || '<p></p>';
    const html = makeSectionHtml(markup, draft.heading || title, lang);
    let cachedUrl: string | null = null;

    const section: FoliateSection = {
      id,
      size: Math.max(1, draft.body.length + draft.heading.length),
      linear: 'yes',
      load: () => {
        if (cachedUrl) return cachedUrl;
        cachedUrl = URL.createObjectURL(new Blob([html], {type: 'application/xhtml+xml'}));
        urls.add(cachedUrl);
        return cachedUrl;
      },
      unload: () => {
        if (!cachedUrl) return;
        try {
          URL.revokeObjectURL(cachedUrl);
        } catch {
          // ignore
        }
        urls.delete(cachedUrl);
        cachedUrl = null;
      },
      createDocument: () => {
        const doc = new DOMParser().parseFromString(html, 'application/xhtml+xml');
        if (doc.getElementsByTagName('parsererror').length > 0) {
          return new DOMParser().parseFromString(html, 'text/html');
        }
        return doc;
      },
    };
    sections.push(section);
    if (draft.tocLabel) toc.push({label: draft.tocLabel, href: id, subitems: null});
  });

  const sectionCount = sections.length;

  const resolveHref = (href: string): FoliateResolvedNavigation => {
    const raw = String(href ?? '').trim();
    let pathPart = raw;
    let fragment = '';
    const hashIndex = raw.indexOf('#');
    if (hashIndex >= 0) {
      pathPart = raw.slice(0, hashIndex);
      fragment = raw.slice(hashIndex + 1);
    }
    let index = 0;
    const match = /^s(\d+)$/i.exec(pathPart);
    if (match) index = parseInt(match[1], 10);
    else if (/^\d+$/.test(pathPart)) index = parseInt(pathPart, 10);
    if (!Number.isFinite(index) || index < 0 || index >= sectionCount) index = 0;
    let anchorId = fragment;
    try {
      anchorId = decodeURIComponent(fragment);
    } catch {
      anchorId = fragment;
    }
    const anchor: (doc: Document) => Node | null = anchorId ? (doc) => doc.getElementById(anchorId) : () => null;
    return {index, anchor};
  };

  const splitTOCHref = (href: string): unknown[] => {
    const raw = String(href ?? '');
    const hashIndex = raw.indexOf('#');
    if (hashIndex < 0) return [raw, null];
    return [raw.slice(0, hashIndex), raw.slice(hashIndex + 1) || null];
  };

  const getTOCFragment = (doc: Document, fragment: unknown): Node | null => {
    if (fragment == null) return null;
    try {
      return doc.getElementById(String(fragment));
    } catch {
      return null;
    }
  };

  const book: FoliateBook = {
    sections,
    toc,
    pageList: [],
    metadata: {
      title,
      author: author ? [author] : [],
      language: lang,
    },
    dir: 'ltr',
    rendition: {layout: 'reflowable'},
    resolveHref,
    splitTOCHref,
    getTOCFragment,
    isExternal: (uri: string) => /^(?!blob)\w+:/i.test(String(uri ?? '')),
    destroy: () => {
      for (const url of urls) {
        try {
          URL.revokeObjectURL(url);
        } catch {
          // ignore
        }
      }
      urls.clear();
    },
  };

  return {
    book,
    destroy: () => {
      try {
        book.destroy?.();
      } catch {
        // ignore
      }
    },
    textLength: decoded.length,
  };
}

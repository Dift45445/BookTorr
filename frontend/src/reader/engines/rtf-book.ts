// Lightweight RTF reader adapter: converts RTF bytes into a foliate-js
// compatible `book` object whose sections are safe, escaped XHTML documents.
//
// Supported RTF subset:
//  - single-byte codepages (`\ansicpg1251/1252/1250/866` + a few common ones),
//    `\'hh` hex escapes, `\uN` Unicode escapes with `\ucN` fallback skipping;
//  - `\par`, `\line`, `\tab` and the common typographic symbol words/symbols;
//  - character formatting: `\b`, `\i`, `\ul`, `\strike`, `\super`, `\sub`;
//  - paragraph formatting: `\ql/\qc/\qr/\qj`, `\li`, `\fi`, `\pard`, `\plain`;
//  - headings via `\outlinelevel`, heading paragraph styles (`\stylesheet`),
//    large `\fs`, or keyword/numbered lines;
//  - metadata from the `\info` group (`\title`, `\author`, `\subject`).
// Binary/ignorable destinations (`\pict`, `\object`, `\fonttbl`, `\colortbl`,
// `\stylesheet`, `\header`, `\footer`, `\footnote`, `\*` groups, field
// instructions, etc.) are skipped, including `\binN` raw byte payloads.

import type {FoliateBook, FoliateResolvedNavigation, FoliateSection, FoliateTocItem} from 'foliate-js/view.js';
import {escapeHtml} from './sanitize';

export interface RtfBookOptions {
  title?: string;
  author?: string;
}

export interface RtfBookResult {
  book: FoliateBook;
  destroy: () => void;
  textLength: number;
  /** Generated, escaped XHTML document for each section (same strings the sections load). */
  html: string[];
}

const MAX_RTF_BYTES = 24 * 1024 * 1024;
const MAX_GROUP_DEPTH = 128;
const MAX_PARAGRAPHS = 100_000;
const MAX_PARAGRAPH_CHARS = 20_000;
const MAX_RUNS_PER_PARAGRAPH = 400;
const MAX_TOTAL_CHARS = 8_000_000;
const MAX_HEADINGS = 20_000;
const MAX_SECTION_CHARS = 48_000;
const MAX_INFO_CHARS = 2_000;
const DEFAULT_CODEPAGE = 1251;
const DEFAULT_FONT_SIZE = 24; // half-points (12pt)

// ------------------------------------------------------------------ codepages

const CODEPAGE_LABELS: Record<number, string> = {
  866: 'ibm866',
  874: 'windows-874',
  1250: 'windows-1250',
  1251: 'windows-1251',
  1252: 'windows-1252',
  1253: 'windows-1253',
  1254: 'windows-1254',
  1255: 'windows-1255',
  1256: 'windows-1256',
  1257: 'windows-1257',
  1258: 'windows-1258',
  10000: 'macintosh',
  20866: 'koi8-r',
  21866: 'koi8-u',
  28591: 'iso-8859-1',
  28592: 'iso-8859-2',
  28593: 'iso-8859-3',
  28594: 'iso-8859-4',
  28595: 'iso-8859-5',
  28596: 'iso-8859-6',
  28597: 'iso-8859-7',
  28598: 'iso-8859-8',
  28599: 'iso-8859-9',
  28605: 'iso-8859-15',
};

const decoderCache = new Map<string, TextDecoder>();
const byteTableCache = new Map<number, string[]>();

function normalizeCodepage(cp: number): number {
  return Number.isFinite(cp) && CODEPAGE_LABELS[Math.trunc(cp)] ? Math.trunc(cp) : DEFAULT_CODEPAGE;
}

function getDecoder(cp: number): TextDecoder {
  const normalized = normalizeCodepage(cp);
  const label = CODEPAGE_LABELS[normalized];
  let decoder = decoderCache.get(label);
  if (!decoder) {
    try {
      decoder = new TextDecoder(label);
    } catch {
      decoder = new TextDecoder('windows-1251');
    }
    decoderCache.set(label, decoder);
  }
  return decoder;
}

function getByteTable(cp: number): string[] {
  const normalized = normalizeCodepage(cp);
  let table = byteTableCache.get(normalized);
  if (!table) {
    const decoder = getDecoder(normalized);
    const scratch = new Uint8Array(1);
    table = new Array<string>(256);
    for (let b = 0; b < 256; b++) {
      scratch[0] = b;
      table[b] = decoder.decode(scratch);
    }
    byteTableCache.set(normalized, table);
  }
  return table;
}

// ------------------------------------------------------------------ byte helpers

function isAsciiLetter(b: number): boolean {
  return (b >= 0x41 && b <= 0x5a) || (b >= 0x61 && b <= 0x7a);
}

function isAsciiDigit(b: number): boolean {
  return b >= 0x30 && b <= 0x39;
}

function hexValue(b: number): number {
  if (b >= 0x30 && b <= 0x39) return b - 0x30;
  if (b >= 0x41 && b <= 0x46) return b - 0x41 + 10;
  if (b >= 0x61 && b <= 0x66) return b - 0x61 + 10;
  return -1;
}

function asciiLower(bytes: Uint8Array, start: number, end: number): string {
  let out = '';
  for (let i = start; i < end; i++) {
    const b = bytes[i];
    out += String.fromCharCode(b >= 0x41 && b <= 0x5a ? b + 0x20 : b);
  }
  return out;
}

function findAscii(bytes: Uint8Array, needle: string, from: number, to: number): number {
  const n = needle.length;
  const limit = Math.min(to, bytes.length - n);
  outer: for (let i = Math.max(0, from); i <= limit; i++) {
    for (let j = 0; j < n; j++) {
      if (bytes[i + j] !== needle.charCodeAt(j)) continue outer;
    }
    return i;
  }
  return -1;
}

function clampNumber(value: number, min: number, max: number): number {
  if (!Number.isFinite(value)) return min;
  return Math.min(max, Math.max(min, value));
}

/** RTF normally starts with `{\rtf` (optionally after whitespace/BOM). */
function looksLikeRtf(bytes: Uint8Array): boolean {
  let i = 0;
  const len = Math.min(bytes.length, 1024);
  if (len >= 3 && bytes[0] === 0xef && bytes[1] === 0xbb && bytes[2] === 0xbf) i = 3;
  while (i < len && (bytes[i] === 0x20 || bytes[i] === 0x09 || bytes[i] === 0x0d || bytes[i] === 0x0a)) i++;
  return (
    i + 5 <= bytes.length &&
    bytes[i] === 0x7b && // {
    bytes[i + 1] === 0x5c && // \
    (bytes[i + 2] === 0x72 || bytes[i + 2] === 0x52) && // r / R
    (bytes[i + 3] === 0x74 || bytes[i + 3] === 0x54) && // t / T
    (bytes[i + 4] === 0x66 || bytes[i + 4] === 0x46) // f / F
  );
}

function prescanCodepage(bytes: Uint8Array): number {
  const limit = Math.min(bytes.length, 64 * 1024);
  const at = findAscii(bytes, '\\ansicpg', 0, limit);
  if (at < 0) return DEFAULT_CODEPAGE;
  let i = at + 8;
  let value = 0;
  let digits = 0;
  while (i < bytes.length && isAsciiDigit(bytes[i]) && digits < 6) {
    value = value * 10 + (bytes[i] - 0x30);
    i++;
    digits++;
  }
  return digits ? normalizeCodepage(value) : DEFAULT_CODEPAGE;
}

// ------------------------------------------------------------------ parser model

type RtfAlign = '' | 'left' | 'center' | 'right' | 'justify';
type RtfInfoField = '' | 'title' | 'author' | 'subject';

interface RtfRun {
  text: string;
  bold: boolean;
  italic: boolean;
  underline: boolean;
  strike: boolean;
  sup: boolean;
  sub: boolean;
  fontSize: number;
}

interface RtfParagraph {
  runs: RtfRun[];
  text: string;
  align: RtfAlign;
  indentLeft: number;
  indentFirst: number;
  maxFontSize: number;
  outlineLevel: number | null;
  styleIndex: number | null;
  headingLevel: number | null;
}

interface RtfState {
  bold: boolean;
  italic: boolean;
  underline: boolean;
  strike: boolean;
  sup: boolean;
  sub: boolean;
  fontSize: number;
  uc: number;
  codepage: number;
  align: RtfAlign;
  indentLeft: number;
  indentFirst: number;
  styleIndex: number | null;
  outlineLevel: number | null;
  skip: boolean;
  infoMode: boolean;
  infoField: RtfInfoField;
  groupStart: boolean;
}

interface RtfInfo {
  title: string;
  author: string;
  subject: string;
}

const INFO_DESTINATIONS = new Set<string>(['title', 'author', 'subject']);

const IGNORED_DESTINATIONS = new Set([
  'fonttbl',
  'colortbl',
  'stylesheet',
  'pict',
  'object',
  'objdata',
  'objclass',
  'result',
  'header',
  'headerl',
  'headerr',
  'headerf',
  'footer',
  'footerl',
  'footerr',
  'footerf',
  'footnote',
  'ftnsep',
  'ftnsepc',
  'ftncn',
  'aftnsep',
  'aftnsepc',
  'aftncn',
  'annotation',
  'atnid',
  'atnauthor',
  'atnref',
  'atndate',
  'bkmkstart',
  'bkmkend',
  'fldinst',
  'datafield',
  'pn',
  'pnseclvl',
  'pntxta',
  'pntxtb',
  'listtable',
  'listoverridetable',
  'listpicture',
  'revoked',
  'rsidtbl',
  'generator',
  'xmlnstbl',
  'mmathPr',
  'themedata',
  'colorschememapping',
  'latentstyles',
  'datastore',
  'filetbl',
  'revtbl',
  'shp',
  'shpinst',
  'shprslt',
  'shptxt',
  'sp',
  'sn',
  'sv',
  'picprop',
  'blipuid',
  'nextgraphic',
  'gloss',
  'docvar',
  'userprops',
  'wgrffmtfilter',
  'pgdsctbl',
  'fchars',
  'lchars',
  'private',
  'mhtmltag',
  'htmltag',
  'template',
  'keywords',
  'operator',
  'company',
  'category',
  'comment',
  'doccomm',
  'hlinkbase',
]);

function initialRtfState(codepage: number): RtfState {
  return {
    bold: false,
    italic: false,
    underline: false,
    strike: false,
    sup: false,
    sub: false,
    fontSize: DEFAULT_FONT_SIZE,
    uc: 1,
    codepage,
    align: '',
    indentLeft: 0,
    indentFirst: 0,
    styleIndex: null,
    outlineLevel: null,
    skip: false,
    infoMode: false,
    infoField: '',
    groupStart: false,
  };
}

function cleanInfoText(raw: string): string {
  return raw
    .replace(/[\u0000-\u001f\u007f]+/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
    .slice(0, 500);
}

function trimRuns(runs: RtfRun[]): RtfRun[] {
  const out: RtfRun[] = [];
  let started = false;
  for (const run of runs) {
    let text = run.text.replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/g, '');
    if (!text) continue;
    if (!started) {
      text = text.replace(/^[ \t\r\n]+/, '');
      if (!text) continue;
      started = true;
    }
    out.push({...run, text});
  }
  for (let i = out.length - 1; i >= 0; i--) {
    const trimmed = out[i].text.replace(/[ \t\r\n]+$/, '');
    if (trimmed) {
      out[i].text = trimmed;
      out.length = i + 1;
      break;
    }
    out.pop();
  }
  return out;
}

class RtfParser {
  private readonly bytes: Uint8Array;
  private readonly len: number;
  private pos = 0;
  private state: RtfState;
  private readonly stack: RtfState[] = [];
  private overflowDepth = 0;
  private readonly paragraphs: RtfParagraph[] = [];
  private paragraphRuns: RtfRun[] = [];
  private paragraphChars = 0;
  private maxFontSize = 0;
  private totalChars = 0;
  private truncated = false;
  private readonly info: RtfInfo = {title: '', author: '', subject: ''};

  constructor(bytes: Uint8Array, initialCodepage: number) {
    this.bytes = bytes;
    this.len = bytes.length;
    this.state = initialRtfState(initialCodepage);
  }

  parse(): {paragraphs: RtfParagraph[]; info: RtfInfo} {
    const bytes = this.bytes;
    const len = this.len;
    while (this.pos < len && !this.truncated) {
      const b = bytes[this.pos];
      if (b === 0x7b) {
        // {
        this.pos++;
        // A group that starts with another group is not a destination.
        if (this.state.groupStart) this.state.groupStart = false;
        if (this.stack.length < MAX_GROUP_DEPTH) {
          this.stack.push(this.state);
          this.state = {...this.state, groupStart: true};
        } else {
          this.overflowDepth++;
        }
        continue;
      }
      if (b === 0x7d) {
        // }
        this.pos++;
        if (this.overflowDepth > 0) {
          this.overflowDepth--;
        } else if (this.stack.length > 0) {
          const prev = this.stack.pop();
          if (prev) this.state = prev;
          this.state.groupStart = false;
        }
        continue;
      }
      if (b === 0x5c) {
        this.parseBackslash();
        continue;
      }
      if (b === 0x0d || b === 0x0a) {
        // Raw CR/LF in the RTF source is ignored (paragraphs use \par).
        this.pos++;
        continue;
      }
      const start = this.pos;
      while (this.pos < len) {
        const c = bytes[this.pos];
        if (c === 0x5c || c === 0x7b || c === 0x7d || c === 0x0d || c === 0x0a) break;
        this.pos++;
      }
      if (this.pos === start) {
        this.pos++;
        continue;
      }
      if (this.state.groupStart) this.state.groupStart = false;
      if (this.state.infoField) {
        this.appendInfo(this.decodeChunk(start, this.pos));
      } else if (!this.state.skip) {
        this.appendBodyText(this.decodeChunk(start, this.pos));
      }
    }
    this.flushParagraph();
    return {paragraphs: this.paragraphs, info: this.info};
  }

  private decodeChunk(start: number, end: number): string {
    if (end <= start) return '';
    try {
      return getDecoder(this.state.codepage).decode(this.bytes.subarray(start, end));
    } catch {
      return '';
    }
  }

  private parseBackslash(): void {
    const bytes = this.bytes;
    const len = this.len;
    this.pos++; // consume backslash
    if (this.pos >= len) return;
    const b = bytes[this.pos];

    if (isAsciiLetter(b)) {
      const wordStart = this.pos;
      while (this.pos < len && isAsciiLetter(bytes[this.pos])) this.pos++;
      const word = asciiLower(bytes, wordStart, this.pos);
      let param: number | null = null;
      let p = this.pos;
      let negative = false;
      if (p < len && bytes[p] === 0x2d) {
        negative = true;
        p++;
      }
      if (p < len && isAsciiDigit(bytes[p])) {
        let value = 0;
        let digits = 0;
        while (p < len && isAsciiDigit(bytes[p])) {
          if (digits < 10) {
            value = value * 10 + (bytes[p] - 0x30);
            digits++;
          }
          p++;
        }
        param = negative ? -value : value;
        this.pos = p;
      }
      if (this.pos < len && bytes[this.pos] === 0x20) this.pos++; // delimiter space
      this.handleControlWord(word, param);
      return;
    }

    // Control symbols.
    if (b === 0x27) {
      // \'hh
      this.pos++;
      let value = 0;
      let count = 0;
      while (count < 2 && this.pos < len) {
        const h = hexValue(bytes[this.pos]);
        if (h < 0) break;
        value = (value << 4) | h;
        this.pos++;
        count++;
      }
      if (count === 2) {
        const table = getByteTable(this.state.codepage);
        const ch = table[value] || '';
        if (ch) this.emitText(ch);
      }
      return;
    }

    this.pos++; // consume the symbol character
    if (this.state.groupStart) this.state.groupStart = false;
    switch (b) {
      case 0x2a: // \* ignorable destination
        this.state.skip = true;
        break;
      case 0x7e: // \~ non-breaking space
        this.emitText('\u00a0');
        break;
      case 0x5f: // \_ non-breaking hyphen
        this.emitText('\u2011');
        break;
      case 0x2d: // \- optional hyphen
        this.emitText('\u00ad');
        break;
      case 0x5c: // \\
        this.emitText('\\');
        break;
      case 0x7b: // \{
        this.emitText('{');
        break;
      case 0x7d: // \}
        this.emitText('}');
        break;
      case 0x0d:
        if (this.pos < len && bytes[this.pos] === 0x0a) this.pos++;
        break;
      case 0x0a:
      default:
        // Other control symbols (e.g. \: \|) are ignored.
        break;
    }
  }

  private handleControlWord(word: string, param: number | null): void {
    const state = this.state;

    if (state.groupStart) {
      state.groupStart = false;
      const inheritedSkip = state.skip;
      if (word === 'info') {
        state.skip = true;
        state.infoMode = true;
        return;
      }
      if (IGNORED_DESTINATIONS.has(word)) {
        state.skip = true;
        return;
      }
      if (INFO_DESTINATIONS.has(word) && (!inheritedSkip || state.infoMode)) {
        state.skip = true;
        state.infoField = word as RtfInfoField;
        return;
      }
      // Otherwise this group is a regular formatting/content group. If it is
      // nested inside a skipped destination, the skip flag stays active.
    }

    if (word === 'bin') {
      // Raw binary payload follows the control word (even inside skipped groups).
      if (param != null && param > 0) this.pos = Math.min(this.len, this.pos + param);
      return;
    }

    if (state.skip && !state.infoField) {
      if (state.infoMode && INFO_DESTINATIONS.has(word)) {
        state.infoField = word as RtfInfoField;
      }
      return;
    }

    if (word === 'ansicpg') {
      if (param != null) state.codepage = normalizeCodepage(param);
      return;
    }
    if (word === 'uc') {
      state.uc = clampNumber(param ?? 1, 0, 10);
      return;
    }
    if (word === 'u') {
      this.handleUnicode(param);
      return;
    }

    if (state.infoField) {
      if (state.infoMode && INFO_DESTINATIONS.has(word)) {
        state.infoField = word as RtfInfoField;
      } else if (word === 'par' || word === 'line' || word === 'tab') {
        this.appendInfo(' ');
      }
      return;
    }
    if (state.infoMode) {
      if (INFO_DESTINATIONS.has(word)) state.infoField = word as RtfInfoField;
      return;
    }

    switch (word) {
      case 'par':
        this.flushParagraph();
        break;
      case 'line':
        this.appendBodyText('\n');
        break;
      case 'tab':
        this.appendBodyText('\t');
        break;
      case 'emdash':
        this.appendBodyText('\u2014');
        break;
      case 'endash':
        this.appendBodyText('\u2013');
        break;
      case 'lquote':
        this.appendBodyText('\u2018');
        break;
      case 'rquote':
        this.appendBodyText('\u2019');
        break;
      case 'ldblquote':
        this.appendBodyText('\u201c');
        break;
      case 'rdblquote':
        this.appendBodyText('\u201d');
        break;
      case 'bullet':
        this.appendBodyText('\u2022');
        break;
      case 'enspace':
        this.appendBodyText('\u2002');
        break;
      case 'emspace':
        this.appendBodyText('\u2003');
        break;
      case 'plain':
        state.bold = false;
        state.italic = false;
        state.underline = false;
        state.strike = false;
        state.sup = false;
        state.sub = false;
        state.fontSize = DEFAULT_FONT_SIZE;
        break;
      case 'b':
        state.bold = param !== 0;
        break;
      case 'i':
        state.italic = param !== 0;
        break;
      case 'ul':
      case 'uld':
      case 'uldb':
      case 'ulw':
      case 'ulth':
        state.underline = param !== 0;
        break;
      case 'ulnone':
        state.underline = false;
        break;
      case 'strike':
      case 'striked':
        state.strike = param !== 0;
        break;
      case 'super':
        state.sup = param !== 0;
        if (state.sup) state.sub = false;
        break;
      case 'sub':
        state.sub = param !== 0;
        if (state.sub) state.sup = false;
        break;
      case 'nosupersub':
        state.sup = false;
        state.sub = false;
        break;
      case 'up':
        if (param != null) {
          state.sup = param > 0;
          if (param > 0) state.sub = false;
        }
        break;
      case 'dn':
        if (param != null) {
          state.sub = param > 0;
          if (param > 0) state.sup = false;
        }
        break;
      case 'fs':
        if (param != null && param > 0) {
          state.fontSize = clampNumber(param, 2, 1000);
          if (state.fontSize > this.maxFontSize) this.maxFontSize = state.fontSize;
        }
        break;
      case 'pard':
        state.align = '';
        state.indentLeft = 0;
        state.indentFirst = 0;
        state.styleIndex = null;
        state.outlineLevel = null;
        this.maxFontSize = 0;
        break;
      case 'ql':
        state.align = 'left';
        break;
      case 'qc':
        state.align = 'center';
        break;
      case 'qr':
        state.align = 'right';
        break;
      case 'qj':
        state.align = 'justify';
        break;
      case 'li':
        state.indentLeft = clampNumber(param ?? 0, -20000, 20000);
        break;
      case 'fi':
        state.indentFirst = clampNumber(param ?? 0, -20000, 20000);
        break;
      case 's':
        if (param != null && param >= 0 && param <= 1000) state.styleIndex = param;
        break;
      case 'outlinelevel':
        if (param != null) state.outlineLevel = clampNumber(param, 0, 8);
        break;
      case 'cell':
      case 'row':
      case 'nestcell':
        this.flushParagraph();
        break;
      default:
        // All other control words (fonts, colors, spacing, page breaks,
        // field plumbing, etc.) are ignored for this lightweight reader.
        break;
    }
  }

  private handleUnicode(param: number | null): void {
    if (param == null) return;
    const code = param < 0 ? param + 65536 : param;
    if (code < 0 || code > 0xffff) return;
    this.emitText(String.fromCharCode(code));
    const skip = this.state.uc;
    if (skip > 0 && (!this.state.skip || Boolean(this.state.infoField))) {
      this.skipFallback(skip);
    }
  }

  /** Skip `\ucN` fallback characters following a `\uN` escape. */
  private skipFallback(count: number): void {
    const bytes = this.bytes;
    let remaining = count;
    while (remaining > 0 && this.pos < this.len) {
      const b = bytes[this.pos];
      if (b === 0x7b || b === 0x7d) break; // never consume group delimiters
      if (b === 0x5c) {
        const next = this.pos + 1 < this.len ? bytes[this.pos + 1] : 0;
        if (isAsciiLetter(next)) break; // don't swallow control words like \par
        if (next === 0x27) {
          this.pos += 2;
          let digits = 0;
          while (digits < 2 && this.pos < this.len && hexValue(bytes[this.pos]) >= 0) {
            this.pos++;
            digits++;
          }
        } else {
          this.pos = Math.min(this.len, this.pos + 2);
        }
        remaining--;
        continue;
      }
      if (b === 0x0d && this.pos + 1 < this.len && bytes[this.pos + 1] === 0x0a) {
        this.pos += 2;
        remaining--;
        continue;
      }
      this.pos++;
      remaining--;
    }
  }

  private emitText(text: string): void {
    if (!text) return;
    if (this.state.infoField) {
      this.appendInfo(text);
      return;
    }
    if (this.state.skip) return;
    this.appendBodyText(text);
  }

  private appendInfo(text: string): void {
    if (!text || this.truncated) return;
    const field = this.state.infoField;
    if (!field) return;
    const current = this.info[field];
    if (current.length >= MAX_INFO_CHARS) return;
    this.info[field] = (current + text).slice(0, MAX_INFO_CHARS);
  }

  private appendBodyText(text: string): void {
    if (!text || this.truncated) return;
    const remaining = MAX_PARAGRAPH_CHARS - this.paragraphChars;
    if (remaining <= 0) return;
    const chunk = text.length > remaining ? text.slice(0, remaining) : text;
    if (!chunk) return;
    const state = this.state;
    const last = this.paragraphRuns[this.paragraphRuns.length - 1];
    const sameFormat =
      last &&
      last.bold === state.bold &&
      last.italic === state.italic &&
      last.underline === state.underline &&
      last.strike === state.strike &&
      last.sup === state.sup &&
      last.sub === state.sub &&
      last.fontSize === state.fontSize;
    if (last && (sameFormat || this.paragraphRuns.length >= MAX_RUNS_PER_PARAGRAPH)) {
      last.text += chunk;
    } else {
      this.paragraphRuns.push({
        text: chunk,
        bold: state.bold,
        italic: state.italic,
        underline: state.underline,
        strike: state.strike,
        sup: state.sup,
        sub: state.sub,
        fontSize: state.fontSize,
      });
    }
    this.paragraphChars += chunk.length;
  }

  private flushParagraph(): void {
    const rawRuns = this.paragraphRuns;
    this.paragraphRuns = [];
    this.paragraphChars = 0;
    const maxFontSize = this.maxFontSize;
    this.maxFontSize = 0;
    if (!rawRuns.length) return;

    const runs = trimRuns(rawRuns);
    if (!runs.length) return;
    const text = runs.map((run) => run.text).join('');
    if (!text.trim()) return;

    const paragraph: RtfParagraph = {
      runs,
      text,
      align: this.state.align,
      indentLeft: this.state.indentLeft,
      indentFirst: this.state.indentFirst,
      maxFontSize: maxFontSize > 0 ? maxFontSize : this.state.fontSize,
      outlineLevel: this.state.outlineLevel,
      styleIndex: this.state.styleIndex,
      headingLevel: null,
    };

    if (this.paragraphs.length >= MAX_PARAGRAPHS || this.totalChars >= MAX_TOTAL_CHARS) {
      this.truncated = true;
      return;
    }
    this.totalChars += text.length;
    this.paragraphs.push(paragraph);
    if (this.totalChars >= MAX_TOTAL_CHARS) this.truncated = true;
  }
}

// ------------------------------------------------------------------ stylesheet headings

/**
 * Very small stylesheet scan: collects paragraph styles whose name or
 * `\outlinelevel` marks them as headings (e.g. `{\s1\outlinelevel0 Heading 1;}`).
 */
function extractStyleHeadingLevels(bytes: Uint8Array): Map<number, number> {
  const levels = new Map<number, number>();
  try {
    const at = findAscii(bytes, '\\stylesheet', 0, Math.min(bytes.length, 256 * 1024));
    if (at < 0) return levels;
    const end = Math.min(bytes.length, at + 512 * 1024);
    let raw = '';
    try {
      raw = new TextDecoder('windows-1251').decode(bytes.subarray(at, end));
    } catch {
      return levels;
    }
    const styleRe = /\{\s*\\s(\d+)([^{}]*?);\s*\}/g;
    let match: RegExpExecArray | null;
    while ((match = styleRe.exec(raw)) !== null) {
      const styleId = parseInt(match[1], 10);
      if (!Number.isFinite(styleId) || styleId < 0 || styleId > 1000) continue;
      const attrs = match[2] || '';
      const outline = /\\outlinelevel(\d+)/i.exec(attrs);
      if (outline) {
        levels.set(styleId, clampNumber(parseInt(outline[1], 10) + 1, 1, 3));
        continue;
      }
      // Strip control words/parameters to get the style name.
      const name = attrs
        .replace(/\\[a-zA-Z]+(-?\d+)? ?/g, ' ')
        .replace(/\s+/g, ' ')
        .trim();
      if (!name) continue;
      if (/(?:heading|head\b|заголов|назван|chapter|глава|часть|part|title)/i.test(name)) {
        const numMatch = /(\d{1,2})/.exec(name);
        const num = numMatch ? parseInt(numMatch[1], 10) : 1;
        levels.set(styleId, clampNumber(num >= 1 ? num : 1, 1, 3));
      }
    }
  } catch {
    // ignore stylesheet parsing errors
  }
  return levels;
}

// ------------------------------------------------------------------ heading detection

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
  if (!rest) return true;
  if (/^[0-9]/.test(rest)) return true;
  if (/^[.:;\-—–)]/.test(rest)) return true;
  const firstToken = rest.split(/\s+/)[0] || '';
  const bareToken = firstToken.replace(/[.:;,!?]+$/g, '');
  if (/^[IVXLCDM]+$/.test(bareToken)) return true;
  if (ORDINAL_WORD_RE.test(bareToken)) return true;
  if (/^[A-ZА-ЯЁ][A-Za-zА-Яа-яЁё-]{1,30}$/.test(bareToken)) {
    const words = rest.split(/\s+/);
    return words.length <= 9 && !/[,;:]$/.test(rest);
  }
  return false;
}

function isNumberedHeading(trimmed: string): boolean {
  if (/^[IVXLCDM]{1,7}[.)]?$/.test(trimmed)) return true;
  if (/^[IVXLCDM]{1,7}[.)]\s+\S/.test(trimmed) && trimmed.length <= 90) return true;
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

function isRtfKeywordHeading(text: string): boolean {
  const trimmed = text.replace(/\s+/g, ' ').trim();
  if (!trimmed || trimmed.length > 100) return false;
  return isKeywordHeading(trimmed) || isNumberedHeading(trimmed);
}

function assignHeadingLevels(paragraphs: RtfParagraph[], styleLevels: Map<number, number>): void {
  // Body font size = the font size carrying the most characters.
  const weights = new Map<number, number>();
  for (const paragraph of paragraphs) {
    const fs = Math.round(paragraph.maxFontSize || DEFAULT_FONT_SIZE);
    const weight = paragraph.text.replace(/\s+/g, '').length;
    if (weight > 0) weights.set(fs, (weights.get(fs) || 0) + weight);
  }
  let bodyFontSize = DEFAULT_FONT_SIZE;
  let bestWeight = -1;
  for (const [fs, weight] of weights) {
    // On equal weight prefer the smaller font size (body text is rarely
    // larger than headings).
    if (weight > bestWeight || (weight === bestWeight && fs < bodyFontSize)) {
      bestWeight = weight;
      bodyFontSize = fs;
    }
  }

  for (const paragraph of paragraphs) {
    const text = paragraph.text.replace(/\s+/g, ' ').trim();
    if (!text) {
      paragraph.headingLevel = null;
      continue;
    }
    const fs = paragraph.maxFontSize || DEFAULT_FONT_SIZE;
    const singleLineShort = text.length <= 200 && !text.includes('\n');

    if (singleLineShort && paragraph.outlineLevel != null) {
      paragraph.headingLevel = clampNumber(paragraph.outlineLevel + 1, 1, 3);
      continue;
    }
    if (singleLineShort && paragraph.styleIndex != null) {
      const mapped = styleLevels.get(paragraph.styleIndex);
      if (mapped) {
        paragraph.headingLevel = mapped;
        continue;
      }
    }

    // Large font: >= 1.25x body and >= 32 half-points, or >= 1.8x body.
    const bigFontCandidate =
      text.length >= 2 &&
      text.length <= 160 &&
      !text.includes('\n') &&
      text.split(/\s+/).length <= 18 &&
      !/[,;]$/.test(text) &&
      ((fs >= 32 && fs >= bodyFontSize * 1.25) || (fs >= 28 && fs >= bodyFontSize * 1.8));

    if (bigFontCandidate) {
      let largeChars = 0;
      let totalChars = 0;
      for (const run of paragraph.runs) {
        const len = run.text.trim().length;
        if (!len) continue;
        totalChars += len;
        if (run.fontSize >= fs * 0.95) largeChars += len;
      }
      if (totalChars > 0 && largeChars / totalChars >= 0.5) {
        paragraph.headingLevel = fs >= Math.max(36, bodyFontSize * 1.5) ? 1 : 2;
        continue;
      }
    }

    if (isRtfKeywordHeading(text)) {
      paragraph.headingLevel = 1;
      continue;
    }
    paragraph.headingLevel = null;
  }
}

// ------------------------------------------------------------------ chapters / sections

interface RtfChapter {
  heading: string;
  level: number;
  headingAlign: RtfAlign;
  paragraphs: RtfParagraph[];
}

interface RtfSectionDraft {
  heading: string;
  level: number;
  headingAlign: RtfAlign;
  tocLabel: string | null;
  paragraphs: RtfParagraph[];
}

function splitParagraphs(paragraphs: RtfParagraph[], maxChars: number): RtfParagraph[][] {
  const chunks: RtfParagraph[][] = [];
  let current: RtfParagraph[] = [];
  let size = 0;
  for (const paragraph of paragraphs) {
    const len = paragraph.text.length + 1;
    if (current.length > 0 && size + len > maxChars) {
      chunks.push(current);
      current = [];
      size = 0;
    }
    current.push(paragraph);
    size += len;
  }
  if (current.length > 0) chunks.push(current);
  return chunks;
}

function buildChapters(paragraphs: RtfParagraph[]): {chapters: RtfChapter[]; hasHeadings: boolean} {
  const chapters: RtfChapter[] = [];
  let current: RtfChapter = {heading: '', level: 0, headingAlign: '', paragraphs: []};
  let hasHeadings = false;
  let acceptedHeadings = 0;

  const flush = (): void => {
    if (current.heading || current.paragraphs.length > 0) chapters.push(current);
    current = {heading: '', level: 0, headingAlign: '', paragraphs: []};
  };

  for (const paragraph of paragraphs) {
    const headingText = paragraph.text.replace(/\s+/g, ' ').trim();
    if (paragraph.headingLevel != null && headingText && acceptedHeadings < MAX_HEADINGS) {
      flush();
      current = {
        heading: headingText.slice(0, 200),
        level: clampNumber(paragraph.headingLevel, 1, 3),
        headingAlign: paragraph.align,
        paragraphs: [],
      };
      hasHeadings = true;
      acceptedHeadings++;
      continue;
    }
    current.paragraphs.push(paragraph);
  }
  flush();
  return {chapters, hasHeadings};
}

function buildSectionDrafts(
  chapters: RtfChapter[],
  hasHeadings: boolean,
  fallbackTitle: string,
): RtfSectionDraft[] {
  const drafts: RtfSectionDraft[] = [];

  if (!hasHeadings) {
    const all = chapters.reduce<RtfParagraph[]>((acc, chapter) => acc.concat(chapter.paragraphs), []);
    const chunks = splitParagraphs(all, MAX_SECTION_CHARS);
    if (!chunks.length) {
      drafts.push({heading: '', level: 0, headingAlign: '', tocLabel: fallbackTitle || 'Начало', paragraphs: []});
      return drafts;
    }
    if (chunks.length === 1) {
      drafts.push({heading: '', level: 0, headingAlign: '', tocLabel: fallbackTitle || 'Начало', paragraphs: chunks[0]});
      return drafts;
    }
    chunks.forEach((chunk, index) => {
      const label = `Часть ${index + 1}`;
      drafts.push({heading: label, level: 2, headingAlign: '', tocLabel: label, paragraphs: chunk});
    });
    return drafts;
  }

  for (const chapter of chapters) {
    if (!chapter.heading) {
      // Content before the first heading.
      const chunks = splitParagraphs(chapter.paragraphs, MAX_SECTION_CHARS);
      chunks.forEach((chunk, index) => {
        drafts.push({
          heading: '',
          level: 0,
          headingAlign: '',
          tocLabel: index === 0 ? 'Начало' : null,
          paragraphs: chunk,
        });
      });
      continue;
    }
    const chunks = splitParagraphs(chapter.paragraphs, MAX_SECTION_CHARS);
    if (!chunks.length) {
      drafts.push({
        heading: chapter.heading,
        level: chapter.level,
        headingAlign: chapter.headingAlign,
        tocLabel: chapter.heading,
        paragraphs: [],
      });
      continue;
    }
    chunks.forEach((chunk, index) => {
      drafts.push({
        heading: index === 0 ? chapter.heading : '',
        level: index === 0 ? chapter.level : 0,
        headingAlign: index === 0 ? chapter.headingAlign : '',
        tocLabel: index === 0 ? chapter.heading : null,
        paragraphs: chunk,
      });
    });
  }

  if (!drafts.length) {
    drafts.push({heading: '', level: 0, headingAlign: '', tocLabel: fallbackTitle || 'Начало', paragraphs: []});
  }
  return drafts;
}

// ------------------------------------------------------------------ HTML rendering

function renderRunsHtml(runs: RtfRun[]): string {
  const parts: string[] = [];
  for (const run of runs) {
    if (!run.text) continue;
    let html = escapeHtml(run.text)
      .replace(/\t/g, '&#160;&#160;&#160;&#160;')
      .replace(/\n/g, '<br/>');
    if (run.sup) html = `<sup>${html}</sup>`;
    else if (run.sub) html = `<sub>${html}</sub>`;
    if (run.strike) html = `<s>${html}</s>`;
    if (run.underline) html = `<u>${html}</u>`;
    if (run.italic) html = `<em>${html}</em>`;
    if (run.bold) html = `<strong>${html}</strong>`;
    parts.push(html);
  }
  return parts.join('');
}

function paragraphStyleAttr(paragraph: RtfParagraph, heading: boolean): string {
  const styles: string[] = [];
  if (paragraph.align === 'center') styles.push('text-align:center !important');
  else if (paragraph.align === 'right') styles.push('text-align:right !important');
  if (!heading) {
    if (paragraph.indentLeft) styles.push(`margin-left:${Math.round(paragraph.indentLeft / 15)}px`);
    if (paragraph.indentFirst) styles.push(`text-indent:${Math.round(paragraph.indentFirst / 15)}px !important`);
  }
  return styles.length ? ` style="${escapeHtml(styles.join(';'))}"` : '';
}

function renderParagraphHtml(paragraph: RtfParagraph): string {
  const inner = renderRunsHtml(paragraph.runs);
  if (!inner) return '';
  return `<p${paragraphStyleAttr(paragraph, false)}>${inner}</p>`;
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

// ------------------------------------------------------------------ public builder

/**
 * Build a foliate-js compatible book object from RTF bytes.
 * Throws when the input does not look like an RTF document at all.
 */
export function buildRtfBook(buffer: ArrayBuffer, options: RtfBookOptions = {}): RtfBookResult {
  const allBytes = new Uint8Array(buffer);
  if (!looksLikeRtf(allBytes)) {
    throw new Error('Файл не является документом RTF');
  }
  const startOffset = allBytes.length >= 3 && allBytes[0] === 0xef && allBytes[1] === 0xbb && allBytes[2] === 0xbf ? 3 : 0;
  const maxLength = startOffset + MAX_RTF_BYTES;
  const bytes = allBytes.length > maxLength ? allBytes.subarray(startOffset, maxLength) : allBytes.subarray(startOffset);
  const initialCodepage = prescanCodepage(bytes);
  const styleLevels = extractStyleHeadingLevels(bytes);

  const parser = new RtfParser(bytes, initialCodepage);
  const parsed = parser.parse();
  const paragraphs = parsed.paragraphs;
  assignHeadingLevels(paragraphs, styleLevels);
  const {chapters, hasHeadings} = buildChapters(paragraphs);

  const optionTitle = (options.title || '').trim();
  const optionAuthor = (options.author || '').trim();
  const infoTitle = cleanInfoText(parsed.info.title);
  const infoAuthor = cleanInfoText(parsed.info.author);
  const infoSubject = cleanInfoText(parsed.info.subject);

  const firstHeading = chapters.find((chapter) => chapter.heading)?.heading || '';
  const titleBase = infoTitle || optionTitle;
  const drafts = buildSectionDrafts(chapters, hasHeadings, titleBase || '');
  const title = titleBase || firstHeading || 'Текст';
  const author = infoAuthor || optionAuthor;

  const plainSample = paragraphs
    .map((paragraph) => paragraph.text)
    .join('\n')
    .slice(0, 40000);
  const textLength = paragraphs.reduce((sum, paragraph) => sum + paragraph.text.length, 0);
  const lang = detectLanguage(plainSample);

  const sections: FoliateSection[] = [];
  const sectionHtml: string[] = [];
  const toc: FoliateTocItem[] = [];
  const urls = new Set<string>();

  drafts.forEach((draft, index) => {
    const id = 's' + index;
    const parts: string[] = [];
    if (draft.heading) {
      const level = clampNumber(draft.level || 2, 1, 3);
      const tag = level === 1 ? 'h1' : level === 2 ? 'h2' : 'h3';
      const styleAttr =
        draft.headingAlign === 'center'
          ? ' style="text-align:center !important"'
          : draft.headingAlign === 'right'
            ? ' style="text-align:right !important"'
            : '';
      parts.push(
        `<${tag} class="rtf-heading" id="h${index}"${styleAttr}>${escapeHtml(draft.heading)}</${tag}>`,
      );
    }
    for (const paragraph of draft.paragraphs) {
      const html = renderParagraphHtml(paragraph);
      if (html) parts.push(html);
    }
    const markup = parts.join('\n') || '<p></p>';
    const html = makeSectionHtml(markup, draft.heading || title, lang);
    sectionHtml.push(html);
    let cachedUrl: string | null = null;

    const section: FoliateSection = {
      id,
      size: Math.max(1, draft.paragraphs.reduce((sum, paragraph) => sum + paragraph.text.length, 0) + draft.heading.length),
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
      ...(infoSubject ? {description: infoSubject} : {}),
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
    textLength,
    html: sectionHtml,
  };
}

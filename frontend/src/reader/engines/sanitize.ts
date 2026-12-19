// Security helpers for rendering untrusted e-book content.
//
// Everything that ends up inside a `blob:` iframe (which foliate renders with
// `allow-same-origin allow-scripts` for WebKit compatibility) must pass through
// these sanitizers BEFORE the document reaches the iframe. `sanitizeDocument`
// is an additional in-place pass for documents that are already loaded.

export type ResourceKind = 'image' | 'css' | 'font' | 'link' | 'media';

export type SanitizedMarkupMime = 'application/xhtml+xml' | 'text/html' | 'image/svg+xml';

export interface SanitizedMarkup {
  markup: string;
  mime: SanitizedMarkupMime;
}

const FORBIDDEN_TAGS = new Set([
  'script',
  'iframe',
  'frame',
  'frameset',
  'object',
  'embed',
  'applet',
  'form',
  'input',
  'button',
  'textarea',
  'select',
  'base',
  'foreignobject',
  // SVG animation / scripting elements that could rewrite URLs at runtime.
  'animate',
  'animatemotion',
  'animatetransform',
  'set',
  'discard',
  'handler',
]);

// Attributes that carry a single URL.
const URL_ATTRIBUTES = new Set([
  'href',
  'xlink:href',
  'src',
  'poster',
  'data',
  'action',
  'formaction',
  'background',
  'cite',
  'longdesc',
  'ping',
  'usemap',
  'manifest',
  'codebase',
  'classid',
  'archive',
  'dynsrc',
  'lowsrc',
  'profile',
  'xml:base',
]);

// SVG presentation attributes that may contain `url(...)` references.
const CSS_URL_ATTRIBUTES = new Set([
  'fill',
  'stroke',
  'filter',
  'clip-path',
  'mask',
  'marker-start',
  'marker-mid',
  'marker-end',
  'marker',
  'cursor',
  'color-profile',
  'style',
]);

const ALLOWED_BINARY_EXACT = new Set([
  'application/vnd.ms-opentype',
  'application/vnd.ms-fontobject',
  'application/x-font-ttf',
  'application/x-font-otf',
  'application/x-font-truetype',
  'application/x-font-opentype',
  'application/font-woff',
  'application/font-sfnt',
]);

// Strip ASCII control characters and whitespace that browsers ignore when
// parsing URL schemes (e.g. "java\tscript:").
function normalizeUrlForCheck(raw: string): string {
  return String(raw || '')
    .replace(/[\u0000-\u0020\u007f-\u009f]/g, '')
    .trim();
}

/**
 * Returns true when a URL is safe to keep in book content.
 *
 * Allowed: fragments, relative paths, single-slash root-relative paths,
 * `blob:` URLs, data:image/* (raster only) for image/css resources and
 * `mailto:` for links. Everything with a scheme (http, https, file,
 * javascript, vbscript, ...) or protocol-relative (`//`, `\\`) is rejected.
 */
export function isAllowedResourceUrl(rawUrl: string, kind: ResourceKind = 'image'): boolean {
  if (typeof rawUrl !== 'string') return false;
  const url = normalizeUrlForCheck(rawUrl);
  if (!url) return true;
  if (url.startsWith('#')) return true;
  // Protocol-relative URLs (including backslash tricks browsers normalize).
  if (url.startsWith('//') || url.startsWith('\\\\') || url.startsWith('/\\') || url.startsWith('\\/')) {
    return false;
  }
  const schemeMatch = /^([a-z][a-z0-9+.-]*):/i.exec(url);
  if (!schemeMatch) return true; // relative path or single-slash root-relative path
  const scheme = schemeMatch[1].toLowerCase();
  if (scheme === 'blob') return /^blob:/i.test(url);
  if (scheme === 'data') {
    if (kind === 'image' || kind === 'css') {
      // Only raster images; data:image/svg+xml and data:text/html are rejected.
      return /^data:image\/(?:png|jpe?g|gif|webp|avif|bmp|x-icon|vnd\.microsoft\.icon)[;,]/i.test(url);
    }
    return false;
  }
  if (kind === 'link' && scheme === 'mailto') return /^mailto:[^<>"']*$/i.test(url);
  return false;
}

/** Only http(s) and mailto links may ever be handed to the OS/browser. */
export function isSafeExternalLink(rawUrl: string): boolean {
  const url = normalizeUrlForCheck(rawUrl);
  if (!url) return false;
  if (/^mailto:[^<>"']*$/i.test(url)) return true;
  if (!/^https?:\/\//i.test(url)) return false;
  try {
    const parsed = new URL(url);
    return parsed.protocol === 'http:' || parsed.protocol === 'https:';
  } catch {
    return false;
  }
}

/**
 * Sanitize CSS text (stylesheets and inline `style` attributes).
 *
 * Removes `@import`, `expression()`, `javascript:`/`vbscript:`, `behavior`,
 * `-moz-binding` and any `url(...)` that is not a blob:/relative/data:image
 * resource.
 */
function decodeCssEscapes(value: string): string {
  if (!value.includes('\\')) return value;
  try {
    // CSS line continuations, then hex escapes (`\69 mport` → `import`) and
    // single-character escapes. Decoding first means escape obfuscation cannot
    // hide `@import`, `url(http://...)`, `expression(` etc. from the filters
    // below.
    return value
      .replace(/\\(?:\r\n|[\n\r\f])/g, '')
      .replace(/\\([0-9a-fA-F]{1,6})[ \t\r\n\f]?|\\([\s\S])/g, (_match, hex: string | undefined, ch: string | undefined) => {
        if (hex) {
          const codePoint = parseInt(hex, 16);
          if (Number.isFinite(codePoint) && codePoint > 0 && codePoint <= 0x10ffff) {
            try {
              return String.fromCodePoint(codePoint);
            } catch {
              return '';
            }
          }
          return '';
        }
        return ch ?? '';
      });
  } catch {
    return value;
  }
}

export function sanitizeCssText(css: string): string {
  if (typeof css !== 'string' || !css) return '';
  try {
    let out = css;
    // Comments are not needed for rendering and only obscure constructs.
    out = out.replace(/\/\*[\s\S]*?\*\//g, '');
    // Normalize CSS escapes so obfuscated keywords/URLs are still recognized.
    out = decodeCssEscapes(out);

    // Strip all @import rules (both string and url() forms).
    out = out.replace(/@import\b[^;{}]*(?:;|$)/gi, '');
    // In case a malformed @import was followed by a block, neutralize it too.
    out = out.replace(/@import\b/gi, '');

    // Filter url(...) references.
    out = out.replace(
      /url\(\s*(?:"([^"]*)"|'([^']*)'|([^)]*?))\s*\)/gi,
      (match, dq: string | undefined, sq: string | undefined, bare: string | undefined) => {
        const raw = String(dq ?? sq ?? bare ?? '').trim();
        return isAllowedResourceUrl(raw, 'css') ? match : 'url("")';
      },
    );

    // image-set("http://...") accepts bare strings; drop unsafe image-set calls.
    out = out.replace(/(?:-webkit-)?image-set\(([^)]*)\)/gi, (match, inner: string) => {
      const urls = inner.match(/["'][^"']*["']/g) || [];
      for (const quoted of urls) {
        const value = quoted.slice(1, -1);
        if (!isAllowedResourceUrl(value, 'image')) return 'none';
      }
      return match;
    });

    // IE-era scriptable CSS: neutralize the dangerous identifiers entirely so
    // the resulting text contains no `expression(`, `behavior:`, etc.
    out = out.replace(/\bexpression\s*\(/gi, 'blocked-fn(');
    out = out.replace(/\b(?:java|vb)script\s*:/gi, 'blocked-scheme:');
    out = out.replace(/(^|[;{\s])(?:behavior|-moz-binding|-o-link(?:-source)?)\s*:[^;}]*;?/gi, '$1');

    return out;
  } catch {
    return '';
  }
}

function isForbiddenElement(el: Element): boolean {
  const tag = (el.localName || el.tagName || '').toLowerCase();
  if (FORBIDDEN_TAGS.has(tag)) return true;
  if (tag === 'meta') {
    const equiv = (el.getAttribute('http-equiv') || '').trim().toLowerCase();
    if (equiv === 'refresh') return true;
  }
  if (tag === 'link') {
    const rel = (el.getAttribute('rel') || '').toLowerCase().split(/\s+/);
    if (rel.includes('import')) return true;
  }
  return false;
}

function sanitizeSrcset(value: string): string {
  const kept: string[] = [];
  for (const part of String(value || '').split(',')) {
    const trimmed = part.trim();
    if (!trimmed) continue;
    const url = trimmed.split(/\s+/)[0] || '';
    if (isAllowedResourceUrl(url, 'image')) kept.push(trimmed);
  }
  return kept.join(', ');
}

function attrKind(el: Element, attrName: string, localName: string): ResourceKind {
  const tag = (el.localName || el.tagName || '').toLowerCase();
  if (attrName === 'href' || attrName === 'xlink:href' || localName === 'href') {
    if (tag === 'img' || tag === 'image') return 'image';
    if (tag === 'video' || tag === 'audio' || tag === 'source' || tag === 'track') return 'media';
    if (tag === 'a' || tag === 'area') return 'link';
    return 'link';
  }
  if (attrName === 'poster' || attrName === 'src' || attrName === 'data' || attrName === 'background') {
    return tag === 'video' || tag === 'audio' || tag === 'source' || tag === 'track' ? 'media' : 'image';
  }
  return 'image';
}

/**
 * Sanitize a DOM document in place (works for both HTML and XML documents,
 * including live iframe documents and detached DOMParser documents).
 */
export function sanitizeDocument(doc: Document): void {
  if (!doc) return;
  try {
    const root = doc.documentElement;
    if (!root) return;
    const elements = Array.from(doc.querySelectorAll('*'));
    for (const el of elements) {
      // Skip descendants of already removed elements.
      if (el !== root && !el.isConnected) continue;
      if (isForbiddenElement(el)) {
        el.remove();
        continue;
      }
      const tag = (el.localName || el.tagName || '').toLowerCase();
      const attrs = Array.from(el.attributes || []);
      for (const attr of attrs) {
        const name = (attr.name || '').toLowerCase();
        const local = (attr.localName || name).toLowerCase();
        if (!attr.ownerElement) continue; // already removed

        // Inline event handlers.
        if (name.startsWith('on') || local.startsWith('on')) {
          el.removeAttributeNode(attr);
          continue;
        }
        if (name === 'srcdoc' || name === 'formaction' || name === 'ping' || name === 'nonce') {
          el.removeAttributeNode(attr);
          continue;
        }
        if (name === 'target' && (tag === 'a' || tag === 'area' || tag === 'form' || tag === 'base')) {
          el.removeAttributeNode(attr);
          continue;
        }
        if (name === 'style' || local === 'style') {
          const clean = sanitizeCssText(attr.value);
          if (clean.trim()) el.setAttribute(attr.name, clean);
          else el.removeAttributeNode(attr);
          continue;
        }
        if (name === 'srcset' || name === 'imagesrcset') {
          const clean = sanitizeSrcset(attr.value);
          if (clean) el.setAttribute(attr.name, clean);
          else el.removeAttributeNode(attr);
          continue;
        }
        if (URL_ATTRIBUTES.has(name) || URL_ATTRIBUTES.has(local)) {
          const kind = attrKind(el, name, local);
          if (!isAllowedResourceUrl(attr.value, kind)) el.removeAttributeNode(attr);
          continue;
        }
        if (CSS_URL_ATTRIBUTES.has(local) && /url\s*\(/i.test(attr.value)) {
          const clean = sanitizeCssText(attr.value);
          if (clean.trim()) el.setAttribute(attr.name, clean);
          else el.removeAttributeNode(attr);
          continue;
        }
      }

      if (tag === 'style') {
        // Never remove the element itself here: foliate injects empty <style>
        // placeholders into the live document and keeps references to them.
        const original = el.textContent || '';
        if (original) el.textContent = sanitizeCssText(original);
      }
    }
  } catch {
    // Never let sanitization break the caller; worst case the document stays
    // as-is, which callers handle via CSP / additional checks.
  }
}

function parseAsXml(input: string): Document | null {
  try {
    const doc = new DOMParser().parseFromString(input, 'application/xhtml+xml');
    if (!doc || !doc.documentElement) return null;
    if (doc.getElementsByTagName('parsererror').length > 0) return null;
    // A parser error document can also be returned with a namespaced root.
    const ns = doc.documentElement.namespaceURI || '';
    if (/parsererror/i.test(doc.documentElement.localName || '') || /parsererror/i.test(ns)) return null;
    if (!ns) return null;
    return doc;
  } catch {
    return null;
  }
}

function sanitizeAsHtml(input: string): string | null {
  try {
    const htmlDoc = new DOMParser().parseFromString(input, 'text/html');
    if (!htmlDoc || !htmlDoc.documentElement) return null;
    sanitizeDocument(htmlDoc);
    let doctype = '<!DOCTYPE html>';
    try {
      if (htmlDoc.doctype) doctype = new XMLSerializer().serializeToString(htmlDoc.doctype);
    } catch {
      doctype = '<!DOCTYPE html>';
    }
    return doctype + '\n' + htmlDoc.documentElement.outerHTML;
  } catch {
    return null;
  }
}

/**
 * Sanitize an HTML string, always parsing and serializing it as HTML
 * (no XML attempt). Output is safe to serve as `text/html`.
 */
export function sanitizeHtmlString(input: string): string {
  if (typeof input !== 'string' || !input) return '';
  return sanitizeAsHtml(input) ?? '';
}

/**
 * Sanitize an HTML/XHTML/SVG string and report which MIME type the result
 * must be served with. XML-serialized output is served as
 * `application/xhtml+xml` (or `image/svg+xml`) so empty tags stay
 * well-formed; the HTML fallback is served as `text/html`.
 */
export function sanitizeMarkup(input: string): SanitizedMarkup {
  if (typeof input !== 'string' || !input) return {markup: '', mime: 'text/html'};
  try {
    const xmlDoc = parseAsXml(input);
    if (xmlDoc) {
      const rootName = (xmlDoc.documentElement.localName || '').toLowerCase();
      const isSvg = rootName === 'svg';
      sanitizeDocument(xmlDoc);
      let markup = '';
      try {
        markup = new XMLSerializer().serializeToString(xmlDoc);
      } catch {
        markup = '';
      }
      if (markup) {
        return {markup, mime: isSvg ? 'image/svg+xml' : 'application/xhtml+xml'};
      }
    }

    // Fallback: parse as HTML (also handles malformed XHTML and HTML entities
    // without DTD definitions).
    const markup = sanitizeAsHtml(input);
    if (markup == null) return {markup: '', mime: 'text/html'};
    return {markup, mime: 'text/html'};
  } catch {
    return {markup: '', mime: 'text/html'};
  }
}

/** Sanitize an HTML/XHTML/SVG string and return the sanitized markup. */
export function sanitizeXhtmlString(html: string): string {
  return sanitizeMarkup(html).markup;
}

/** Escape text for safe interpolation into HTML markup. */
export function escapeHtml(value: string): string {
  return String(value ?? '').replace(/[&<>"']/g, (ch) => {
    switch (ch) {
      case '&':
        return '&amp;';
      case '<':
        return '&lt;';
      case '>':
        return '&gt;';
      case '"':
        return '&quot;';
      case "'":
        return '&#39;';
      default:
        return ch;
    }
  });
}

export type {SanitizedMarkup as SanitizedMarkupResult};

/** True for binary resource MIME types we allow through untouched. */
export function isAllowedBinaryMime(type: string): boolean {
  const mime = String(type || '').split(';')[0].trim().toLowerCase();
  if (!mime) return false;
  if (mime === 'image/svg+xml') return false;
  if (mime.startsWith('image/') || mime.startsWith('font/') || mime.startsWith('audio/') || mime.startsWith('video/')) {
    return true;
  }
  if (mime.startsWith('application/font-') || mime.startsWith('application/x-font-')) return true;
  return ALLOWED_BINARY_EXACT.has(mime);
}

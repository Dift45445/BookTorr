import './engines.css';
// The wasm binaries are passed to djvu-rs init() explicitly: Vite's dev-mode
// dependency optimizer rewrites `import.meta.url` inside pre-bundled deps, so
// djvu-rs' built-in `new URL(..., import.meta.url)` cannot locate the wasm in
// `vite dev`. `?url` imports work in both dev and production builds.
import simdWasmUrl from '../../../node_modules/djvu-rs/simd128/djvu_rs_bg.wasm?url';
import scalarWasmUrl from '../../../node_modules/djvu-rs/scalar/djvu_rs_bg.wasm?url';
import type {WasmDocument, WasmLazyDocument} from 'djvu-rs';
import {readerFetch, readerFetchBlob} from '../url';
import type {
  ReaderBookInfo,
  ReaderEngine,
  ReaderEngineHost,
  ReaderFormat,
  ReaderLocation,
  ReaderSavedPosition,
  ReaderSettings,
  ReaderThemePalette,
} from '../types';
import {applyPaletteVars, clamp, clamp01, errorToMessage, isAbortLike} from './common';

const RENDER_MARGIN_PX = 500;
const MAX_CONCURRENCY = 1;
const MAX_RENDER_PIXELS = 10_000_000;
const MIN_DPI = 24;
const MAX_DPI = 300;

type SlotState = 'idle' | 'queued' | 'rendering' | 'done' | 'error';

interface DjvuPageInfo {
  width: number;
  height: number;
  dpi: number;
}

interface DjvuDocumentAdapter {
  pageCount(): number;
  pageInfo(index: number): Promise<DjvuPageInfo>;
  renderPage(index: number, targetDpi: number): Promise<ImageData>;
  destroy(): void;
}

interface DjvuPageSlot {
  index: number;
  el: HTMLDivElement;
  label: HTMLDivElement;
  canvas: HTMLCanvasElement | null;
  ratio: number;
  cssWidth: number;
  cssHeight: number;
  state: SlotState;
  renderKey: string;
  token: number;
}

function toImageData(pixels: Uint8ClampedArray | Uint8Array, width: number, height: number): ImageData {
  // `WasmPixmap.view()` actually returns a `Uint8Array` at runtime (despite
  // the bundled d.ts saying Uint8ClampedArray), and `ImageData` rejects plain
  // Uint8Array input. Re-wrap the same memory as Uint8ClampedArray (no copy);
  // the ImageData constructor then copies the pixels.
  let clamped: Uint8ClampedArray;
  if (pixels instanceof Uint8ClampedArray) {
    clamped = pixels;
  } else {
    clamped = new Uint8ClampedArray(pixels.buffer as ArrayBuffer, pixels.byteOffset, pixels.byteLength);
  }
  return new ImageData(clamped as Uint8ClampedArray<ArrayBuffer>, width, height);
}

function makeLazyAdapter(doc: WasmLazyDocument): DjvuDocumentAdapter {
  let freed = false;
  return {
    pageCount: () => doc.page_count(),
    async pageInfo(index: number): Promise<DjvuPageInfo> {
      const info = await doc.page_info(index);
      const width = Number(info?.[0] || 0);
      const height = Number(info?.[1] || 0);
      const dpi = Number(info?.[2] || 0);
      return {width, height, dpi: dpi > 0 ? dpi : 72};
    },
    async renderPage(index: number, targetDpi: number): Promise<ImageData> {
      const pixmap = await doc.render_page(index, targetDpi);
      try {
        const width = pixmap.width();
        const height = pixmap.height();
        if (!width || !height) throw new Error('Пустая страница DjVu');
        // `new ImageData(view, w, h)` copies the pixels out of wasm memory,
        // so the pixmap can be freed immediately afterwards.
        return toImageData(pixmap.view() as Uint8ClampedArray | Uint8Array, width, height);
      } finally {
        try {
          pixmap.free();
        } catch {
          // ignore double-free safety
        }
      }
    },
    destroy(): void {
      if (freed) return;
      freed = true;
      try {
        doc.free();
      } catch {
        // ignore
      }
    },
  };
}

function makeMemoryAdapter(doc: WasmDocument): DjvuDocumentAdapter {
  let freed = false;
  return {
    pageCount: () => doc.page_count(),
    async pageInfo(index: number): Promise<DjvuPageInfo> {
      const page = doc.page(index);
      try {
        const dpi = Number(page.dpi() || 0) || 72;
        const width = page.width_at(dpi);
        const height = page.height_at(dpi);
        return {width, height, dpi};
      } finally {
        try {
          page.free();
        } catch {
          // ignore
        }
      }
    },
    async renderPage(index: number, targetDpi: number): Promise<ImageData> {
      const page = doc.page(index);
      try {
        const width = page.width_at(targetDpi);
        const height = page.height_at(targetDpi);
        if (!width || !height) throw new Error('Пустая страница DjVu');
        const pixels = page.render(targetDpi);
        if (!pixels || pixels.length !== width * height * 4) {
          throw new Error('Некорректный размер отрендеренной страницы DjVu');
        }
        return toImageData(pixels, width, height);
      } finally {
        try {
          page.free();
        } catch {
          // ignore
        }
      }
    },
    destroy(): void {
      if (freed) return;
      freed = true;
      try {
        doc.free();
      } catch {
        // ignore
      }
    },
  };
}

export class DjvuReaderEngine implements ReaderEngine {
  readonly format: ReaderFormat = 'djvu';
  readonly reflowable = false;

  private host: ReaderEngineHost | null = null;
  private settings: ReaderSettings | null = null;
  private palette: ReaderThemePalette | null = null;
  private destroyed = false;
  private ready = false;

  private abortController: AbortController | null = null;
  private rootEl: HTMLDivElement | null = null;
  private scrollEl: HTMLDivElement | null = null;
  private pagesEl: HTMLDivElement | null = null;

  private adapter: DjvuDocumentAdapter | null = null;
  private totalPages = 0;

  private slots: DjvuPageSlot[] = [];
  private baseRatio = 1.4142;
  private layoutSignature = '';

  private observer: IntersectionObserver | null = null;
  private resizeObserver: ResizeObserver | null = null;
  private visible = new Set<number>();
  private queue: number[] = [];
  private activeRenders = 0;

  private scrollRaf = 0;
  private resizeRaf = 0;

  private lastReported: ReaderLocation | null = null;
  // While restoring a saved scroll fraction, placeholder pages still use page
  // 1's aspect ratio; re-apply the fraction when real page sizes arrive.
  private pendingRestoreFraction: number | null = null;

  // ------------------------------------------------------------------ mount

  async mount(host: ReaderEngineHost): Promise<void> {
    if (this.host) throw new Error('DjVu engine is already mounted');
    this.host = host;
    this.settings = host.settings;
    this.palette = host.palette;
    this.destroyed = false;
    this.abortController = new AbortController();
    this.buildShell();

    try {
      host.reportLoad({phase: 'downloading', loaded: 0, total: 0});
      const mod = await import('djvu-rs');
      if (this.destroyed) return;
      const simdSupported = typeof mod.wasmSimd128Supported === 'function' ? mod.wasmSimd128Supported() : true;
      await mod.default(simdSupported ? simdWasmUrl : scalarWasmUrl);
      if (this.destroyed) return;

      const adapter = await this.openDocument(mod, host);
      if (!adapter || this.destroyed) return;

      const pageCount = adapter.pageCount();
      if (!pageCount || pageCount < 1) {
        adapter.destroy();
        throw new Error('DjVu не содержит страниц');
      }
      this.adapter = adapter;
      this.totalPages = pageCount;
      host.reportLoad({phase: 'parsing'});

      let firstInfo: DjvuPageInfo | null = null;
      try {
        firstInfo = await adapter.pageInfo(0);
      } catch (err) {
        if (this.destroyed) return;
        console.warn('Failed to read DjVu page 1 info', err);
      }
      if (this.destroyed) return;
      if (firstInfo && firstInfo.width > 0 && firstInfo.height > 0) {
        this.baseRatio = firstInfo.height / firstInfo.width;
      }

      const fallbackName = (host.request.fileName || '').replace(/\.[a-z0-9]+$/i, '').trim();
      const info: ReaderBookInfo = {
        title: (host.request.title || '').trim() || fallbackName || 'DjVu',
        author: (host.request.author || '').trim(),
        format: 'djvu',
        reflowable: false,
        toc: [],
        totalPages: pageCount,
        supportsSearch: false,
        supportsReflowSettings: false,
      };

      this.buildPages(pageCount);
      this.applyLayout(false);
      this.attachObservers();
      this.restoreInitialPosition(host.initialPosition);
      this.primeVisible();

      this.ready = true;
      host.reportLoad({phase: 'ready'});
      host.reportReady(info);
      this.updateLocation(true);
    } catch (err) {
      if (this.destroyed) {
        this.teardown();
        return;
      }
      const message = this.friendlyError(err);
      host.reportLoad({phase: 'error', message});
      host.reportError(message, err);
      this.teardown();
      throw new Error(message);
    }
  }

  private async openDocument(
    mod: typeof import('djvu-rs'),
    host: ReaderEngineHost,
  ): Promise<DjvuDocumentAdapter | null> {
    const {bookId, sourceId} = host.request;
    let totalSize = 0;
    try {
      const head = await readerFetch(bookId, sourceId, {
        method: 'HEAD',
        signal: this.abortController?.signal,
      });
      totalSize = Math.max(0, Math.trunc(Number(head.headers.get('content-length') || 0) || 0));
    } catch (err) {
      if (this.destroyed || isAbortLike(err)) throw err;
      totalSize = 0;
    }
    if (this.destroyed) return null;

    if (totalSize > 0) {
      try {
        const lazyDoc = await mod.WasmLazyDocument.open(totalSize, async (offset: number, len: number) => {
          const start = Math.max(0, Math.trunc(Number(offset) || 0));
          const length = Math.max(0, Math.trunc(Number(len) || 0));
          if (length <= 0) return new Uint8Array(0);
          const end = start + length - 1;
          const res = await readerFetch(bookId, sourceId, {
            headers: {Range: `bytes=${start}-${end}`},
            signal: this.abortController?.signal,
          });
          if (res.status === 206) {
            const buf = new Uint8Array(await res.arrayBuffer());
            if (buf.byteLength < length) throw new Error('Сервер вернул неполный диапазон DjVu');
            return buf.byteLength === length ? buf : buf.slice(0, length);
          }
          // Server ignored Range and returned the whole file.
          const full = new Uint8Array(await res.arrayBuffer());
          if (full.byteLength >= start + length) return full.slice(start, start + length);
          throw new Error('Сервер не поддерживает чтение DjVu по диапазонам');
        });
        if (this.destroyed) {
          try {
            lazyDoc.free();
          } catch {
            // ignore
          }
          return null;
        }
        return makeLazyAdapter(lazyDoc);
      } catch (err) {
        if (this.destroyed || isAbortLike(err)) throw err;
        console.warn('DjVu lazy open failed, falling back to full download', err);
      }
    }
    if (this.destroyed) return null;

    // Fallback: download the whole file and parse in memory.
    host.reportLoad({phase: 'downloading', loaded: 0, total: 0});
    const blob = await readerFetchBlob(bookId, sourceId, {
      signal: this.abortController?.signal,
      onProgress: (loaded, total) => {
        if (!this.destroyed) host.reportLoad({phase: 'downloading', loaded, total});
      },
    });
    if (this.destroyed) return null;
    host.reportLoad({phase: 'parsing'});
    const bytes = new Uint8Array(await blob.arrayBuffer());
    if (this.destroyed) return null;
    let doc: WasmDocument;
    try {
      doc = mod.WasmDocument.from_bytes(bytes);
    } catch {
      throw new Error('Не удалось открыть DjVu: файл повреждён или не является DjVu');
    }
    return makeMemoryAdapter(doc);
  }

  // ------------------------------------------------------------------ DOM

  private buildShell(): void {
    const host = this.host;
    if (!host) return;
    const root = document.createElement('div');
    root.className = 'bt-reader-fixed bt-reader-djvu';
    root.dataset.readerEngine = 'djvu';
    if (this.palette) applyPaletteVars(root, this.palette);

    const scrollEl = document.createElement('div');
    scrollEl.className = 'bt-reader-fixed-scroll';
    scrollEl.tabIndex = 0;
    scrollEl.setAttribute('role', 'region');
    scrollEl.setAttribute('aria-label', host.request.title ? `Просмотр DjVu: ${host.request.title}` : 'Просмотр DjVu');

    const pagesEl = document.createElement('div');
    pagesEl.className = 'bt-reader-fixed-pages';

    scrollEl.append(pagesEl);
    root.append(scrollEl);
    host.root.append(root);

    this.rootEl = root;
    this.scrollEl = scrollEl;
    this.pagesEl = pagesEl;
    scrollEl.addEventListener('scroll', this.onScroll, {passive: true});
  }

  private buildPages(total: number): void {
    const pagesEl = this.pagesEl;
    if (!pagesEl) return;
    pagesEl.replaceChildren();
    this.slots = [];
    for (let i = 0; i < total; i++) {
      const el = document.createElement('div');
      el.className = 'bt-reader-fixed-page bt-reader-djvu-page';
      el.dataset.page = String(i);
      el.setAttribute('aria-label', `Страница ${i + 1}`);

      const label = document.createElement('div');
      label.className = 'bt-reader-fixed-page-label bt-reader-djvu-page-label';
      label.textContent = String(i + 1);
      el.append(label);
      pagesEl.append(el);

      this.slots.push({
        index: i,
        el,
        label,
        canvas: null,
        ratio: this.baseRatio,
        cssWidth: 0,
        cssHeight: 0,
        state: 'idle',
        renderKey: '',
        token: 0,
      });
    }
  }

  // ------------------------------------------------------------------ layout

  private metrics(): {availW: number; availH: number} {
    const sc = this.scrollEl;
    if (!sc) return {availW: 600, availH: 800};
    const style = window.getComputedStyle(sc);
    const padX = (parseFloat(style.paddingLeft) || 0) + (parseFloat(style.paddingRight) || 0);
    const padY = (parseFloat(style.paddingTop) || 0) + (parseFloat(style.paddingBottom) || 0);
    return {
      availW: Math.max(160, sc.clientWidth - padX),
      availH: Math.max(160, sc.clientHeight - padY),
    };
  }

  private currentPixelRatio(): number {
    const dpr = typeof window !== 'undefined' && Number.isFinite(window.devicePixelRatio) ? window.devicePixelRatio : 1;
    return clamp(dpr || 1, 1, 3);
  }

  private zoom(): number {
    return clamp(Number(this.settings?.fixedZoom) || 1, 0.25, 4);
  }

  private fitMode(): 'width' | 'page' {
    return this.settings?.fixedFit === 'page' ? 'page' : 'width';
  }

  private computeBox(ratio: number, m: {availW: number; availH: number}): {cssWidth: number; cssHeight: number} {
    const safeRatio = ratio > 0 && Number.isFinite(ratio) ? ratio : 1.4142;
    const zoom = this.zoom();
    let cssWidth: number;
    let cssHeight: number;
    if (this.fitMode() === 'page') {
      if (m.availW * safeRatio <= m.availH) {
        cssWidth = m.availW;
        cssHeight = m.availW * safeRatio;
      } else {
        cssHeight = m.availH;
        cssWidth = m.availH / safeRatio;
      }
      cssWidth *= zoom;
      cssHeight *= zoom;
    } else {
      cssWidth = m.availW * zoom;
      cssHeight = cssWidth * safeRatio;
    }
    return {
      cssWidth: Math.max(60, Math.round(cssWidth * 100) / 100),
      cssHeight: Math.max(60, Math.round(cssHeight * 100) / 100),
    };
  }

  private layoutSignatureFor(m: {availW: number; availH: number}): string {
    return `${this.fitMode()}|${this.zoom().toFixed(3)}|${Math.round(m.availW)}x${Math.round(m.availH)}|dpr${this.currentPixelRatio().toFixed(2)}`;
  }

  private currentRenderKey(): string {
    return this.layoutSignature || this.layoutSignatureFor(this.metrics());
  }

  private applyLayout(preserveAnchor: boolean): void {
    const sc = this.scrollEl;
    if (!sc || !this.pagesEl) return;
    if (preserveAnchor) this.pendingRestoreFraction = null;
    const anchor = preserveAnchor ? this.captureAnchor() : null;
    const m = this.metrics();
    this.layoutSignature = this.layoutSignatureFor(m);

    for (const slot of this.slots) {
      const box = this.computeBox(slot.ratio, m);
      slot.cssWidth = box.cssWidth;
      slot.cssHeight = box.cssHeight;
      slot.el.style.width = box.cssWidth + 'px';
      slot.el.style.height = box.cssHeight + 'px';
    }

    this.invalidateStaleRenders();

    if (anchor) this.restoreAnchor(anchor);
    if (this.ready) {
      this.primeVisible();
      this.updateLocation(true);
    }
  }

  private invalidateStaleRenders(): void {
    const key = this.currentRenderKey();
    this.queue = [];
    for (const slot of this.slots) {
      if (slot.state === 'rendering' || slot.state === 'queued') {
        slot.token++;
        slot.state = 'idle';
      }
      if ((slot.state === 'done' || slot.state === 'error') && slot.renderKey !== key) {
        slot.state = 'idle';
        slot.renderKey = '';
      }
    }
  }

  private captureAnchor(): {page: number; offset: number} | null {
    const sc = this.scrollEl;
    if (!sc || !this.slots.length) return null;
    const {page} = this.computeScrollState();
    const slot = this.slots[Math.min(page, this.slots.length - 1)];
    if (!slot) return null;
    const offset = slot.el.getBoundingClientRect().top - sc.getBoundingClientRect().top;
    return {page: slot.index, offset};
  }

  private restoreAnchor(anchor: {page: number; offset: number}): void {
    const sc = this.scrollEl;
    if (!sc) return;
    const slot = this.slots[Math.min(anchor.page, this.slots.length - 1)];
    if (!slot) return;
    const delta = slot.el.getBoundingClientRect().top - sc.getBoundingClientRect().top - anchor.offset;
    if (Math.abs(delta) > 0.5) {
      const maxScroll = Math.max(0, sc.scrollHeight - sc.clientHeight);
      sc.scrollTop = clamp(sc.scrollTop + delta, 0, maxScroll);
    }
  }

  private scrollTopForPage(index: number): number {
    const sc = this.scrollEl;
    const slot = this.slots[index];
    if (!sc || !slot) return 0;
    const style = window.getComputedStyle(sc);
    const paddingTop = parseFloat(style.paddingTop) || 0;
    const scRect = sc.getBoundingClientRect();
    const slotRect = slot.el.getBoundingClientRect();
    const contentTop = slotRect.top - scRect.top + sc.scrollTop;
    const maxScroll = Math.max(0, sc.scrollHeight - sc.clientHeight);
    return clamp(contentTop - paddingTop, 0, maxScroll);
  }

  private scrollToPage(index: number): void {
    const sc = this.scrollEl;
    if (!sc || !this.slots.length) return;
    const target = clamp(Math.trunc(index), 0, this.slots.length - 1);
    sc.scrollTop = this.scrollTopForPage(target);
  }

  private computeScrollState(): {page: number; fraction: number} {
    const sc = this.scrollEl;
    const pagesEl = this.pagesEl;
    if (!sc || !pagesEl || !pagesEl.children.length) return {page: 0, fraction: 0};
    const maxScroll = Math.max(0, sc.scrollHeight - sc.clientHeight);
    const fraction = maxScroll > 0 ? clamp01(sc.scrollTop / maxScroll) : 0;
    const lastIndex = pagesEl.children.length - 1;
    if (sc.scrollTop <= 0.5) return {page: 0, fraction};
    if (maxScroll > 0 && sc.scrollTop >= maxScroll - 1) return {page: lastIndex, fraction: 1};

    const scRect = sc.getBoundingClientRect();
    const probe = scRect.top + Math.min(scRect.height * 0.35, 260);
    let page = 0;
    for (let i = 0; i < pagesEl.children.length; i++) {
      const r = (pagesEl.children[i] as HTMLElement).getBoundingClientRect();
      if (r.top <= probe) page = i;
      else break;
    }
    return {page, fraction};
  }

  private primeVisible(): void {
    const sc = this.scrollEl;
    if (!sc || !this.pagesEl) return;
    const scRect = sc.getBoundingClientRect();
    const top = scRect.top - RENDER_MARGIN_PX;
    const bottom = scRect.bottom + RENDER_MARGIN_PX;
    const nextVisible = new Set<number>();
    for (const slot of this.slots) {
      const r = slot.el.getBoundingClientRect();
      if (r.bottom >= top && r.top <= bottom) nextVisible.add(slot.index);
    }
    for (const slot of this.slots) {
      if (slot.state === 'queued' && !nextVisible.has(slot.index)) slot.state = 'idle';
    }
    this.visible = nextVisible;
    for (const index of nextVisible) this.ensureRendered(index);
  }

  // ------------------------------------------------------------------ observers

  private attachObservers(): void {
    const sc = this.scrollEl;
    if (!sc) return;
    if (typeof IntersectionObserver !== 'undefined') {
      this.observer = new IntersectionObserver(this.onIntersect, {
        root: sc,
        rootMargin: `${RENDER_MARGIN_PX}px 0px`,
        threshold: 0,
      });
      for (const slot of this.slots) this.observer.observe(slot.el);
    }
    if (typeof ResizeObserver !== 'undefined') {
      this.resizeObserver = new ResizeObserver(() => this.onResize());
      this.resizeObserver.observe(sc);
    }
  }

  private onScroll = (): void => {
    if (this.destroyed || !this.scrollEl) return;
    if (this.scrollRaf) return;
    this.scrollRaf = requestAnimationFrame(() => {
      this.scrollRaf = 0;
      if (!this.destroyed) this.updateLocation();
    });
  };

  private onIntersect = (entries: IntersectionObserverEntry[]): void => {
    if (this.destroyed) return;
    for (const entry of entries) {
      const index = Number((entry.target as HTMLElement).dataset.page);
      if (!Number.isFinite(index)) continue;
      const slot = this.slots[index];
      if (!slot) continue;
      if (entry.isIntersecting) {
        this.visible.add(index);
        this.ensureRendered(index);
      } else {
        this.visible.delete(index);
        this.unmountSlot(index);
      }
    }
  };

  private onResize = (): void => {
    if (this.destroyed) return;
    if (this.resizeRaf) return;
    this.resizeRaf = requestAnimationFrame(() => {
      this.resizeRaf = 0;
      if (this.destroyed || !this.ready) return;
      const m = this.metrics();
      if (this.layoutSignatureFor(m) !== this.layoutSignature) this.applyLayout(true);
    });
  };

  // ------------------------------------------------------------------ rendering

  private ensureRendered(index: number): void {
    if (this.destroyed || !this.adapter) return;
    const slot = this.slots[index];
    if (!slot) return;
    const key = this.currentRenderKey();
    if ((slot.state === 'done' || slot.state === 'error') && slot.renderKey === key) return;
    if (slot.state === 'queued' || slot.state === 'rendering') return;
    slot.state = 'queued';
    this.queue.push(index);
    this.pumpQueue();
  }

  private pumpQueue(): void {
    if (this.destroyed || !this.adapter) return;
    while (this.activeRenders < MAX_CONCURRENCY && this.queue.length) {
      const index = this.queue.shift();
      if (index == null) break;
      const slot = this.slots[index];
      if (!slot || slot.state !== 'queued') continue;
      slot.state = 'rendering';
      this.activeRenders++;
      void this.renderSlot(index)
        .catch(() => undefined)
        .finally(() => {
          this.activeRenders = Math.max(0, this.activeRenders - 1);
          if (!this.destroyed) {
            this.pumpQueue();
            this.finishPendingRestore();
          }
        });
    }
  }

  private unmountSlot(index: number): void {
    const slot = this.slots[index];
    if (!slot) return;
    if (slot.state === 'idle' && !slot.canvas) return;
    slot.token++;
    slot.state = 'idle';
    slot.renderKey = '';
    const canvas = slot.canvas;
    slot.canvas = null;
    if (canvas) {
      canvas.width = 0;
      canvas.height = 0;
      canvas.remove();
    }
    slot.el.classList.remove('is-error');
    slot.label.textContent = String(index + 1);
  }

  private async renderSlot(index: number): Promise<void> {
    const slot = this.slots[index];
    const adapter = this.adapter;
    if (!slot || !adapter) return;
    const token = ++slot.token;
    const key = this.currentRenderKey();
    try {
      const pageInfo = await adapter.pageInfo(index);
      if (this.destroyed || slot.token !== token || this.adapter !== adapter) return;
      if (!pageInfo || !(pageInfo.width > 0) || !(pageInfo.height > 0)) {
        throw new Error('Некорректный размер страницы DjVu');
      }

      const ratio = pageInfo.height / pageInfo.width;
      if (Math.abs(ratio - slot.ratio) > 0.002) {
        slot.ratio = ratio;
        const box = this.computeBox(ratio, this.metrics());
        slot.cssWidth = box.cssWidth;
        slot.cssHeight = box.cssHeight;
        slot.el.style.width = box.cssWidth + 'px';
        slot.el.style.height = box.cssHeight + 'px';
        // The placeholder height changed, which changes the scrollable height
        // and therefore the scroll fraction; refresh the reported location
        // (or keep the pending restore fraction pinned).
        if (this.pendingRestoreFraction != null) this.applyPendingRestoreFraction();
        if (this.ready) this.updateLocation();
      }

      const nativeDpi = clamp(Number(pageInfo.dpi) || 72, 24, 1200);
      const dpr = this.currentPixelRatio();
      let targetDpi = (slot.cssWidth * dpr * nativeDpi) / pageInfo.width;
      targetDpi = clamp(targetDpi, MIN_DPI, MAX_DPI);
      const outW = (pageInfo.width * targetDpi) / nativeDpi;
      const outH = (pageInfo.height * targetDpi) / nativeDpi;
      const area = outW * outH;
      if (area > MAX_RENDER_PIXELS) {
        targetDpi = Math.max(MIN_DPI, targetDpi * Math.sqrt(MAX_RENDER_PIXELS / area));
      }
      targetDpi = clamp(Math.round(targetDpi), MIN_DPI, MAX_DPI);

      const imageData = await adapter.renderPage(index, targetDpi);
      if (this.destroyed || slot.token !== token || this.adapter !== adapter) return;
      if (!imageData || !imageData.width || !imageData.height) {
        throw new Error('Пустое изображение страницы DjVu');
      }

      const canvas = document.createElement('canvas');
      canvas.width = imageData.width;
      canvas.height = imageData.height;
      canvas.style.width = '100%';
      canvas.style.height = '100%';
      canvas.setAttribute('aria-hidden', 'true');
      const ctx = canvas.getContext('2d', {alpha: false});
      if (!ctx) throw new Error('Canvas 2D context is unavailable');
      ctx.putImageData(imageData, 0, 0);

      const old = slot.canvas;
      slot.canvas = canvas;
      slot.el.insertBefore(canvas, slot.label);
      if (old) {
        old.width = 0;
        old.height = 0;
        old.remove();
      }
      slot.state = 'done';
      slot.renderKey = key;
      slot.el.classList.remove('is-error');
    } catch (err) {
      if (this.destroyed || slot.token !== token || this.adapter !== adapter) return;
      slot.state = 'error';
      slot.renderKey = key;
      slot.el.classList.add('is-error');
      slot.label.textContent = `Стр. ${index + 1}: ошибка`;
      console.warn('DjVu page render failed', index, err);
    }
  }

  // ------------------------------------------------------------------ navigation

  private restoreInitialPosition(position?: ReaderSavedPosition | null): void {
    const sc = this.scrollEl;
    if (!sc || !this.slots.length) return;
    const total = this.slots.length;
    let page: number | null = null;
    let fraction: number | null = null;
    if (position) {
      if (typeof position.page === 'number' && Number.isFinite(position.page)) {
        page = Math.trunc(position.page);
      }
      if (page == null && typeof position.locator === 'string') {
        const match = /^page:(-?\d+)$/.exec(position.locator.trim());
        if (match) page = parseInt(match[1], 10);
      }
      if (typeof position.fraction === 'number' && Number.isFinite(position.fraction)) {
        fraction = clamp01(position.fraction);
      }
    }
    // Prefer the exact scroll fraction (it preserves mid-page positions and
    // matches the saved progress); fall back to the page index for positions
    // saved without a fraction.
    this.pendingRestoreFraction = null;
    if (fraction != null) {
      const maxScroll = Math.max(0, sc.scrollHeight - sc.clientHeight);
      sc.scrollTop = Math.round(fraction * maxScroll);
      this.pendingRestoreFraction = fraction;
    } else if (page != null) {
      sc.scrollTop = this.scrollTopForPage(clamp(page, 0, total - 1));
    } else {
      sc.scrollTop = 0;
    }
  }

  private applyPendingRestoreFraction(): void {
    const sc = this.scrollEl;
    const fraction = this.pendingRestoreFraction;
    if (!sc || fraction == null) return;
    const maxScroll = Math.max(0, sc.scrollHeight - sc.clientHeight);
    sc.scrollTop = Math.round(clamp01(fraction) * maxScroll);
  }

  private finishPendingRestore(): void {
    if (this.pendingRestoreFraction == null) return;
    if (this.queue.length > 0 || this.activeRenders > 0) return;
    this.applyPendingRestoreFraction();
    this.pendingRestoreFraction = null;
    if (this.ready) this.updateLocation(true);
  }

  private goToPage(index: number): void {
    if (!this.scrollEl || !this.slots.length) return;
    this.pendingRestoreFraction = null;
    const target = clamp(Math.trunc(index), 0, this.slots.length - 1);
    this.scrollToPage(target);
    this.ensureRendered(target);
    this.updateLocation(true);
  }

  private goToFractionValue(fraction: number): void {
    const sc = this.scrollEl;
    if (!sc) return;
    this.pendingRestoreFraction = null;
    const value = clamp01(fraction);
    const maxScroll = Math.max(0, sc.scrollHeight - sc.clientHeight);
    sc.scrollTop = Math.round(value * maxScroll);
    this.primeVisible();
    this.updateLocation(true);
  }

  async next(): Promise<void> {
    const sc = this.scrollEl;
    if (!this.ready || this.destroyed || !sc || !this.slots.length) return;
    this.pendingRestoreFraction = null;
    const {page} = this.computeScrollState();
    if (page >= this.slots.length - 1) {
      // Already on the last page: scroll to its end so progress reaches 100%.
      const maxScroll = Math.max(0, sc.scrollHeight - sc.clientHeight);
      if (sc.scrollTop < maxScroll - 1) {
        sc.scrollTop = maxScroll;
        this.primeVisible();
        this.updateLocation(true);
      }
      return;
    }
    this.goToPage(page + 1);
  }

  async prev(): Promise<void> {
    if (!this.ready || this.destroyed || !this.scrollEl) return;
    this.pendingRestoreFraction = null;
    const {page} = this.computeScrollState();
    this.goToPage(Math.max(0, page - 1));
  }

  async goTo(locator: string): Promise<void> {
    if (!this.ready || this.destroyed || !this.scrollEl) return;
    const value = String(locator ?? '').trim();
    if (!value) return;
    if (value.startsWith('page:')) {
      const n = Number(value.slice(5));
      if (Number.isFinite(n)) this.goToPage(Math.trunc(n));
      return;
    }
    if (value.startsWith('fraction:')) {
      const f = Number(value.slice(9));
      if (Number.isFinite(f)) this.goToFractionValue(f);
      return;
    }
    if (/^-?\d+$/.test(value)) {
      this.goToPage(parseInt(value, 10));
      return;
    }
    const hash = /^#?page=(-?\d+)$/i.exec(value);
    if (hash) this.goToPage(parseInt(hash[1], 10));
  }

  async goToFraction(fraction: number): Promise<void> {
    if (!this.ready || this.destroyed || !this.scrollEl) return;
    const value = Number(fraction);
    if (!Number.isFinite(value)) return;
    this.goToFractionValue(value);
  }

  // ------------------------------------------------------------------ location reporting

  private updateLocation(force = false): void {
    if (this.destroyed || !this.host || !this.ready) return;
    if (!this.scrollEl || !this.slots.length) return;
    const {page, fraction} = this.computeScrollState();
    const total = this.slots.length;
    const location: ReaderLocation = {
      fraction,
      percent: Math.round(fraction * 100),
      page,
      totalPages: total,
      label: `Страница ${page + 1} из ${total}`,
      locator: `page:${page}`,
    };
    const prev = this.lastReported;
    if (
      !force &&
      prev &&
      prev.page === location.page &&
      prev.percent === location.percent &&
      prev.fraction === location.fraction &&
      prev.totalPages === location.totalPages
    ) {
      return;
    }
    this.lastReported = location;
    this.host.reportLocation(location);
  }

  // ------------------------------------------------------------------ settings

  applySettings(settings: ReaderSettings, palette: ReaderThemePalette): void {
    this.settings = settings;
    this.palette = palette;
    if (this.rootEl) applyPaletteVars(this.rootEl, palette);
    if (!this.ready || !this.scrollEl || this.destroyed) return;
    const m = this.metrics();
    if (this.layoutSignatureFor(m) !== this.layoutSignature) this.applyLayout(true);
  }

  // ------------------------------------------------------------------ errors

  private friendlyError(err: unknown): string {
    const raw = errorToMessage(err);
    if (/повреждён|не является DjVu/i.test(raw)) return raw;
    if (/wasm|WebAssembly/i.test(raw)) return `Не удалось загрузить движок DjVu: ${raw}`;
    if (/djvu/i.test(raw) && /(invalid|failed to|parse|decode|unexpected)/i.test(raw)) {
      return 'Не удалось открыть DjVu: файл повреждён или не является DjVu';
    }
    if (raw) return `Не удалось открыть DjVu: ${raw}`;
    return 'Не удалось открыть DjVu';
  }

  // ------------------------------------------------------------------ teardown

  destroy(): void {
    if (this.destroyed) return;
    this.destroyed = true;
    this.teardown();
  }

  private teardown(): void {
    if (this.scrollRaf) {
      cancelAnimationFrame(this.scrollRaf);
      this.scrollRaf = 0;
    }
    if (this.resizeRaf) {
      cancelAnimationFrame(this.resizeRaf);
      this.resizeRaf = 0;
    }
    try {
      this.observer?.disconnect();
    } catch {
      // ignore
    }
    this.observer = null;
    try {
      this.resizeObserver?.disconnect();
    } catch {
      // ignore
    }
    this.resizeObserver = null;
    this.scrollEl?.removeEventListener('scroll', this.onScroll);

    this.queue = [];
    for (const slot of this.slots) {
      slot.token++;
      if (slot.canvas) {
        slot.canvas.width = 0;
        slot.canvas.height = 0;
        slot.canvas.remove();
        slot.canvas = null;
      }
    }
    this.slots = [];
    this.visible.clear();
    this.activeRenders = 0;

    try {
      this.pagesEl?.replaceChildren();
    } catch {
      // ignore
    }
    this.rootEl?.remove();
    this.rootEl = null;
    this.scrollEl = null;
    this.pagesEl = null;

    const adapter = this.adapter;
    this.adapter = null;
    if (adapter) {
      try {
        adapter.destroy();
      } catch {
        // ignore
      }
    }

    try {
      this.abortController?.abort();
    } catch {
      // ignore
    }
    this.abortController = null;

    this.ready = false;
    this.lastReported = null;
    this.pendingRestoreFraction = null;
  }
}

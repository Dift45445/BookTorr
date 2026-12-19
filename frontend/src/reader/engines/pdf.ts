import './engines.css';
import type {PDFDocumentLoadingTask, PDFDocumentProxy, PDFPageProxy, RenderTask} from 'pdfjs-dist';
import {apiAuthHeader} from '../../api';
import {readerDownloadUrl} from '../url';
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
import {applyPaletteVars, clamp, clamp01, errorToMessage} from './common';

const RENDER_MARGIN_PX = 600;
const MAX_RENDER_CONCURRENCY = 2;
const MAX_CANVAS_PIXELS = 16_000_000;
const MAX_CANVAS_SIDE = 8192;
const MAX_SEARCH_RESULTS = 500;
const MAX_RESULTS_PER_PAGE = 25;

type SlotState = 'idle' | 'queued' | 'rendering' | 'done' | 'error';

interface PdfPageSlot {
  index: number;
  el: HTMLDivElement;
  label: HTMLDivElement;
  canvas: HTMLCanvasElement | null;
  page: PDFPageProxy | null;
  task: RenderTask | null;
  ratio: number;
  cssWidth: number;
  cssHeight: number;
  state: SlotState;
  renderKey: string;
  token: number;
}

interface FlatTocEntry {
  page: number;
  label: string;
  href: string;
}

interface PdfOutlineNode {
  title?: unknown;
  dest?: unknown;
  items?: unknown;
}

interface PdfMetadataSummary {
  title: string;
  author: string;
  language: string;
  description: string;
  publisher: string;
  published: string;
}

function isCancelledRender(err: unknown): boolean {
  if (!err || typeof err !== 'object') return false;
  const name = String((err as {name?: unknown}).name || '');
  if (name === 'RenderingCancelledException') return true;
  return /rendering cancelled/i.test(errorToMessage(err));
}

function pad2(value: number): string {
  return value < 10 ? '0' + value : String(value);
}

function formatPdfDate(raw: string): string {
  const match = /^D:(\d{4})(\d{2})?(\d{2})?/.exec(raw.trim());
  if (!match) return raw.trim();
  const year = match[1];
  const month = match[2] ? match[2] : '';
  const day = match[3] ? match[3] : '';
  if (month && day) return `${day}.${month}.${year}`;
  if (month) return `${pad2(Number(month))}.${year}`;
  return year;
}

export class PdfReaderEngine implements ReaderEngine {
  readonly format: ReaderFormat = 'pdf';
  readonly reflowable = false;

  private host: ReaderEngineHost | null = null;
  private settings: ReaderSettings | null = null;
  private palette: ReaderThemePalette | null = null;
  private destroyed = false;
  private ready = false;

  private rootEl: HTMLDivElement | null = null;
  private scrollEl: HTMLDivElement | null = null;
  private pagesEl: HTMLDivElement | null = null;

  private loadingTask: PDFDocumentLoadingTask | null = null;
  private doc: PDFDocumentProxy | null = null;
  private totalPages = 0;

  private slots: PdfPageSlot[] = [];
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
  private tocFlat: FlatTocEntry[] = [];
  private textCache = new Map<number, string>();
  // While restoring a saved scroll fraction, placeholder pages still use page
  // 1's aspect ratio; re-apply the fraction when real page sizes arrive.
  private pendingRestoreFraction: number | null = null;

  // ------------------------------------------------------------------ mount

  async mount(host: ReaderEngineHost): Promise<void> {
    if (this.host) throw new Error('PDF engine is already mounted');
    this.host = host;
    this.settings = host.settings;
    this.palette = host.palette;
    this.destroyed = false;
    this.buildShell();

    try {
      const pdfjs = await import('pdfjs-dist');
      if (this.destroyed) return;

      const workerModule = await import('pdfjs-dist/build/pdf.worker.min.mjs?url');
      if (this.destroyed) return;
      if (workerModule.default) pdfjs.GlobalWorkerOptions.workerSrc = workerModule.default;

      host.reportLoad({phase: 'downloading', loaded: 0, total: 0});
      const auth = apiAuthHeader();
      const loadingTask = pdfjs.getDocument({
        url: readerDownloadUrl(host.request.bookId, host.request.sourceId),
        withCredentials: false,
        rangeChunkSize: 65536,
        disableAutoFetch: false,
        disableStream: false,
        ...(auth ? {httpHeaders: {Authorization: auth}} : {}),
      });
      this.loadingTask = loadingTask;

      let lastLoaded = -1;
      let lastTotal = -1;
      loadingTask.onProgress = (params: {loaded?: number; total?: number}) => {
        if (this.destroyed) return;
        const loaded = Math.max(0, Number(params?.loaded) || 0);
        const total = Math.max(0, Number(params?.total) || 0);
        if (loaded === lastLoaded && total === lastTotal) return;
        lastLoaded = loaded;
        lastTotal = total;
        host.reportLoad({phase: 'downloading', loaded, total});
      };

      let passwordProtected = false;
      loadingTask.onPassword = (updatePassword: (password: string | Error) => void) => {
        // The reader has no password prompt: reject the password request so
        // loadingTask.promise rejects promptly, then report a clear error.
        passwordProtected = true;
        try {
          updatePassword(new Error('PDF защищён паролем'));
        } catch {
          void loadingTask.destroy().catch(() => undefined);
        }
      };

      let doc: PDFDocumentProxy;
      try {
        doc = await loadingTask.promise;
      } catch (err) {
        if (this.destroyed) return;
        const errName = err && typeof err === 'object' ? String((err as {name?: unknown}).name || '') : '';
        if (passwordProtected || errName === 'PasswordException') {
          throw new Error('PDF защищён паролем');
        }
        throw err;
      }
      if (this.destroyed) {
        void loadingTask.destroy().catch(() => undefined);
        return;
      }
      this.doc = doc;

      host.reportLoad({phase: 'parsing'});
      const totalPages = doc.numPages;
      if (!totalPages || totalPages < 1) throw new Error('PDF не содержит страниц');
      this.totalPages = totalPages;

      const firstPage = await doc.getPage(1);
      if (this.destroyed) return;
      const vp1 = firstPage.getViewport({scale: 1});
      this.baseRatio = vp1.width > 0 && vp1.height > 0 ? vp1.height / vp1.width : 1.4142;

      const meta = await this.readMetadata(doc, host);
      if (this.destroyed) return;
      const outline = await this.readOutline(doc, totalPages);
      if (this.destroyed) return;

      this.tocFlat = outline.flat;
      const info: ReaderBookInfo = {
        title: meta.title,
        author: meta.author,
        format: 'pdf',
        reflowable: false,
        toc: outline.toc,
        totalPages,
        language: meta.language || undefined,
        description: meta.description || undefined,
        publisher: meta.publisher || undefined,
        published: meta.published || undefined,
        supportsSearch: true,
        supportsReflowSettings: false,
      };

      this.buildPages(totalPages);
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

  // ------------------------------------------------------------------ DOM

  private buildShell(): void {
    const host = this.host;
    if (!host) return;
    const root = document.createElement('div');
    root.className = 'bt-reader-fixed bt-reader-pdf';
    root.dataset.readerEngine = 'pdf';
    if (this.palette) applyPaletteVars(root, this.palette);

    const scrollEl = document.createElement('div');
    scrollEl.className = 'bt-reader-fixed-scroll';
    scrollEl.tabIndex = 0;
    scrollEl.setAttribute('role', 'region');
    scrollEl.setAttribute('aria-label', host.request.title ? `Просмотр PDF: ${host.request.title}` : 'Просмотр PDF');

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
      el.className = 'bt-reader-fixed-page bt-reader-pdf-page';
      el.dataset.page = String(i);
      el.setAttribute('aria-label', `Страница ${i + 1}`);

      const label = document.createElement('div');
      label.className = 'bt-reader-fixed-page-label bt-reader-pdf-page-label';
      label.textContent = String(i + 1);
      el.append(label);
      pagesEl.append(el);

      this.slots.push({
        index: i,
        el,
        label,
        canvas: null,
        page: null,
        task: null,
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
    const availW = Math.max(160, sc.clientWidth - padX);
    const availH = Math.max(160, sc.clientHeight - padY);
    return {availW, availH};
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
        this.cancelSlot(slot);
        slot.state = 'idle';
      }
      if ((slot.state === 'done' || slot.state === 'error') && slot.renderKey !== key) {
        // Keep the previous canvas on screen (it scales with the page box)
        // until the refreshed bitmap replaces it.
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
    if (this.destroyed || !this.doc) return;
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
    if (this.destroyed) return;
    while (this.activeRenders < MAX_RENDER_CONCURRENCY && this.queue.length) {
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

  private cancelSlot(slot: PdfPageSlot): void {
    slot.token++;
    const task = slot.task;
    slot.task = null;
    if (task) {
      try {
        task.cancel();
      } catch {
        // ignore
      }
    }
  }

  private unmountSlot(index: number): void {
    const slot = this.slots[index];
    if (!slot) return;
    if (slot.state === 'idle' && !slot.canvas && !slot.task) return;
    this.cancelSlot(slot);
    slot.state = 'idle';
    slot.renderKey = '';
    const canvas = slot.canvas;
    slot.canvas = null;
    if (canvas) {
      canvas.width = 0;
      canvas.height = 0;
      canvas.remove();
    }
    const page = slot.page;
    slot.page = null;
    if (page) {
      try {
        page.cleanup();
      } catch {
        // ignore
      }
    }
    slot.el.classList.remove('is-error');
    slot.label.textContent = String(index + 1);
  }

  private async renderSlot(index: number): Promise<void> {
    const slot = this.slots[index];
    const doc = this.doc;
    if (!slot || !doc) return;
    const token = ++slot.token;
    const key = this.currentRenderKey();
    try {
      const page = await doc.getPage(index + 1);
      if (this.destroyed || slot.token !== token) return;
      slot.page = page;

      const vp1 = page.getViewport({scale: 1});
      const ratio = vp1.width > 0 && vp1.height > 0 ? vp1.height / vp1.width : slot.ratio;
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

      let scale = (slot.cssWidth * this.currentPixelRatio()) / vp1.width;
      const probeW = vp1.width * scale;
      const probeH = vp1.height * scale;
      if (probeW * probeH > MAX_CANVAS_PIXELS) scale *= Math.sqrt(MAX_CANVAS_PIXELS / (probeW * probeH));
      const maxSide = Math.max(vp1.width * scale, vp1.height * scale);
      if (maxSide > MAX_CANVAS_SIDE) scale *= MAX_CANVAS_SIDE / maxSide;
      scale = Math.max(0.05, scale);

      const viewport = page.getViewport({scale});
      const canvas = document.createElement('canvas');
      canvas.width = Math.max(1, Math.floor(viewport.width));
      canvas.height = Math.max(1, Math.floor(viewport.height));
      canvas.style.width = '100%';
      canvas.style.height = '100%';
      canvas.setAttribute('aria-hidden', 'true');

      const ctx = canvas.getContext('2d', {alpha: false});
      if (!ctx) throw new Error('Canvas 2D context is unavailable');
      ctx.fillStyle = '#ffffff';
      ctx.fillRect(0, 0, canvas.width, canvas.height);

      const task = page.render({
        canvas,
        canvasContext: ctx,
        viewport,
        intent: 'display',
        background: '#ffffff',
      });
      slot.task = task;
      await task.promise;
      if (this.destroyed || slot.token !== token) return;
      slot.task = null;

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
      if (this.destroyed || slot.token !== token || isCancelledRender(err)) {
        if (slot.token === token) slot.task = null;
        return;
      }
      slot.task = null;
      slot.state = 'error';
      slot.renderKey = key;
      slot.el.classList.add('is-error');
      slot.label.textContent = `Стр. ${index + 1}: ошибка`;
      console.warn('PDF page render failed', index, err);
    }
  }

  // ------------------------------------------------------------------ metadata / TOC

  private async readMetadata(doc: PDFDocumentProxy, host: ReaderEngineHost): Promise<PdfMetadataSummary> {
    let info: Record<string, unknown> = {};
    let language = '';
    try {
      const meta = await doc.getMetadata();
      info = (meta?.info as Record<string, unknown>) || {};
      try {
        const raw = meta?.metadata?.get?.('dc:language');
        if (raw) language = String(raw).trim();
      } catch {
        // ignore metadata errors
      }
    } catch {
      // ignore metadata errors
    }
    const str = (key: string): string => {
      const value = info[key];
      if (typeof value === 'string') return value.replace(/\s+/g, ' ').trim();
      if (typeof value === 'number') return String(value);
      return '';
    };
    const fallbackTitle = (host.request.title || '').trim();
    const fallbackFileName = (host.request.fileName || '').replace(/\.[a-z0-9]+$/i, '').trim();
    const title = str('Title') || fallbackTitle || fallbackFileName || 'PDF';
    const author = str('Author') || (host.request.author || '').trim();
    return {
      title,
      author,
      language,
      description: str('Subject'),
      publisher: str('Publisher'),
      published: formatPdfDate(str('CreationDate')),
    };
  }

  private async readOutline(
    doc: PDFDocumentProxy,
    totalPages: number,
  ): Promise<{toc: ReaderTocItem[]; flat: FlatTocEntry[]}> {
    let outline: unknown = null;
    try {
      outline = await doc.getOutline();
    } catch {
      outline = null;
    }
    if (!Array.isArray(outline) || !outline.length) return {toc: [], flat: []};

    const flat: FlatTocEntry[] = [];
    let counter = 0;
    const maxIndex = Math.max(0, totalPages - 1);

    const resolveDestPage = async (dest: unknown): Promise<number> => {
      try {
        let target: unknown = dest;
        if (typeof target === 'string') target = await doc.getDestination(target);
        if (!Array.isArray(target) || !target.length) return 0;
        let first: unknown = target[0];
        if (typeof first === 'string') {
          const named = await doc.getDestination(first);
          if (Array.isArray(named) && named.length) first = named[0];
        }
        if (typeof first === 'number' && Number.isFinite(first)) {
          return clamp(Math.trunc(first), 0, maxIndex);
        }
        if (first && typeof first === 'object' && 'num' in (first as Record<string, unknown>)) {
          const idx = await doc.getPageIndex(first as {num: number; gen: number});
          if (Number.isFinite(idx)) return clamp(Math.trunc(idx), 0, maxIndex);
        }
      } catch {
        // unresolved destinations fall back to the first page
      }
      return 0;
    };

    const mapNodes = async (nodes: unknown[], depth: number): Promise<ReaderTocItem[]> => {
      const result: ReaderTocItem[] = [];
      for (const raw of nodes) {
        if (this.destroyed) break;
        if (!raw || typeof raw !== 'object') continue;
        const node = raw as PdfOutlineNode;
        const label = (typeof node.title === 'string' ? node.title : '').replace(/\s+/g, ' ').trim() || 'Без названия';
        const page = await resolveDestPage(node.dest);
        if (this.destroyed) break;
        const item: ReaderTocItem = {
          id: 'pdf-toc-' + counter++,
          label,
          href: 'page:' + page,
          depth,
        };
        flat.push({page, label, href: item.href});
        if (Array.isArray(node.items) && node.items.length) {
          const children = await mapNodes(node.items, depth + 1);
          if (children.length) item.children = children;
        }
        result.push(item);
      }
      return result;
    };

    const toc = await mapNodes(outline, 0);
    flat.sort((a, b) => a.page - b.page);
    return {toc, flat};
  }

  private chapterForPage(page: number): FlatTocEntry | null {
    let best: FlatTocEntry | null = null;
    for (const entry of this.tocFlat) {
      if (entry.page <= page) best = entry;
      else break;
    }
    return best;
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
    const chapter = this.chapterForPage(page);
    if (chapter) {
      location.chapterTitle = chapter.label;
      location.tocHref = chapter.href;
    }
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

  // ------------------------------------------------------------------ search

  async search(
    query: string,
    signal?: AbortSignal,
    onProgress?: (progress: number) => void,
  ): Promise<ReaderSearchResult[]> {
    const doc = this.doc;
    const needleRaw = String(query ?? '').trim();
    if (!doc || !needleRaw || this.destroyed) return [];
    const total = this.totalPages || doc.numPages;
    const needle = needleRaw.toLocaleLowerCase();
    const results: ReaderSearchResult[] = [];
    let id = 0;

    for (let i = 0; i < total; i++) {
      if (this.destroyed || signal?.aborted) break;
      let text = this.textCache.get(i);
      if (text == null) {
        try {
          const page = await doc.getPage(i + 1);
          if (this.destroyed || signal?.aborted) break;
          const content = await page.getTextContent();
          const parts: string[] = [];
          for (const item of content.items) {
            if (item && typeof item === 'object' && 'str' in item) {
              const textItem = item as {str?: unknown; hasEOL?: unknown};
              parts.push(String(textItem.str ?? '') + (textItem.hasEOL ? '\n' : ' '));
            }
          }
          text = parts.join('').replace(/\s+/g, ' ').trim();
        } catch (err) {
          if (!this.destroyed) console.warn('PDF text extraction failed for page', i + 1, err);
          text = '';
        }
        if (!this.destroyed) this.textCache.set(i, text);
      }
      if (this.destroyed || signal?.aborted) break;

      if (text) {
        const haystack = text.toLocaleLowerCase();
        let from = 0;
        let countOnPage = 0;
        while (results.length < MAX_SEARCH_RESULTS && countOnPage < MAX_RESULTS_PER_PAGE) {
          if (signal?.aborted) break;
          const index = haystack.indexOf(needle, from);
          if (index < 0) break;
          const start = Math.max(0, index - 50);
          const end = Math.min(text.length, index + needle.length + 50);
          let excerpt = text.slice(start, end).trim();
          if (start > 0) excerpt = '…' + excerpt;
          if (end < text.length) excerpt += '…';
          results.push({
            id: 'pdf-search-' + id++,
            excerpt,
            chapterTitle: `Страница ${i + 1}`,
            locator: `page:${i}`,
            fraction: total > 1 ? i / (total - 1) : 0,
            page: i,
          });
          countOnPage++;
          from = index + Math.max(1, needle.length);
        }
      }
      onProgress?.(clamp01((i + 1) / total));
      if (results.length >= MAX_SEARCH_RESULTS) break;
    }
    onProgress?.(1);
    return results;
  }

  clearSearch(): void {
    // Text search results are not highlighted on the page canvas; nothing to clear.
  }

  // ------------------------------------------------------------------ errors

  private friendlyError(err: unknown): string {
    const raw = errorToMessage(err);
    const name = err && typeof err === 'object' ? String((err as {name?: unknown}).name || '') : '';
    if (
      raw === 'PDF защищён паролем' ||
      name === 'PasswordException' ||
      /password/i.test(raw) ||
      /during onPassword callback/i.test(raw)
    ) {
      return 'PDF защищён паролем';
    }
    if (raw.startsWith('Не удалось открыть PDF') || raw.startsWith('Не удалось загрузить PDF')) return raw;
    if (name === 'InvalidPDFException' || /invalid pdf/i.test(raw)) {
      return 'Не удалось открыть PDF: файл повреждён или не является PDF';
    }
    if (raw) return `Не удалось открыть PDF: ${raw}`;
    return 'Не удалось открыть PDF';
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
      this.cancelSlot(slot);
      if (slot.canvas) {
        slot.canvas.width = 0;
        slot.canvas.height = 0;
        slot.canvas.remove();
        slot.canvas = null;
      }
      slot.page = null;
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

    const loadingTask = this.loadingTask;
    const doc = this.doc;
    this.loadingTask = null;
    this.doc = null;
    if (loadingTask) {
      try {
        void loadingTask.destroy().catch(() => undefined);
      } catch {
        // ignore
      }
    } else if (doc) {
      try {
        void doc.cleanup().catch(() => undefined);
      } catch {
        // ignore
      }
    }

    this.textCache.clear();
    this.ready = false;
    this.lastReported = null;
    this.pendingRestoreFraction = null;
  }
}

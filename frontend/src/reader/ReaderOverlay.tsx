import React, {useCallback, useEffect, useMemo, useRef, useState} from 'react';
import {
  Button,
  Card,
  Drawer,
  Label,
  Progress,
  Sheet,
  Slider,
  Spin,
  Text,
  ThemeProvider,
} from '@gravity-ui/uikit';
import {
  ArrowDownToLine,
  ArrowLeft,
  ArrowRotateLeft,
  ArrowUpRightFromSquare,
  ArrowsExpand,
  ChevronLeft,
  ChevronRight,
  CircleExclamation,
  Eye,
  ListUl,
  Magnifier,
  SlidersVertical,
} from '@gravity-ui/icons';
import {api, errorMessage as apiErrorMessage} from '../api';
import {useApp} from '../app-context';
import {useIsMobile} from '../hooks';
import {fmtBytes} from '../utils';
import {BookCover, bookCoverURL} from '../components/BookCover';
import {
  DEFAULT_READER_SETTINGS,
  loadReaderSettings,
  normalizeReaderSettings,
  readerPalette,
  readerPaletteCssVars,
  saveReaderSettings,
} from './settings';
import {
  getReaderPosition,
  readerPercentText,
  readerRemainingLabel,
  saveReaderPosition,
} from './positions';
import {readerDownloadUrl} from './url';
import {
  readerFormatLabel,
  type ReaderBookInfo,
  type ReaderEngine,
  type ReaderEngineHost,
  type ReaderLoadState,
  type ReaderLocation,
  type ReaderOpenRequest,
  type ReaderSavedPosition,
  type ReaderSearchResult,
  type ReaderSettings,
  type ReaderTocItem,
} from './types';
import {ReaderSettingsPanel} from './ReaderSettingsPanel';
import {ReaderSearchPanel, ReaderTocPanel} from './ReaderSidebar';
import './reader.css';

type ReaderPanel = 'toc' | 'search' | 'settings' | null;
type ReaderStatus = 'loading' | 'ready' | 'error';
type ActivePanel = Exclude<ReaderPanel, null>;

interface ProgressEntry {
  floor: number;
  lastSent: number;
  pending: number | null;
  lastSentAt: number;
  inFlight: boolean;
  timer: number;
}

const SYNC_DEBOUNCE_MS = 4000;
const SYNC_MIN_INTERVAL_MS = 8000;
const SYNC_RETRY_MS = 12000;

const SLIDER_OR_INPUT_SELECTOR =
  'input, textarea, select, [role="slider"], [role="textbox"], [role="combobox"], [contenteditable="true"], [contenteditable=""]';
const FORM_CONTROL_SELECTOR =
  'input, textarea, select, button, a, summary, [role="button"], [role="slider"], [role="textbox"], [role="combobox"], [contenteditable="true"], [contenteditable=""]';

function clamp(value: number, min: number, max: number): number {
  if (!Number.isFinite(value)) return min;
  return Math.min(max, Math.max(min, value));
}

function scheduleBookSync(map: Map<number, ProgressEntry>, bookId: number, delayMs: number): void {
  const entry = map.get(bookId);
  if (!entry) return;
  if (entry.timer) window.clearTimeout(entry.timer);
  const wait = Math.max(
    delayMs,
    entry.lastSentAt ? entry.lastSentAt + SYNC_MIN_INTERVAL_MS - Date.now() : 0,
  );
  entry.timer = window.setTimeout(
    () => {
      entry.timer = 0;
      void flushBookSync(map, bookId);
    },
    Math.max(0, wait),
  );
}

async function flushBookSync(map: Map<number, ProgressEntry>, bookId: number): Promise<void> {
  const entry = map.get(bookId);
  if (!entry) return;
  if (entry.timer) {
    window.clearTimeout(entry.timer);
    entry.timer = 0;
  }
  if (entry.inFlight || entry.pending === null) return;
  const value = clamp(Math.round(Math.max(entry.pending, entry.floor, entry.lastSent)), 0, 100);
  entry.pending = null;
  if (value <= entry.lastSent) return;
  const previousSent = entry.lastSent;
  entry.inFlight = true;
  entry.lastSent = value;
  entry.lastSentAt = Date.now();
  try {
    await api('/api/books/' + encodeURIComponent(String(bookId)) + '/meta', {
      method: 'PUT',
      body: {reading_progress: Math.round(value)},
    });
  } catch (err) {
    // Put the value back so a transient network failure is retried later.
    entry.lastSent = Math.min(previousSent, entry.lastSent);
    entry.pending = entry.pending === null ? value : Math.max(entry.pending, value);
  } finally {
    entry.inFlight = false;
    if (entry.pending !== null && entry.pending > entry.lastSent) {
      scheduleBookSync(map, bookId, SYNC_RETRY_MS);
    }
  }
}

function normalizeLocation(location: ReaderLocation): ReaderLocation {
  const rawPercent = Number(location.percent);
  const rawFraction = Number(location.fraction);
  let fraction = Number.isFinite(rawFraction)
    ? rawFraction
    : Number.isFinite(rawPercent)
      ? rawPercent / 100
      : 0;
  fraction = clamp(fraction, 0, 1);
  const percent = clamp(Number.isFinite(rawPercent) ? rawPercent : fraction * 100, 0, 100);
  return {...location, fraction, percent};
}

function isTypingTarget(target: EventTarget | null): boolean {
  const element = target as HTMLElement | null;
  if (!element || typeof element.closest !== 'function') return false;
  return Boolean(
    element.closest(
      'input, textarea, select, [contenteditable="true"], [contenteditable=""], [role="textbox"], [role="combobox"], [role="searchbox"]',
    ),
  );
}

function matchesClosest(target: EventTarget | null, selector: string): boolean {
  const element = target as HTMLElement | null;
  if (!element || typeof element.closest !== 'function') return false;
  return Boolean(element.closest(selector));
}

export function ReaderOverlay() {
  const {readerRequest, closeReader, openBookExternal, shelf, toast} = useApp();
  const isMobile = useIsMobile();

  const [settings, setSettings] = useState<ReaderSettings>(() => loadReaderSettings());
  const palette = useMemo(() => readerPalette(settings.theme), [settings.theme]);
  const [retryKey, setRetryKey] = useState(0);
  const [status, setStatus] = useState<ReaderStatus>('loading');
  const [loadState, setLoadState] = useState<ReaderLoadState | null>(null);
  const [bookInfo, setBookInfo] = useState<ReaderBookInfo | null>(null);
  const [location, setLocation] = useState<ReaderLocation | null>(null);
  const [scrubPercent, setScrubPercent] = useState<number | null>(null);
  const [loadError, setLoadError] = useState('');
  const [panel, setPanel] = useState<ReaderPanel>(null);
  const [immersive, setImmersive] = useState(false);
  const [portalHost, setPortalHost] = useState<HTMLDivElement | null>(null);

  const overlayRef = useRef<HTMLDivElement | null>(null);
  const topbarRef = useRef<HTMLElement | null>(null);
  const bottombarRef = useRef<HTMLElement | null>(null);
  const surfaceRef = useRef<HTMLDivElement | null>(null);
  const rootRef = useRef<HTMLDivElement | null>(null);
  const engineRef = useRef<ReaderEngine | null>(null);
  const engineReadyRef = useRef(false);
  const settingsRef = useRef(settings);
  const paletteRef = useRef(palette);
  const shelfRef = useRef(shelf);
  const requestRef = useRef<ReaderOpenRequest | null>(readerRequest);
  const bookInfoRef = useRef<ReaderBookInfo | null>(bookInfo);
  const statusRef = useRef<ReaderStatus>(status);
  const panelRef = useRef<ReaderPanel>(panel);
  const immersiveRef = useRef(immersive);
  const lastPanelRef = useRef<ActivePanel>('toc');
  const prevPanelRef = useRef<ReaderPanel>(null);
  const settingsApplyTimerRef = useRef(0);
  const progressMapRef = useRef<Map<number, ProgressEntry>>(new Map());
  const touchRef = useRef<{x: number; y: number; time: number} | null>(null);

  const open = readerRequest !== null;
  const engineKey = readerRequest
    ? readerRequest.bookId +
      ':' +
      (readerRequest.sourceId ?? 0) +
      ':' +
      readerRequest.format +
      ':' +
      retryKey
    : '';

  settingsRef.current = settings;
  paletteRef.current = palette;
  shelfRef.current = shelf;
  requestRef.current = readerRequest;
  bookInfoRef.current = bookInfo;
  statusRef.current = status;
  panelRef.current = panel;
  immersiveRef.current = immersive;
  if (panel) lastPanelRef.current = panel;

  const openExternal = useCallback(() => {
    const req = requestRef.current;
    if (!req) return;
    void openBookExternal(req.bookId, req.sourceId).finally(() => closeReader());
  }, [closeReader, openBookExternal]);

  const runEngineAction = useCallback((action: (engine: ReaderEngine) => Promise<void> | void) => {
    const engine = engineRef.current;
    if (!engine || statusRef.current !== 'ready') return;
    try {
      const result = action(engine);
      if (result && typeof (result as Promise<void>).catch === 'function') {
        (result as Promise<void>).catch((err) => {
          console.error('Reader navigation failed', err);
        });
      }
    } catch (err) {
      console.error('Reader navigation failed', err);
    }
  }, []);

  const goPrev = useCallback(() => {
    runEngineAction((engine) => engine.prev());
  }, [runEngineAction]);

  const goNext = useCallback(() => {
    runEngineAction((engine) => engine.next());
  }, [runEngineAction]);

  const handleTouchStart = useCallback((event: React.TouchEvent<HTMLDivElement>) => {
    if (bookInfoRef.current?.reflowable !== false) return;
    if (event.touches.length !== 1) {
      touchRef.current = null;
      return;
    }
    if (
      matchesClosest(
        event.target,
        'button, a, input, textarea, select, [role="button"], [role="slider"], [role="dialog"], .g-drawer, .g-sheet',
      )
    ) {
      touchRef.current = null;
      return;
    }
    const touch = event.touches[0];
    touchRef.current = {x: touch.clientX, y: touch.clientY, time: Date.now()};
  }, []);

  const handleTouchEnd = useCallback(
    (event: React.TouchEvent<HTMLDivElement>) => {
      const start = touchRef.current;
      touchRef.current = null;
      if (!start || bookInfoRef.current?.reflowable !== false) return;
      const touch = event.changedTouches[0];
      if (!touch) return;
      const dx = touch.clientX - start.x;
      const dy = touch.clientY - start.y;
      const elapsed = Date.now() - start.time;
      const absX = Math.abs(dx);
      const absY = Math.abs(dy);
      if (absX > 50 && absX > absY * 1.4) {
        if (dx < 0) runEngineAction((engine) => engine.next());
        else runEngineAction((engine) => engine.prev());
        return;
      }
      if (absX < 12 && absY < 12 && elapsed < 450) {
        const selection = window.getSelection ? String(window.getSelection() || '') : '';
        if (selection) return;
        const surface = surfaceRef.current;
        if (!surface) return;
        const rect = surface.getBoundingClientRect();
        if (!rect.width) return;
        const ratio = (touch.clientX - rect.left) / rect.width;
        if (ratio < 0.22) runEngineAction((engine) => engine.prev());
        else if (ratio > 0.78) runEngineAction((engine) => engine.next());
        else if (statusRef.current === 'ready') setImmersive((value) => !value);
      }
    },
    [runEngineAction],
  );

  const handleSeekUpdate = useCallback((value: number | [number, number]) => {
    const next = typeof value === 'number' ? value : value[0];
    setScrubPercent(clamp(Number.isFinite(next) ? next : 0, 0, 100));
  }, []);

  const handleSeekComplete = useCallback(
    (value: number | [number, number]) => {
      const next = typeof value === 'number' ? value : value[0];
      setScrubPercent(null);
      if (Number.isFinite(next)) {
        runEngineAction((engine) => engine.goToFraction(clamp(next / 100, 0, 1)));
      }
    },
    [runEngineAction],
  );

  const handlePanelOpenChange = useCallback((nextOpen: boolean) => {
    if (!nextOpen) setPanel(null);
  }, []);

  const handleClosePanel = useCallback(() => {
    setPanel(null);
  }, []);

  const handleTocSelect = useCallback(
    (item: ReaderTocItem) => {
      runEngineAction((engine) => engine.goTo(item.href));
      setPanel(null);
    },
    [runEngineAction],
  );

  const handleSearchSelect = useCallback(
    (result: ReaderSearchResult) => {
      runEngineAction((engine) => engine.goTo(result.locator));
      setPanel(null);
    },
    [runEngineAction],
  );

  const handleSettingsChange = useCallback((patch: Partial<ReaderSettings>) => {
    setSettings((prev) => normalizeReaderSettings({...prev, ...patch}));
  }, []);

  const handleSettingsReset = useCallback(() => {
    setSettings({...DEFAULT_READER_SETTINGS});
  }, []);

  const handleRetry = useCallback(() => {
    setPanel(null);
    setImmersive(false);
    setRetryKey((value) => value + 1);
  }, []);

  const togglePanel = useCallback((next: ActivePanel) => {
    setPanel((prev) => (prev === next ? null : next));
  }, []);

  // ---------------------------------------------------------------------------
  // Engine lifecycle: create, mount, destroy on book switch / retry / close.
  // ---------------------------------------------------------------------------
  useEffect(() => {
    const req = requestRef.current;
    const root = rootRef.current;
    if (!req || !root || !engineKey) return undefined;

    let cancelled = false;
    let engine: ReaderEngine | null = null;
    let isReady = false;
    let pendingLocation: ReaderLocation | null = null;
    let lastBookInfo: ReaderBookInfo | null = null;
    const bookId = req.bookId;
    const map = progressMapRef.current;
    const initialSettings = settingsRef.current;
    const initialPalette = paletteRef.current;

    root.replaceChildren();
    engineReadyRef.current = false;
    setStatus('loading');
    statusRef.current = 'loading';
    setLoadState({phase: 'downloading'});
    setBookInfo(null);
    bookInfoRef.current = null;
    setLocation(null);
    setScrubPercent(null);
    setLoadError('');
    setPanel(null);
    setImmersive(false);

    const shelfItem = shelfRef.current.find(
      (item) => item.book_id === bookId || (item.book && item.book.id === bookId),
    );
    const floor = clamp(Math.round(Number(shelfItem?.book?.reading_progress) || 0), 0, 100);
    let entry = map.get(bookId);
    if (!entry) {
      entry = {floor, lastSent: floor, pending: null, lastSentAt: 0, inFlight: false, timer: 0};
      map.set(bookId, entry);
    } else if (floor > entry.floor) {
      entry.floor = floor;
    }

    const persistAndSync = (loc: ReaderLocation) => {
      const saved: ReaderSavedPosition = {
        format: lastBookInfo?.format || req.format,
        fraction: loc.fraction,
        percent: Math.round(loc.percent * 10) / 10,
        cfi: loc.cfi,
        locator: loc.locator,
        page: loc.page,
        chapterIndex: loc.chapterIndex,
        chapterTitle: loc.chapterTitle || loc.chapterLabel || loc.label,
        label: loc.label,
        updatedAt: Date.now(),
      };
      saveReaderPosition(bookId, saved);
      const syncEntry = map.get(bookId);
      if (!syncEntry) return;
      const target = clamp(
        Math.round(Math.max(syncEntry.pending ?? 0, syncEntry.floor, loc.percent)),
        0,
        100,
      );
      if (target > syncEntry.lastSent && target > (syncEntry.pending ?? -1)) {
        syncEntry.pending = target;
        scheduleBookSync(map, bookId, SYNC_DEBOUNCE_MS);
      }
    };

    // Prefer the exact local locator. If this device/browser has no local
    // position yet (new device, cleared storage), fall back to the server-side
    // reading_progress percentage so reading still resumes near the last place.
    const savedPosition = getReaderPosition(bookId);
    const initialPosition: ReaderSavedPosition | null =
      savedPosition ||
      (floor > 0
        ? {
            format: req.format,
            fraction: clamp(floor / 100, 0, 1),
            percent: floor,
            updatedAt: 0,
          }
        : null);

    const host: ReaderEngineHost = {
      root,
      request: req,
      settings: initialSettings,
      palette: initialPalette,
      initialPosition,
      reportLoad: (state) => {
        if (cancelled) return;
        setLoadState(state);
        if (state && state.phase === 'error') {
          setStatus('error');
          statusRef.current = 'error';
          if (state.message) setLoadError(state.message);
        }
      },
      reportReady: (info) => {
        if (cancelled) return;
        lastBookInfo = info;
        isReady = true;
        engineReadyRef.current = true;
        bookInfoRef.current = info;
        setBookInfo(info);
        setStatus('ready');
        statusRef.current = 'ready';
        setLoadState({phase: 'ready'});
        if (
          engine &&
          (settingsRef.current !== initialSettings || paletteRef.current !== initialPalette)
        ) {
          try {
            engine.applySettings(settingsRef.current, paletteRef.current);
          } catch (err) {
            console.error('Reader applySettings failed', err);
          }
        }
        if (pendingLocation) {
          const loc = pendingLocation;
          pendingLocation = null;
          persistAndSync(loc);
        }
      },
      reportLocation: (rawLocation) => {
        if (cancelled || !rawLocation) return;
        const next = normalizeLocation(rawLocation);
        setLocation(next);
        if (isReady) persistAndSync(next);
        else pendingLocation = next;
      },
      reportError: (message, error) => {
        if (cancelled) return;
        console.error('Reader error:', message, error);
        const text =
          message || (error ? apiErrorMessage(error) : '') || 'Не удалось открыть книгу';
        if (isReady) {
          // The book is already open (e.g. a failed in-book search or a minor
          // rendering warning): keep reading and surface the problem as a toast.
          toast(text, 'danger', 5000);
          return;
        }
        setStatus('error');
        statusRef.current = 'error';
        setLoadError(text);
        setLoadState({phase: 'error', message: text});
      },
      requestExternalOpen: (href) => {
        try {
          const url = new URL(href, window.location.href);
          if (url.protocol === 'http:' || url.protocol === 'https:' || url.protocol === 'mailto:' || url.protocol === 'tel:') {
            window.open(url.href, '_blank', 'noopener,noreferrer');
          }
        } catch (err) {
          console.error('Reader external link failed', err);
        }
      },
    };

    const flushCurrent = () => {
      void flushBookSync(map, bookId);
    };
    const onVisibilityChange = () => {
      if (document.visibilityState === 'hidden') flushCurrent();
    };
    window.addEventListener('pagehide', flushCurrent);
    window.addEventListener('beforeunload', flushCurrent);
    document.addEventListener('visibilitychange', onVisibilityChange);

    const start = async () => {
      try {
        const {createReaderEngine} = await import('./engines');
        if (cancelled) return;
        const created = await createReaderEngine(req.format);
        if (cancelled) return;
        engine = created;
        engineRef.current = created;
        await created.mount(host);
      } catch (err) {
        if (cancelled) return;
        console.error('Reader mount failed', err);
        const text = apiErrorMessage(err) || 'Не удалось открыть книгу';
        setStatus('error');
        statusRef.current = 'error';
        setLoadError(text);
        setLoadState({phase: 'error', message: text});
      }
    };
    void start();

    return () => {
      cancelled = true;
      window.removeEventListener('pagehide', flushCurrent);
      window.removeEventListener('beforeunload', flushCurrent);
      document.removeEventListener('visibilitychange', onVisibilityChange);
      const active = engine;
      engine = null;
      if (engineRef.current === active) engineRef.current = null;
      engineReadyRef.current = false;
      if (active) {
        try {
          active.destroy();
        } catch (err) {
          console.error('Reader destroy failed', err);
        }
      }
      try {
        root.replaceChildren();
      } catch (err) {
        console.error(err);
      }
      void flushBookSync(map, bookId);
      // Reset the view state so the next book opens on a clean loading screen
      // instead of flashing the previous book's title and progress for a frame.
      setStatus('loading');
      statusRef.current = 'loading';
      setLoadState({phase: 'downloading'});
      setBookInfo(null);
      bookInfoRef.current = null;
      setLocation(null);
      setScrubPercent(null);
      setLoadError('');
      setPanel(null);
      setImmersive(false);
    };
    // The engine is recreated only when the request key (book/source/format/retry) changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [engineKey]);

  // Persist settings immediately and push them into the mounted engine (debounced a little
  // so dragging sliders does not trigger a relayout on every pixel).
  useEffect(() => {
    settingsRef.current = settings;
    paletteRef.current = palette;
    saveReaderSettings(settings);
    const engine = engineRef.current;
    if (!engine || !engineReadyRef.current) return undefined;
    if (settingsApplyTimerRef.current) window.clearTimeout(settingsApplyTimerRef.current);
    settingsApplyTimerRef.current = window.setTimeout(() => {
      settingsApplyTimerRef.current = 0;
      const active = engineRef.current;
      if (!active || !engineReadyRef.current) return;
      try {
        active.applySettings(settingsRef.current, paletteRef.current);
      } catch (err) {
        console.error('Reader applySettings failed', err);
      }
    }, 50);
    return () => {
      if (settingsApplyTimerRef.current) {
        window.clearTimeout(settingsApplyTimerRef.current);
        settingsApplyTimerRef.current = 0;
      }
    };
  }, [settings, palette]);

  // Flush every pending server progress update when the overlay unmounts.
  useEffect(() => {
    const map = progressMapRef.current;
    return () => {
      map.forEach((entry, bookId) => {
        if (entry.timer) {
          window.clearTimeout(entry.timer);
          entry.timer = 0;
        }
        void flushBookSync(map, bookId);
      });
    };
  }, []);

  // Body scroll lock while the reader covers the app. A body class (instead of
  // inline overflow) keeps this independent from the Drawer/Sheet scroll locks
  // that Gravity UI installs while a side panel is open.
  useEffect(() => {
    if (!open) return undefined;
    document.body.classList.add('bt-reader-body-lock');
    return () => {
      document.body.classList.remove('bt-reader-body-lock');
    };
  }, [open]);

  // Move focus into the reader dialog and restore it on close.
  useEffect(() => {
    if (!open) return undefined;
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const timer = window.setTimeout(() => {
      try {
        overlayRef.current?.focus({preventScroll: true});
      } catch (err) {
        console.error(err);
      }
    }, 30);
    return () => {
      window.clearTimeout(timer);
      if (previous && document.contains(previous)) {
        try {
          previous.focus({preventScroll: true});
        } catch (err) {
          console.error(err);
        }
      }
    };
  }, [open]);

  // Measure the chrome bars so the reading surface never hides under them.
  useEffect(() => {
    if (!open) return undefined;
    const overlay = overlayRef.current;
    const top = topbarRef.current;
    const bottom = bottombarRef.current;
    if (!overlay || !top || !bottom) return undefined;
    const update = () => {
      overlay.style.setProperty(
        '--bt-reader-topbar-h',
        Math.ceil(top.getBoundingClientRect().height) + 'px',
      );
      overlay.style.setProperty(
        '--bt-reader-bottombar-h',
        Math.ceil(bottom.getBoundingClientRect().height) + 'px',
      );
    };
    update();
    let observer: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      observer = new ResizeObserver(update);
      observer.observe(top);
      observer.observe(bottom);
    }
    window.addEventListener('resize', update);
    return () => {
      if (observer) observer.disconnect();
      window.removeEventListener('resize', update);
    };
  }, [open]);

  // Immersive mode changes the height of the engine root without resizing the window;
  // nudge engines that re-fit on the window resize event.
  useEffect(() => {
    if (!open) return undefined;
    const frame = window.requestAnimationFrame(() => {
      window.dispatchEvent(new Event('resize'));
    });
    const timer = window.setTimeout(() => {
      window.dispatchEvent(new Event('resize'));
    }, 320);
    return () => {
      window.cancelAnimationFrame(frame);
      window.clearTimeout(timer);
    };
  }, [immersive, open]);

  // Clear search highlights when the search panel closes.
  useEffect(() => {
    if (prevPanelRef.current === 'search' && panel !== 'search') {
      try {
        engineRef.current?.clearSearch?.();
      } catch (err) {
        console.error('Reader clearSearch failed', err);
      }
    }
    prevPanelRef.current = panel;
  }, [panel]);

  // Keyboard shortcuts.
  useEffect(() => {
    if (!open) return undefined;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented) return;
      const key = event.key;
      const target = event.target;
      const activePanel = panelRef.current;
      if (key === 'Escape' || key === 'Esc') {
        if (activePanel) {
          setPanel(null);
          return;
        }
        if (immersiveRef.current) {
          setImmersive(false);
          return;
        }
        event.preventDefault();
        closeReader();
        return;
      }
      if (activePanel) return;
      if (isTypingTarget(target)) return;

      const lower = key.toLowerCase();
      const mod = event.ctrlKey || event.metaKey;
      const engine = engineRef.current;
      const ready = statusRef.current === 'ready' && Boolean(engine);

      if ((mod && lower === 'f') || key === '/') {
        if (bookInfoRef.current?.supportsSearch && engine) {
          event.preventDefault();
          setPanel('search');
        } else if (key === '/') {
          event.preventDefault();
        }
        return;
      }
      if (mod || event.altKey) return;

      switch (lower) {
        case 't':
        case 'т':
          if (!ready) return;
          event.preventDefault();
          setPanel((prev) => (prev === 'toc' ? null : 'toc'));
          return;
        case 'f':
        case 'а':
          if (!ready) return;
          event.preventDefault();
          setImmersive((prev) => !prev);
          return;
        case 'arrowright':
        case 'pagedown':
          if (!ready || matchesClosest(target, SLIDER_OR_INPUT_SELECTOR)) return;
          event.preventDefault();
          runEngineAction((active) => active.next());
          return;
        case 'arrowleft':
        case 'pageup':
          if (!ready || matchesClosest(target, SLIDER_OR_INPUT_SELECTOR)) return;
          event.preventDefault();
          runEngineAction((active) => active.prev());
          return;
        case ' ':
        case 'spacebar':
          if (!ready) return;
          if (matchesClosest(target, FORM_CONTROL_SELECTOR)) return;
          event.preventDefault();
          runEngineAction((active) => (event.shiftKey ? active.prev() : active.next()));
          return;
        case 'home':
          if (!ready || matchesClosest(target, SLIDER_OR_INPUT_SELECTOR)) return;
          event.preventDefault();
          runEngineAction((active) => active.goToFraction(0));
          return;
        case 'end':
          if (!ready || matchesClosest(target, SLIDER_OR_INPUT_SELECTOR)) return;
          event.preventDefault();
          runEngineAction((active) => active.goToFraction(1));
          return;
        default:
          return;
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, closeReader, runEngineAction]);

  if (!readerRequest) return null;

  // ---------------------------------------------------------------------------
  // Derived view state
  // ---------------------------------------------------------------------------
  const title = bookInfo?.title || readerRequest.title || readerRequest.fileName || 'Книга';
  const author = bookInfo?.author || readerRequest.author || '';
  const format = bookInfo?.format || readerRequest.format;
  const ready = status === 'ready';
  const isFixed = bookInfo
    ? bookInfo.reflowable === false
    : readerRequest.format === 'pdf' || readerRequest.format === 'djvu';
  const supportsSearch = Boolean(bookInfo?.supportsSearch);
  const rawPercent = scrubPercent !== null ? scrubPercent : (location?.percent ?? 0);
  const displayPercent = clamp(Number.isFinite(rawPercent) ? rawPercent : 0, 0, 100);
  const chapterLabel = location
    ? location.chapterTitle ||
      location.chapterLabel ||
      (isFixed ? '' : location.label || '')
    : '';
  const chapterText = chapterLabel || (ready ? title : '');
  const remainingText = readerRemainingLabel(location?.timeLeftMinutes);
  const pageIndex =
    location && typeof location.page === 'number' && Number.isFinite(location.page)
      ? location.page
      : null;
  // Fixed-layout engines report a zero-based page index; reflowable ones (if they
  // ever report pages) use one-based numbers.
  const pageNumber = pageIndex === null ? null : isFixed ? pageIndex + 1 : pageIndex;
  const totalPages =
    location && typeof location.totalPages === 'number' && location.totalPages > 0
      ? location.totalPages
      : bookInfo && typeof bookInfo.totalPages === 'number' && bookInfo.totalPages > 0
        ? bookInfo.totalPages
        : null;
  let pagesText = '';
  if (pageNumber !== null && totalPages !== null) {
    pagesText = 'Страница ' + pageNumber + ' из ' + totalPages;
  } else if (pageNumber !== null) {
    pagesText = 'Страница ' + pageNumber;
  } else if (isFixed && location?.label) {
    pagesText = location.label;
  }

  const coverSrc = bookInfo?.coverUrl || bookCoverURL(readerRequest.bookId);
  const loadPhase = loadState?.phase || 'downloading';
  const phaseText =
    loadPhase === 'parsing'
      ? 'Разбираем книгу…'
      : loadPhase === 'ready'
        ? 'Почти готово…'
        : 'Загружаем книгу…';
  const loadedBytes =
    typeof loadState?.loaded === 'number' && loadState.loaded >= 0 ? loadState.loaded : null;
  const totalBytes =
    typeof loadState?.total === 'number' && loadState.total > 0 ? loadState.total : null;
  const loadPercent =
    loadedBytes !== null && totalBytes !== null
      ? clamp(Math.round((loadedBytes / totalBytes) * 100), 0, 100)
      : null;
  const loadDetail =
    loadedBytes !== null && totalBytes !== null
      ? fmtBytes(loadedBytes) + ' из ' + fmtBytes(totalBytes)
      : loadState?.message || '';

  const panelOpen = panel !== null;
  const shownPanel: ActivePanel = panel || lastPanelRef.current;
  const panelTitle =
    shownPanel === 'toc'
      ? 'Оглавление'
      : shownPanel === 'search'
        ? 'Поиск по книге'
        : 'Настройки чтения';
  const portalContainer = portalHost || undefined;

  const renderPanel = (which: ActivePanel) => {
    if (which === 'toc') {
      return (
        <ReaderTocPanel
          bookInfo={bookInfo}
          bookId={readerRequest.bookId}
          location={location}
          percent={displayPercent}
          isMobile={isMobile}
          onSelect={handleTocSelect}
          onClose={handleClosePanel}
        />
      );
    }
    if (which === 'search') {
      return (
        <ReaderSearchPanel
          engine={engineRef.current}
          isMobile={isMobile}
          onSelect={handleSearchSelect}
          onClose={handleClosePanel}
        />
      );
    }
    return (
      <ReaderSettingsPanel
        settings={settings}
        onChange={handleSettingsChange}
        onReset={handleSettingsReset}
        bookInfo={bookInfo}
        isMobile={isMobile}
        onClose={handleClosePanel}
      />
    );
  };

  return (
    <ThemeProvider theme={palette.mode} scoped>
      <div
        ref={overlayRef}
        className={'bt-reader' + (immersive ? ' bt-reader--immersive' : '')}
        style={readerPaletteCssVars(palette) as React.CSSProperties}
        role="dialog"
        aria-modal="true"
        aria-label={'Читалка: ' + title}
        tabIndex={-1}
      >
        <header
          ref={topbarRef}
          className={'bt-reader-topbar' + (immersive ? ' bt-reader-topbar--hidden' : '')}
          aria-hidden={immersive || undefined}
        >
          <div className="bt-reader-topbar-left">
            <Button
              view="flat"
              size="m"
              className="bt-reader-back"
              onClick={closeReader}
              title="К библиотеке (Esc)"
              aria-label="К библиотеке"
            >
              <Button.Icon>
                <ArrowLeft />
              </Button.Icon>
              <span className="bt-reader-back-label">К библиотеке</span>
            </Button>
            <div className="bt-reader-book">
              <Text variant="subheader-1" ellipsis className="bt-reader-book-title">
                {title}
              </Text>
              <div className="bt-reader-book-meta">
                {author ? (
                  <Text
                    variant="caption-2"
                    color="secondary"
                    ellipsis
                    className="bt-reader-book-author"
                  >
                    {author}
                  </Text>
                ) : null}
                <Label size="xs" theme="normal" className="bt-reader-format-label">
                  {readerFormatLabel(format)}
                </Label>
              </div>
            </div>
          </div>

          <div className="bt-reader-topbar-actions">
            <Button
              view="flat"
              size="m"
              className="bt-reader-tool-btn"
              onClick={() => togglePanel('toc')}
              disabled={!ready}
              aria-label="Оглавление"
              selected={panel === 'toc'}
              title="Оглавление (T)"
            >
              <Button.Icon>
                <ListUl />
              </Button.Icon>
            </Button>
            {!bookInfo || supportsSearch ? (
              <Button
                view="flat"
                size="m"
                className="bt-reader-tool-btn"
                onClick={() => togglePanel('search')}
                disabled={!ready || !supportsSearch}
                aria-label="Поиск по книге"
                selected={panel === 'search'}
                title="Поиск по книге (/)"
              >
                <Button.Icon>
                  <Magnifier />
                </Button.Icon>
              </Button>
            ) : null}
            <Button
              view="flat"
              size="m"
              className="bt-reader-tool-btn"
              onClick={() => togglePanel('settings')}
              aria-label="Настройки чтения"
              selected={panel === 'settings'}
              title="Настройки чтения"
            >
              <Button.Icon>
                <SlidersVertical />
              </Button.Icon>
            </Button>
            <Button
              view="flat"
              size="m"
              className="bt-reader-tool-btn bt-reader-chrome-toggle"
              onClick={() => setImmersive(true)}
              disabled={!ready}
              aria-label="Скрыть панели"
              title="Скрыть панели (F)"
            >
              <Button.Icon>
                <ArrowsExpand />
              </Button.Icon>
            </Button>
            {status !== 'error' ? (
              <Button
                view="flat"
                size="m"
                className="bt-reader-tool-btn"
                onClick={openExternal}
                aria-label="Открыть во внешней читалке"
                title="Открыть во внешней читалке"
              >
                <Button.Icon>
                  <ArrowUpRightFromSquare />
                </Button.Icon>
              </Button>
            ) : null}
          </div>
        </header>

        <div className="bt-reader-stage">
          <div
            ref={surfaceRef}
            className={'bt-reader-surface' + (isFixed ? ' bt-reader-surface--fixed' : '')}
            onTouchStart={handleTouchStart}
            onTouchEnd={handleTouchEnd}
          >
            <div className="bt-reader-engine" ref={rootRef} />
          </div>

          {ready ? (
            <>
              <Button
                view="raised"
                size="m"
                className="bt-reader-edge bt-reader-edge--prev"
                onClick={goPrev}
                aria-label="Пролистать назад"
                title="Пролистать назад (←)"
              >
                <Button.Icon>
                  <ChevronLeft />
                </Button.Icon>
              </Button>
              <Button
                view="raised"
                size="m"
                className="bt-reader-edge bt-reader-edge--next"
                onClick={goNext}
                aria-label="Пролистать вперёд"
                title="Пролистать вперёд (→)"
              >
                <Button.Icon>
                  <ChevronRight />
                </Button.Icon>
              </Button>
            </>
          ) : null}

          {status === 'loading' ? (
            <div className="bt-reader-state bt-reader-state--loading" role="status" aria-live="polite">
              <Card view="raised" className="bt-reader-state-card bt-reader-loading-card">
                <div className="bt-reader-state-cover">
                  <BookCover src={coverSrc} size="detail" alt={title} />
                </div>
                <div className="bt-reader-state-body">
                  <div className="bt-reader-state-titles">
                    <Text variant="subheader-2" ellipsisLines={2} className="bt-reader-state-title">
                      {title}
                    </Text>
                    {author ? (
                      <Text
                        variant="body-2"
                        color="secondary"
                        ellipsisLines={1}
                        className="bt-reader-state-author"
                      >
                        {author}
                      </Text>
                    ) : null}
                    <div className="bt-reader-state-badges">
                      <Label size="xs" theme="normal">
                        {readerFormatLabel(format)}
                      </Label>
                    </div>
                  </div>
                  <div className="bt-reader-state-phase">
                    <Spin size="m" />
                    <Text variant="body-2" className="bt-reader-state-phase-text">
                      {phaseText}
                    </Text>
                  </div>
                  {loadPercent !== null ? (
                    <Progress
                      value={loadPercent}
                      size="s"
                      className="bt-reader-accent-progress bt-reader-load-progress"
                    />
                  ) : null}
                  {loadDetail ? (
                    <Text variant="caption-2" color="secondary" className="bt-reader-state-detail">
                      {loadDetail}
                    </Text>
                  ) : null}
                </div>
              </Card>
            </div>
          ) : null}

          {status === 'error' ? (
            <div className="bt-reader-state bt-reader-state--error" role="alert">
              <Card view="raised" className="bt-reader-state-card bt-reader-error-card">
                <div className="bt-reader-error-icon" aria-hidden="true">
                  <CircleExclamation width={34} height={34} />
                </div>
                <Text as="h2" variant="header-1" className="bt-reader-error-title">
                  Не удалось открыть книгу
                </Text>
                <Text variant="body-2" color="secondary" className="bt-reader-error-text">
                  {loadError || 'Произошла ошибка при загрузке или разборе файла.'}
                </Text>
                <div className="bt-reader-error-actions">
                  <Button view="action" size="l" onClick={handleRetry}>
                    <Button.Icon>
                      <ArrowRotateLeft />
                    </Button.Icon>
                    Повторить
                  </Button>
                  <Button view="outlined" size="l" onClick={openExternal}>
                    <Button.Icon>
                      <ArrowUpRightFromSquare />
                    </Button.Icon>
                    Открыть во внешней читалке
                  </Button>
                  <Button
                    view="outlined"
                    size="l"
                    href={readerDownloadUrl(readerRequest.bookId, readerRequest.sourceId)}
                    download
                  >
                    <Button.Icon>
                      <ArrowDownToLine />
                    </Button.Icon>
                    Скачать файл
                  </Button>
                </div>
                <Text variant="caption-2" color="secondary" className="bt-reader-error-hint">
                  {title} · {readerFormatLabel(format)}
                </Text>
              </Card>
            </div>
          ) : null}
        </div>

        <footer
          ref={bottombarRef}
          className={'bt-reader-bottombar' + (immersive ? ' bt-reader-bottombar--hidden' : '')}
          aria-hidden={immersive || undefined}
        >
          <div className="bt-reader-bottombar-progress" aria-hidden="true">
            <span style={{width: displayPercent + '%'}} />
          </div>
          <div className="bt-reader-bottombar-head">
            <Text variant="caption-1" ellipsis className="bt-reader-chapter" title={chapterText}>
              {chapterText}
            </Text>
            <div className="bt-reader-bottombar-meta">
              {pagesText ? (
                <Text variant="caption-2" color="secondary" className="bt-reader-pages">
                  {pagesText}
                </Text>
              ) : null}
              {remainingText ? (
                <Text variant="caption-2" color="secondary" className="bt-reader-remaining">
                  {remainingText}
                </Text>
              ) : null}
              <Text variant="subheader-2" className="bt-reader-percent">
                {readerPercentText(displayPercent)}
              </Text>
            </div>
          </div>
          <div className="bt-reader-bottombar-controls">
            <Button
              view="flat"
              size="m"
              className="bt-reader-page-btn"
              onClick={goPrev}
              disabled={!ready}
              aria-label="Предыдущая страница"
              title="Предыдущая страница (← / PageUp)"
            >
              <Button.Icon>
                <ChevronLeft />
              </Button.Icon>
            </Button>
            <div className="bt-reader-slider-wrap">
              <Slider
                size={isMobile ? 'l' : 'm'}
                min={0}
                max={100}
                step={1}
                value={displayPercent}
                onUpdate={handleSeekUpdate}
                onUpdateComplete={handleSeekComplete}
                marks={0}
                tooltipDisplay="off"
                disabled={!ready}
                aria-label="Прогресс чтения"
              />
            </div>
            <Button
              view="flat"
              size="m"
              className="bt-reader-page-btn"
              onClick={goNext}
              disabled={!ready}
              aria-label="Следующая страница"
              title="Следующая страница (→ / PageDown / Пробел)"
            >
              <Button.Icon>
                <ChevronRight />
              </Button.Icon>
            </Button>
          </div>
        </footer>

        {immersive ? (
          <Button
            view="raised"
            size="s"
            className="bt-reader-restore bt-reader-chrome-toggle"
            onClick={() => setImmersive(false)}
            title="Показать панели (F)"
            aria-label="Показать панели"
          >
            <Button.Icon>
              <Eye />
            </Button.Icon>
          </Button>
        ) : null}

        <div ref={setPortalHost} className="bt-reader-portal" />

        {!isMobile ? (
          <Drawer
            open={panelOpen}
            onOpenChange={handlePanelOpenChange}
            placement={shownPanel === 'toc' ? 'left' : 'right'}
            size={shownPanel === 'toc' ? 380 : 384}
            contentClassName={
              'bt-reader-drawer' + (shownPanel === 'toc' ? ' bt-reader-drawer--toc' : ' bt-reader-drawer--right')
            }
            container={portalContainer}
            aria-label={panelTitle}
            disableVisuallyHiddenDismiss
          >
            {renderPanel(shownPanel)}
          </Drawer>
        ) : (
          <Sheet
            open={panelOpen}
            onOpenChange={handlePanelOpenChange}
            title={panelTitle}
            id="bt-reader-panel"
            className="bt-reader-sheet"
            contentClassName={
              'bt-reader-sheet-content bt-reader-sheet-content--' + shownPanel
            }
            maxContentHeightCoefficient={0.92}
            container={portalContainer}
            disableVisuallyHiddenDismiss
          >
            {renderPanel(shownPanel)}
          </Sheet>
        )}
      </div>
    </ThemeProvider>
  );
}

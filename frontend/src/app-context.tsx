import React, {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {useToaster} from '@gravity-ui/uikit';
import {
  activeRemote,
  api,
  apiAuthHeader,
  apiURL,
  applyRemoteConfig,
  assetURL,
  basicAuth,
  copyText,
  errorMessage,
  isLocalHostname,
  localServerURL,
  openPlaylist,
  remoteBase,
  remoteConfig,
  setApiSettings,
  setMediaToken,
  updateCachedStoredAuth,
} from './api';
import {bridge, callBridge, isAndroidApp, loadNativePrefs, type NativePrefs} from './bridge';
import {
  AUDIO_PLAYER_BUILTIN,
  audioPlayerPreference,
  setUIPrefs,
  uiPrefs,
  type UIPrefs,
} from './prefs';
import type {
  AppVersion,
  AudioStatus,
  Book,
  BookListResponse,
  CatalogData,
  CatalogView,
  Collection,
  CollectionFetchItem,
  CollectionFetchJob,
  CollectionFetchStart,
  CollectionListResponse,
  FavoriteAuthor,
  SearchPreset,
  SearchState,
  Section,
  Settings,
  ShelfItem,
  Torrent,
  TorrentsResponse,
  TorrentUpdateApply,
  TorrentUpdatePreview,
  UpdateCheck,
  UpdateDownload,
  UpdateStatusResponse,
} from './types';
import {fmtBytes, isAudioOnly} from './utils';
import {setCoverVersionsFromShelf} from './covers';
import {normalizeReaderFormat, type ReaderFormat, type ReaderOpenRequest} from './reader/types';

export type CatalogMode = 'search' | CatalogView;
export type ToastTheme = 'normal' | 'info' | 'success' | 'warning' | 'danger' | 'utility';

export interface ConfirmOptions {
  title: string;
  message?: React.ReactNode;
  confirmLabel?: string;
  cancelLabel?: string;
  danger?: boolean;
}

export interface ConfirmState extends ConfirmOptions {
  open: boolean;
}

export interface FetchJob {
  status: string;
  pct: number;
  total: number;
  done: number;
}

export interface AuthPayload {
  enabled: boolean;
  authLocal?: boolean;
  localUser: string;
  localPass: string;
  remoteUser: string;
  remotePass: string;
}

export interface ServerConnectOptions {
  user?: string;
  pass?: string;
  token?: string;
}

export interface AppContextValue {
  section: Section;
  setSection: (section: Section) => void;
  catalogMode: CatalogMode;
  setCatalogMode: (mode: CatalogMode) => void;
  search: SearchState;
  setSearch: (next: SearchState) => void;
  searchData: BookListResponse | null;
  searchLoading: boolean;
  searchError: string;
  collections: Collection[];
  collectionsLoading: boolean;
  collectionJobs: Record<string, CollectionFetchJob>;
  shelfCollectionsVersion: number;
  loadSearch: (next?: SearchState) => Promise<void>;
  runSearch: (next: SearchState) => Promise<void>;
  startCollectionFetch: (
    collectionId: number,
    bookIds?: number[],
    items?: CollectionFetchItem[],
    options?: {addToShelf?: boolean},
  ) => Promise<CollectionFetchStart>;
  startLiveLibImport: (importId: string) => Promise<CollectionFetchStart>;
  cancelCollectionFetch: (jobId: string) => Promise<void>;
  favorites: Book[];
  loadFavorites: () => Promise<void>;
  favoriteAuthors: FavoriteAuthor[];
  newReleases: Book[];
  loadAuthors: () => Promise<void>;
  addFavoriteAuthor: (name: string) => Promise<void>;
  removeFavoriteAuthor: (name: string) => Promise<void>;
  shelf: ShelfItem[];
  loadShelf: () => Promise<void>;
  updateShelfOrder: (bookIds: number[]) => Promise<void>;
  torrents: Torrent[];
  cacheBytes: number;
  dbBytes: number;
  loadTorrents: () => Promise<void>;
  presets: SearchPreset[];
  loadPresets: () => Promise<void>;
  savePreset: (name: string) => Promise<number>;
  deletePreset: (id: number) => Promise<void>;
  applyPreset: (id: number) => Promise<void>;
  catalog: CatalogData;
  catalogLoaded: boolean;
  catalogLoading: boolean;
  catalogTab: 'genres' | 'authors' | 'series';
  setCatalogTab: (tab: 'genres' | 'authors' | 'series') => void;
  catalogPrefix: string;
  setCatalogPrefix: (prefix: string) => void;
  catalogOpen: boolean;
  setCatalogOpen: (open: boolean) => void;
  catalogQuery: string;
  setCatalogQuery: (query: string) => void;
  loadCatalog: () => Promise<void>;
  refreshCatalogForFilters: () => Promise<void>;
  openCatalogItem: (kind: 'author' | 'series' | 'genre', name: string) => Promise<void>;
  browseTorrent: (hash: string) => Promise<void>;
  settings: Settings | null;
  loadSettings: () => Promise<void>;
  refreshSettings: () => Promise<void>;
  putSettings: (payload: Record<string, unknown>) => Promise<Settings>;
  connectionError: boolean;
  connection: 'connecting' | 'online' | 'offline' | 'remote';
  prefs: UIPrefs;
  updatePrefs: (patch: Partial<UIPrefs>) => void;
  nativePrefs: NativePrefs;
  setNativePref: (patch: Partial<NativePrefs>) => void;
  isAndroid: boolean;
  versionInfo: AppVersion | null;
  updateCheck: UpdateCheck | null;
  updateDownload: UpdateDownload | null;
  updateChecking: boolean;
  updateBusy: boolean;
  checkForUpdates: (silent?: boolean) => Promise<void>;
  downloadUpdate: () => Promise<void>;
  applyUpdate: () => Promise<void>;
  fetchJobs: Record<number, FetchJob>;
  audioStatuses: Record<number, AudioStatus>;
  toggleFavorite: (book: Book) => Promise<void>;
  rateBook: (book: Book, rating: number) => Promise<void>;
  fetchBook: (book: Book, sourceID?: number) => Promise<boolean>;
  downloadAudioBook: (book: Book) => Promise<void>;
  openBook: (bookId: number, sourceID?: number) => Promise<void>;
  readerRequest: ReaderOpenRequest | null;
  openReader: (bookId: number, sourceID?: number, format?: string | null) => Promise<void>;
  closeReader: () => void;
  openBookExternal: (bookId: number, sourceID?: number) => Promise<void>;
  removeShelf: (item: ShelfItem) => Promise<void>;
  addMagnet: (uri: string) => Promise<boolean>;
  uploadTorrent: (file: File) => Promise<boolean>;
  deleteTorrent: (
    hash: string,
    children?: number,
    options?: {purge?: boolean; skipConfirm?: boolean},
  ) => Promise<{
    ok: boolean;
    deletedChildren?: number;
    dbBefore?: number;
    dbAfter?: number;
    cacheBefore?: number;
    cacheAfter?: number;
    vacuumError?: string;
  }>;
  setTorrentPriority: (hash: string, priority: number) => Promise<void>;
  clearCache: () => Promise<void>;
  vacuum: () => Promise<void>;
  attachInpx: (hash: string, file: File) => Promise<void>;
  replaceTorrent: (hash: string, magnet: string, file: File | null) => Promise<void>;
  previewTorrentUpdate: (hash: string, file: File) => Promise<TorrentUpdatePreview>;
  applyTorrentUpdate: (hash: string, file: File, action: 'attach' | 'replace', absorbedChildren: string[], deleteAbsorbed: boolean) => Promise<TorrentUpdateApply>;
  copyPlaylist: (bookId: number, sourceID?: number) => Promise<void>;
  openPlaylistUrl: (bookId: number, sourceID?: number, startIndex?: number) => void;
  saveOfflineAudio: (bookId: number) => Promise<void>;
  deleteOfflineAudio: (bookId: number) => Promise<void>;
  openShelfFolder: () => Promise<void>;
  exportShelf: () => Promise<void>;
  importShelfFile: (file: File) => Promise<void>;
  runSpeedtest: () => Promise<void>;
  speedtestResult: string;
  speedtestMbps: number;
  restartServer: () => Promise<void>;
  stopServer: () => Promise<void>;
  submitServerURL: (raw: string, options?: ServerConnectOptions) => Promise<void>;
  submitAuth: (payload: AuthPayload) => Promise<void>;
  reconnect: () => void;
  toast: (title: string, theme?: ToastTheme, autoHiding?: number) => void;
  confirm: (options: ConfirmOptions) => Promise<boolean>;
  confirmState: ConfirmState;
  resolveConfirm: (value: boolean) => void;
}

const AppContext = createContext<AppContextValue | null>(null);

export function blankSearch(overrides: Partial<SearchState> = {}): SearchState {
  return Object.assign(
    {
      q: '',
      author: '',
      series: '',
      genre: '',
      lang: '',
      torrentHash: '',
      contentType: 'all' as const,
      sort: 'relevance',
      favorite: false,
      year: 0,
      minRate: 0,
      ext: '',
      page: 1,
      pageSize: 24,
    },
    overrides,
  );
}

const EMPTY_CATALOG: CatalogData = {authors: [], series: [], genres: [], langs: [], exts: []};
const EMPTY_CONFIRM: ConfirmState = {open: false, title: ''};

let toastCounter = 0;

const CLIENT_ID_KEY = 'booktorr.client.id';

function getClientID(): string {
  try {
    let id = window.localStorage.getItem(CLIENT_ID_KEY);
    if (!id) {
      id =
        typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
          ? crypto.randomUUID()
          : 'client-' + Date.now().toString(36) + '-' + Math.random().toString(36).slice(2);
      window.localStorage.setItem(CLIENT_ID_KEY, id);
    }
    return id;
  } catch (err) {
    return 'client-' + Date.now().toString(36);
  }
}

export function AppProvider({children}: {children: React.ReactNode}) {
  const toaster = useToaster();
  const [section, setSectionState] = useState<Section>('catalog');
  const [catalogMode, setCatalogMode] = useState<CatalogMode>('search');
  const [search, setSearchState] = useState<SearchState>(() => blankSearch());
  const [searchData, setSearchData] = useState<BookListResponse | null>(null);
  const [searchLoading, setSearchLoading] = useState(false);
  const [searchError, setSearchError] = useState('');
  const [collections, setCollections] = useState<Collection[]>([]);
  const [collectionsLoading, setCollectionsLoading] = useState(false);
  const [collectionJobs, setCollectionJobs] = useState<Record<string, CollectionFetchJob>>({});
  const [shelfCollectionsVersion, setShelfCollectionsVersion] = useState(0);
  const [favorites, setFavorites] = useState<Book[]>([]);
  const [favoriteAuthors, setFavoriteAuthors] = useState<FavoriteAuthor[]>([]);
  const [newReleases, setNewReleases] = useState<Book[]>([]);
  const [shelf, setShelf] = useState<ShelfItem[]>([]);
  const [torrents, setTorrents] = useState<Torrent[]>([]);
  const [cacheBytes, setCacheBytes] = useState(0);
  const [dbBytes, setDbBytes] = useState(0);
  const [presets, setPresets] = useState<SearchPreset[]>([]);
  const [catalog, setCatalog] = useState<CatalogData>(EMPTY_CATALOG);
  const [catalogLoaded, setCatalogLoaded] = useState(false);
  const [catalogLoading, setCatalogLoading] = useState(false);
  const [catalogTab, setCatalogTabState] = useState<'genres' | 'authors' | 'series'>('genres');
  const [catalogPrefix, setCatalogPrefixState] = useState('');
  const [catalogOpen, setCatalogOpenState] = useState(false);
  const [catalogQuery, setCatalogQueryState] = useState('');
  const [settings, setSettings] = useState<Settings | null>(null);
  const [versionInfo, setVersionInfo] = useState<AppVersion | null>(null);
  const [updateCheck, setUpdateCheck] = useState<UpdateCheck | null>(null);
  const [updateDownload, setUpdateDownload] = useState<UpdateDownload | null>(null);
  const [updateChecking, setUpdateChecking] = useState(false);
  const [updateBusy, setUpdateBusy] = useState(false);
  const [connectionError, setConnectionError] = useState(false);
  const [connection, setConnection] = useState<'connecting' | 'online' | 'offline' | 'remote'>(
    'connecting',
  );
  const [prefs, setPrefs] = useState<UIPrefs>(() => uiPrefs());
  const [nativePrefs, setNativePrefs] = useState<NativePrefs>(() => loadNativePrefs());
  const [fetchJobs, setFetchJobs] = useState<Record<number, FetchJob>>({});
  const [audioStatuses, setAudioStatuses] = useState<Record<number, AudioStatus>>({});
  const [speedtestResult, setSpeedtestResult] = useState('');
  const [speedtestMbps, setSpeedtestMbps] = useState(0);
  const [confirmState, setConfirmState] = useState<ConfirmState>(EMPTY_CONFIRM);
  const [readerRequest, setReaderRequest] = useState<ReaderOpenRequest | null>(null);

  const confirmResolver = useRef<((value: boolean) => void) | null>(null);
  const readerOpenSeq = useRef(0);
  const searchRef = useRef(search);
  const sectionRef = useRef(section);
  const catalogModeRef = useRef(catalogMode);
  const catalogOpenRef = useRef(catalogOpen);
  const searchSeq = useRef(0);
  const collectionsSeq = useRef(0);
  const completedCollectionJobs = useRef<Set<string>>(new Set());
  const catalogPending = useRef(false);
  const audioPollers = useRef<Record<number, number>>({});
  const nativePrefsRef = useRef(nativePrefs);
  const isAndroid = useMemo(() => isAndroidApp(), []);

  searchRef.current = search;
  sectionRef.current = section;
  catalogModeRef.current = catalogMode;
  catalogOpenRef.current = catalogOpen;
  nativePrefsRef.current = nativePrefs;

  const toast = useCallback(
    (title: string, theme: ToastTheme = 'normal', autoHiding = 4200) => {
      try {
        const ui = uiPrefs();
        if (ui.internal_notifications === false) return;
      } catch (err) {
        console.error(err);
      }
      const name = 'booktorr-toast-' + ++toastCounter;
      toaster.add({name, title, theme, autoHiding, isClosable: true});
    },
    [toaster],
  );

  const confirm = useCallback((options: ConfirmOptions) => {
    return new Promise<boolean>((resolve) => {
      confirmResolver.current = resolve;
      setConfirmState({...options, open: true});
    });
  }, []);

  const resolveConfirm = useCallback((value: boolean) => {
    setConfirmState((prev) => ({...prev, open: false}));
    const resolve = confirmResolver.current;
    confirmResolver.current = null;
    if (resolve) resolve(value);
  }, []);

  const showError = useCallback(
    (err: unknown, ms = 6000) => {
      console.error(err);
      toast(errorMessage(err), 'danger', ms);
    },
    [toast],
  );

  const setSearch = useCallback((next: SearchState) => {
    setSearchState(next);
    searchRef.current = next;
  }, []);

  const setSection = useCallback((next: Section) => {
    setSectionState(next);
    sectionRef.current = next;
  }, []);

  const setCatalogTab = useCallback((tab: 'genres' | 'authors' | 'series') => {
    setCatalogTabState(tab);
    setCatalogPrefixState('');
  }, []);

  const setCatalogPrefix = useCallback((prefix: string) => {
    setCatalogPrefixState(prefix);
  }, []);

  const setCatalogOpen = useCallback((open: boolean) => {
    setCatalogOpenState(open);
    catalogOpenRef.current = open;
  }, []);

  const setCatalogQuery = useCallback((query: string) => {
    setCatalogQueryState(query);
  }, []);

  const loadSettings = useCallback(async () => {
    try {
      const data = await api<Settings>('/api/settings');
      setSettings(data);
      setApiSettings(data);
      setConnectionError(false);
      const token = data.auth_token || '';
      setMediaToken(token);
      const remote = remoteConfig();
      if (remote && token && remote.token !== token) {
        applyRemoteConfig({...remote, token});
      }
    } catch (err) {
      setConnectionError(true);
      showError(err);
    }
  }, [showError]);

  const refreshSettings = useCallback(async () => {
    try {
      const data = await api<Settings>('/api/settings');
      setSettings(data);
      setApiSettings(data);
    } catch {
      // Online mode polling: keep the last snapshot while the server is
      // unreachable; the connection indicator handles offline state.
    }
  }, []);

  const checkForUpdates = useCallback(
    async (silent = false) => {
      setUpdateChecking(true);
      try {
        const info = await api<AppVersion>('/api/version');
        setVersionInfo(info);
        const check = await api<UpdateCheck>('/api/update/check');
        setUpdateCheck(check);
        localStorage.setItem('booktorr.updateCheckedAt', String(Date.now()));
        if (check.error) {
          if (!silent) toast(check.error, 'danger', 6000);
        } else if (check.available) {
          toast(
            'Доступно обновление BookTorr ' + (check.latest_version || ''),
            'info',
            silent ? 8000 : 5000,
          );
        } else if (!silent) {
          toast('У вас последняя версия BookTorr', 'success', 4000);
        }
      } catch (err) {
        const message = errorMessage(err);
        setUpdateCheck({
          current_version: versionInfo?.version || '',
          current_channel: versionInfo?.channel || '',
          platform: versionInfo?.platform || '',
          available: false,
          error: message,
        });
        if (!silent) toast(message, 'danger', 6000);
      } finally {
        setUpdateChecking(false);
      }
    },
    [toast, versionInfo],
  );

  const downloadUpdate = useCallback(async () => {
    setUpdateBusy(true);
    try {
      const first = await api<UpdateDownload>('/api/update/download', {method: 'POST'});
      setUpdateDownload(first);
      for (let i = 0; i < 900; i++) {
        await new Promise((resolve) => window.setTimeout(resolve, 700));
        const state = await api<UpdateStatusResponse>('/api/update/status');
        setUpdateDownload(state.download);
        setUpdateCheck(state.check);
        if (state.download.status === 'ready') {
          toast('Обновление скачано и проверено', 'success', 5000);
          return;
        }
        if (state.download.status === 'error') {
          toast(state.download.error || 'Не удалось скачать обновление', 'danger', 7000);
          return;
        }
      }
      toast('Скачивание обновления занимает слишком много времени', 'danger', 7000);
    } catch (err) {
      toast(errorMessage(err), 'danger', 7000);
    } finally {
      setUpdateBusy(false);
    }
  }, [toast]);

  const applyUpdate = useCallback(async () => {
    if (!updateDownload || updateDownload.status !== 'ready') {
      toast('Сначала скачайте обновление', 'warning', 5000);
      return;
    }
    setUpdateBusy(true);
    try {
      if (isAndroid && !activeRemote()) {
        if (!updateDownload.path) throw new Error('путь к APK не получен');
        callBridge('installUpdate', updateDownload.path);
        toast('Открыт системный установщик — подтвердите обновление', 'info', 7000);
        return;
      }
      await api('/api/update/apply', {method: 'POST'});
      toast('BookTorr перезапускается для установки обновления…', 'info', 8000);
      window.setTimeout(() => window.location.reload(), 6000);
    } catch (err) {
      toast(errorMessage(err), 'danger', 7000);
    } finally {
      setUpdateBusy(false);
    }
  }, [isAndroid, toast, updateDownload]);

  const putSettings = useCallback(
    async (payload: Record<string, unknown>) => {
      const data = await api<Settings>('/api/settings', {method: 'PUT', body: payload});
      setSettings(data);
      setApiSettings(data);
      setConnectionError(false);
      const token = data.auth_token || '';
      if (token) {
        setMediaToken(token);
        const remote = remoteConfig();
        if (remote) applyRemoteConfig({...remote, token});
      }
      return data;
    },
    [],
  );

  const loadCollections = useCallback(
    async (params: URLSearchParams, total: number, seq: number) => {
      if (total <= 0 || total > 2500) {
        if (seq === searchSeq.current) {
          setCollections([]);
          setCollectionsLoading(false);
        }
        return;
      }
      const cseq = ++collectionsSeq.current;
      const cp = new URLSearchParams(params);
      cp.set('limit', '6');
      cp.set('total', String(total));
      try {
        const data = await api<CollectionListResponse>('/api/collections?' + cp.toString());
        if (cseq !== collectionsSeq.current || seq !== searchSeq.current) return;
        setCollections(data.collections || []);
      } catch (err) {
        if (cseq === collectionsSeq.current && seq === searchSeq.current) {
          setCollections([]);
        }
      } finally {
        if (cseq === collectionsSeq.current && seq === searchSeq.current) {
          setCollectionsLoading(false);
        }
      }
    },
    [],
  );

  const loadSearch = useCallback(
    async (next?: SearchState) => {
      const s = next || searchRef.current;
      const seq = ++searchSeq.current;
      const params = new URLSearchParams();
      if (s.q) params.set('q', s.q);
      if (s.author) params.set('author', s.author);
      if (s.series) params.set('series', s.series);
      if (s.genre) params.set('genre', s.genre);
      if (s.lang) params.set('lang', s.lang);
      if (s.torrentHash) params.set('torrent', s.torrentHash);
      if (s.contentType) params.set('type', s.contentType);
      if (s.sort) params.set('sort', s.sort);
      if (s.favorite) params.set('favorite', '1');
      if (s.year >= 1000) params.set('year', String(s.year));
      if (s.minRate) params.set('min_rate', String(s.minRate));
      if (s.ext) params.set('ext', s.ext);
      params.set('page', String(s.page));
      params.set('page_size', String(s.pageSize));

      const empty =
        !s.q &&
        !s.author &&
        !s.series &&
        !s.genre &&
        !s.lang &&
        !s.torrentHash &&
        !s.favorite &&
        !(s.year >= 1000) &&
        !s.minRate &&
        !s.ext &&
        s.contentType === 'all' &&
        (!s.sort || s.sort === 'relevance');
      if (empty) {
        ++collectionsSeq.current;
        if (seq === searchSeq.current) {
          setSearchData(null);
          setSearchLoading(false);
          setSearchError('');
          setCollections([]);
          setCollectionsLoading(false);
        }
        return;
      }
      setSearchLoading(true);
      setSearchError('');
      setCollections([]);
      setCollectionsLoading(true);
      ++collectionsSeq.current;
      try {
        const data = await api<BookListResponse>('/api/books?' + params.toString());
        if (seq !== searchSeq.current) return;
        setSearchData(data);
        void loadCollections(params, data.total, seq);
      } catch (err) {
        if (seq !== searchSeq.current) return;
        setSearchError(errorMessage(err));
        setCollections([]);
        setCollectionsLoading(false);
        showError(err);
      } finally {
        if (seq === searchSeq.current) setSearchLoading(false);
      }
    },
    [loadCollections, showError],
  );

  const runSearch = useCallback(
    async (next: SearchState) => {
      setSearch(next);
      await loadSearch(next);
    },
    [loadSearch, setSearch],
  );

  const loadFavorites = useCallback(async () => {
    try {
      const data = await api<{books: Book[]}>('/api/favorites?page_size=100');
      setFavorites(data.books || []);
    } catch (err) {
      showError(err);
    }
  }, [showError]);

  const loadAuthors = useCallback(async () => {
    try {
      const [favoriteData, releaseData] = await Promise.all([
        api<{authors: FavoriteAuthor[]}>('/api/authors'),
        api<{books: Book[]}>('/api/authors/new-releases?limit=24'),
      ]);
      setFavoriteAuthors(favoriteData.authors || []);
      setNewReleases(releaseData.books || []);
    } catch (err) {
      showError(err);
    }
  }, [showError]);

  const loadShelf = useCallback(async () => {
    try {
      const data = await api<{items: ShelfItem[]}>('/api/shelf');
      setShelf(data.items || []);
      setCoverVersionsFromShelf(data.items || []);
    } catch (err) {
      showError(err);
    }
  }, [showError]);

  const updateShelfOrder = useCallback(
    async (bookIds: number[]) => {
      setShelf((prev) => {
        const byId = new Map(prev.map((item) => [item.book_id, item]));
        const next: ShelfItem[] = [];
        for (const bookId of bookIds) {
          const item = byId.get(bookId);
          if (item) {
            next.push(item);
            byId.delete(bookId);
          }
        }
        for (const item of prev) {
          if (byId.has(item.book_id)) next.push(item);
        }
        return next;
      });
      try {
        await api('/api/shelf/order', {method: 'PUT', body: {book_ids: bookIds}});
      } catch (err) {
        showError(err);
        void loadShelf();
      }
    },
    [loadShelf, showError],
  );

  const loadTorrents = useCallback(async () => {
    try {
      const data = await api<TorrentsResponse>('/api/torrents');
      setTorrents(data.torrents || []);
      setCacheBytes(data.cache_bytes || 0);
      setDbBytes(data.db_bytes || 0);
    } catch (err) {
      showError(err);
    }
  }, [showError]);

  const loadPresets = useCallback(async () => {
    try {
      const data = await api<{presets: SearchPreset[]}>('/api/search-presets');
      setPresets(data.presets || []);
    } catch (err) {
      showError(err);
    }
  }, [showError]);

  const loadCatalog = useCallback(async () => {
    if (catalogLoading) {
      catalogPending.current = true;
      return;
    }
    setCatalogLoading(true);
    const params = new URLSearchParams();
    params.set('limit', '500');
    params.set('tab', catalogTab);
    if (searchRef.current.torrentHash) params.set('torrent', searchRef.current.torrentHash);
    if (catalogQuery.trim()) params.set('q', catalogQuery.trim());
    if (catalogPrefix) params.set('prefix', catalogPrefix);
    try {
      const data = await api<CatalogData>('/api/catalog?' + params.toString());
      setCatalog({
        authors: data.authors || [],
        series: data.series || [],
        genres: data.genres || [],
        langs: data.langs || [],
        exts: data.exts || [],
      });
      setCatalogLoaded(true);
    } catch (err) {
      showError(err);
    } finally {
      setCatalogLoading(false);
      if (catalogPending.current) {
        catalogPending.current = false;
        window.setTimeout(() => {
          void loadCatalog();
        }, 0);
      }
    }
  }, [catalogLoading, catalogPrefix, catalogQuery, catalogTab, showError]);

  const clearCatalog = useCallback(() => {
    setCatalog(EMPTY_CATALOG);
    setCatalogLoaded(false);
  }, []);

  const refreshCatalogForFilters = useCallback(async () => {
    await loadCatalog();
  }, [loadCatalog]);

  const openCatalogItem = useCallback(
    async (kind: 'author' | 'series' | 'genre', name: string) => {
      const torrentHash = searchRef.current.torrentHash || '';
      const next = blankSearch({torrentHash});
      if (kind === 'author') next.author = name;
      if (kind === 'series') {
        next.series = name;
        next.sort = 'series_asc';
      }
      if (kind === 'genre') next.genre = name;
      setSearch(next);
      setCatalogMode('search');
      setSection('catalog');
      await loadSearch(next);
      window.setTimeout(() => {
        document.getElementById('bt-search-meta')?.scrollIntoView({behavior: 'smooth', block: 'start'});
      }, 0);
    },
    [loadSearch, setSearch, setSection],
  );

  const browseTorrent = useCallback(
    async (hash: string) => {
      const next = blankSearch({torrentHash: hash});
      setSearch(next);
      setCatalogPrefix('');
      setCatalogMode('search');
      setSection('catalog');
      await refreshCatalogForFilters();
      await loadSearch(next);
      window.setTimeout(() => {
        document.getElementById('bt-search-meta')?.scrollIntoView({behavior: 'smooth', block: 'start'});
      }, 0);
    },
    [loadSearch, refreshCatalogForFilters, setCatalogPrefix, setSearch, setSection],
  );

  const patchBook = useCallback((bookId: number, patch: Partial<Book>) => {
    setSearchData((prev) =>
      prev
        ? {...prev, books: prev.books.map((b) => (b.id === bookId ? {...b, ...patch} : b))}
        : prev,
    );
    setFavorites((prev) => prev.map((b) => (b.id === bookId ? {...b, ...patch} : b)));
    setNewReleases((prev) => prev.map((b) => (b.id === bookId ? {...b, ...patch} : b)));
    setShelf((prev) =>
      prev.map((item) =>
        item.book && item.book.id === bookId ? {...item, book: {...item.book, ...patch}} : item,
      ),
    );
  }, []);

  const markOnShelf = useCallback(
    (bookId: number) => {
      patchBook(bookId, {on_shelf: true});
    },
    [patchBook],
  );

  const updateBookMeta = useCallback(
    async (book: Book, patch: Record<string, unknown>) => {
      const data = await api<{meta?: {is_favorite?: boolean; user_rating?: number}}>(
        '/api/books/' + book.id + '/meta',
        {method: 'PUT', body: patch},
      );
      const next: Partial<Book> = {};
      if (data && data.meta) {
        next.is_favorite = !!data.meta.is_favorite;
        next.user_rating = data.meta.user_rating || 0;
      }
      patchBook(book.id, next);
      if (next.is_favorite === false && catalogModeRef.current === 'favorites') {
        setFavorites((prev) => prev.filter((b) => b.id !== book.id));
      }
      if (next.is_favorite === false && searchRef.current.favorite) {
        await loadSearch();
      }
      return next;
    },
    [loadSearch, patchBook],
  );

  const toggleFavorite = useCallback(
    async (book: Book) => {
      try {
        const next = await updateBookMeta(book, {is_favorite: !book.is_favorite});
        toast(next.is_favorite ? 'Добавлено в избранное' : 'Убрано из избранного', 'success');
      } catch (err) {
        showError(err);
      }
    },
    [showError, toast, updateBookMeta],
  );

  const rateBook = useCallback(
    async (book: Book, rating: number) => {
      try {
        await updateBookMeta(book, {user_rating: book.user_rating === rating ? 0 : rating});
      } catch (err) {
        showError(err);
      }
    },
    [showError, updateBookMeta],
  );

  const fetchBook = useCallback(
    async (book: Book, sourceID?: number) => {
      setFetchJobs((prev) => ({...prev, [book.id]: {status: 'downloading', pct: 0, total: 0, done: 0}}));
      try {
        const qs = sourceID ? '?source_id=' + sourceID : '';
        await api('/api/books/' + book.id + '/fetch' + qs, {method: 'POST'});
        markOnShelf(book.id);
        setFetchJobs((prev) => {
          const next = {...prev};
          delete next[book.id];
          return next;
        });
        toast(
          isAudioOnly(book)
            ? 'Аудиокнига добавлена на полку'
            : 'Книга скачана в библиотеку на полке',
          'success',
        );
        await loadShelf();
        return true;
      } catch (err) {
        setFetchJobs((prev) => {
          const next = {...prev};
          delete next[book.id];
          return next;
        });
        showError(err);
        return false;
      }
    },
    [loadShelf, markOnShelf, showError, toast],
  );

  const startCollectionFetch = useCallback(
    async (
      collectionId: number,
      bookIds: number[] = [],
      items: CollectionFetchItem[] = [],
      options: {addToShelf?: boolean} = {},
    ) => {
      const data = await api<CollectionFetchStart>(
        '/api/collections/' + collectionId + '/fetch',
        {
          method: 'POST',
          body: {book_ids: bookIds, items, add_to_shelf: Boolean(options.addToShelf)},
        },
      );
      setCollectionJobs((prev) => ({
        ...prev,
        [data.job_id]: {
          job_id: data.job_id,
          collection_id: collectionId,
          status: 'running',
          total: data.total,
          done: 0,
          added: 0,
          skipped: 0,
          failed: 0,
        },
      }));
      if (data.shelf_collection_id) {
        setShelfCollectionsVersion((version) => version + 1);
      }
      return data;
    },
    [],
  );

  const startLiveLibImport = useCallback(async (importId: string) => {
    const data = await api<CollectionFetchStart>('/api/shelf/import/livelib/start', {
      method: 'POST',
      body: {import_id: importId},
    });
    setCollectionJobs((prev) => ({
      ...prev,
      [data.job_id]: {
        job_id: data.job_id,
        collection_id: 0,
        status: 'running',
        total: data.total,
        done: 0,
        added: 0,
        skipped: 0,
        failed: 0,
      },
    }));
    return data;
  }, []);

  const cancelCollectionFetch = useCallback(async (jobId: string) => {
    await api('/api/collection-fetch/' + jobId + '/cancel', {method: 'POST'});
  }, []);

  const openBookExternal = useCallback(
    async (bookId: number, sourceID?: number) => {
      const item = shelf.find((it) => it.book && it.book.id === bookId);
      const apiBridge = bridge();
      if (apiBridge && item && item.local_path) {
        try {
          apiBridge.openBook(item.local_path, '', prefs.book_reader_app || '');
          if (prefs.internal_notifications !== false) {
            toast('Открываем книгу в системной читалке', 'success');
          }
          return;
        } catch (err) {
          console.error(err);
        }
      }
      try {
        const qs = sourceID ? '?source_id=' + sourceID : '';
        await api('/api/books/' + bookId + '/open-local' + qs, {method: 'POST'});
        toast('Открываем книгу в системной читалке', 'success');
      } catch (err) {
        showError(err);
      }
    },
    [shelf, showError, toast],
  );

  const openReader = useCallback(
    async (bookId: number, sourceID?: number, format?: string | null) => {
      const seq = ++readerOpenSeq.current;
      let item = shelf.find((it) => it.book && it.book.id === bookId);
      let book: Book | undefined = item?.book;
      const localExt = item ? pathExtension(item.local_path) : '';
      let resolved: ReaderFormat | null =
        normalizeReaderFormat(format) ||
        normalizeReaderFormat(localExt) ||
        readerFormatFromBook(book);
      if (!book) {
        try {
          const data = await api<{book?: Book; shelf?: ShelfItem}>(
            '/api/books/' + encodeURIComponent(String(bookId)),
          );
          if (seq !== readerOpenSeq.current) return;
          if (data && data.book) book = data.book;
          if (data && data.shelf) {
            item = data.shelf;
            if (!book && data.shelf.book) book = data.shelf.book;
          }
          if (!resolved) {
            const fetchedLocalExt = data && data.shelf ? pathExtension(data.shelf.local_path) : '';
            resolved = normalizeReaderFormat(fetchedLocalExt) || readerFormatFromBook(book);
          }
        } catch (err) {
          if (seq !== readerOpenSeq.current) return;
          console.error(err);
        }
      }
      if (seq !== readerOpenSeq.current) return;
      if (!resolved) {
        const label = String(format || localExt || book?.ext || '')
          .replace(/^\./, '')
          .toUpperCase();
        if (label) {
          toast(
            'Формат ' + label + ' не поддерживается встроенной читалкой — открываем во внешней',
            'info',
            5000,
          );
        }
        await openBookExternal(bookId, sourceID);
        return;
      }
      const title = String(book?.title || book?.file_name || '').trim();
      const author = String(book?.authors || '').trim();
      setReaderRequest({
        bookId,
        sourceId: sourceID && sourceID > 0 ? sourceID : undefined,
        format: resolved,
        title: title || undefined,
        author: author || undefined,
      });
    },
    [openBookExternal, shelf, toast],
  );

  // Compatibility router: supported e-book formats open in the built-in reader,
  // everything else keeps the previous external-reader behaviour.
  const openBook = useCallback(
    async (bookId: number, sourceID?: number) => {
      const item = shelf.find((it) => it.book && it.book.id === bookId);
      if (!item) {
        await openReader(bookId, sourceID);
        return;
      }
      const localExt = pathExtension(item.local_path);
      const localFormat = normalizeReaderFormat(localExt);
      const bookFormat = localExt ? null : readerFormatFromBook(item.book);
      let format: ReaderFormat | null = null;
      let effectiveSource: number | undefined = sourceID && sourceID > 0 ? sourceID : undefined;
      if (effectiveSource) {
        const source = (item.book.sources || []).find((src) => src.source_id === effectiveSource);
        const sourceFormat = normalizeReaderFormat(source?.ext);
        if (sourceFormat) format = sourceFormat;
      }
      if (!format) {
        format = localFormat || bookFormat;
        if (format && localFormat) effectiveSource = undefined;
      }
      if (format) {
        await openReader(bookId, effectiveSource, format);
        return;
      }
      await openBookExternal(bookId, sourceID);
    },
    [openBookExternal, openReader, shelf],
  );

  const closeReader = useCallback(() => {
    readerOpenSeq.current++;
    setReaderRequest(null);
    // The overlay flushes the pending reading progress right after closing;
    // refresh now and once more shortly after so the shelf shows the new percent.
    void loadShelf();
    window.setTimeout(() => {
      void loadShelf();
    }, 900);
  }, [loadShelf]);

  const removeShelf = useCallback(
    async (item: ShelfItem) => {
      const ok = await confirm({
        title: 'Удалить книгу?',
        message: 'Книга «' + (item.book.title || item.book.file_name || '') + '» будет удалена с полки и с диска.',
        confirmLabel: 'Удалить',
        danger: true,
      });
      if (!ok) return;
      try {
        await api('/api/shelf/' + item.id + '?delete_file=1', {method: 'DELETE'});
        toast('Книга удалена', 'success');
        await Promise.all([loadShelf(), loadSearch()]);
      } catch (err) {
        showError(err);
      }
    },
    [confirm, loadSearch, loadShelf, showError, toast],
  );

  const addFavoriteAuthor = useCallback(
    async (name: string) => {
      try {
        await api('/api/authors', {method: 'POST', body: {author_name: name}});
        toast('Автор добавлен в отслеживаемые', 'success');
        await loadAuthors();
      } catch (err) {
        showError(err);
      }
    },
    [loadAuthors, showError, toast],
  );

  const removeFavoriteAuthor = useCallback(
    async (name: string) => {
      try {
        await api('/api/authors/' + encodeURIComponent(name), {method: 'DELETE'});
        toast('Автор убран из отслеживаемых', 'success');
        await loadAuthors();
      } catch (err) {
        showError(err);
      }
    },
    [loadAuthors, showError, toast],
  );

  const addMagnet = useCallback(
    async (uri: string) => {
      try {
        const data = await api<{info_hash: string}>('/api/torrents', {
          method: 'POST',
          body: {magnet: uri},
        });
        toast('Раздача добавлена: ' + String(data.info_hash || '').slice(0, 12) + '…', 'success');
        await loadTorrents();
        return true;
      } catch (err) {
        showError(err);
        return false;
      }
    },
    [loadTorrents, showError, toast],
  );

  const uploadTorrent = useCallback(
    async (file: File) => {
      const fd = new FormData();
      fd.append('file', file);
      try {
        await api('/api/torrents', {method: 'POST', body: fd});
        toast('Торрент-файл добавлен', 'success');
        await loadTorrents();
        return true;
      } catch (err) {
        showError(err);
        return false;
      }
    },
    [loadTorrents, showError, toast],
  );

  const deleteTorrent = useCallback(
    async (
      hash: string,
      children?: number,
      options?: {purge?: boolean; skipConfirm?: boolean},
    ) => {
      const purge = options?.purge === true;
      const skipConfirm = options?.skipConfirm === true;
      const branchCount = children || 0;
      if (!skipConfirm) {
        const lines: string[] = [];
        if (branchCount > 0) {
          lines.push('Будет удалено ' + branchCount + ' ' + pluralBranches(branchCount) + ' вместе с раздачей.');
        }
        lines.push(
          purge
            ? 'Каталог и кэш этой раздачи будут очищены, база данных сжата. Скачанные книги на «Моей полке» останутся.'
            : 'Книги на «Моей полке» останутся.',
        );
        const ok = await confirm({
          title: 'Удалить раздачу?',
          message: lines.join('\n'),
          confirmLabel: 'Удалить',
          danger: true,
        });
        if (!ok) return {ok: false};
      }
      const before = torrents;
      setTorrents((prev) => prev.filter((t) => t.info_hash !== hash));
      try {
        const query = '?keep_shelf=1' + (purge ? '&vacuum=1' : '');
        const res = await api<{
          ok: boolean;
          deleted_children?: number;
          db_before_bytes?: number;
          db_after_bytes?: number;
          cache_before_bytes?: number;
          cache_after_bytes?: number;
          vacuum_error?: string;
        }>('/api/torrents/' + encodeURIComponent(hash) + query, {method: 'DELETE'});
        let message = 'Раздача удалена';
        if (res.deleted_children) {
          message += ', удалено дополнений: ' + res.deleted_children;
        }
        if (purge) {
          if (res.db_before_bytes !== undefined && res.db_after_bytes !== undefined) {
            message += '; база: ' + fmtBytes(res.db_before_bytes) + ' → ' + fmtBytes(res.db_after_bytes);
          }
          if (
            res.cache_before_bytes !== undefined &&
            res.cache_after_bytes !== undefined &&
            res.cache_before_bytes > res.cache_after_bytes
          ) {
            message += '; кэш: −' + fmtBytes(res.cache_before_bytes - res.cache_after_bytes);
          }
          if (res.vacuum_error) {
            message += '; база не сжата: ' + res.vacuum_error;
          }
          message += '; скачанные книги сохранены';
        } else {
          message += ', книги сохранены';
        }
        toast(message, res.vacuum_error ? 'warning' : 'success', 8000);
        await loadTorrents();
        return {
          ok: true,
          deletedChildren: res.deleted_children,
          dbBefore: res.db_before_bytes,
          dbAfter: res.db_after_bytes,
          cacheBefore: res.cache_before_bytes,
          cacheAfter: res.cache_after_bytes,
          vacuumError: res.vacuum_error,
        };
      } catch (err) {
        setTorrents(before);
        showError(err);
        return {ok: false};
      }
    },
    [confirm, loadTorrents, showError, toast, torrents],
  );

  const setTorrentPriority = useCallback(
    async (hash: string, priority: number) => {
      try {
        await api('/api/torrents/' + encodeURIComponent(hash) + '/priority', {
          method: 'PUT',
          body: {priority: Number(priority)},
        });
        toast('Приоритет раздачи обновлён: ' + priority, 'success');
        await loadTorrents();
      } catch (err) {
        showError(err);
      }
    },
    [loadTorrents, showError, toast],
  );

  const clearCache = useCallback(async () => {
    const ok = await confirm({
      title: 'Очистить кэш торрентов?',
      message:
        'Все неактивные куски раздач будут удалены, прогресс раздач сбросится — это нормально. Книги на полке останутся, при следующем чтении куски скачаются заново.',
      confirmLabel: 'Очистить',
    });
    if (!ok) return;
    try {
      const data = await api<{
        freed_bytes?: number;
        cleared_bytes?: number;
        cache_bytes?: number;
        db_bytes?: number;
      }>('/api/maintenance/clear-cache', {method: 'POST'});
      const freed = data.freed_bytes || 0;
      const cleared = data.cleared_bytes || 0;
      const message =
        cleared > freed
          ? 'Очищено данных: ' + fmtBytes(cleared) + '; на диске освобождено: ' + fmtBytes(freed)
          : 'Освобождено: ' + fmtBytes(freed);
      toast(message, 'success', 6000);
      setCacheBytes(data.cache_bytes || 0);
      setDbBytes(data.db_bytes || 0);
      await loadTorrents();
    } catch (err) {
      showError(err);
    }
  }, [confirm, loadTorrents, showError, toast]);

  const vacuum = useCallback(async () => {
    const ok = await confirm({
      title: 'Оптимизировать базу?',
      message: 'Во время операции поиск может отвечать медленнее.',
      confirmLabel: 'Оптимизировать',
    });
    if (!ok) return;
    try {
      const data = await api<{before_bytes: number; after_bytes: number}>('/api/maintenance/vacuum', {
        method: 'POST',
      });
      toast(
        'База оптимизирована: ' + fmtBytes(data.before_bytes) + ' / ' + fmtBytes(data.after_bytes),
        'success',
        6000,
      );
      await loadTorrents();
    } catch (err) {
      showError(err);
    }
  }, [confirm, loadTorrents, showError, toast]);

  const attachInpx = useCallback(
    async (hash: string, file: File) => {
      const fd = new FormData();
      fd.append('file', file);
      const data = await api<{books: number}>('/api/torrents/' + encodeURIComponent(hash) + '/inpx', {
        method: 'POST',
        body: fd,
      });
      toast(
        'Индекс прикреплён: ' + data.books + ' ' + pluralBooks(data.books),
        'success',
      );
      await Promise.all([loadTorrents(), loadSearch()]);
    },
    [loadSearch, loadTorrents, toast],
  );

  const previewTorrentUpdate = useCallback(
    async (hash: string, file: File) => {
      const fd = new FormData();
      fd.append('file', file);
      return api<TorrentUpdatePreview>('/api/torrents/' + encodeURIComponent(hash) + '/update-preview', {
        method: 'POST',
        body: fd,
      });
    },
    [],
  );

  const applyTorrentUpdate = useCallback(
    async (hash: string, file: File, action: 'attach' | 'replace', absorbedChildren: string[], deleteAbsorbed: boolean) => {
      const fd = new FormData();
      fd.append('file', file);
      fd.append('action', action);
      fd.append('absorbed_children', JSON.stringify(absorbedChildren));
      fd.append('delete_absorbed', deleteAbsorbed ? '1' : '0');
      return api<TorrentUpdateApply>('/api/torrents/' + encodeURIComponent(hash) + '/update-apply', {
        method: 'POST',
        body: fd,
      });
    },
    [],
  );

  const replaceTorrent = useCallback(
    async (hash: string, magnet: string, file: File | null) => {
      const fd = new FormData();
      if (magnet) fd.append('magnet', magnet);
      else if (file) fd.append('file', file);
      const data = await api<{reindexed?: boolean; info_hash?: string}>(
        '/api/torrents/' + encodeURIComponent(hash) + '/replace',
        {method: 'POST', body: fd},
      );
      toast(
        data.reindexed
          ? 'Переиндексация запущена'
          : 'Обновление запущено: ' + String(data.info_hash || '').slice(0, 12) + '…',
        'success',
        6000,
      );
      await Promise.all([loadTorrents(), loadSearch()]);
    },
    [loadSearch, loadTorrents, toast],
  );

  const savePreset = useCallback(
    async (name: string) => {
      const s = searchRef.current;
      try {
        const data = await api<{id: number}>('/api/search-presets', {
          method: 'POST',
          body: {
            name,
            query: s.q,
            filters: {
              author: s.author,
              series: s.series,
              genre: s.genre,
              lang: s.lang,
              torrentHash: s.torrentHash,
              contentType: s.contentType,
              sort: s.sort || 'relevance',
              favorite: s.favorite,
              year: s.year || 0,
              minRate: s.minRate || 0,
              ext: s.ext || '',
            },
          },
        });
        toast('Пресет сохранён', 'success');
        await loadPresets();
        return data.id;
      } catch (err) {
        showError(err);
        throw err;
      }
    },
    [loadPresets, showError, toast],
  );

  const deletePreset = useCallback(
    async (id: number) => {
      try {
        await api('/api/search-presets/' + encodeURIComponent(String(id)), {method: 'DELETE'});
        toast('Пресет удалён', 'success');
        await loadPresets();
      } catch (err) {
        showError(err);
      }
    },
    [loadPresets, showError, toast],
  );

  const applyPreset = useCallback(
    async (id: number) => {
      const preset = presets.find((p) => p.id === id);
      if (!preset) return;
      let filters: Record<string, unknown> = {};
      try {
        filters = JSON.parse(preset.filters || '{}') || {};
      } catch (err) {
        filters = {};
      }
      let torrentHash = String(filters.torrentHash || '');
      if (!torrentHash && filters.torrentId) {
        const torrent = torrents.find((t) => String(t.id) === String(filters.torrentId));
        if (torrent) torrentHash = torrent.info_hash || '';
      }
      const next = blankSearch({
        q: preset.query || '',
        author: String(filters.author || ''),
        series: String(filters.series || ''),
        genre: String(filters.genre || ''),
        lang: String(filters.lang || ''),
        torrentHash,
        contentType: (filters.contentType as SearchState['contentType']) || 'all',
        sort: String(filters.sort || 'relevance') || 'relevance',
        favorite: !!filters.favorite,
        year: Number(filters.year) || 0,
        minRate: Number(filters.minRate) || 0,
        ext: String(filters.ext || ''),
      });
      setSearch(next);
      setCatalogPrefix('');
      setCatalogMode('search');
      setSection('catalog');
      await refreshCatalogForFilters();
      await loadSearch(next);
    },
    [loadSearch, presets, refreshCatalogForFilters, setCatalogMode, setCatalogPrefix, setSearch, setSection, torrents],
  );

  const copyPlaylist = useCallback(
    async (bookId: number, sourceID?: number) => {
      const qs = sourceID ? '?source_id=' + sourceID : '';
      const url = new URL(assetURL('/api/books/' + bookId + '/playlist.m3u8' + qs), window.location.origin)
        .href;
      await copyText(url);
      toast('Стрим-ссылка скопирована', 'success');
    },
    [toast],
  );

  const openPlaylistUrl = useCallback(
    (bookId: number, sourceID?: number, startIndex?: number) => {
      const params: string[] = [];
      if (sourceID) params.push('source_id=' + sourceID);
      if (startIndex && startIndex > 0) params.push('start=' + startIndex);
      const qs = params.length ? '?' + params.join('&') : '';
      const url = assetURL('/api/books/' + bookId + '/playlist.m3u8' + qs);
      const preference = audioPlayerPreference(prefs);
      const packageName =
        preference === AUDIO_PLAYER_BUILTIN || preference === '__ask__' ? '' : preference;
      const api = bridge();
      if (isAndroid && api && typeof api.openAudio === 'function') {
        try {
          api.openAudio(new URL(url, window.location.origin).href, packageName);
          return;
        } catch (err) {
          console.error(err);
        }
      }
      openPlaylist(url, packageName);
    },
    [isAndroid, openPlaylist, prefs],
  );

  const pollAudioStatus = useCallback(
    (bookId: number) => {
      if (audioPollers.current[bookId]) return;
      const tick = async () => {
        try {
          const status = await api<AudioStatus>('/api/shelf/' + bookId + '/audio-status');
          setAudioStatuses((prev) => ({...prev, [bookId]: status}));
          if (status && ['ready', 'error', 'absent'].includes(status.status)) {
            delete audioPollers.current[bookId];
            if (status.status === 'ready') toast('Аудиокнига сохранена офлайн', 'success');
            if (status.status === 'error') {
              toast('Ошибка загрузки аудио: ' + (status.error || ''), 'danger', 7000);
            }
            return;
          }
        } catch (err) {
          delete audioPollers.current[bookId];
          return;
        }
        audioPollers.current[bookId] = window.setTimeout(tick, 1500);
      };
      audioPollers.current[bookId] = window.setTimeout(tick, 1200);
    },
    [toast],
  );

  const saveOfflineAudio = useCallback(
    async (bookId: number) => {
      try {
        const status = await api<AudioStatus>('/api/shelf/' + bookId + '/download-audio', {
          method: 'POST',
        });
        setAudioStatuses((prev) => ({...prev, [bookId]: status}));
        toast('Загрузка аудио началась', 'success');
        pollAudioStatus(bookId);
      } catch (err) {
        showError(err);
      }
    },
    [pollAudioStatus, showError, toast],
  );

  const deleteOfflineAudio = useCallback(
    async (bookId: number) => {
      const ok = await confirm({
        title: 'Удалить офлайн-копию?',
        message: 'Аудиокнига будет удалена с устройства.',
        confirmLabel: 'Удалить',
        danger: true,
      });
      if (!ok) return;
      try {
        await api('/api/shelf/' + bookId + '/download-audio', {method: 'DELETE'});
        setAudioStatuses((prev) => ({
          ...prev,
          [bookId]: {
            book_id: bookId,
            status: 'absent',
            progress: 0,
            done_bytes: 0,
            total_bytes: 0,
            current_track: 0,
            total_tracks: 0,
          },
        }));
        toast('Офлайн-копия удалена', 'success');
      } catch (err) {
        showError(err);
      }
    },
    [confirm, showError, toast],
  );

  const downloadAudioBook = useCallback(
    async (book: Book) => {
      // «Добавить на полку» is a separate, instant action for audiobooks; the
      // download button also registers the card first so the offline copy is
      // visible on My Shelf and exported to Download/BookTorr on Android.
      if (!book.on_shelf) {
        const added = await fetchBook(book);
        if (!added) return;
      }
      await saveOfflineAudio(book.id);
    },
    [fetchBook, saveOfflineAudio],
  );

  const openShelfFolder = useCallback(async () => {
    const apiBridge = bridge();
    // When the client is connected to an external host, the folder belongs to
    // that host; only self-hosted Android opens the phone's local export folder.
    if (!activeRemote() && apiBridge && typeof apiBridge.openShelfFolder === 'function') {
      try {
        const result = String(apiBridge.openShelfFolder() || '');
        if (result === 'EMPTY') {
          toast(
            'Скачанных книг пока нет — папка Download/BookTorr появится после первой загрузки',
            'info',
            6000,
          );
          return;
        }
        if (result.startsWith('FAILED')) {
          const path = result.slice('FAILED:'.length) || 'Download/BookTorr';
          toast(
            'Не удалось открыть папку. Она находится в «' +
              path +
              '» — откройте вручную в файловом менеджере.',
            'danger',
            8000,
          );
          return;
        }
        toast('Открываю папку: ' + (result || 'Download/BookTorr'), 'success');
        return;
      } catch (err) {
        console.error(err);
      }
    }
    try {
      const data = await api<{opened?: boolean; path?: string}>('/api/shelf/open-folder', {
        method: 'POST',
      });
      if (data && data.opened === false) {
        toast('Папка на сервере: ' + (data.path || 'папка книг'), 'info', 7000);
      } else {
        toast('Открыто: ' + (data && data.path ? data.path : 'папка книг'), 'success');
      }
    } catch (err) {
      showError(err);
    }
  }, [showError, toast]);

  const exportShelf = useCallback(async () => {
    try {
      const headers: Record<string, string> = {};
      const auth = apiAuthHeader();
      if (auth) headers.Authorization = auth;
      const res = await fetch(apiURL('/api/shelf/export'), {headers});
      if (!res.ok) throw new Error('HTTP ' + res.status);
      const apiBridge = bridge();
      if (apiBridge && typeof apiBridge.saveShelfBackup === 'function') {
        const text = await res.text();
        const path = apiBridge.saveShelfBackup(text);
        toast(path ? 'Полка сохранена: ' + path : 'Полка экспортирована', 'success', 7000);
        return;
      }
      const blob = await res.blob();
      const url = URL.createObjectURL(blob);
      const link = document.createElement('a');
      link.href = url;
      link.download = 'booktorr-shelf-' + new Date().toISOString().slice(0, 10) + '.json';
      document.body.appendChild(link);
      link.click();
      link.remove();
      window.setTimeout(() => URL.revokeObjectURL(url), 2000);
      toast('Полка экспортирована', 'success');
    } catch (err) {
      showError(err);
    }
  }, [showError, toast]);

  const importShelfFile = useCallback(
    async (file: File) => {
      try {
        const text = await file.text();
        let parsed: unknown;
        try {
          parsed = JSON.parse(text);
        } catch (err) {
          throw new Error('Файл не является корректным JSON');
        }
        const data = await api<{imported?: number; skipped?: number}>('/api/shelf/import', {
          method: 'POST',
          body: parsed,
        });
        toast(
          'Импортировано: ' + (data.imported || 0) + ', пропущено: ' + (data.skipped || 0),
          'success',
          7000,
        );
        await Promise.all([loadShelf(), loadSearch()]);
      } catch (err) {
        showError(err);
      }
    },
    [loadSearch, loadShelf, showError, toast],
  );

  const runSpeedtest = useCallback(async () => {
    setSpeedtestResult('Проверка скорости…');
    const bytes = 8 * 1024 * 1024;
    const started = performance.now();
    try {
      const headers: Record<string, string> = {};
      const auth = apiAuthHeader();
      if (auth) headers.Authorization = auth;
      const res = await fetch(apiURL('/api/speedtest?bytes=' + bytes + '&t=' + Date.now()), {
        headers,
        cache: 'no-store',
      });
      if (!res.ok) throw new Error('HTTP ' + res.status);
      const blob = await res.blob();
      const seconds = Math.max((performance.now() - started) / 1000, 0.001);
      const mbs = blob.size / seconds / (1024 * 1024);
      const mbps = (blob.size * 8) / seconds / 1e6;
      const text = mbs.toFixed(1) + ' МБ/с · ' + mbps.toFixed(0) + ' Мбит/с';
      setSpeedtestResult(text);
      setSpeedtestMbps(mbs);
      toast('Скорость: ' + mbs.toFixed(1) + ' МБ/с', 'success');
    } catch (err) {
      setSpeedtestResult('Не удалось проверить скорость');
      setSpeedtestMbps(0);
      showError(err);
    }
  }, [showError, toast]);

  const submitServerURL = useCallback(
    async (rawInput: string, options?: ServerConnectOptions) => {
      const raw = rawInput.trim().replace(/\/+$/, '');
      if (!raw) {
        toast('Укажите адрес BookTorr', 'danger');
        return;
      }
      let parsed: URL;
      try {
        parsed = new URL(raw);
      } catch (err) {
        toast('Некорректный URL-адрес', 'danger');
        return;
      }
      if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
        toast('Адрес должен начинаться с http:// или https://', 'danger');
        return;
      }
      const url =
        parsed.origin +
        (parsed.pathname && parsed.pathname !== '/' ? parsed.pathname.replace(/\/+$/, '') : '');
      const pageLocal = !activeRemote();
      const remote = activeRemote() || {mode: 'remote' as const, url: '', user: '', pass: '', token: ''};
      const s = settings || ({} as Settings);
      const apiBridge = bridge();

      if (isLocalHostname(parsed.hostname)) {
        applyRemoteConfig(null);
        if (apiBridge && typeof apiBridge.setRemoteMode === 'function') {
          apiBridge.setRemoteMode(false, '', '', '', '');
        }
        if (pageLocal) {
          try {
            await api('/api/settings', {method: 'PUT', body: {connection_mode: 'local'}});
          } catch (err) {
            console.error(err);
          }
        }
        toast('Переключаемся на локальный сервер', 'success');
        if (apiBridge && typeof apiBridge.reconnect === 'function') {
          // Android reloads the WebView only after the embedded server is ready.
          apiBridge.reconnect();
          return;
        }
        const destination = url || localServerURL();
        window.setTimeout(() => {
          window.location.href = destination + '/';
        }, 500);
        return;
      }

      const explicit = options !== undefined;
      const user = explicit ? options.user || '' : remote.user || s.remote_user || '';
      const pass = explicit ? options.pass || '' : remote.pass || s.remote_pass || '';
      // Never reuse the local server's media token for a different host.
      const token = explicit ? options.token || '' : remote.token || '';
      if (pageLocal) {
        try {
          // Must be sent to the local server before switching remoteBase():
          // connecting to another host turns this device into a client and
          // automatically disables its local LAN host mode (the remote host
          // itself stays a host for everyone else).
          await api('/api/settings', {
            method: 'PUT',
            body: {
              connection_mode: 'remote',
              remote_url: url,
              remote_user: user,
              remote_pass: pass,
              host_mode: false,
            },
          });
        } catch (err) {
          console.error(err);
        }
      }
      applyRemoteConfig({mode: 'remote', url, user, pass, token});
      if (apiBridge && typeof apiBridge.setHostMode === 'function') {
        callBridge('setHostMode', false);
      }
      if (apiBridge && typeof apiBridge.setRemoteMode === 'function') {
        apiBridge.setRemoteMode(true, url, user, pass, token);
      }
      toast('Подключение к внешнему серверу; локальный хост отключён', 'success');
      if (apiBridge && nativePrefs.stop_local_on_remote) {
        window.setTimeout(() => {
          window.location.href = url + '/';
        }, 500);
        return;
      }
      window.setTimeout(() => window.location.reload(), 600);
    },
    [nativePrefs.stop_local_on_remote, settings, toast],
  );

  const submitAuth = useCallback(
    async (payload: AuthPayload) => {
      const remote = activeRemote();
      if (!remote) {
        if (payload.enabled && (!payload.localUser || !payload.localPass)) {
          toast('Укажите логин и пароль локального сервера', 'danger');
          return;
        }
        const before = settings || ({} as Settings);
        const changed =
          payload.enabled !== !!before.auth_enabled ||
          payload.localUser !== (before.auth_user || '') ||
          payload.localPass !== (before.auth_pass || '');
        try {
          const data = await putSettings({
            auth_enabled: payload.enabled,
            ...(payload.authLocal !== undefined ? {auth_local: payload.authLocal} : {}),
            auth_user: payload.localUser,
            auth_pass: payload.localPass,
            remote_user: payload.remoteUser,
            remote_pass: payload.remotePass,
          });
          callBridge('setLocalAuth', payload.localUser, payload.localPass, payload.enabled);
          updateCachedStoredAuth({
            local_user: payload.localUser,
            local_pass: payload.localPass,
            local_enabled: payload.enabled,
          });
          const cfg = remoteConfig();
          if (cfg) {
            applyRemoteConfig({
              ...cfg,
              user: payload.remoteUser,
              pass: payload.remotePass,
              token: data.auth_token || cfg.token,
            });
          }
          toast('Авторизация сохранена', 'success');
          if (changed) window.setTimeout(() => window.location.reload(), 700);
        } catch (err) {
          showError(err);
        }
        return;
      }

      if (!payload.remoteUser || !payload.remotePass) {
        toast('Укажите логин и пароль удалённого сервера', 'danger');
        return;
      }
      try {
        const headers = {Authorization: basicAuth(payload.remoteUser, payload.remotePass)};
        const res = await fetch(apiURL('/api/settings'), {headers});
        if (res.status === 401) throw new Error('Неверный логин или пароль');
        if (!res.ok) throw new Error('HTTP ' + res.status);
        const data = (await res.json()) as Settings;
        const token = data.auth_token || '';
        setMediaToken(token);
        applyRemoteConfig({
          mode: 'remote',
          url: remote.url,
          user: payload.remoteUser,
          pass: payload.remotePass,
          token,
        });
        callBridge('setRemoteMode', true, remote.url, payload.remoteUser, payload.remotePass, token);
        updateCachedStoredAuth({
          remote_user: payload.remoteUser,
          remote_pass: payload.remotePass,
        });
        toast('Подключение обновлено', 'success');
        window.setTimeout(() => window.location.reload(), 600);
      } catch (err) {
        showError(err);
      }
    },
    [putSettings, settings, showError, toast],
  );

  const reconnect = useCallback(() => {
    const apiBridge = bridge();
    if (apiBridge && typeof apiBridge.reconnect === 'function') {
      try {
        apiBridge.reconnect();
        return;
      } catch (err) {
        console.error(err);
      }
    }
    window.location.reload();
  }, []);

  const restartServer = useCallback(async () => {
    try {
      if (isAndroid) {
        callBridge('restartLocalServer');
        toast('Локальный сервер перезапускается…', 'info', 5000);
        window.setTimeout(() => window.location.reload(), 3500);
        return;
      }
      await api('/api/server/restart', {method: 'POST'});
      toast('Сервер перезапускается…', 'info', 5000);
      window.setTimeout(() => window.location.reload(), 4000);
    } catch (err) {
      showError(err);
    }
  }, [isAndroid, showError, toast]);

  const stopServer = useCallback(async () => {
    try {
      if (isAndroid) {
        callBridge('stopLocalServer');
        toast('Локальный сервер остановлен', 'success', 5000);
        return;
      }
      await api('/api/server/stop', {method: 'POST'});
      toast('Сервер остановлен', 'success', 5000);
    } catch (err) {
      showError(err);
    }
  }, [isAndroid, showError, toast]);

  const updatePrefs = useCallback((patch: Partial<UIPrefs>) => {
    const next = setUIPrefs(patch);
    setPrefs(next);
  }, []);

  const setNativePref = useCallback((patch: Partial<NativePrefs>) => {
    const next = {...nativePrefsRef.current, ...patch};
    nativePrefsRef.current = next;
    setNativePrefs(next);
    if ('auto_start' in patch) callBridge('setAutoStart', !!next.auto_start);
    if ('background_server' in patch) {
      callBridge('setBackgroundServer', !!next.background_server);
    }
    if ('wifi_only' in patch) callBridge('setWifiOnly', !!next.wifi_only);
    if ('stop_local_on_remote' in patch) {
      callBridge('setStopLocalOnRemote', !!next.stop_local_on_remote);
    }
  }, []);

  const reloadVisible = useCallback(async () => {
    const s = sectionRef.current;
    if (s === 'catalog') {
      if (catalogModeRef.current === 'search') await loadSearch();
      if (catalogModeRef.current === 'favorites') await loadFavorites();
      if (catalogModeRef.current === 'authors') await loadAuthors();
      if (catalogOpenRef.current || searchRef.current.torrentHash) await loadCatalog();
    }
    if (s === 'shelf') await loadShelf();
    if (s === 'torrents') await loadTorrents();
  }, [loadAuthors, loadCatalog, loadFavorites, loadSearch, loadShelf, loadTorrents]);

  const handleFetchEvent = useCallback(
    (data: {
      book_id?: number;
      status?: string;
      done?: number;
      total?: number;
      error?: string;
    }) => {
      const bookId = Number(data.book_id);
      if (!bookId) return;
      const status = String(data.status || '');
      const total = Number(data.total || 0);
      const done = Number(data.done || 0);
      const pct = total > 0 ? Math.min(99, Math.floor((done / total) * 100)) : 0;
      if (status === 'done') {
        setFetchJobs((prev) => {
          const next = {...prev};
          delete next[bookId];
          return next;
        });
        markOnShelf(bookId);
        void loadShelf();
        return;
      }
      if (status === 'error') {
        setFetchJobs((prev) => {
          const next = {...prev};
          delete next[bookId];
          return next;
        });
        if (data.error) toast('Ошибка скачивания: ' + data.error, 'danger', 7000);
        return;
      }
      setFetchJobs((prev) => ({
        ...prev,
        [bookId]: {
          status,
          pct,
          total,
          done,
        },
      }));
    },
    [loadShelf, markOnShelf, toast],
  );

  const connectSSE = useCallback(() => {
    if (remoteBase()) {
      setConnection('remote');
      const timer = window.setInterval(() => {
        if (sectionRef.current === 'catalog' && catalogModeRef.current === 'search') {
          void loadSearch();
        }
        if (sectionRef.current === 'shelf') void loadShelf();
        if (sectionRef.current === 'torrents') void loadTorrents();
      }, 5000);
      return () => window.clearInterval(timer);
    }

    let es: EventSource | null = null;
    try {
      es = new EventSource(assetURL('/api/events'));
    } catch (err) {
      setConnection('offline');
      return undefined;
    }
    es.onopen = () => setConnection('online');
    es.onerror = () => setConnection('offline');
    es.addEventListener('torrents', (ev) => {
      try {
        const data = JSON.parse((ev as MessageEvent).data);
        setTorrents(Array.isArray(data) ? data : []);
      } catch (err) {
        console.error(err);
      }
    });
    es.addEventListener('catalog', () => {
      void reloadVisible();
    });
    es.addEventListener('audio', (ev) => {
      let data: AudioStatus;
      try {
        data = JSON.parse((ev as MessageEvent).data);
      } catch (err) {
        return;
      }
      if (!data || !data.book_id) return;
      setAudioStatuses((prev) => ({...prev, [data.book_id]: data}));
      if (data.status === 'ready') toast('Аудиокнига сохранена офлайн', 'success');
      if (data.status === 'error') {
        toast('Ошибка загрузки аудио: ' + (data.error || 'неизвестная ошибка'), 'danger', 7000);
      }
    });
    es.addEventListener('fetch', (ev) => {
      try {
        handleFetchEvent(JSON.parse((ev as MessageEvent).data));
      } catch (err) {
        console.error(err);
      }
    });
    es.addEventListener('collection-fetch', (ev) => {
      let data: CollectionFetchJob;
      try {
        data = JSON.parse((ev as MessageEvent).data);
      } catch (err) {
        return;
      }
      if (!data || !data.job_id) return;
      setCollectionJobs((prev) => ({...prev, [data.job_id]: data}));
      if (data.status === 'done' && !completedCollectionJobs.current.has(data.job_id)) {
        completedCollectionJobs.current.add(data.job_id);
        const isImport = data.collection_id === 0;
        const title = data.failed > 0
          ? (isImport ? 'Импорт добавлен с ошибками' : 'Коллекция добавлена с ошибками')
          : (isImport ? 'Книги из CSV добавлены на полку' : 'Коллекция добавлена на полку');
        const ambiguous = data.ambiguous || 0;
        toast(
          title +
            ': добавлено ' +
            data.added +
            ', пропущено ' +
            data.skipped +
            (ambiguous ? ' (из них ' + ambiguous + ' с несколькими изданиями)' : '') +
            ', ошибок ' +
            data.failed,
          data.failed > 0 ? 'warning' : 'success',
          7000,
        );
        void loadShelf();
        void loadSearch();
      }
    });
    es.addEventListener('index', (ev) => {
      let data: {status?: string; books?: number; message?: string};
      try {
        data = JSON.parse((ev as MessageEvent).data);
      } catch (err) {
        return;
      }
      if (data.status === 'INDEXED') {
        toast(
          'Индексация завершена: ' + (data.books || 0) + ' ' + pluralBooks(data.books || 0),
          'success',
        );
      } else if (data.status === 'NEEDS_EXTERNAL_INPX') {
        toast('Для раздачи нужен внешний .inpx индекс', 'danger', 7000);
      } else if (data.status === 'ERROR') {
        toast('Ошибка индексации: ' + (data.message || 'неизвестная ошибка'), 'danger', 7000);
      }
    });
    es.addEventListener('replace', (ev) => {
      let data: {status?: string; error?: string};
      try {
        data = JSON.parse((ev as MessageEvent).data);
      } catch (err) {
        return;
      }
      if (data.status === 'failed') {
        toast('Обновление раздачи не завершено: ' + (data.error || 'неизвестная ошибка'), 'danger', 8000);
      } else if (data.status === 'done') {
        toast('Раздача обновлена', 'success', 6000);
      }
      void loadTorrents();
      if (sectionRef.current === 'catalog') void loadSearch();
    });
    return () => {
      es?.close();
    };
  }, [handleFetchEvent, loadSearch, loadShelf, loadTorrents, reloadVisible, toast]);

  useEffect(() => {
    let cancelled = false;
    const init = async () => {
      await loadSettings();
      if (cancelled) return;
      try {
        setVersionInfo(await api<AppVersion>('/api/version'));
      } catch (err) {
        // Version endpoint is optional for older servers.
      }
      void loadSearch();
      void loadShelf();
      void loadTorrents();
      void loadPresets();
    };
    void init();
    const disconnect = connectSSE();
    return () => {
      cancelled = true;
      if (disconnect) disconnect();
      Object.values(audioPollers.current).forEach((timer) => window.clearTimeout(timer));
      audioPollers.current = {};
    };
    // The initial bootstrap must run exactly once; all live data flows through
    // refs and the SSE handlers above.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Presence heartbeat: lets the connected host show how many clients are
  // using it and automatically drops closed clients after the server TTL.
  useEffect(() => {
    const id = getClientID();
    let cancelled = false;
    const beat = () => {
      if (cancelled || document.visibilityState === 'hidden') return;
      void api('/api/clients/heartbeat', {method: 'POST', body: {id}}).catch(() => {});
    };
    const initial = window.setTimeout(beat, 1000);
    const timer = window.setInterval(beat, 10000);
    const onVisibility = () => {
      if (document.visibilityState === 'visible') beat();
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      cancelled = true;
      window.clearTimeout(initial);
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, []);

  useEffect(() => {
    if (prefs.autoCheckUpdates === false) return;
    const last = Number(localStorage.getItem('booktorr.updateCheckedAt') || 0);
    if (Date.now() - last < 24 * 60 * 60 * 1000) return;
    const timer = window.setTimeout(() => {
      void checkForUpdates(true);
    }, 5000);
    return () => window.clearTimeout(timer);
  }, [checkForUpdates, prefs.autoCheckUpdates]);

  const value: AppContextValue = {
    section,
    setSection,
    catalogMode,
    setCatalogMode,
    search,
    setSearch,
    searchData,
    searchLoading,
    searchError,
    collections,
    collectionsLoading,
    collectionJobs,
    shelfCollectionsVersion,
    loadSearch,
    runSearch,
    startCollectionFetch,
    startLiveLibImport,
    cancelCollectionFetch,
    favorites,
    loadFavorites,
    favoriteAuthors,
    newReleases,
    loadAuthors,
    addFavoriteAuthor,
    removeFavoriteAuthor,
    shelf,
    loadShelf,
    updateShelfOrder,
    torrents,
    cacheBytes,
    dbBytes,
    loadTorrents,
    presets,
    loadPresets,
    savePreset,
    deletePreset,
    applyPreset,
    catalog,
    catalogLoaded,
    catalogLoading,
    catalogTab,
    setCatalogTab,
    catalogPrefix,
    setCatalogPrefix,
    catalogOpen,
    setCatalogOpen,
    catalogQuery,
    setCatalogQuery,
    loadCatalog,
    refreshCatalogForFilters,
    openCatalogItem,
    browseTorrent,
    settings,
    loadSettings,
    refreshSettings,
    putSettings,
    connectionError,
    connection,
    prefs,
    updatePrefs,
    nativePrefs,
    setNativePref,
    isAndroid,
    versionInfo,
    updateCheck,
    updateDownload,
    updateChecking,
    updateBusy,
    checkForUpdates,
    downloadUpdate,
    applyUpdate,
    fetchJobs,
    audioStatuses,
    toggleFavorite,
    rateBook,
    fetchBook,
    downloadAudioBook,
    openBook,
    readerRequest,
    openReader,
    closeReader,
    openBookExternal,
    removeShelf,
    addMagnet,
    uploadTorrent,
    deleteTorrent,
    setTorrentPriority,
    clearCache,
    vacuum,
    attachInpx,
    replaceTorrent,
    previewTorrentUpdate,
    applyTorrentUpdate,
    copyPlaylist,
    openPlaylistUrl,
    saveOfflineAudio,
    deleteOfflineAudio,
    openShelfFolder,
    exportShelf,
    importShelfFile,
    runSpeedtest,
    speedtestResult,
    speedtestMbps,
    restartServer,
    stopServer,
    submitServerURL,
    submitAuth,
    reconnect,
    toast,
    confirm,
    confirmState,
    resolveConfirm,
  };

  return <AppContext.Provider value={value}>{children}</AppContext.Provider>;
}

function pathExtension(path?: string | null): string {
  const base = String(path || '').split(/[\\/]/).pop() || '';
  const lower = base.toLowerCase();
  if (lower.endsWith('.fb2.zip')) return 'fb2.zip';
  const dot = base.lastIndexOf('.');
  return dot > 0 ? base.slice(dot + 1).toLowerCase() : '';
}

function readerFormatFromBook(book: Book | null | undefined, explicit?: string | null): ReaderFormat | null {
  const direct = normalizeReaderFormat(explicit);
  if (direct) return direct;
  const ext = normalizeReaderFormat(book?.ext);
  if (ext) return ext;
  for (const file of book?.files || []) {
    const fileExt = normalizeReaderFormat(file.ext);
    if (fileExt) return fileExt;
  }
  for (const src of book?.sources || []) {
    const srcExt = normalizeReaderFormat(src.ext);
    if (srcExt) return srcExt;
  }
  return null;
}

function pluralBooks(n: number): string {
  const mod10 = n % 10;
  const mod100 = n % 100;
  if (mod10 === 1 && mod100 !== 11) return 'книга';
  if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return 'книги';
  return 'книг';
}

function pluralBranches(n: number): string {
  const mod10 = n % 10;
  const mod100 = n % 100;
  if (mod10 === 1 && mod100 !== 11) return 'дополнение';
  if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return 'дополнения';
  return 'дополнений';
}

export function useApp(): AppContextValue {
  const value = useContext(AppContext);
  if (!value) throw new Error('useApp must be used inside AppProvider');
  return value;
}

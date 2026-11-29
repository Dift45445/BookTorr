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
import {setUIPrefs, uiPrefs, type UIPrefs} from './prefs';
import type {
  AudioStatus,
  Book,
  BookListResponse,
  CatalogData,
  CatalogView,
  FavoriteAuthor,
  SearchPreset,
  SearchState,
  Section,
  Settings,
  ShelfItem,
  Torrent,
  TorrentsResponse,
} from './types';
import {fmtBytes} from './utils';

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
  localUser: string;
  localPass: string;
  remoteUser: string;
  remotePass: string;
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
  loadSearch: (next?: SearchState) => Promise<void>;
  runSearch: (next: SearchState) => Promise<void>;
  favorites: Book[];
  loadFavorites: () => Promise<void>;
  favoriteAuthors: FavoriteAuthor[];
  newReleases: Book[];
  loadAuthors: () => Promise<void>;
  addFavoriteAuthor: (name: string) => Promise<void>;
  removeFavoriteAuthor: (name: string) => Promise<void>;
  shelf: ShelfItem[];
  loadShelf: () => Promise<void>;
  torrents: Torrent[];
  cacheBytes: number;
  dbBytes: number;
  loadTorrents: () => Promise<void>;
  presets: SearchPreset[];
  loadPresets: () => Promise<void>;
  savePreset: (name: string) => Promise<void>;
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
  putSettings: (payload: Record<string, unknown>) => Promise<Settings>;
  connectionError: boolean;
  connection: 'connecting' | 'online' | 'offline' | 'remote';
  prefs: UIPrefs;
  updatePrefs: (patch: Partial<UIPrefs>) => void;
  nativePrefs: NativePrefs;
  setNativePref: (patch: Partial<NativePrefs>) => void;
  isAndroid: boolean;
  fetchJobs: Record<number, FetchJob>;
  audioStatuses: Record<number, AudioStatus>;
  toggleFavorite: (book: Book) => Promise<void>;
  rateBook: (book: Book, rating: number) => Promise<void>;
  fetchBook: (book: Book) => Promise<void>;
  openBook: (bookId: number) => Promise<void>;
  removeShelf: (item: ShelfItem) => Promise<void>;
  addMagnet: (uri: string) => Promise<boolean>;
  uploadTorrent: (file: File) => Promise<boolean>;
  deleteTorrent: (hash: string) => Promise<void>;
  setTorrentPriority: (hash: string, priority: number) => Promise<void>;
  clearCache: () => Promise<void>;
  vacuum: () => Promise<void>;
  attachInpx: (hash: string, file: File) => Promise<void>;
  replaceTorrent: (hash: string, magnet: string, file: File | null) => Promise<void>;
  copyPlaylist: (bookId: number) => Promise<void>;
  openPlaylistUrl: (bookId: number) => void;
  saveOfflineAudio: (bookId: number) => Promise<void>;
  deleteOfflineAudio: (bookId: number) => Promise<void>;
  openShelfFolder: () => Promise<void>;
  exportShelf: () => Promise<void>;
  importShelfFile: (file: File) => Promise<void>;
  runSpeedtest: () => Promise<void>;
  speedtestResult: string;
  submitServerURL: (raw: string) => Promise<void>;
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
      sort: '',
      favorite: false,
      page: 1,
      pageSize: 24,
    },
    overrides,
  );
}

const EMPTY_CATALOG: CatalogData = {authors: [], series: [], genres: [], langs: [], exts: []};
const EMPTY_CONFIRM: ConfirmState = {open: false, title: ''};

let toastCounter = 0;

export function AppProvider({children}: {children: React.ReactNode}) {
  const toaster = useToaster();
  const [section, setSectionState] = useState<Section>('catalog');
  const [catalogMode, setCatalogMode] = useState<CatalogMode>('search');
  const [search, setSearchState] = useState<SearchState>(() => blankSearch());
  const [searchData, setSearchData] = useState<BookListResponse | null>(null);
  const [searchLoading, setSearchLoading] = useState(false);
  const [searchError, setSearchError] = useState('');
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
  const [connectionError, setConnectionError] = useState(false);
  const [connection, setConnection] = useState<'connecting' | 'online' | 'offline' | 'remote'>(
    'connecting',
  );
  const [prefs, setPrefs] = useState<UIPrefs>(() => uiPrefs());
  const [nativePrefs, setNativePrefs] = useState<NativePrefs>(() => loadNativePrefs());
  const [fetchJobs, setFetchJobs] = useState<Record<number, FetchJob>>({});
  const [audioStatuses, setAudioStatuses] = useState<Record<number, AudioStatus>>({});
  const [speedtestResult, setSpeedtestResult] = useState('');
  const [confirmState, setConfirmState] = useState<ConfirmState>(EMPTY_CONFIRM);

  const confirmResolver = useRef<((value: boolean) => void) | null>(null);
  const searchRef = useRef(search);
  const sectionRef = useRef(section);
  const catalogModeRef = useRef(catalogMode);
  const catalogOpenRef = useRef(catalogOpen);
  const searchSeq = useRef(0);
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
        !s.contentType &&
        !s.sort;
      if (empty) {
        if (seq === searchSeq.current) {
          setSearchData(null);
          setSearchLoading(false);
          setSearchError('');
        }
        return;
      }
      setSearchLoading(true);
      setSearchError('');
      try {
        const data = await api<BookListResponse>('/api/books?' + params.toString());
        if (seq !== searchSeq.current) return;
        setSearchData(data);
      } catch (err) {
        if (seq !== searchSeq.current) return;
        setSearchError(errorMessage(err));
        showError(err);
      } finally {
        if (seq === searchSeq.current) setSearchLoading(false);
      }
    },
    [showError],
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
    } catch (err) {
      showError(err);
    }
  }, [showError]);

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
    if (!searchRef.current.torrentHash && !catalogOpenRef.current) return;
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
    if (searchRef.current.torrentHash || catalogOpenRef.current) {
      await loadCatalog();
    } else {
      clearCatalog();
    }
  }, [clearCatalog, loadCatalog]);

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
    async (book: Book) => {
      setFetchJobs((prev) => ({...prev, [book.id]: {status: 'downloading', pct: 0, total: 0, done: 0}}));
      try {
        await api('/api/books/' + book.id + '/fetch', {method: 'POST'});
        markOnShelf(book.id);
        setFetchJobs((prev) => {
          const next = {...prev};
          delete next[book.id];
          return next;
        });
        toast('Книга скачана в библиотеку на полке', 'success');
        await loadShelf();
      } catch (err) {
        setFetchJobs((prev) => {
          const next = {...prev};
          delete next[book.id];
          return next;
        });
        showError(err);
      }
    },
    [loadShelf, markOnShelf, showError, toast],
  );

  const openBook = useCallback(
    async (bookId: number) => {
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
        await api('/api/books/' + bookId + '/open-local', {method: 'POST'});
        toast('Открываем книгу в системной читалке', 'success');
      } catch (err) {
        showError(err);
      }
    },
    [shelf, showError, toast],
  );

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
    async (hash: string) => {
      const ok = await confirm({
        title: 'Удалить раздачу?',
        message: 'Книги на «Моей полке» останутся.',
        confirmLabel: 'Удалить',
        danger: true,
      });
      if (!ok) return;
      const before = torrents;
      setTorrents((prev) => prev.filter((t) => t.info_hash !== hash));
      try {
        await api('/api/torrents/' + encodeURIComponent(hash) + '?keep_shelf=1', {method: 'DELETE'});
        toast('Раздача удалена, книги сохранены', 'success');
        await loadTorrents();
      } catch (err) {
        setTorrents(before);
        showError(err);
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
        'Все неактивные куски раздач будут удалены. Книги на полке останутся, при следующем чтении куски скачаются заново.',
      confirmLabel: 'Очистить',
    });
    if (!ok) return;
    try {
      const data = await api<{freed_bytes?: number; cache_bytes?: number; db_bytes?: number}>(
        '/api/maintenance/clear-cache',
        {method: 'POST'},
      );
      toast('Освобождено: ' + fmtBytes(data.freed_bytes || 0), 'success', 6000);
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
        await api<{id: number}>('/api/search-presets', {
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
              sort: s.sort,
              favorite: s.favorite,
            },
          },
        });
        toast('Пресет сохранён', 'success');
        await loadPresets();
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
        sort: String(filters.sort || ''),
        favorite: !!filters.favorite,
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
    async (bookId: number) => {
      const url = new URL(assetURL('/api/books/' + bookId + '/playlist.m3u8'), window.location.origin)
        .href;
      await copyText(url);
      toast('Стрим-ссылка скопирована', 'success');
    },
    [toast],
  );

  const openPlaylistUrl = useCallback(
    (bookId: number) => {
      const url = assetURL('/api/books/' + bookId + '/playlist.m3u8');
      const api = bridge();
      if (isAndroid && api && typeof api.openAudio === 'function') {
        try {
          api.openAudio(new URL(url, window.location.origin).href, prefs.audio_player_app || '');
          return;
        } catch (err) {
          console.error(err);
        }
      }
      openPlaylist(url, prefs.audio_player_app || '');
    },
    [isAndroid, openPlaylist, prefs.audio_player_app],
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

  const openShelfFolder = useCallback(async () => {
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
      toast('Скорость: ' + mbs.toFixed(1) + ' МБ/с', 'success');
    } catch (err) {
      setSpeedtestResult('Не удалось проверить скорость');
      showError(err);
    }
  }, [showError, toast]);

  const submitServerURL = useCallback(
    async (rawInput: string) => {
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
        const destination = url || localServerURL();
        window.setTimeout(() => {
          window.location.href = destination + '/';
        }, 500);
        return;
      }

      const user = remote.user || s.remote_user || '';
      const pass = remote.pass || s.remote_pass || '';
      const token = remote.token || s.auth_token || '';
      applyRemoteConfig({mode: 'remote', url, user, pass, token});
      if (apiBridge && typeof apiBridge.setRemoteMode === 'function') {
        apiBridge.setRemoteMode(true, url, user, pass, token);
      }
      if (pageLocal) {
        try {
          await api('/api/settings', {
            method: 'PUT',
            body: {connection_mode: 'remote', remote_url: url, remote_user: user, remote_pass: pass},
          });
        } catch (err) {
          console.error(err);
        }
      }
      toast('Переключаемся на внешний сервер', 'success');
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

  const updatePrefs = useCallback((patch: Partial<UIPrefs>) => {
    const next = setUIPrefs(patch);
    setPrefs(next);
  }, []);

  const setNativePref = useCallback((patch: Partial<NativePrefs>) => {
    const next = {...nativePrefsRef.current, ...patch};
    nativePrefsRef.current = next;
    setNativePrefs(next);
    if ('auto_start' in patch) callBridge('setAutoStart', !!next.auto_start);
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
    loadSearch,
    runSearch,
    favorites,
    loadFavorites,
    favoriteAuthors,
    newReleases,
    loadAuthors,
    addFavoriteAuthor,
    removeFavoriteAuthor,
    shelf,
    loadShelf,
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
    putSettings,
    connectionError,
    connection,
    prefs,
    updatePrefs,
    nativePrefs,
    setNativePref,
    isAndroid,
    fetchJobs,
    audioStatuses,
    toggleFavorite,
    rateBook,
    fetchBook,
    openBook,
    removeShelf,
    addMagnet,
    uploadTorrent,
    deleteTorrent,
    setTorrentPriority,
    clearCache,
    vacuum,
    attachInpx,
    replaceTorrent,
    copyPlaylist,
    openPlaylistUrl,
    saveOfflineAudio,
    deleteOfflineAudio,
    openShelfFolder,
    exportShelf,
    importShelfFile,
    runSpeedtest,
    speedtestResult,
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

function pluralBooks(n: number): string {
  const mod10 = n % 10;
  const mod100 = n % 100;
  if (mod10 === 1 && mod100 !== 11) return 'книга';
  if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return 'книги';
  return 'книг';
}

export function useApp(): AppContextValue {
  const value = useContext(AppContext);
  if (!value) throw new Error('useApp must be used inside AppProvider');
  return value;
}

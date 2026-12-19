import React, {useCallback, useEffect, useRef, useState} from 'react';
import {
  Button,
  Card,
  Checkbox,
  Dialog,
  Disclosure,
  Label,
  Pagination,
  SegmentedRadioGroup,
  Select,
  Sheet,
  Skeleton,
  Spin,
  Tab,
  TabList,
  Text,
  TextInput,
} from '@gravity-ui/uikit';
import {
  LayoutColumns3,
  LayoutList,
  Magnifier,
  Plus,
  Sliders,
  TrashBin,
} from '@gravity-ui/icons';
import {useApp, blankSearch} from '../app-context';
import {api, errorMessage} from '../api';
import {useIsMobile} from '../hooks';
import type {Book, Collection, SearchState, ShelfItem} from '../types';
import {clampShelfCoverScale, type BooksView} from '../prefs';
import {BookCard} from '../components/BookCard';
import {CatalogBookDialog} from '../components/CatalogBookDialog';
import {CollectionDialog} from '../components/CollectionDialog';
import {CollectionSpotlight} from '../components/CollectionSpotlight';
import {EmptyState, ErrorNote, PageHead} from '../components/ui';
import {fmtBytes} from '../utils';
import {genreLabel, langLabel} from '../genres';

const SORT_OPTIONS = [
  {value: 'relevance', content: 'По релевантности'},
  {value: 'title', content: 'По названию'},
  {value: 'year_desc', content: 'Сначала новые'},
  {value: 'series_asc', content: 'По серии'},
];

const FORMAT_OPTIONS = [
  {value: '', content: 'Любой формат'},
  {value: 'fb2', content: 'FB2'},
  {value: 'epub', content: 'EPUB'},
  {value: 'pdf', content: 'PDF'},
  {value: 'mobi', content: 'MOBI'},
  {value: 'djvu', content: 'DJVU'},
  {value: 'txt', content: 'TXT'},
  {value: 'audio', content: 'Аудио'},
];

const RATING_OPTIONS = [
  {value: '0', content: 'Любой'},
  {value: '3', content: '3 и выше'},
  {value: '4', content: '4 и выше'},
  {value: '5', content: '5'},
];

const CONTENT_TYPES = [
  {value: 'all', content: 'Все'},
  {value: 'text', content: 'Текст'},
  {value: 'audio', content: '♪ Аудио'},
];

const SEARCH_URL_KEYS = [
  'q',
  'author',
  'series',
  'genre',
  'lang',
  'torrent',
  'type',
  'sort',
  'favorite',
  'year',
  'min_rate',
  'ext',
  'page',
  'page_size',
];

function parseIntParam(value: string | null, fallback: number): number {
  if (!value) return fallback;
  const parsed = Number.parseInt(value, 10);
  return Number.isFinite(parsed) ? parsed : fallback;
}

function searchKey(s: SearchState): string {
  return JSON.stringify([
    s.q,
    s.author,
    s.series,
    s.genre,
    s.lang,
    s.torrentHash,
    s.contentType,
    s.sort,
    s.favorite,
    s.year,
    s.minRate,
    s.ext,
    s.page,
    s.pageSize,
  ]);
}

function searchStateFromLocation(): SearchState | null {
  if (typeof window === 'undefined') return null;
  const params = new URLSearchParams(window.location.search);
  if (!SEARCH_URL_KEYS.some((key) => params.has(key))) return null;
  const typeRaw = params.get('type') || '';
  const contentType: SearchState['contentType'] =
    typeRaw === 'text' || typeRaw === 'audio' ? typeRaw : 'all';
  const sortRaw = params.get('sort') || '';
  const sort = SORT_OPTIONS.some((option) => option.value === sortRaw) ? sortRaw : 'relevance';
  const favoriteRaw = (params.get('favorite') || '').toLowerCase();
  const year = parseIntParam(params.get('year'), 0);
  const minRate = parseIntParam(params.get('min_rate'), 0);
  const page = parseIntParam(params.get('page'), 1);
  const pageSizeRaw = parseIntParam(params.get('page_size'), 24);
  const pageSize = [12, 24, 48, 96].includes(pageSizeRaw) ? pageSizeRaw : 24;
  const extRaw = (params.get('ext') || '').toLowerCase();
  const ext = FORMAT_OPTIONS.some((option) => option.value === extRaw) ? extRaw : '';
  return blankSearch({
    q: params.get('q') || '',
    author: params.get('author') || '',
    series: params.get('series') || '',
    genre: params.get('genre') || '',
    lang: params.get('lang') || '',
    torrentHash: params.get('torrent') || '',
    contentType,
    sort,
    favorite: favoriteRaw === '1' || favoriteRaw === 'true',
    year: year >= 1000 ? year : 0,
    minRate: minRate > 0 ? minRate : 0,
    ext,
    page: page >= 1 ? page : 1,
    pageSize,
  });
}

function syncSearchUrl(next: SearchState, push: boolean): void {
  if (typeof window === 'undefined') return;
  const url = new URL(window.location.href);
  for (const key of SEARCH_URL_KEYS) url.searchParams.delete(key);
  if (next.q) url.searchParams.set('q', next.q);
  if (next.author) url.searchParams.set('author', next.author);
  if (next.series) url.searchParams.set('series', next.series);
  if (next.genre) url.searchParams.set('genre', next.genre);
  if (next.lang) url.searchParams.set('lang', next.lang);
  if (next.torrentHash) url.searchParams.set('torrent', next.torrentHash);
  if (next.contentType && next.contentType !== 'all') url.searchParams.set('type', next.contentType);
  if (next.sort && next.sort !== 'relevance') url.searchParams.set('sort', next.sort);
  if (next.favorite) url.searchParams.set('favorite', '1');
  if (next.year >= 1000) url.searchParams.set('year', String(next.year));
  if (next.minRate > 0) url.searchParams.set('min_rate', String(next.minRate));
  if (next.ext) url.searchParams.set('ext', next.ext);
  if (next.page > 1) url.searchParams.set('page', String(next.page));
  if (next.pageSize !== 24) url.searchParams.set('page_size', String(next.pageSize));
  const target = url.pathname + url.search + url.hash;
  const current = window.location.pathname + window.location.search + window.location.hash;
  if (target === current) return;
  if (push) window.history.pushState({}, '', target);
  else window.history.replaceState({}, '', target);
}

const RU_LETTERS = 'АБВГДЕЁЖЗИЙКЛМНОПРСТУФХЦЧШЩЭЮЯ'.split('');
const EN_LETTERS = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ'.split('');

export function CatalogPage() {
  const app = useApp();
  const {
    catalogMode,
    setCatalogMode,
    search,
    setSearch,
    runSearch,
    loadSearch,
    searchData,
    searchLoading,
    searchError,
    collections,
    collectionsLoading,
    favorites,
    loadFavorites,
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
    torrents,
    prefs,
    updatePrefs,
    toast,
  } = app;

  const isMobile = useIsMobile();
  const debounceTimer = useRef<number | null>(null);
  const lastSentRef = useRef('');
  const skipUrlSyncRef = useRef(true);
  const uncommittedRef = useRef(false);
  const [presetID, setPresetID] = useState('');
  const [presetDialogOpen, setPresetDialogOpen] = useState(false);
  const [presetName, setPresetName] = useState('');
  const [favoritesBusy, setFavoritesBusy] = useState(false);
  const [yearInput, setYearInput] = useState('');
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [activeCollection, setActiveCollection] = useState<Collection | null>(null);
  const [detailsBook, setDetailsBook] = useState<Book | null>(null);
  const [detailsCoverRect, setDetailsCoverRect] = useState<DOMRect | null>(null);
  const [seriesCollection, setSeriesCollection] = useState<Collection | null>(null);

  const activeFilterCount = [
    search.author,
    search.series,
    search.genre,
    search.lang,
    search.torrentHash,
    search.year >= 1000 ? 'year' : '',
    search.minRate > 0 ? 'rate' : '',
    search.ext,
    search.sort && search.sort !== 'relevance' ? search.sort : '',
    search.contentType !== 'all' ? 'ct' : '',
    search.favorite ? 'fav' : '',
  ].filter(Boolean).length;
  const activePreset = presets.find((p) => String(p.id) === presetID) || null;

  useEffect(() => {
    void loadPresets();
  }, [loadPresets]);

  useEffect(() => {
    if (catalogLoaded && !catalogOpen && !search.torrentHash) return;
    const timer = window.setTimeout(() => {
      void loadCatalog();
    }, catalogQuery ? 320 : 0);
    return () => window.clearTimeout(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [catalogOpen, catalogTab, catalogPrefix, catalogQuery, search.torrentHash, catalogLoaded]);

  // Restore search state from the URL once on mount.
  useEffect(() => {
    const fromUrl = searchStateFromLocation();
    if (fromUrl) {
      lastSentRef.current = searchKey(fromUrl);
      setPresetID('');
      void runSearch(fromUrl);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Keep the URL in sync with committed state changes (presets, catalog
  // links). Local typing is handled when its debounce/search actually runs.
  useEffect(() => {
    if (skipUrlSyncRef.current) {
      skipUrlSyncRef.current = false;
      return;
    }
    if (uncommittedRef.current) return;
    syncSearchUrl(search, false);
  }, [search]);

  useEffect(() => {
    const onPop = () => {
      if (debounceTimer.current) {
        window.clearTimeout(debounceTimer.current);
        debounceTimer.current = null;
      }
      uncommittedRef.current = false;
      const next = searchStateFromLocation() || blankSearch();
      lastSentRef.current = searchKey(next);
      setPresetID('');
      setSearch(next);
      void loadSearch(next);
    };
    window.addEventListener('popstate', onPop);
    return () => window.removeEventListener('popstate', onPop);
  }, [loadSearch, setSearch]);

  useEffect(() => {
    if (searchError) lastSentRef.current = '';
  }, [searchError]);

  useEffect(() => {
    setYearInput(search.year >= 1000 ? String(search.year) : '');
  }, [search.year]);

  useEffect(() => {
    if (presetID && !presets.some((p) => String(p.id) === presetID)) setPresetID('');
  }, [presetID, presets]);

  useEffect(() => {
    return () => {
      if (debounceTimer.current) window.clearTimeout(debounceTimer.current);
    };
  }, []);

  const scrollToResultsTop = () => {
    const meta = document.getElementById('bt-search-meta');
    if (!meta) return;
    const page = document.querySelector<HTMLElement>('.bt-page');
    if (page && page.scrollHeight > page.clientHeight + 1) {
      const top =
        meta.getBoundingClientRect().top -
        page.getBoundingClientRect().top +
        page.scrollTop -
        12;
      page.scrollTo({top: Math.max(0, top), behavior: 'smooth'});
      return;
    }
    meta.scrollIntoView({behavior: 'smooth', block: 'start'});
  };

  const queueSearch = (patch: Partial<SearchState>, delay = 350) => {
    const next = {...search, ...patch, page: 1};
    uncommittedRef.current = true;
    setSearch(next);
    setPresetID('');
    if (debounceTimer.current) window.clearTimeout(debounceTimer.current);
    debounceTimer.current = window.setTimeout(() => {
      debounceTimer.current = null;
      uncommittedRef.current = false;
      const key = searchKey(next);
      if (key === lastSentRef.current) return;
      lastSentRef.current = key;
      syncSearchUrl(next, false);
      void loadSearch(next);
      // Auto-search while typing must not move the viewport: the user is still
      // editing the query. Scroll only on explicit actions (Enter/«Найти»,
      // filter changes, pagination).
    }, delay);
  };

  const immediateSearch = (patch: Partial<SearchState>) => {
    if (debounceTimer.current) {
      window.clearTimeout(debounceTimer.current);
      debounceTimer.current = null;
    }
    uncommittedRef.current = false;
    const next = {...search, ...patch, page: 1};
    syncSearchUrl(next, true);
    setSearch(next);
    setPresetID('');
    const key = searchKey(next);
    if (key === lastSentRef.current) {
      scrollToResultsTop();
      return;
    }
    lastSentRef.current = key;
    void loadSearch(next);
    scrollToResultsTop();
  };

  const genreOptions = [
    {value: '', content: 'Все жанры'},
    ...catalog.genres.map((g) => ({
      value: g.name,
      content: genreLabel(g.name) + ' (' + g.count + ')',
    })),
  ];
  const langOptions = [
    {value: '', content: 'Все языки'},
    ...catalog.langs.map((l) => ({
      value: l.name,
      content: langLabel(l.name) + ' (' + l.count + ')',
    })),
  ];
  const torrentOptions = [
    {value: '', content: 'Все торренты'},
    ...torrents
      .filter((t) => t.info_hash)
      .map((t) => ({
        value: t.info_hash,
        content: (t.name || t.info_hash) + (t.book_count ? ' (' + t.book_count + ')' : ''),
      })),
  ];

  const pages = searchData
    ? Math.max(1, Math.ceil(searchData.total / searchData.page_size))
    : 1;

  const activeFilters: Array<{
    key: string;
    label: string;
    reset: Partial<SearchState>;
    refreshCatalog?: boolean;
  }> = [];
  if (search.q) {
    activeFilters.push({key: 'q', label: 'Поиск: «' + search.q + '»', reset: {q: ''}});
  }
  if (search.author) {
    activeFilters.push({
      key: 'author',
      label: 'Автор: ' + search.author,
      reset: {author: ''},
    });
  }
  if (search.series) {
    activeFilters.push({
      key: 'series',
      label: 'Серия: ' + search.series,
      reset: {series: ''},
    });
  }
  if (search.genre) {
    activeFilters.push({
      key: 'genre',
      label: 'Жанр: ' + genreLabel(search.genre),
      reset: {genre: ''},
    });
  }
  if (search.lang) {
    activeFilters.push({
      key: 'lang',
      label: 'Язык: ' + langLabel(search.lang),
      reset: {lang: ''},
    });
  }
  if (search.torrentHash) {
    const torrent = torrents.find((entry) => entry.info_hash === search.torrentHash);
    activeFilters.push({
      key: 'torrentHash',
      label: 'Торрент: ' + (torrent?.name || search.torrentHash.slice(0, 12)),
      reset: {torrentHash: ''},
      refreshCatalog: true,
    });
  }
  if (search.contentType !== 'all') {
    const type = CONTENT_TYPES.find((entry) => entry.value === search.contentType);
    activeFilters.push({
      key: 'contentType',
      label: 'Тип: ' + (type?.content || search.contentType),
      reset: {contentType: 'all'},
    });
  }
  if (search.year >= 1000) {
    activeFilters.push({
      key: 'year',
      label: 'Год: ' + search.year,
      reset: {year: 0},
    });
  }
  if (search.minRate > 0) {
    activeFilters.push({
      key: 'minRate',
      label: 'Рейтинг: от ' + search.minRate,
      reset: {minRate: 0},
    });
  }
  if (search.ext) {
    const format = FORMAT_OPTIONS.find((entry) => entry.value === search.ext);
    activeFilters.push({
      key: 'ext',
      label: 'Формат: ' + (format?.content || search.ext.toUpperCase()),
      reset: {ext: ''},
    });
  }
  if (search.sort && search.sort !== 'relevance') {
    const sort = SORT_OPTIONS.find((entry) => entry.value === search.sort);
    activeFilters.push({
      key: 'sort',
      label: 'Сортировка: ' + (sort?.content || search.sort),
      reset: {sort: 'relevance'},
    });
  }
  if (search.favorite) {
    activeFilters.push({
      key: 'favorite',
      label: 'Только избранное',
      reset: {favorite: false},
    });
  }

  const removeFilter = (filter: (typeof activeFilters)[number]) => {
    if (filter.key === 'torrentHash') setCatalogPrefix('');
    immediateSearch(filter.reset);
    if (filter.refreshCatalog) {
      window.setTimeout(() => {
        void refreshCatalogForFilters();
      }, 0);
    }
  };

  const resetFilters = () => {
    if (debounceTimer.current) {
      window.clearTimeout(debounceTimer.current);
      debounceTimer.current = null;
    }
    uncommittedRef.current = false;
    const next = blankSearch();
    setSearch(next);
    setPresetID('');
    setCatalogPrefix('');
    syncSearchUrl(next, true);
    const key = searchKey(next);
    if (key !== lastSentRef.current) {
      lastSentRef.current = key;
      void loadSearch(next);
    }
    void refreshCatalogForFilters();
  };

  const savePresetNow = async () => {
    const name = presetName.trim();
    if (!name) {
      toast('Укажите название пресета', 'danger');
      return;
    }
    try {
      const id = await savePreset(name);
      setPresetID(String(id));
      setPresetDialogOpen(false);
      setPresetName('');
    } catch (err) {
      // savePreset already shows the error
    }
  };

  const renderFacetList = (
    items: Array<{name: string; count: number}>,
    kind: 'author' | 'series' | 'genre',
  ) => {
    if (!items.length) {
      return (
        <Text as="p" color="secondary">
          Ничего не найдено.
        </Text>
      );
    }
    return (
      <div className="bt-facet-list">
        {items.map((item) => (
          <Button
            key={kind + item.name}
            view="flat"
            width="max"
            className="bt-facet"
            onClick={() => void openCatalogItem(kind, item.name)}
          >
            <span className="bt-facet-name">
              {kind === 'genre' ? genreLabel(item.name) : item.name}
            </span>
            <Label size="xs" theme="normal">
              {item.count}
            </Label>
          </Button>
        ))}
      </div>
    );
  };

  const openDetails = useCallback(
    (book: Book, _item?: ShelfItem, coverRect?: DOMRect | null) => {
      setDetailsBook(book);
      setDetailsCoverRect(coverRect || null);
    },
    [],
  );

  const openSeries = useCallback(
    async (seriesName: string) => {
      try {
        const collection = await api<Collection>(
          '/api/series?name=' + encodeURIComponent(seriesName),
        );
        setDetailsBook(null);
        setDetailsCoverRect(null);
        setSeriesCollection(collection);
      } catch (err) {
        const message = errorMessage(err);
        toast(
          /not found/i.test(message) ? 'Цикл не найден в каталоге' : message,
          'danger',
          6000,
        );
      }
    },
    [toast],
  );

  const liveDetailsBook = detailsBook
    ? searchData?.books.find((book) => book.id === detailsBook.id) ||
      favorites.find((book) => book.id === detailsBook.id) ||
      detailsBook
    : null;

  const fieldSize = isMobile ? 'l' : 'm';
  const coverScale = clampShelfCoverScale(prefs.shelfCoverScale);
  const catalogStyle = {'--bt-cover-scale': String(coverScale)} as React.CSSProperties;
  const skeletonWidth =
    (isMobile ? (prefs.catalogView === 'list' ? 80 : 56) : 90) * coverScale;
  const skeletonHeight =
    (isMobile ? (prefs.catalogView === 'list' ? 120 : 84) : 135) * coverScale;
  const catalogFacetLabel =
    catalogTab === 'genres' ? 'жанрам' : catalogTab === 'authors' ? 'авторам' : 'сериям';
  const filterPanel = (
    <div className="bt-filter-panel" id="bt-filter-panel">
      <div className="bt-filter-grid">
        <TextInput
          size={fieldSize}
          value={search.author}
          onUpdate={(value) => queueSearch({author: value})}
          label="Автор"
          placeholder="Любой"
          aria-label="Фильтр по автору"
          hasClear
        />
        <TextInput
          size={fieldSize}
          value={search.series}
          onUpdate={(value) => queueSearch({series: value})}
          label="Серия"
          placeholder="Любая"
          aria-label="Фильтр по серии"
          hasClear
        />
        <Select
          size={fieldSize}
          value={search.genre ? [search.genre] : []}
          onUpdate={(value) => immediateSearch({genre: value[0] || ''})}
          options={genreOptions}
          label="Жанр"
          placeholder="Все"
          aria-label="Фильтр по жанру"
          width="max"
          hasClear
          filterable
        />
        <Select
          size={fieldSize}
          value={search.lang ? [search.lang] : []}
          onUpdate={(value) => immediateSearch({lang: value[0] || ''})}
          options={langOptions}
          label="Язык"
          placeholder="Все"
          aria-label="Фильтр по языку"
          width="max"
          hasClear
          filterable
        />
        <TextInput
          size={fieldSize}
          value={yearInput}
          onUpdate={(value) => {
            const digits = value.replace(/\D/g, '').slice(0, 4);
            setYearInput(digits);
            if (!digits) queueSearch({year: 0});
            else if (digits.length === 4) queueSearch({year: Number(digits)});
          }}
          label="Год издания"
          placeholder="Любой"
          aria-label="Фильтр по году издания"
          hasClear
        />
        <Select
          size={fieldSize}
          value={search.ext ? [search.ext] : []}
          onUpdate={(value) => immediateSearch({ext: value[0] || ''})}
          options={FORMAT_OPTIONS}
          label="Формат"
          placeholder="Любой"
          aria-label="Фильтр по формату"
          width="max"
          hasClear
        />
        <Select
          size={fieldSize}
          value={[String(search.minRate || 0)]}
          onUpdate={(value) => immediateSearch({minRate: Number(value[0] || 0) || 0})}
          options={RATING_OPTIONS}
          label="Рейтинг"
          placeholder="Любой"
          aria-label="Фильтр по рейтингу"
          width="max"
        />
        <Select
          size={fieldSize}
          value={search.torrentHash ? [search.torrentHash] : []}
          onUpdate={(value) => {
            setCatalogPrefix('');
            immediateSearch({torrentHash: value[0] || ''});
            window.setTimeout(() => {
              void refreshCatalogForFilters();
            }, 0);
          }}
          options={torrentOptions}
          label="Торрент"
          placeholder="Все"
          aria-label="Фильтр по торренту"
          width="max"
          hasClear
          filterable
        />
        <Select
          size={fieldSize}
          value={[search.sort || 'relevance']}
          onUpdate={(value) => immediateSearch({sort: value[0] || 'relevance'})}
          options={SORT_OPTIONS}
          label="Сортировка"
          placeholder="По релевантности"
          aria-label="Сортировка"
          width="max"
        />
      </div>

      <div className="bt-filter-actions">
        <div className="bt-filter-actions-left">
          <SegmentedRadioGroup
            size={isMobile ? 'l' : 'm'}
            value={search.contentType}
            onUpdate={(value) =>
              immediateSearch({contentType: value as SearchState['contentType']})
            }
            options={CONTENT_TYPES}
            aria-label="Тип книги"
          />
          <Checkbox
            size={isMobile ? 'l' : 'm'}
            checked={search.favorite}
            onUpdate={(checked) => immediateSearch({favorite: checked})}
            content="Только избранное"
          />
        </div>
        <div className="bt-filter-actions-right">
          <Select
            size={fieldSize}
            value={presetID ? [presetID] : []}
            onUpdate={(value) => {
              const id = value[0] || '';
              setPresetID(id);
              if (!id) return;
              if (debounceTimer.current) {
                window.clearTimeout(debounceTimer.current);
                debounceTimer.current = null;
              }
              uncommittedRef.current = false;
              lastSentRef.current = '';
              void applyPreset(Number(id));
            }}
            options={presets.map((p) => ({value: String(p.id), content: p.name}))}
            placeholder="Сохранённые пресеты…"
            aria-label="Сохранённые пресеты"
            width={isMobile ? 'max' : 260}
          />
          <Button
            view="outlined"
            size={fieldSize}
            onClick={() => {
              setPresetName(search.q || 'Мой поиск');
              setPresetDialogOpen(true);
            }}
          >
            <Button.Icon>
              <Plus />
            </Button.Icon>
            Сохранить пресет
          </Button>
          <Button
            view="outlined"
            size={fieldSize}
            disabled={!presetID}
            onClick={() => {
              if (presetID) {
                void deletePreset(Number(presetID));
                setPresetID('');
              }
            }}
          >
            <Button.Icon>
              <TrashBin />
            </Button.Icon>
            Удалить
          </Button>
        </div>
      </div>
      {isMobile ? (
        <Button
          view="action"
          size="l"
          className="bt-sheet-filter-done"
          onClick={() => setFiltersOpen(false)}
        >
          Готово
        </Button>
      ) : null}
    </div>
  );

  return (
    <div className="bt-page">
      <PageHead
        title="Каталог"
        subtitle="Поиск по проиндексированным раздачам и обзор каталога."
        actions={null}
      />

      {catalogMode === 'search' ? (
        <>
          <Card view="outlined" className="bt-filter-card">
            <form
              role="search"
              className="bt-filter-row bt-filter-main-row"
              onSubmit={(event) => {
                event.preventDefault();
                immediateSearch({});
              }}
            >
              <TextInput
                size="l"
                value={search.q}
                onUpdate={(value) => queueSearch({q: value})}
                placeholder="Название, автор, серия…"
                aria-label="Поиск книг"
                startContent={<Magnifier width={16} height={16} />}
                endContent={searchLoading ? <Spin size="s" /> : undefined}
                hasClear
              />
              <Button
                view="outlined"
                size="l"
                aria-expanded={filtersOpen}
                aria-haspopup={isMobile ? 'dialog' : undefined}
                aria-controls={!isMobile ? 'bt-filter-panel' : undefined}
                onClick={() => setFiltersOpen((open) => !open)}
              >
                <Button.Icon>
                  <Sliders width={16} height={16} />
                </Button.Icon>
                Фильтры{activeFilterCount > 0 ? ' (' + activeFilterCount + ')' : ''}
              </Button>
              <Button view="action" size="l" type="submit">
                Найти
              </Button>
            </form>

            {!isMobile && filtersOpen ? filterPanel : null}

            {activeFilters.length ? (
              <div className="bt-active-filters" aria-label="Активные фильтры">
                {activeFilters.map((filter) => (
                  <Label
                    key={filter.key}
                    type="close"
                    size="s"
                    theme="info"
                    onCloseClick={() => removeFilter(filter)}
                    closeButtonLabel={'Убрать фильтр ' + filter.label}
                    title={filter.label}
                  >
                    {filter.label}
                  </Label>
                ))}
                <Button view="flat" size="s" onClick={resetFilters}>
                  Сбросить всё
                </Button>
              </div>
            ) : null}
          </Card>

          {isMobile ? (
            <Sheet
              open={filtersOpen}
              onOpenChange={setFiltersOpen}
              title="Фильтры поиска"
              contentClassName="bt-sheet-filters"
            >
              {filterPanel}
            </Sheet>
          ) : null}

          <Disclosure
            size="l"
            className="bt-catalog-disclosure"
            expanded={catalogOpen}
            onUpdate={(expanded) => {
              setCatalogOpen(expanded);
              if (expanded) void loadCatalog();
            }}
            summary={
              <span className="bt-disclosure-summary">
                <span>Обзор каталога</span>
                <Text color="secondary">Авторы, серии и жанры из проиндексированных раздач</Text>
              </span>
            }
          >
            <div className="bt-catalog-panel">
              <div className="bt-catalog-toolbar">
                <TabList
                  value={catalogTab}
                  onUpdate={(value) => setCatalogTab(value as 'genres' | 'authors' | 'series')}
                  size="m"
                >
                  <Tab value="genres">Жанры</Tab>
                  <Tab value="authors">Авторы</Tab>
                  <Tab value="series">Серии</Tab>
                </TabList>
                <TextInput
                  value={catalogQuery}
                  onUpdate={setCatalogQuery}
                  size={isMobile ? 'l' : 'm'}
                  placeholder={'Поиск по ' + catalogFacetLabel + '…'}
                  aria-label={'Поиск по ' + catalogFacetLabel}
                  startContent={<Magnifier width={16} height={16} />}
                  hasClear
                  className="bt-catalog-search"
                />
                {catalogLoading ? (
                  <span className="bt-inline-loader" role="status" aria-label="Загружаем каталог">
                    <Spin size="s" />
                  </span>
                ) : null}
              </div>

              {catalogTab !== 'genres' ? (
                <div className="bt-alphabet">
                  <Button
                    view={catalogPrefix ? 'flat' : 'normal'}
                    size="s"
                    onClick={() => setCatalogPrefix('')}
                  >
                    Все
                  </Button>
                  {RU_LETTERS.concat(EN_LETTERS).map((letter) => (
                    <Button
                      key={letter}
                      view={catalogPrefix === letter ? 'normal' : 'flat'}
                      size="s"
                      onClick={() => setCatalogPrefix(letter)}
                    >
                      {letter}
                    </Button>
                  ))}
                </div>
              ) : null}

              <div className="bt-catalog-columns">
                {catalogTab === 'genres' ? (
                  <section className="bt-catalog-panel-section">
                    <Text variant="subheader-1">Жанры</Text>
                    {renderFacetList(catalog.genres, 'genre')}
                  </section>
                ) : null}
                {catalogTab === 'authors' ? (
                  <section className="bt-catalog-panel-section">
                    <Text variant="subheader-1">Авторы</Text>
                    {renderFacetList(catalog.authors, 'author')}
                  </section>
                ) : null}
                {catalogTab === 'series' ? (
                  <section className="bt-catalog-panel-section">
                    <Text variant="subheader-1">Серии</Text>
                    {renderFacetList(catalog.series, 'series')}
                  </section>
                ) : null}
                {!catalogLoaded && !catalogLoading ? (
                  <Text as="p" color="secondary">
                    Откройте обзор, чтобы загрузить авторов, серии и жанры.
                  </Text>
                ) : null}
              </div>
            </div>
          </Disclosure>

          <CollectionSpotlight
            collections={collections}
            loading={collectionsLoading}
            onOpen={setActiveCollection}
          />

          {collections.length > 0 || collectionsLoading ? (
            <div className="bt-results-head">
              <Text as="h2" variant="subheader-1">
                Книги
              </Text>
            </div>
          ) : null}

          <div id="bt-search-meta" className="bt-meta-line" role="status" aria-live="polite">
            <div className="bt-meta-line-main">
              {searchLoading ? (
                <Text color="secondary">Ищем…</Text>
              ) : searchData ? (
                <Text color="secondary">
                  Найдено {searchData.total}{' '}
                  {pluralBooks(searchData.total)} · страница {searchData.page} из {pages}
                </Text>
              ) : (
                <Text color="secondary" />
              )}
              {activePreset ? (
                <Label
                  type="close"
                  size="s"
                  theme="normal"
                  onCloseClick={() => setPresetID('')}
                  closeButtonLabel="Снять выбор пресета"
                >
                  Пресет: {activePreset.name}
                </Label>
              ) : null}
            </div>
            <div className="bt-meta-line-side">
              {searchData ? (
                <Text color="secondary">
                  {fmtBytes(
                    searchData.books.reduce((sum, book) => sum + (book.file_size || 0), 0),
                  )}{' '}
                  на странице
                </Text>
              ) : null}
              <SegmentedRadioGroup
                size="s"
                value={prefs.catalogView}
                onUpdate={(value) => updatePrefs({catalogView: value as BooksView})}
                options={[
                  {
                    value: 'grid',
                    content: (
                      <span className="bt-view-option">
                        <LayoutColumns3 width={14} height={14} />
                        Плитки
                      </span>
                    ),
                  },
                  {
                    value: 'list',
                    content: (
                      <span className="bt-view-option">
                        <LayoutList width={14} height={14} />
                        Список
                      </span>
                    ),
                  },
                ]}
                aria-label="Вид карточек в каталоге"
                className="bt-view-toggle"
              />
            </div>
          </div>

          <ErrorNote text={searchError} />

          {searchLoading && !searchData ? (
            <div className="bt-catalog-books" style={catalogStyle}>
              <div
                className={
                  prefs.catalogView === 'list'
                    ? 'bt-book-grid bt-book-grid--list'
                    : 'bt-book-grid'
                }
                aria-busy="true"
                aria-label="Загружаем книги"
              >
                {Array.from({length: 6}).map((_, index) => (
                  <Card key={index} view="raised" className="bt-book-card bt-book-card--skeleton">
                    <Skeleton variant="rect" width={skeletonWidth} height={skeletonHeight} />
                    <div className="bt-book-main">
                      <Skeleton variant="text" width="82%" />
                      <Skeleton variant="text" width="55%" />
                      <Skeleton variant="text" width="70%" />
                      <Skeleton variant="text" width="42%" />
                    </div>
                  </Card>
                ))}
              </div>
            </div>
          ) : null}

          {!searchData && !searchLoading && !searchError ? (
            <EmptyState title="Начните поиск">
              Введите название, автора, серию или жанр. Также можно выбрать автора, серию или
              жанр в блоке «Обзор каталога».
            </EmptyState>
          ) : null}

          {searchData && searchData.books.length === 0 && !searchLoading ? (
            <EmptyState
              title="Ничего не найдено"
              actions={
                <>
                  {activeFilters.length ? (
                    <Button
                      view="action"
                      size={isMobile ? 'l' : 'm'}
                      onClick={resetFilters}
                    >
                      Сбросить фильтры
                    </Button>
                  ) : null}
                  <Button
                    view="outlined"
                    size={isMobile ? 'l' : 'm'}
                    onClick={() => {
                      setCatalogOpen(true);
                      void loadCatalog();
                    }}
                  >
                    Обзор каталога
                  </Button>
                </>
              }
            >
              {search.q
                ? 'По запросу «' +
                  search.q +
                  '» ничего не найдено. Попробуйте изменить запрос, убрать часть фильтров или добавить раздачу с индексом .inpx.'
                : 'Попробуйте изменить фильтры или добавить раздачу с индексом .inpx.'}
            </EmptyState>
          ) : null}

          {searchData && searchData.books.length ? (
            <>
              <div className="bt-catalog-books" style={catalogStyle}>
                <div
                  className={
                    (prefs.catalogView === 'list'
                      ? 'bt-book-grid bt-book-grid--list'
                      : 'bt-book-grid') + (searchLoading ? ' bt-book-grid--stale' : '')
                  }
                  aria-busy={searchLoading}
                >
                  {searchData.books.map((book) => (
                    <BookCard
                      key={book.id}
                      book={book}
                      searchQuery={search.q}
                      onOpenDetails={openDetails}
                    />
                  ))}
                </div>
              </div>
              <div className="bt-pagination">
                <Pagination
                  page={searchData.page}
                  pageSize={searchData.page_size}
                  total={searchData.total}
                  onUpdate={(page, pageSize) => {
                    const next = {...search, page, pageSize};
                    uncommittedRef.current = false;
                    setSearch(next);
                    syncSearchUrl(next, true);
                    lastSentRef.current = searchKey(next);
                    void loadSearch(next);
                    scrollToResultsTop();
                  }}
                  pageSizeOptions={[12, 24, 48, 96]}
                  size="m"
                />
              </div>
            </>
          ) : null}
        </>
      ) : null}

      <Dialog open={presetDialogOpen} onOpenChange={setPresetDialogOpen} maxWidth="s">
        <Dialog.Header caption="Сохранить пресет" />
        <Dialog.Body>
          <TextInput
            value={presetName}
            onUpdate={setPresetName}
            placeholder="Название пресета"
            autoFocus
            onKeyDown={(event) => {
              if (event.key === 'Enter') {
                event.preventDefault();
                void savePresetNow();
              }
            }}
          />
        </Dialog.Body>
        <Dialog.Footer
          onClickButtonCancel={() => setPresetDialogOpen(false)}
          onClickButtonApply={() => void savePresetNow()}
          textButtonCancel="Отмена"
          textButtonApply="Сохранить"
        />
      </Dialog>

      <CatalogBookDialog
        book={liveDetailsBook}
        open={Boolean(liveDetailsBook)}
        onOpenChange={(open) => {
          if (!open) {
            setDetailsBook(null);
            setDetailsCoverRect(null);
          }
        }}
        coverRect={detailsCoverRect}
        onOpenSeries={openSeries}
      />

      <CollectionDialog
        collection={activeCollection}
        open={Boolean(activeCollection)}
        onOpenChange={(open) => {
          if (!open) setActiveCollection(null);
        }}
      />

      <CollectionDialog
        collection={seriesCollection}
        open={Boolean(seriesCollection)}
        onOpenChange={(open) => {
          if (!open) setSeriesCollection(null);
        }}
      />
    </div>
  );
}

function pluralBooks(n: number): string {
  const mod10 = n % 10;
  const mod100 = n % 100;
  if (mod10 === 1 && mod100 !== 11) return 'книга';
  if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return 'книги';
  return 'книг';
}

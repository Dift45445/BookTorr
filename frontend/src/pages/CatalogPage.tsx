import React, {useEffect, useRef, useState} from 'react';
import {
  Button,
  Card,
  Checkbox,
  Dialog,
  Disclosure,
  Label,
  SegmentedRadioGroup,
  Select,
  Tab,
  TabList,
  Text,
  TextInput,
} from '@gravity-ui/uikit';
import {
  ArrowLeft,
  ArrowRight,
  Book as BookIcon,
  Magnifier,
  PersonPlus,
  Plus,
  Sliders,
  TrashBin,
} from '@gravity-ui/icons';
import {useApp, blankSearch, type CatalogMode} from '../app-context';
import type {Book, SearchState} from '../types';
import {BookCard} from '../components/BookCard';
import {EmptyState, ErrorNote, PageHead} from '../components/ui';
import {fmtBytes} from '../utils';
import {genreLabel, langLabel} from '../genres';

const SORT_OPTIONS = [
  {value: '', content: 'По названию'},
  {value: 'relevance', content: 'По релевантности'},
  {value: 'year_desc', content: 'Сначала новые'},
  {value: 'series_asc', content: 'По сериям'},
];

const CONTENT_TYPES = [
  {value: 'all', content: 'Все'},
  {value: 'text', content: 'Текст'},
  {value: 'audio', content: '♪ Аудио'},
];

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
    toast,
  } = app;

  const debounceTimer = useRef<number | null>(null);
  const [presetID, setPresetID] = useState('');
  const [presetDialogOpen, setPresetDialogOpen] = useState(false);
  const [presetName, setPresetName] = useState('');
  const [favoritesBusy, setFavoritesBusy] = useState(false);
  const [filtersOpen, setFiltersOpen] = useState(false);

  const activeFilterCount = [
    search.author,
    search.series,
    search.genre,
    search.lang,
    search.torrentHash,
    search.sort,
    search.contentType !== 'all' ? 'ct' : '',
    search.favorite ? 'fav' : '',
  ].filter(Boolean).length;

  useEffect(() => {
    void loadPresets();
  }, [loadPresets]);

  useEffect(() => {
    if (!catalogOpen && !search.torrentHash) return;
    const timer = window.setTimeout(() => {
      void loadCatalog();
    }, catalogQuery ? 320 : 0);
    return () => window.clearTimeout(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [catalogOpen, catalogTab, catalogPrefix, catalogQuery, search.torrentHash]);

  useEffect(() => {
    if (presetID && !presets.some((p) => String(p.id) === presetID)) setPresetID('');
  }, [presetID, presets]);

  useEffect(() => {
    return () => {
      if (debounceTimer.current) window.clearTimeout(debounceTimer.current);
    };
  }, []);

  const queueSearch = (patch: Partial<SearchState>, delay = 350) => {
    const next = {...search, ...patch, page: 1};
    setSearch(next);
    if (debounceTimer.current) window.clearTimeout(debounceTimer.current);
    debounceTimer.current = window.setTimeout(() => {
      void loadSearch(next);
    }, delay);
  };

  const immediateSearch = (patch: Partial<SearchState>) => {
    if (debounceTimer.current) window.clearTimeout(debounceTimer.current);
    void runSearch({...search, ...patch, page: 1});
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

  const savePresetNow = async () => {
    const name = presetName.trim();
    if (!name) {
      toast('Укажите название пресета', 'danger');
      return;
    }
    try {
      await savePreset(name);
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
                hasClear
              />
              <Button
                view="outlined"
                size="l"
                aria-expanded={filtersOpen}
                aria-controls="bt-filter-panel"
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

            {filtersOpen && (
              <div className="bt-filter-panel" id="bt-filter-panel">
                <div className="bt-filter-grid">
                  <TextInput
                    value={search.author}
                    onUpdate={(value) => queueSearch({author: value})}
                    placeholder="Автор"
                    aria-label="Фильтр по автору"
                    hasClear
                  />
                  <TextInput
                    value={search.series}
                    onUpdate={(value) => queueSearch({series: value})}
                    placeholder="Серия"
                    aria-label="Фильтр по серии"
                    hasClear
                  />
                  <Select
                    value={search.genre ? [search.genre] : []}
                    onUpdate={(value) =>
                      immediateSearch({genre: value[0] || ''})
                    }
                    options={genreOptions}
                    placeholder="Все жанры"
                    aria-label="Фильтр по жанру"
                    width="max"
                  />
                  <Select
                    value={search.lang ? [search.lang] : []}
                    onUpdate={(value) => immediateSearch({lang: value[0] || ''})}
                    options={langOptions}
                    placeholder="Все языки"
                    aria-label="Фильтр по языку"
                    width="max"
                  />
                  <Select
                    value={search.torrentHash ? [search.torrentHash] : []}
                    onUpdate={(value) => {
                      setCatalogPrefix('');
                      immediateSearch({torrentHash: value[0] || ''});
                      window.setTimeout(() => {
                        void refreshCatalogForFilters();
                      }, 0);
                    }}
                    options={torrentOptions}
                    placeholder="Все торренты"
                    aria-label="Фильтр по торренту"
                    width="max"
                  />
                  <Select
                    value={search.sort ? [search.sort] : []}
                    onUpdate={(value) => immediateSearch({sort: value[0] || ''})}
                    options={SORT_OPTIONS}
                    placeholder="Сортировка"
                    aria-label="Сортировка"
                    width="max"
                  />
                </div>

                <div className="bt-filter-actions">
                  <div className="bt-filter-actions-left">
                    <SegmentedRadioGroup
                      value={search.contentType}
                      onUpdate={(value) =>
                        immediateSearch({contentType: value as SearchState['contentType']})
                      }
                      options={CONTENT_TYPES}
                      aria-label="Тип книги"
                    />
                    <Checkbox
                      checked={search.favorite}
                      onUpdate={(checked) => immediateSearch({favorite: checked})}
                      content="Только избранное"
                    />
                  </div>
                  <div className="bt-filter-actions-right">
                    <Select
                      value={presetID ? [presetID] : []}
                      onUpdate={(value) => {
                        const id = value[0] || '';
                        setPresetID(id);
                        if (id) void applyPreset(Number(id));
                      }}
                      options={presets.map((p) => ({value: String(p.id), content: p.name}))}
                      placeholder="Сохранённые пресеты…"
                      aria-label="Сохранённые пресеты"
                      width={260}
                    />
                    <Button
                      view="outlined"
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
                    <Button
                      view="flat"
                      onClick={() => {
                        const torrentHash = search.torrentHash;
                        const next = blankSearch({torrentHash});
                        setSearch(next);
                        setCatalogPrefix('');
                        void refreshCatalogForFilters();
                        void loadSearch(next);
                      }}
                    >
                      Сбросить фильтры
                    </Button>
                  </div>
                </div>
              </div>
            )}
          </Card>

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
                {catalogLoading ? (
                  <Text color="secondary" className="bt-filter-note">
                    Загружаем…
                  </Text>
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

          <div id="bt-search-meta" className="bt-meta-line">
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
            {searchData ? (
              <Text color="secondary">
                {fmtBytes(
                  searchData.books.reduce((sum, book) => sum + (book.file_size || 0), 0),
                )}{' '}
                на странице
              </Text>
            ) : null}
          </div>

          <ErrorNote text={searchError} />

          {!searchData && !searchLoading && !searchError ? (
            <EmptyState title="Начните поиск">
              Введите название, автора, серию или жанр. Также можно выбрать автора, серию или
              жанр в блоке «Обзор каталога».
            </EmptyState>
          ) : null}

          {searchData && searchData.books.length === 0 ? (
            <EmptyState title="Ничего не найдено">
              Попробуйте другой запрос или добавьте раздачу с индексом .inpx.
            </EmptyState>
          ) : null}

          {searchData && searchData.books.length ? (
            <>
              <div className="bt-book-grid">
                {searchData.books.map((book) => (
                  <BookCard key={book.id} book={book} />
                ))}
              </div>
              <div className="bt-pagination">
                <Button
                  view="outlined"
                  disabled={searchData.page <= 1}
                  onClick={() => {
                    const next = {...search, page: searchData.page - 1};
                    setSearch(next);
                    void loadSearch(next);
                    window.scrollTo({top: 0, behavior: 'smooth'});
                  }}
                >
                  <Button.Icon>
                    <ArrowLeft />
                  </Button.Icon>
                  Назад
                </Button>
                <Text>
                  {searchData.page} / {pages}
                </Text>
                <Button
                  view="outlined"
                  disabled={searchData.page >= pages}
                  onClick={() => {
                    const next = {...search, page: searchData.page + 1};
                    setSearch(next);
                    void loadSearch(next);
                    window.scrollTo({top: 0, behavior: 'smooth'});
                  }}
                >
                  Вперёд
                  <Button.Icon side="end">
                    <ArrowRight />
                  </Button.Icon>
                </Button>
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

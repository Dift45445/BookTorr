import React, {useCallback, useEffect, useMemo, useRef, useState} from 'react';
import {
  Alert,
  Button,
  Checkbox,
  Dialog,
  Label,
  Progress,
  Select,
  Skeleton,
  Text,
  TextInput,
} from '@gravity-ui/uikit';
import {ArrowDownToLine, Bookmark, CircleCheck, Magnifier} from '@gravity-ui/icons';
import {useApp} from '../app-context';
import {api, assetURL, errorMessage} from '../api';
import type {Book, Collection, CollectionBooksResponse} from '../types';
import {bookFormats, bookSourceForExt, fmtBytes, plural} from '../utils';
import {langLabel} from '../genres';
import {BookCover, bookCoverURL} from './BookCover';
import {CollectionArtwork} from './CollectionSpotlight';
import {EmptyState} from './ui';

const PAGE_SIZE = 50;

const SORT_OPTIONS = [
  {value: 'collection', content: 'По порядку в серии'},
  {value: 'title', content: 'По названию'},
  {value: 'year_desc', content: 'Сначала новые'},
];

function mergeBooks(current: Book[], next: Book[]): Book[] {
  const seen = new Set(current.map((book) => book.id));
  return current.concat(next.filter((book) => !seen.has(book.id)));
}

function formatLabel(ext: string): string {
  return ext === 'audio' ? 'Аудио' : ext.toUpperCase();
}

function collectionYears(collection: Collection): string {
  const min = collection.year_min || 0;
  const max = collection.year_max || 0;
  if (!min && !max) return '';
  if (!max || min === max) return String(min || max);
  return min + '–' + max;
}

type BookStatus = 'safe' | 'unverified' | 'missing';

function bookStatus(book: Book, collectionID?: number): BookStatus {
  // The backend classifies every collection row. exact/primary mean the work
  // is attributable to the opened series; missing means editions exist but
  // none has a source in this collection; unverified means the work was
  // merged across translations and the source cannot be pinned without INPX.
  if (book.translation === 'exact' || book.translation === 'primary') return 'safe';
  if (book.translation === 'missing') return 'missing';
  if (book.translation === 'unverified') return 'unverified';

  const editions = book.editions || [];
  if (editions.length) {
    if (!collectionID) return 'safe';
    const matching = editions.filter((edition) => edition.series_id === collectionID);
    if (!matching.length) return 'missing';
    return matching.some((edition) => (edition.preferred_source_id || 0) > 0) ? 'safe' : 'missing';
  }
  // Legacy fallback for an older backend: several series links on one work
  // mean the translations were merged, so the file cannot be trusted, but it
  // still exists and may be fetched after an explicit user choice.
  return (book.series_count || 0) > 1 ? 'unverified' : 'safe';
}

function editionLabel(edition: {series: string; lang: string; series_no: number; title: string}): string {
  const name = edition.series || edition.title || 'Издание';
  const lang = edition.lang ? ' · ' + langLabel(edition.lang) : '';
  const no = edition.series_no ? ' · #' + edition.series_no : '';
  return name + lang + no;
}

export function CollectionDialog({
  collection,
  open,
  onOpenChange,
}: {
  collection: Collection | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const {
    fetchBook,
    fetchJobs,
    openBook,
    collectionJobs,
    startCollectionFetch,
    cancelCollectionFetch,
    toast,
    confirm,
  } = useApp();
  const [books, setBooks] = useState<Book[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [loading, setLoading] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const [sort, setSort] = useState('collection');
  const [selected, setSelected] = useState<Set<number>>(new Set());
  const [selectedExt, setSelectedExt] = useState<Record<number, string>>({});
  const [selectedEdition, setSelectedEdition] = useState<Record<number, number>>({});
  const [activeJobId, setActiveJobId] = useState('');
  const [isMobile, setIsMobile] = useState(() =>
    typeof window === 'undefined' ? false : window.matchMedia('(max-width: 767px)').matches,
  );
  const collectionKey = useRef('');
  const queryRef = useRef('');
  const sortRef = useRef('collection');

  queryRef.current = query;
  sortRef.current = sort;

  useEffect(() => {
    const media = window.matchMedia('(max-width: 767px)');
    const onChange = (event: MediaQueryListEvent) => setIsMobile(event.matches);
    setIsMobile(media.matches);
    media.addEventListener('change', onChange);
    return () => media.removeEventListener('change', onChange);
  }, []);

  const fetchPage = useCallback(
    async (nextPage: number, append: boolean, search: string, sortKey: string) => {
      if (!collection) return;
      const params = new URLSearchParams();
      params.set('page', String(nextPage));
      params.set('page_size', String(PAGE_SIZE));
      params.set('sort', sortKey);
      if (search.trim()) params.set('q', search.trim());
      setError('');
      if (append) {
        setLoadingMore(true);
      } else {
        setLoading(true);
        setSelected(new Set());
      }
      try {
        const data = await api<CollectionBooksResponse>(
          '/api/collections/' + collection.id + '/books?' + params.toString(),
        );
        setTotal(data.total);
        setPage(data.page);
        const nextBooks = data.books || [];
        setBooks((prev) => (append ? mergeBooks(prev, nextBooks) : nextBooks));
        const defaults: Record<number, number> = {};
        for (const book of nextBooks) {
          const editions = book.editions || [];
          const matching = editions.filter(
            (edition) => edition.series_id === collection?.id,
          );
          const preferred =
            matching.find((edition) => (edition.preferred_source_id || 0) > 0) ||
            matching[0] ||
            editions[0];
          if (preferred) defaults[book.id] = preferred.id;
        }
        setSelectedEdition((prev) => (append ? {...prev, ...defaults} : defaults));
      } catch (err) {
        setError(errorMessage(err));
      } finally {
        setLoading(false);
        setLoadingMore(false);
      }
    },
    [collection],
  );

  useEffect(() => {
    if (!open || !collection) return;
    const key = String(collection.id);
    if (collectionKey.current !== key) {
      collectionKey.current = key;
      setBooks([]);
      setTotal(0);
      setPage(1);
      setSelected(new Set());
      setSelectedExt({});
      setSelectedEdition({});
      setActiveJobId('');
      setQuery('');
      setSort('collection');
      const timer = window.setTimeout(() => {
        void fetchPage(1, false, '', 'collection');
      }, 0);
      return () => window.clearTimeout(timer);
    }
    const timer = window.setTimeout(() => {
      void fetchPage(1, false, query, sort);
    }, query || sort !== 'collection' ? 320 : 0);
    return () => window.clearTimeout(timer);
  }, [open, collection, query, sort, fetchPage]);

  const job = useMemo(() => {
    if (!collection) return null;
    if (activeJobId && collectionJobs[activeJobId]) return collectionJobs[activeJobId];
    return (
      Object.values(collectionJobs).find(
        (entry) => entry.collection_id === collection.id && entry.status === 'running',
      ) || null
    );
  }, [activeJobId, collection, collectionJobs]);
  const jobRunning = job?.status === 'running';

  useEffect(() => {
    if (!job || !collection) return;
    if (job.status !== 'running' && activeJobId) {
      setActiveJobId('');
      if (job.status === 'done') {
        void fetchPage(1, false, queryRef.current, sortRef.current);
      }
    }
  }, [job, activeJobId, collection, fetchPage]);

  const statusFor = useCallback(
    (book: Book) => bookStatus(book, collection?.id),
    [collection?.id],
  );
  const selectableBooks = useMemo(
    () => books.filter((book) => statusFor(book) !== 'missing'),
    [books, statusFor],
  );
  const verifiedBooks = useMemo(
    () => books.filter((book) => statusFor(book) === 'safe'),
    [books, statusFor],
  );
  const missingCount = books.length - selectableBooks.length;
  const unverifiedCount = selectableBooks.length - verifiedBooks.length;
  const selectedBooks = useMemo(
    () => books.filter((book) => selected.has(book.id)),
    [books, selected],
  );
  const selectedSize = useMemo(
    () => selectedBooks.reduce((sum, book) => sum + (book.file_size || 0), 0),
    [selectedBooks],
  );
  const allSelected =
    verifiedBooks.length > 0 && verifiedBooks.every((book) => selected.has(book.id));
  const someSelected = selected.size > 0 && !allSelected;

  const toggleBook = (bookID: number, checked: boolean) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (checked) next.add(bookID);
      else next.delete(bookID);
      return next;
    });
  };

  const toggleAll = (checked: boolean) => {
    setSelected((prev) => {
      const next = new Set(prev);
      for (const book of verifiedBooks) {
        if (checked) next.add(book.id);
        else next.delete(book.id);
      }
      return next;
    });
  };

  const startBulk = async (bookIDs?: number[]) => {
    if (!collection || jobRunning) return;
    const count = bookIDs?.length || collection.count;
    const selectedUnverified = (bookIDs || []).filter((bookID) => {
      const book = books.find((entry) => entry.id === bookID);
      return Boolean(book && statusFor(book) === 'unverified');
    }).length;
    const ok = await confirm({
      title: 'Добавить коллекцию на полку?',
      message:
        'Коллекция «' +
        collection.name +
        '» появится в разделе «Моя полка → Коллекции». Доступные книги скачаются на полку (' +
        (bookIDs?.length ? 'выбрано ' + count : 'до ' + count) +
        ', уже добавленные будут пропущены).' +
        (selectedUnverified > 0
          ? ' У выбранных книг перевод не подтверждён — будет скачан предпочтительный файл.'
          : unverifiedCount > 0
            ? ' Книги с неподтверждённым переводом не скачиваются автоматически — их можно выбрать вручную.'
            : '') +
        (missingCount > 0
          ? ' Для ' +
            missingCount +
            ' ' +
            plural(missingCount, 'книги', 'книг', 'книг') +
            ' в этой коллекции нет доступного издания.'
          : ''),
      confirmLabel: 'Добавить коллекцию',
    });
    if (!ok) return;
    try {
      const items = bookIDs?.map((bookID) => {
        const book = books.find((entry) => entry.id === bookID);
        const edition = book ? editionFor(book) : null;
        return {
          book_id: bookID,
          edition_id: edition?.id || 0,
          allow_unverified: book ? statusFor(book) === 'unverified' : false,
        };
      });
      const data = await startCollectionFetch(collection.id, bookIDs, items, {
        addToShelf: true,
      });
      setActiveJobId(data.job_id);
      toast('Коллекция добавляется на полку', 'info');
    } catch (err) {
      toast(errorMessage(err), 'danger', 7000);
    }
  };

  const cancelJob = async () => {
    if (!job) return;
    try {
      await cancelCollectionFetch(job.job_id);
      toast('Загрузка коллекции остановлена', 'info');
    } catch (err) {
      toast(errorMessage(err), 'danger', 7000);
    }
  };

  const editionFor = (book: Book) => {
    const editions = book.editions || [];
    if (!editions.length) return null;
    const matching = editions.filter((edition) => edition.series_id === collection?.id);
    if (!matching.length) return null;
    const selectedID = selectedEdition[book.id];
    return (
      matching.find((edition) => edition.id === selectedID && edition.preferred_source_id > 0) ||
      matching.find((edition) => edition.preferred_source_id > 0) ||
      matching.find((edition) => edition.id === selectedID) ||
      matching[0]
    );
  };

  const handleFetch = async (book: Book) => {
    if (bookStatus(book, collection?.id) === 'unverified') {
      const ok = await confirm({
        title: 'Перевод не подтверждён',
        message:
          'База не различает издания этой книги: в ней объединены несколько переводов. ' +
          'Будет скачан предпочтительный файл. Проверьте название и перевод перед чтением.',
        confirmLabel: 'Скачать',
      });
      if (!ok) return;
    }
    const formats = bookFormats(book);
    const ext = selectedExt[book.id] || formats[0] || '';
    const edition = editionFor(book);
    const sourceID = edition?.preferred_source_id || bookSourceForExt(book, ext);
    const ok = await fetchBook(book, sourceID);
    if (ok) {
      setBooks((prev) =>
        prev.map((entry) => (entry.id === book.id ? {...entry, on_shelf: true} : entry)),
      );
    }
  };

  if (!collection) return null;
  const years = collectionYears(collection);
  const jobPct = job && job.total > 0 ? Math.round((job.done / job.total) * 100) : 0;

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      maxWidth="l"
      className="bt-collection-dialog"
      modalClassName="bt-collection-dialog-modal"
      hasCloseButton
    >
      <Dialog.Header
        insertBefore={<CollectionArtwork size="s" />}
        caption={
          <div className="bt-collection-dialog-caption">
            <Text as="h2" variant="subheader-2">
              {collection.name}
            </Text>
            <div className="bt-collection-dialog-meta">
              <Text color="secondary">{collection.author || 'Автор не указан'}</Text>
              <Label size="xs" theme="normal">
                {collection.count} {plural(collection.count, 'книга', 'книги', 'книг')}
              </Label>
              {years ? (
                <Label size="xs" theme="normal">
                  {years}
                </Label>
              ) : null}
              {collection.lang ? (
                <Label size="xs" theme="normal">
                  {langLabel(collection.lang)}
                </Label>
              ) : null}
            </div>
          </div>
        }
      />
      <Dialog.Body className="bt-collection-dialog-body">
        <div className="bt-collection-toolbar">
          <TextInput
            value={query}
            onUpdate={setQuery}
            size={isMobile ? 'l' : 'm'}
            placeholder="Поиск по коллекции"
            aria-label="Поиск по коллекции"
            startContent={<Magnifier width={16} height={16} />}
            hasClear
            className="bt-collection-search"
          />
          <Select
            value={[sort]}
            onUpdate={(value) => setSort(value[0] || 'collection')}
            size={isMobile ? 'l' : 'm'}
            options={SORT_OPTIONS}
            width={isMobile ? undefined : 210}
            aria-label="Сортировка коллекции"
          />
          <Checkbox
            checked={allSelected}
            indeterminate={someSelected}
            size={isMobile ? 'l' : 'm'}
            onUpdate={toggleAll}
            content={'Выбрать все' + (verifiedBooks.length ? ' (' + verifiedBooks.length + ')' : '')}
            className="bt-collection-check-all"
          />
          <Text color="secondary" className="bt-collection-total">
            {total} {plural(total, 'книга', 'книги', 'книг')}
          </Text>
        </div>

        {missingCount > 0 ? (
          <Alert
            theme="warning"
            view="outlined"
            title="Некоторых изданий нет в наличии"
            message={
              missingCount +
              ' ' +
              plural(missingCount, 'книга', 'книги', 'книг') +
              ' с другим изданием или без доступного файла в этой коллекции. Их нельзя скачать, пока не появится источник нужного перевода.'
            }
          />
        ) : null}

        {unverifiedCount > 0 ? (
          <Alert
            theme="info"
            view="outlined"
            title="Перевод не подтверждён"
            message={
              unverifiedCount +
              ' ' +
              plural(unverifiedCount, 'книга', 'книги', 'книг') +
              ': в каталоге объединены несколько переводов одного произведения. Они помечены, но доступны — отметьте нужные вручную, чтобы скачать предпочтительный файл.'
            }
          />
        ) : null}

        {error ? (
          <Alert
            theme="danger"
            view="outlined"
            title="Не удалось загрузить коллекцию"
            message={error}
          />
        ) : null}

        {loading ? (
          <div className="bt-collection-book-list" aria-busy="true">
            {Array.from({length: 6}).map((_, index) => (
              <div className="bt-collection-book-row bt-collection-book-row--skeleton" key={index}>
                <Skeleton variant="rect" width={20} height={20} />
                <Skeleton variant="rect" width={44} height={62} />
                <div className="bt-collection-book-main">
                  <Skeleton variant="text" width="70%" />
                  <Skeleton variant="text" width="45%" />
                  <Skeleton variant="text" width="55%" />
                </div>
              </div>
            ))}
          </div>
        ) : books.length === 0 ? (
          <EmptyState title="В коллекции нет книг">
            Попробуйте изменить запрос или открыть другую коллекцию.
          </EmptyState>
        ) : (
          <div className="bt-collection-book-list">
            {books.map((book) => {
              const formats = bookFormats(book);
              const ext = selectedExt[book.id] || formats[0] || '';
              const collectionEditions = (book.editions || []).filter(
                (entry) => entry.series_id === collection?.id,
              );
              const edition = editionFor(book);
              const sourceID = edition?.preferred_source_id || bookSourceForExt(book, ext);
              const fetchJob = fetchJobs[book.id];
              const fetching = Boolean(
                fetchJob && ['queued', 'downloading', 'extracting'].includes(fetchJob.status),
              );
              const status = statusFor(book);
              const ambiguous = status === 'missing';
              const unverified = status === 'unverified';
              return (
                <div className="bt-collection-book-row" key={book.id}>
                  <Checkbox
                    checked={selected.has(book.id)}
                    disabled={ambiguous}
                    size={isMobile ? 'l' : 'm'}
                    onUpdate={(checked) => toggleBook(book.id, checked)}
                    aria-label={'Выбрать книгу ' + book.title}
                    title={
                      ambiguous
                        ? 'В коллекции нет доступного файла этого издания'
                        : unverified
                          ? 'Перевод не подтверждён: в каталоге объединены несколько переводов'
                          : undefined
                    }
                    className="bt-collection-check"
                  />
                  <div className="bt-collection-book-cover">
                    <BookCover
                      src={book.on_shelf ? bookCoverURL(book.id) : ''}
                      size="compact"
                      alt={book.title}
                    />
                  </div>
                  <div className="bt-collection-book-main">
                    <div className="bt-collection-book-titleline">
                      <Text variant="body-2" className="bt-collection-book-title">
                        {book.title}
                      </Text>
                      {book.series_no ? (
                        <Label size="xs" theme="normal">
                          #{book.series_no}
                        </Label>
                      ) : null}
                      {ambiguous ? (
                        <Label size="xs" theme="warning">
                          издание не найдено
                        </Label>
                      ) : unverified ? (
                        <Label
                          size="xs"
                          theme="warning"
                          title="Основная запись произведения относится к другому переводу. Файл можно скачать вручную, проверив перевод."
                        >
                          перевод не подтверждён
                        </Label>
                      ) : null}
                      {book.on_shelf ? (
                        <Label size="xs" theme="success" icon={<CircleCheck width={12} height={12} />}>
                          На полке
                        </Label>
                      ) : null}
                    </div>
                    <Text as="p" color="secondary" className="bt-collection-book-author">
                      {book.authors || 'Автор не указан'}
                    </Text>
                    <div className="bt-collection-book-meta">
                      {book.year ? <span>{book.year}</span> : null}
                      {book.lang ? <span>{langLabel(book.lang)}</span> : null}
                      {formats.length ? <span>{formats.map(formatLabel).join(' · ')}</span> : null}
                      <span>{fmtBytes(book.file_size)}</span>
                    </div>
                    {fetching ? (
                      <div className="bt-collection-book-progress">
                        <Progress
                          value={fetchJob?.pct || 0}
                          size="xs"
                          theme="info"
                          text={fetchJob?.pct ? fetchJob.pct + '%' : 'Скачиваем…'}
                        />
                      </div>
                    ) : null}
                  </div>
                  <div className="bt-collection-book-actions">
                    {collectionEditions.length > 1 ? (
                      <Select
                        size={isMobile ? 'l' : 's'}
                        value={edition ? [String(edition.id)] : []}
                        onUpdate={(value) =>
                          setSelectedEdition((prev) => ({
                            ...prev,
                            [book.id]: Number(value[0] || 0),
                          }))
                        }
                        options={collectionEditions.map((entry) => ({
                          value: String(entry.id),
                          content: editionLabel(entry),
                        }))}
                        width={240}
                        aria-label={'Издание книги ' + book.title}
                      />
                    ) : edition && (edition.series || edition.title) ? (
                      <Label size="xs" theme="normal">
                        {editionLabel(edition)}
                      </Label>
                    ) : null}
                    {formats.length > 1 ? (
                      <Select
                        size={isMobile ? 'l' : 's'}
                        value={[ext]}
                        disabled={ambiguous}
                        onUpdate={(value) =>
                          setSelectedExt((prev) => ({...prev, [book.id]: value[0] || ''}))
                        }
                        options={formats.map((format) => ({
                          value: format,
                          content: formatLabel(format),
                        }))}
                        width={112}
                        aria-label={'Формат книги ' + book.title}
                      />
                    ) : formats.length === 1 ? (
                      <Label size="xs" theme="normal">
                        {formatLabel(formats[0])}
                      </Label>
                    ) : null}
                    {ambiguous ? (
                      <Button
                        view="outlined"
                        size={isMobile ? 'l' : 's'}
                        disabled
                        title="В торрентах нет файла этого издания"
                      >
                        Нужно издание
                      </Button>
                    ) : book.on_shelf ? (
                      <Button
                        view="outlined"
                        size={isMobile ? 'l' : 's'}
                        onClick={() => void openBook(book.id, sourceID)}
                      >
                        Открыть
                      </Button>
                    ) : (
                      <Button
                        view="action"
                        size={isMobile ? 'l' : 's'}
                        loading={fetching}
                        onClick={() => void handleFetch(book)}
                      >
                        На полку
                      </Button>
                    )}
                    <Button
                      view="flat"
                      size={isMobile ? 'l' : 's'}
                      disabled={ambiguous}
                      href={
                        ambiguous
                          ? undefined
                          : assetURL('/api/books/' + book.id + '/download?source_id=' + sourceID)
                      }
                      onClick={(event: React.MouseEvent<HTMLElement>) => {
                        if (!unverified) return;
                        event.preventDefault();
                        const url = assetURL(
                          '/api/books/' + book.id + '/download?source_id=' + sourceID,
                        );
                        void confirm({
                          title: 'Перевод не подтверждён',
                          message:
                            'В каталоге объединены несколько переводов этой книги. Проверьте перевод после скачивания.',
                          confirmLabel: 'Скачать',
                        }).then((ok) => {
                          if (ok) window.open(url, '_blank', 'noopener');
                        });
                      }}
                      title={
                        ambiguous
                          ? 'В торрентах нет файла этого издания'
                          : unverified
                            ? 'Перевод не подтверждён — скачать предпочтительный файл'
                            : 'Скачать файл'
                      }
                      aria-label={'Скачать файл ' + book.title}
                    >
                      <Button.Icon>
                        <ArrowDownToLine width={16} height={16} />
                      </Button.Icon>
                    </Button>
                  </div>
                </div>
              );
            })}
          </div>
        )}

        {!loading && books.length < total ? (
          <div className="bt-collection-more">
            <Button
              view="outlined"
              size={isMobile ? 'l' : 's'}
              loading={loadingMore}
              onClick={() => void fetchPage(page + 1, true, query, sort)}
            >
              Показать ещё
            </Button>
          </div>
        ) : null}
      </Dialog.Body>
      <Dialog.Footer
        renderButtons={() => (
          <div className="bt-collection-dialog-footer">
            {jobRunning && job ? (
              <div className="bt-collection-job">
                <div className="bt-collection-job-head">
                  <Text variant="body-2">Добавляем коллекцию</Text>
                  <Text color="secondary">
                    {job.done} / {job.total}
                  </Text>
                </div>
                <Progress value={jobPct} size="s" theme="info" />
                <div className="bt-collection-job-foot">
                  <Text color="secondary" className="bt-collection-job-title">
                    {job.current_title || 'Подготовка…'}
                  </Text>
                  <Button
                    view="flat"
                    size={isMobile ? 'l' : 's'}
                    onClick={() => void cancelJob()}
                  >
                    Отмена
                  </Button>
                </div>
              </div>
            ) : (
              <>
                <div className="bt-collection-selection">
                  <Text>
                    {selected.size
                      ? 'Будет скачано выбранных книг: ' + selected.size
                      : 'Коллекция появится в «Моя полка → Коллекции», доступные книги скачаются на полку'}
                  </Text>
                  {selected.size ? <Text color="secondary">{fmtBytes(selectedSize)}</Text> : null}
                </div>
                <div className="bt-collection-footer-actions">
                  <Button
                    view="action"
                    size={isMobile ? 'l' : 'm'}
                    disabled={jobRunning}
                    onClick={() => void startBulk(selected.size ? Array.from(selected) : undefined)}
                  >
                    <Button.Icon>
                      <Bookmark />
                    </Button.Icon>
                    Добавить коллекцию
                  </Button>
                </div>
              </>
            )}
          </div>
        )}
      />
    </Dialog>
  );
}

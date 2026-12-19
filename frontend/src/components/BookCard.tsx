import React, {useMemo, useRef, useState} from 'react';
import {
  Button,
  Card,
  Disclosure,
  Label,
  Progress,
  SegmentedRadioGroup,
  Select,
  Text,
} from '@gravity-ui/uikit';
import {
  ArrowDownToLine,
  ArrowUpRightFromSquare,
  Bookmark,
  Heart,
  HeartFill,
  MusicNote,
  Play,
  Star,
  StarFill,
  TrashBin,
} from '@gravity-ui/icons';
import {normalizeReaderFormat} from '../reader/types';
import {assetURL} from '../api';
import {BookCover, bookCoverURL} from '../components/BookCover';
import {useAudioPlayer} from '../audio/AudioPlayerContext';
import {useApp} from '../app-context';
import type {Book, ShelfItem} from '../types';
import {
  authorNames,
  bookDefaultSource,
  bookExt,
  bookFormatBadge,
  bookFormats,
  fmtBytes,
  fmtDate,
  hasAudio,
  isAudioExt,
  isAudioOnly,
  seriesSuffix,
} from '../utils';
import {genreCodes, genreLabel, langLabel} from '../genres';

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function highlightSearch(text: string, query?: string): React.ReactNode {
  if (!query || !query.trim()) return text;
  const terms = query
    .trim()
    .split(/\s+/)
    .map((term) => escapeRegExp(term))
    .filter(Boolean);
  if (!terms.length) return text;
  const re = new RegExp('(' + terms.join('|') + ')', 'gi');
  const parts = text.split(re);
  if (parts.length <= 1) return text;
  return parts.map((part, index) =>
    index % 2 === 1 ? (
      <mark key={index} className="bt-search-mark">
        {part}
      </mark>
    ) : (
      <React.Fragment key={index}>{part}</React.Fragment>
    ),
  );
}

export function BookCard({
  book,
  shelfItem,
  onOpenDetails,
  sortMode,
  sortSelected,
  onSortTap,
  searchQuery,
  onOpenSeries,
}: {
  book: Book;
  shelfItem?: ShelfItem;
  onOpenDetails?: (book: Book, shelfItem?: ShelfItem, coverRect?: DOMRect | null) => void;
  sortMode?: boolean;
  sortSelected?: boolean;
  onSortTap?: (item: ShelfItem) => void;
  searchQuery?: string;
  onOpenSeries?: (seriesName: string) => void;
}) {
  const {
    prefs,
    fetchJobs,
    audioStatuses,
    toggleFavorite,
    rateBook,
    fetchBook,
    downloadAudioBook,
    openReader,
    openBookExternal,
    openCatalogItem,
    copyPlaylist,
    saveOfflineAudio,
    deleteOfflineAudio,
    removeShelf,
    shelf,
  } = useApp();
  const {playBook, book: playingBook, playing: isPlayerPlaying} = useAudioPlayer();
  const coverRef = useRef<HTMLDivElement>(null);
  const job = fetchJobs[book.id];
  const audio = hasAudio(book);
  const audioOnly = isAudioOnly(book);
  const ext = bookExt(book);
  const formats = bookFormats(book);
  const downloadFormats = formats.filter((f) => !isAudioExt(f));
  const files = book.files || [];
  const tracks = book.tracks || [];
  const isCurrentPlaying = playingBook?.id === book.id && isPlayerPlaying;
  const item = shelfItem || shelf.find((it) => it.book && it.book.id === book.id);
  const liveAudio = audioStatuses[book.id];
  const audioStatus = liveAudio ? liveAudio.status : item?.audio_status || 'absent';
  const audioProgress = liveAudio ? liveAudio.progress : item?.audio_progress || 0;
  const audioDone = liveAudio ? liveAudio.done_bytes : item?.audio_done_bytes || 0;
  const audioTotal = liveAudio ? liveAudio.total_bytes : item?.audio_total_bytes || 0;
  const audioBusy = audioStatus === 'downloading' || audioStatus === 'queued';
  const audioDownloadLabel = audioOnly ? 'Скачать' : 'Скачать аудио';
  const authors = authorNames(book.authors);
  const codes = genreCodes(book.genre).slice(0, 2);
  const hasFB2 = ext === 'fb2' || files.some((f) => String(f.ext || '').toLowerCase() === 'fb2');
  const isDownloadOnly = ext === 'azw3' || ext === 'mobi' || ext === 'djvu' ||
    files.some((f) => {
      const e = String(f.ext || '').replace(/^\./, '').toLowerCase();
      return e === 'azw3' || e === 'mobi' || e === 'djvu';
    });
  const [selectedSource, setSelectedSource] = useState(bookDefaultSource(book));
  const [selectedFormats, setSelectedFormats] = useState<string[]>(() => downloadFormats.slice(0, 1));
  const sourceIDFor = (ext: string): number => {
    if (!ext) return selectedSource;
    const wantAudio = isAudioExt(ext);
    const list = book.sources || [];
    for (const src of list) {
      const e = String(src.ext || '').replace(/^\./, '').toLowerCase();
      if (wantAudio) {
        if (isAudioExt(e)) return src.source_id;
      } else if (e === ext) {
        return src.source_id;
      }
    }
    return selectedSource;
  };
  const shelfLocalExt = (() => {
    if (!shelfItem?.local_path) return '';
    const base = String(shelfItem.local_path).split(/[\\/]/).pop() || '';
    const dot = base.lastIndexOf('.');
    return dot > 0 ? base.slice(dot + 1).toLowerCase() : '';
  })();
  // After a torrent is deleted the catalog source disappears, but the local
  // shelf file is still there. Fall back to its real extension so "Открыть"
  // remains available for downloaded books.
  const textExt = ext === 'audio' ? '' : ext || (shelfItem ? shelfLocalExt : '');
  const selectedFormat = selectedFormats[0] || '';
  const selectedIsAudio = isAudioExt(selectedFormat);
  const actionSource = selectedIsAudio ? bookDefaultSource(book) : selectedSource;
  const audioSource = sourceIDFor('audio');
  const download = assetURL('/api/books/' + book.id + '/download?source_id=' + actionSource);
  const pickedExt = selectedFormat && !selectedIsAudio ? selectedFormat : '';
  const labelExt = pickedExt || textExt;
  const downloadLabel = labelExt ? 'Скачать ' + labelExt.toUpperCase() : 'Скачать';
  const coverURL = book.on_shelf || shelfItem || item ? bookCoverURL(book.id) : '';
  const localReaderFormat = normalizeReaderFormat(shelfLocalExt);
  const bookReaderFormat =
    normalizeReaderFormat(labelExt) ||
    normalizeReaderFormat(textExt) ||
    normalizeReaderFormat(ext) ||
    downloadFormats.map((f) => normalizeReaderFormat(f)).find((f) => f !== null) ||
    null;
  // A shelf item is opened from its real local file, so prefer the local extension.
  const shelfReaderFormat = localReaderFormat || bookReaderFormat;
  const readerFormat = shelfItem ? shelfReaderFormat : bookReaderFormat;
  const canRead = Boolean(readerFormat);
  const openBuiltInReader = () => {
    if (shelfItem) {
      if (shelfReaderFormat) {
        void openReader(book.id, localReaderFormat ? undefined : actionSource, shelfReaderFormat);
      } else {
        void openBookExternal(book.id);
      }
      return;
    }
    if (bookReaderFormat) {
      void openReader(book.id, actionSource, bookReaderFormat);
    } else {
      void openBookExternal(book.id, actionSource);
    }
  };

  const audioLabel = useMemo(() => {
    if (!audio) return '';
    if (audioStatus === 'ready') return 'Аудио офлайн';
    if (audioStatus === 'downloading' || audioStatus === 'queued') {
      return 'Аудио ' + Math.round(audioProgress * 100) + '%';
    }
    if (audioStatus === 'error') return 'Ошибка аудио';
    return 'Аудио' + (tracks.length ? ' (' + tracks.length + ' гл.)' : '');
  }, [audio, audioProgress, audioStatus, tracks.length]);

  const metaItems: React.ReactNode[] = [];
  if (book.series) {
    metaItems.push(
      <Button
        key="series"
        view="flat"
        size="xs"
        className="bt-inline-button"
        onClick={() => {
          if (onOpenSeries) onOpenSeries(book.series);
          else void openCatalogItem('series', book.series);
        }}
      >
        {highlightSearch(book.series + seriesSuffix(book), searchQuery)}
      </Button>,
    );
  }
  if (book.year) metaItems.push(<span key="year">{book.year}</span>);
  if (book.lang) metaItems.push(<span key="lang">{langLabel(book.lang)}</span>);
  metaItems.push(<span key="size">{fmtBytes(book.file_size)}</span>);
  if (book.date) metaItems.push(<span key="date">{fmtDate(book.date)}</span>);

  if (sortMode && item) {
    const selectItem = () => onSortTap?.(item);
    return (
      <Card
        type="action"
        view="outlined"
        className={
          'bt-book-card bt-book-card--sort' +
          (sortSelected ? ' bt-book-card--sort-selected' : '')
        }
        onClick={selectItem}
        onKeyDown={(event) => {
          if (event.key === 'Enter' || event.key === ' ') {
            event.preventDefault();
            selectItem();
          }
        }}
        role="button"
        tabIndex={0}
        aria-pressed={sortSelected}
      >
        <div className="bt-book-cover-wrap" ref={coverRef}>
          <BookCover src={coverURL} size="card" show={prefs.covers !== false} />
        </div>
        <div className="bt-book-main">
          <Text as="h3" variant="subheader-2" className="bt-book-title">
            {highlightSearch(book.title || book.file_name || 'Без названия', searchQuery)}
          </Text>
          <Text as="p" className="bt-book-authors">
            {authors.join(', ') || 'Автор не указан'}
          </Text>
          <div className="bt-book-meta">
            {book.series ? <span>{book.series + seriesSuffix(book)}</span> : null}
            {book.series && book.year ? <span className="bt-meta-sep">·</span> : null}
            {book.year ? <span>{book.year}</span> : null}
            {shelfItem?.annotation && !shelfItem.search_snippet ? (
              <>
                <span className="bt-meta-sep">·</span>
                <span>{shelfItem.annotation.slice(0, 140)}</span>
              </>
            ) : null}
          </div>
          {shelfItem?.search_snippet ? (
            <Text as="p" color="secondary" className="bt-book-annotation">
              {highlightSearch(shelfItem.search_snippet, searchQuery)}
            </Text>
          ) : null}
          {sortSelected ? (
            <Label size="xs" theme="info">
              Выбрано
            </Label>
          ) : null}
        </div>
      </Card>
    );
  }

  const annotationText =
    searchQuery && item?.search_snippet ? item.search_snippet : item?.annotation;
  const clickable = Boolean(onOpenDetails);
  const openDetails = (event: React.MouseEvent) => {
    if (!onOpenDetails) return;
    const target = event.target as HTMLElement | null;
    if (target?.closest('button,a,input,select,textarea,label,[role="button"]')) return;
    onOpenDetails(book, item, coverRef.current?.getBoundingClientRect() || null);
  };

  return (
    <div
      className={
        'bt-book-card-shell' +
        (clickable ? ' bt-book-card-shell--clickable' : '') +
        (audio ? ' bt-book-card-shell--audio' : '')
      }
      onClick={openDetails}
    >
    <Card
      type="container"
      view="raised"
      size="m"
      className={
        'bt-book-card' +
        (clickable ? ' bt-book-card--clickable' : '') +
        (audio ? ' bt-book-card--audio' : '')
      }
    >
      <div className="bt-book-cover-wrap" ref={coverRef}>
        <BookCover src={coverURL} size="card" show={prefs.covers !== false} />
      </div>

      <div className="bt-book-main">
        <div className="bt-book-title-row">
          <Text as="h3" variant="subheader-2" className="bt-book-title">
            {audio ? <span className="bt-audio-note">♪</span> : null}
            {highlightSearch(book.title || book.file_name || 'Без названия', searchQuery)}
          </Text>
          <Button
            view="flat"
            size="s"
            className={book.is_favorite ? 'bt-fav-button active' : 'bt-fav-button'}
            onClick={() => void toggleFavorite(book)}
            title={book.is_favorite ? 'Убрать из избранного' : 'Добавить в избранное'}
            aria-label="Избранное"
          >
            <Button.Icon>{book.is_favorite ? <HeartFill /> : <Heart />}</Button.Icon>
          </Button>
        </div>

        <Text as="p" className="bt-book-authors">
          {authors.map((name, index) => (
            <React.Fragment key={name + index}>
              {index > 0 ? ', ' : ''}
              <Button
                view="flat"
                size="xs"
                className="bt-inline-button"
                onClick={() => void openCatalogItem('author', name)}
              >
                {highlightSearch(name, searchQuery)}
              </Button>
            </React.Fragment>
          ))}
        </Text>

        <div className="bt-book-meta">
          {metaItems.map((itemNode, index) => (
            <React.Fragment key={index}>
              {index > 0 ? <span className="bt-meta-sep">·</span> : null}
              {itemNode}
            </React.Fragment>
          ))}
        </div>

        <div className="bt-book-labels">
          {bookFormatBadge(book) ? (
            <Label size="xs" theme="normal">
              {bookFormatBadge(book)}
            </Label>
          ) : null}
          {audio ? (
            <Label size="xs" theme="success" icon={<MusicNote width={12} height={12} />}>
              {audioLabel}
            </Label>
          ) : null}
          {codes.map((code) => (
            <Label
              key={code}
              size="xs"
              theme="info"
              interactive
              onClick={() => void openCatalogItem('genre', code)}
            >
              {genreLabel(code)}
            </Label>
          ))}
          {!shelfItem && book.on_shelf ? (
            <Label size="xs" theme="utility">
              на полке
            </Label>
          ) : null}
        </div>

        {annotationText ? (
          <Text
            as="p"
            color="secondary"
            className={
              searchQuery && item?.search_snippet
                ? 'bt-book-annotation bt-book-annotation--snippet'
                : 'bt-book-annotation'
            }
          >
            {highlightSearch(annotationText, searchQuery)}
          </Text>
        ) : null}

        {(shelfItem || item || book.on_shelf) && audio && audioStatus !== 'absent' ? (
          <div className="bt-book-offline">
            <div className="bt-book-offline-head">
              <Text
                color={audioStatus === 'error' ? 'danger' : audioStatus === 'ready' ? 'positive' : 'secondary'}
                className="bt-book-offline-text"
              >
                {audioLabel}
              </Text>
              {audioTotal > 0 ? (
                <Text color="secondary" className="bt-book-offline-bytes">
                  {fmtBytes(audioDone)} / {fmtBytes(audioTotal)}
                </Text>
              ) : null}
            </div>
            {audioBusy ? (
              <Progress value={Math.round(audioProgress * 100)} theme="success" size="s" />
            ) : null}
            <div className="bt-book-offline-actions">
              {audioStatus === 'error' ? (
                <Button view="flat" size="xs" onClick={() => void downloadAudioBook(book)}>
                  Повторить
                </Button>
              ) : null}
              {audioStatus === 'ready' || audioBusy ? (
                <Button view="flat" size="xs" onClick={() => void deleteOfflineAudio(book.id)}>
                  Удалить копию
                </Button>
              ) : null}
              <Button view="flat" size="xs" onClick={() => void copyPlaylist(book.id, audioSource)}>
                Скопировать ссылку
              </Button>
            </div>
          </div>
        ) : null}

        {downloadFormats.length > 1 ? (
          <div className="bt-book-format">
            {downloadFormats.length <= 4 ? (
              <SegmentedRadioGroup
                size="s"
                value={selectedFormats[0] || ''}
                onUpdate={(value) => {
                  const v = Array.isArray(value) ? value[0] : value;
                  setSelectedFormats(v ? [String(v)] : []);
                  setSelectedSource(sourceIDFor(String(v)));
                }}
                options={downloadFormats.map((f) => ({value: f, content: f.toUpperCase()}))}
              />
            ) : (
              <Select
                size="s"
                value={selectedFormats}
                onUpdate={(value) => {
                  const v = Array.isArray(value) ? value[0] : value;
                  setSelectedFormats(v ? [String(v)] : []);
                  setSelectedSource(sourceIDFor(String(v)));
                }}
                popupWidth={160}
              >
                {downloadFormats.map((f) => (
                  <Select.Option key={f} value={f}>
                    {f.toUpperCase()}
                  </Select.Option>
                ))}
              </Select>
            )}
          </div>
        ) : null}

        <div className="bt-book-actions">
          <div className="bt-book-actions-primary">
            {shelfItem ? (
              <>
                {!audioOnly && textExt && canRead ? (
                  <>
                    <Button view="action" size="s" onClick={openBuiltInReader}>
                      Читать
                    </Button>
                    <Button
                      view="flat"
                      size="s"
                      className="bt-book-external"
                      onClick={() => void openBookExternal(book.id)}
                      title="Открыть во внешней читалке"
                      aria-label="Открыть во внешней читалке"
                    >
                      <Button.Icon>
                        <ArrowUpRightFromSquare />
                      </Button.Icon>
                    </Button>
                  </>
                ) : !audioOnly && textExt ? (
                  <Button view="action" size="s" onClick={() => void openBookExternal(book.id)}>
                    Открыть
                  </Button>
                ) : null}
                {hasFB2 ? (
                  <Button
                    view="outlined"
                    size="s"
                    className="bt-book-epub"
                    href={assetURL('/api/books/' + book.id + '/download?format=epub&source_id=' + sourceIDFor('fb2'))}
                    title="Скачать и конвертировать FB2 в EPUB"
                  >
                    EPUB
                  </Button>
                ) : null}
                {audio ? (
                  <Button
                    view="outlined"
                    size="s"
                    onClick={() => playBook(book)}
                    aria-pressed={isCurrentPlaying}
                  >
                    <Button.Icon>
                      <MusicNote />
                    </Button.Icon>
                    {isCurrentPlaying ? 'Воспроизводится' : 'Слушать'}
                  </Button>
                ) : null}
                {audio && audioStatus !== 'ready' ? (
                  <Button
                    view="outlined"
                    size="s"
                    loading={audioBusy}
                    disabled={audioBusy}
                    onClick={() => void downloadAudioBook(book)}
                  >
                    <Button.Icon>
                      <ArrowDownToLine />
                    </Button.Icon>
                    {audioStatus === 'error' ? 'Повторить' : audioDownloadLabel}
                  </Button>
                ) : null}
              </>
            ) : book.on_shelf ? (
              <>
                {!audioOnly && textExt && canRead ? (
                  <>
                    <Button view="action" size="s" onClick={openBuiltInReader}>
                      Читать
                    </Button>
                    <Button
                      view="flat"
                      size="s"
                      className="bt-book-external"
                      onClick={() => void openBookExternal(book.id, actionSource)}
                      title="Открыть во внешней читалке"
                      aria-label="Открыть во внешней читалке"
                    >
                      <Button.Icon>
                        <ArrowUpRightFromSquare />
                      </Button.Icon>
                    </Button>
                  </>
                ) : !audioOnly && textExt ? (
                  <Button view="action" size="s" onClick={() => void openBookExternal(book.id, actionSource)}>
                    Открыть
                  </Button>
                ) : null}
                {hasFB2 ? (
                  <Button
                    view="outlined"
                    size="s"
                    className="bt-book-epub"
                    href={assetURL('/api/books/' + book.id + '/download?format=epub&source_id=' + sourceIDFor('fb2'))}
                    title="Скачать и конвертировать FB2 в EPUB"
                  >
                    EPUB
                  </Button>
                ) : null}
                {audio ? (
                  <Button
                    view="outlined"
                    size="s"
                    onClick={() => playBook(book)}
                    aria-pressed={isCurrentPlaying}
                  >
                    <Button.Icon>
                      <MusicNote />
                    </Button.Icon>
                    {isCurrentPlaying ? 'Воспроизводится' : 'Слушать'}
                  </Button>
                ) : null}
                {audio && audioStatus !== 'ready' ? (
                  <Button
                    view="outlined"
                    size="s"
                    loading={audioBusy}
                    disabled={audioBusy}
                    onClick={() => void downloadAudioBook(book)}
                  >
                    <Button.Icon>
                      <ArrowDownToLine />
                    </Button.Icon>
                    {audioStatus === 'error' ? 'Повторить' : audioDownloadLabel}
                  </Button>
                ) : null}
                {isDownloadOnly && !canRead ? (
                  <div className="bt-book-note" role="note">
                    Формат {textExt.toUpperCase()} только для скачивания или открытия во внешнем приложении.
                  </div>
                ) : null}
              </>
            ) : (
              <>
                {audioOnly ? (
                  <>
                    <Button
                      view="action"
                      size="s"
                      loading={Boolean(job)}
                      onClick={() => void fetchBook(book)}
                    >
                      <Button.Icon>
                        <Bookmark />
                      </Button.Icon>
                      Добавить на полку
                    </Button>
                    <Button
                      view="outlined"
                      size="s"
                      loading={audioBusy}
                      disabled={audioBusy}
                      onClick={() => void downloadAudioBook(book)}
                    >
                      <Button.Icon>
                        <ArrowDownToLine />
                      </Button.Icon>
                      Скачать
                    </Button>
                  </>
                ) : textExt ? (
                  job ? (
                    <Button view="action" size="s" loading disabled>
                      {job.pct > 0 ? job.pct + '%' : job.status === 'extracting' ? 'Извлекаем…' : 'Скачиваем…'}
                    </Button>
                  ) : (
                    <Button view="action" size="s" onClick={() => void fetchBook(book, selectedSource)}>
                      {downloadLabel}
                    </Button>
                  )
                ) : null}
                {hasFB2 ? (
                  <Button
                    view="outlined"
                    size="s"
                    className="bt-book-epub"
                    href={assetURL('/api/books/' + book.id + '/download?format=epub&source_id=' + sourceIDFor('fb2'))}
                    title="Скачать и конвертировать FB2 в EPUB"
                  >
                    EPUB
                  </Button>
                ) : null}
                {audio ? (
                  <Button
                    view="outlined"
                    size="s"
                    onClick={() => playBook(book)}
                    aria-pressed={isCurrentPlaying}
                  >
                    <Button.Icon>
                      <MusicNote />
                    </Button.Icon>
                    {isCurrentPlaying ? 'Воспроизводится' : 'Слушать'}
                  </Button>
                ) : null}
                {isDownloadOnly && !canRead ? (
                  <div className="bt-book-note" role="note">
                    Формат {textExt.toUpperCase()} только для скачивания или открытия во внешнем приложении.
                  </div>
                ) : null}
              </>
            )}
          </div>
          <div className="bt-book-actions-side">
            <div className="bt-rating" role="group" aria-label="Оценка книги">
              {[1, 2, 3, 4, 5].map((value) => (
                <Button
                  key={value}
                  view="flat"
                  size="xs"
                  className={value <= (book.user_rating || 0) ? 'bt-star active' : 'bt-star'}
                  onClick={() => void rateBook(book, value)}
                  title={'Оценка ' + value}
                  aria-label={'Оценка ' + value}
                >
                  <Button.Icon>
                    {value <= (book.user_rating || 0) ? <StarFill /> : <Star />}
                  </Button.Icon>
                </Button>
              ))}
            </div>
            {shelfItem ? (
              <Button
                view="flat"
                size="s"
                className="bt-shelf-remove"
                onClick={() => void removeShelf(shelfItem)}
                title="Убрать с полки"
                aria-label="Убрать с полки"
              >
                <Button.Icon>
                  <TrashBin />
                </Button.Icon>
              </Button>
            ) : book.on_shelf && textExt ? (
              <Button
                view="flat"
                size="s"
                className="bt-book-download-extra"
                href={download}
                title={downloadLabel}
                aria-label={downloadLabel}
              >
                <Button.Icon>
                  <ArrowDownToLine />
                </Button.Icon>
              </Button>
            ) : null}
          </div>
        </div>

        {job ? (
          <div className="bt-book-fetch-progress" role="status">
            <Progress value={job.pct || 0} theme="info" size="xs" />
            <Text color="secondary" variant="caption-2">
              {job.status === 'extracting'
                ? 'Извлекаем файл…'
                : job.pct
                  ? job.pct + '%'
                  : 'Скачиваем…'}
            </Text>
          </div>
        ) : null}

        {audio && tracks.length ? (
          <Disclosure
            size="m"
            className="bt-book-disclosure"
            summary={'Список глав (' + tracks.length + ')'}
          >
            <div className="bt-track-list">
              {tracks.map((track) => (
                <div className="bt-track-row" key={track.index}>
                  <Button
                    view="flat"
                    size="s"
                    onClick={() => playBook(book, track.index)}
                    title={'Слушать с главы ' + (track.index + 1)}
                  >
                    <Button.Icon>
                      <Play width={13} height={13} />
                    </Button.Icon>
                    {track.index + 1}. {track.title || track.file_name || 'Глава'}
                  </Button>
                  <Text color="secondary" className="bt-track-size">
                    {fmtBytes(track.size || 0)}
                  </Text>
                </div>
              ))}
            </div>
          </Disclosure>
        ) : null}
      </div>
    </Card>
    </div>
  );
}

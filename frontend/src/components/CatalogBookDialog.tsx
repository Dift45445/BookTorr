import React, {useEffect, useRef, useState} from 'react';
import {
  ActionTooltip,
  Button,
  Card,
  DefinitionList,
  Dialog,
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
  BookOpen,
  Heart,
  HeartFill,
  ListUl,
  MusicNote,
  Play,
  Star,
  StarFill,
  TrashBin,
} from '@gravity-ui/icons';
import {normalizeReaderFormat} from '../reader/types';
import {assetURL} from '../api';
import {useApp} from '../app-context';
import type {Book} from '../types';
import {
  authorNames,
  bookDefaultSource,
  bookExt,
  bookFormatBadge,
  bookFormats,
  bookSourceForExt,
  cleanFileName,
  fmtBytes,
  fmtDate,
  hasAudio,
  isAudioExt,
  isAudioOnly,
  seriesSuffix,
} from '../utils';
import {genreCodes, genreLabel, langLabel} from '../genres';
import {BookCover, bookCoverURL} from './BookCover';
import {useAudioPlayer} from '../audio/AudioPlayerContext';

function formatLabel(ext: string): string {
  return ext === 'audio' ? 'Аудио' : ext.toUpperCase();
}

export function CatalogBookDialog({
  book,
  open,
  onOpenChange,
  coverRect,
  onOpenSeries,
}: {
  book: Book | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  coverRect?: DOMRect | null;
  onOpenSeries: (seriesName: string) => Promise<void> | void;
}) {
  const {
    shelf,
    fetchJobs,
    audioStatuses,
    toggleFavorite,
    rateBook,
    fetchBook,
    downloadAudioBook,
    openReader,
    openBookExternal,
    openCatalogItem,
    removeShelf,
  } = useApp();
  const {playBook, book: playingBook, playing: isPlayerPlaying} = useAudioPlayer();
  const coverRef = useRef<HTMLDivElement>(null);
  const [seriesBusy, setSeriesBusy] = useState(false);
  const [selectedFormats, setSelectedFormats] = useState<string[]>(() =>
    book ? bookFormats(book).filter((f) => !isAudioExt(f)).slice(0, 1) : [],
  );
  const bookID = book?.id;

  useEffect(() => {
    if (!book) return;
    setSelectedFormats(bookFormats(book).filter((f) => !isAudioExt(f)).slice(0, 1));
    // Reset the selected download format when another book opens in the dialog.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [bookID]);

  useEffect(() => {
    setSeriesBusy(false);
  }, [bookID]);

  const openSeries = (seriesName: string) => {
    if (!seriesName || seriesBusy) return;
    setSeriesBusy(true);
    Promise.resolve(onOpenSeries(seriesName)).finally(() => setSeriesBusy(false));
  };

  useEffect(() => {
    if (!open || !book || !coverRect) return;
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    let frame = 0;
    frame = window.requestAnimationFrame(() => {
      const el = coverRef.current;
      if (!el) return;
      const target = el.getBoundingClientRect();
      if (!target.width || !target.height) return;
      const dx = coverRect.left - target.left;
      const dy = coverRect.top - target.top;
      const sx = coverRect.width / target.width;
      const sy = coverRect.height / target.height;
      const animation = el.animate(
        [
          {
            transform: `translate(${dx}px, ${dy}px) scale(${sx}, ${sy})`,
            transformOrigin: 'top left',
            opacity: 0.85,
          },
          {transform: 'none', opacity: 1},
        ],
        {duration: 280, easing: 'cubic-bezier(0.2, 0.7, 0.2, 1)'},
      );
      return () => animation.cancel();
    });
    return () => window.cancelAnimationFrame(frame);
  }, [open, bookID, coverRect]);

  if (!book) return null;

  const auth = authorNames(book.authors);
  const codes = genreCodes(book.genre);
  const formats = bookFormats(book);
  const downloadFormats = formats.filter((f) => !isAudioExt(f));
  const files = book.files || [];
  const tracks = book.tracks || [];
  const audio = hasAudio(book);
  const audioOnly = isAudioOnly(book);
  const isCurrentPlaying = playingBook?.id === book.id && isPlayerPlaying;
  const ext = bookExt(book);
  const shelfItem = shelf.find(
    (item) => item.book_id === book.id || (item.book && item.book.id === book.id),
  );
  const shelfLocalExt = (() => {
    const base = String(shelfItem?.local_path || '').split(/[\\/]/).pop() || '';
    const dot = base.lastIndexOf('.');
    return dot > 0 ? base.slice(dot + 1).toLowerCase() : '';
  })();
  const textExt = ext === 'audio' ? '' : ext || shelfLocalExt;
  const hasFB2 =
    ext === 'fb2' || files.some((f) => String(f.ext || '').toLowerCase() === 'fb2');
  const isDownloadOnly =
    ext === 'azw3' ||
    ext === 'mobi' ||
    ext === 'djvu' ||
    files.some((f) => {
      const e = String(f.ext || '').replace(/^\./, '').toLowerCase();
      return e === 'azw3' || e === 'mobi' || e === 'djvu';
    });
  const selectedFormat =
    selectedFormats.find((format) => downloadFormats.includes(format)) ||
    downloadFormats[0] ||
    '';
  const actionSource = selectedFormat
    ? bookSourceForExt(book, selectedFormat)
    : bookDefaultSource(book);
  const labelExt = selectedFormat || textExt;
  const readerFormat = audioOnly ? null : normalizeReaderFormat(labelExt);
  const canRead = Boolean(readerFormat);
  const openInReader = () => {
    if (readerFormat) {
      onOpenChange(false);
      void openReader(book.id, actionSource, readerFormat);
      return;
    }
    void openBookExternal(book.id, actionSource);
  };
  const downloadLabel = labelExt ? 'Скачать ' + labelExt.toUpperCase() : 'Скачать';
  const download = assetURL('/api/books/' + book.id + '/download?source_id=' + actionSource);
  const job = fetchJobs[book.id];
  const jobText = job
    ? job.pct > 0
      ? job.pct + '%'
      : job.status === 'extracting'
        ? 'Извлекаем…'
        : 'Скачиваем…'
    : '';
  const liveAudio = audioStatuses[book.id];
  const audioStatus = liveAudio ? liveAudio.status : shelfItem?.audio_status || 'absent';
  const audioProgress = liveAudio ? liveAudio.progress : shelfItem?.audio_progress || 0;
  const audioBusy = audioStatus === 'downloading' || audioStatus === 'queued';
  const audioDownloadLabel = audioOnly ? 'Скачать' : 'Скачать аудио';
  const hasEdition =
    Boolean(book.series) ||
    Boolean(book.year) ||
    Boolean(book.lang) ||
    codes.length > 0 ||
    Boolean(shelfItem?.publisher) ||
    Boolean(shelfItem?.city) ||
    Boolean(shelfItem?.pub_year) ||
    Boolean(shelfItem?.isbn) ||
    Boolean(shelfItem?.translators);

  const openFacet = (kind: 'author' | 'genre', name: string) => {
    onOpenChange(false);
    void openCatalogItem(kind, name);
  };

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      maxWidth="l"
      className="bt-collection-dialog bt-shelf-book-dialog bt-catalog-book-dialog"
      modalClassName="bt-collection-dialog-modal"
      hasCloseButton
    >
      <Dialog.Header
        caption={
          <div className="bt-collection-dialog-caption">
            <Text as="h2" variant="subheader-2">
              Карточка книги
            </Text>
            <Text as="p" color="secondary" className="bt-collection-dialog-subtitle">
              {book.title || book.file_name || 'Без названия'}
            </Text>
          </div>
        }
      />
      <Dialog.Body className="bt-collection-dialog-body bt-shelf-book-body">
        <div className="bt-shelf-book-hero">
          <div className="bt-shelf-book-cover" ref={coverRef}>
            <BookCover src={bookCoverURL(book.id)} size="detail" alt={book.title} />
          </div>
          <div className="bt-shelf-book-main">
            <Text as="h3" variant="header-2" className="bt-shelf-book-title">
              {book.title || book.file_name || 'Без названия'}
            </Text>
            {auth.length ? (
              <Text as="p" className="bt-shelf-book-authors">
                {auth.map((name, index) => (
                  <React.Fragment key={name + index}>
                    {index > 0 ? ', ' : ''}
                    <Button
                      view="flat"
                      size="xs"
                      className="bt-inline-button"
                      onClick={() => openFacet('author', name)}
                    >
                      {name}
                    </Button>
                  </React.Fragment>
                ))}
              </Text>
            ) : null}
            <div className="bt-shelf-book-labels">
              {book.series ? (
                <ActionTooltip title="Показать все книги цикла и скачать недостающие">
                  <Button
                    view="outlined-info"
                    size="s"
                    className="bt-shelf-series-button"
                    loading={seriesBusy}
                    onClick={() => openSeries(book.series)}
                  >
                    <Button.Icon>
                      <ListUl width={14} height={14} />
                    </Button.Icon>
                    {book.series + seriesSuffix(book)}
                  </Button>
                </ActionTooltip>
              ) : null}
              {book.year ? (
                <Label size="s" theme="normal">
                  {book.year}
                </Label>
              ) : null}
              {book.lang ? (
                <Label size="s" theme="normal">
                  {langLabel(book.lang)}
                </Label>
              ) : null}
              {bookFormatBadge(book) ? (
                <Label size="s" theme="info">
                  {bookFormatBadge(book)}
                </Label>
              ) : null}
              {codes.map((code) => (
                <Label
                  key={code}
                  size="s"
                  theme="info"
                  interactive
                  onClick={() => openFacet('genre', code)}
                >
                  {genreLabel(code)}
                </Label>
              ))}
              {book.is_favorite ? (
                <Label size="s" theme="utility" icon={<HeartFill width={12} height={12} />}>
                  В избранном
                </Label>
              ) : null}
              {book.on_shelf ? (
                <Label size="s" theme="utility">
                  На полке
                </Label>
              ) : null}
            </div>

            {downloadFormats.length > 1 ? (
              <div className="bt-book-format bt-catalog-book-format">
                {downloadFormats.length <= 4 ? (
                  <SegmentedRadioGroup
                    size="s"
                    value={selectedFormat}
                    onUpdate={(value) => {
                      const v = Array.isArray(value) ? value[0] : value;
                      setSelectedFormats(v ? [String(v)] : []);
                    }}
                    options={downloadFormats.map((f) => ({
                      value: f,
                      content: f.toUpperCase(),
                    }))}
                  />
                ) : (
                  <Select
                    size="s"
                    value={selectedFormats}
                    onUpdate={(value) => {
                      const v = Array.isArray(value) ? value[0] : value;
                      setSelectedFormats(v ? [String(v)] : []);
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

            {job ? (
              <div className="bt-book-fetch-progress" role="status">
                <Progress value={job.pct || 0} theme="info" size="xs" />
                <Text color="secondary" variant="caption-2">
                  {job.status === 'extracting' ? 'Извлекаем файл…' : job.pct ? job.pct + '%' : 'Скачиваем…'}
                </Text>
              </div>
            ) : null}
            {audioBusy ? (
              <div className="bt-book-fetch-progress" role="status">
                <Progress value={Math.round(audioProgress * 100)} theme="success" size="xs" />
                <Text color="secondary" variant="caption-2">
                  Аудио {Math.round(audioProgress * 100)}%
                </Text>
              </div>
            ) : null}

            <div className="bt-shelf-book-actions">
              {book.on_shelf ? (
                <>
                  {!audioOnly && textExt ? (
                    <Button view="action" size="l" onClick={openInReader}>
                      <Button.Icon>
                        {canRead ? <BookOpen /> : <ArrowUpRightFromSquare />}
                      </Button.Icon>
                      {canRead ? 'Читать' : 'Открыть'}
                    </Button>
                  ) : null}
                  {!audioOnly && textExt && canRead ? (
                    <Button
                      view="outlined"
                      size="l"
                      onClick={() => void openBookExternal(book.id, actionSource)}
                    >
                      <Button.Icon>
                        <ArrowUpRightFromSquare />
                      </Button.Icon>
                      Открыть во внешней читалке
                    </Button>
                  ) : null}
                  {textExt ? (
                    <Button view="outlined" size="l" href={download}>
                      <Button.Icon>
                        <ArrowDownToLine />
                      </Button.Icon>
                      {downloadLabel}
                    </Button>
                  ) : null}
                  {audio && audioStatus !== 'ready' ? (
                    <Button
                      view="outlined"
                      size="l"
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
              ) : audioOnly ? (
                <>
                  <Button
                    view="action"
                    size="l"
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
                    size="l"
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
                  <Button view="action" size="l" loading disabled>
                    {jobText}
                  </Button>
                ) : (
                  <Button
                    view="action"
                    size="l"
                    onClick={() => void fetchBook(book, actionSource)}
                  >
                    <Button.Icon>
                      <ArrowDownToLine />
                    </Button.Icon>
                    {downloadLabel}
                  </Button>
                )
              ) : null}
              {hasFB2 ? (
                <Button
                  view="outlined"
                  size="l"
                  href={assetURL(
                    '/api/books/' +
                      book.id +
                      '/download?format=epub&source_id=' +
                      bookSourceForExt(book, 'fb2'),
                  )}
                >
                  <Button.Icon>
                    <ArrowDownToLine />
                  </Button.Icon>
                  EPUB
                </Button>
              ) : null}
              {audio ? (
                <Button
                  view="outlined"
                  size="l"
                  onClick={() => playBook(book)}
                  aria-pressed={isCurrentPlaying}
                >
                  <Button.Icon>
                    <MusicNote />
                  </Button.Icon>
                  {isCurrentPlaying ? 'Воспроизводится' : 'Слушать'}
                </Button>
              ) : null}
              <Button view="outlined" size="l" onClick={() => void toggleFavorite(book)}>
                <Button.Icon>
                  {book.is_favorite ? <HeartFill /> : <Heart />}
                </Button.Icon>
                {book.is_favorite ? 'Убрать из избранного' : 'В избранное'}
              </Button>
              {book.on_shelf && shelfItem ? (
                <Button
                  view="outlined-danger"
                  size="l"
                  onClick={() => {
                    onOpenChange(false);
                    void removeShelf(shelfItem);
                  }}
                >
                  <Button.Icon>
                    <TrashBin />
                  </Button.Icon>
                  Убрать с полки
                </Button>
              ) : null}
            </div>

            {isDownloadOnly && !canRead ? (
              <div className="bt-book-note" role="note">
                Формат {textExt.toUpperCase()} только для скачивания или открытия во внешнем
                приложении.
              </div>
            ) : null}
            {audio && tracks.length ? (
              <section className="bt-shelf-book-section bt-shelf-book-chapters-section">
                <Disclosure
                  size="l"
                  className="bt-shelf-book-chapters"
                  summary={'Список глав (' + tracks.length + ')'}
                >
                  <div className="bt-shelf-track-list" aria-label={'Главы аудиокниги ' + book.title}>
                    {tracks.map((track) => (
                      <div className="bt-shelf-track-row" key={track.index}>
                        <span className="bt-shelf-track-index">
                          {String(track.index + 1).padStart(2, '0')}
                        </span>
                        <Button
                          view="flat"
                          size="s"
                          className="bt-shelf-track-play"
                          onClick={() => playBook(book, track.index)}
                          title={'Слушать с главы ' + (track.index + 1)}
                        >
                          <Button.Icon>
                            <Play width={14} height={14} />
                          </Button.Icon>
                          <span className="bt-shelf-track-title">
                            {track.title || cleanFileName(track.file_name) || 'Глава ' + (track.index + 1)}
                          </span>
                        </Button>
                        <Text color="secondary" variant="caption-2" className="bt-shelf-track-size">
                          {fmtBytes(track.size || 0)}
                        </Text>
                      </div>
                    ))}
                  </div>
                </Disclosure>
              </section>
            ) : null}
          </div>
        </div>

        {shelfItem?.annotation ? (
          <section className="bt-shelf-book-section">
            <Text as="h4" variant="subheader-1">
              О книге
            </Text>
            <Text as="p" className="bt-shelf-book-annotation">
              {shelfItem.annotation}
            </Text>
          </section>
        ) : null}

        {hasEdition ? (
          <section className="bt-shelf-book-section">
            <Text as="h4" variant="subheader-1">
              Издание
            </Text>
            <Card view="outlined" className="bt-shelf-book-info">
              <DefinitionList direction="horizontal" responsive>
                {book.series ? (
                  <DefinitionList.Item name="Серия">
                    <Button
                      view="flat"
                      size="xs"
                      className="bt-inline-button"
                      loading={seriesBusy}
                      onClick={() => openSeries(book.series)}
                    >
                      {book.series + seriesSuffix(book)}
                    </Button>
                  </DefinitionList.Item>
                ) : null}
                {shelfItem?.publisher ? (
                  <DefinitionList.Item name="Издательство">
                    {shelfItem.publisher}
                  </DefinitionList.Item>
                ) : null}
                {shelfItem?.city ? (
                  <DefinitionList.Item name="Город">{shelfItem.city}</DefinitionList.Item>
                ) : null}
                {shelfItem?.pub_year ? (
                  <DefinitionList.Item name="Год издания">{shelfItem.pub_year}</DefinitionList.Item>
                ) : null}
                {book.year ? (
                  <DefinitionList.Item name="Год">{book.year}</DefinitionList.Item>
                ) : null}
                {book.lang ? (
                  <DefinitionList.Item name="Язык">{langLabel(book.lang)}</DefinitionList.Item>
                ) : null}
                {shelfItem?.isbn ? (
                  <DefinitionList.Item name="ISBN">{shelfItem.isbn}</DefinitionList.Item>
                ) : null}
                {shelfItem?.translators ? (
                  <DefinitionList.Item name="Переводчики">
                    {shelfItem.translators}
                  </DefinitionList.Item>
                ) : null}
                {codes.length ? (
                  <DefinitionList.Item name="Жанры">
                    {codes.map((code) => genreLabel(code)).join(', ')}
                  </DefinitionList.Item>
                ) : null}
              </DefinitionList>
            </Card>
          </section>
        ) : null}

        {formats.length || files.length ? (
          <section className="bt-shelf-book-section">
            <Text as="h4" variant="subheader-1">
              Файлы
            </Text>
            <div className="bt-shelf-book-files">
              {formats.map((format) => {
                const fileList = files.filter(
                  (f) => String(f.ext || '').toLowerCase() === format,
                );
                const size =
                  fileList.reduce((sum, file) => sum + (Number(file.size) || 0), 0) ||
                  book.file_size ||
                  0;
                return (
                  <Card key={format} view="outlined" className="bt-shelf-book-file">
                    <Text variant="subheader-2">{formatLabel(format)}</Text>
                    {size > 0 ? (
                      <Text color="secondary" variant="caption-2">
                        {fmtBytes(size)}
                      </Text>
                    ) : null}
                  </Card>
                );
              })}
            </div>
            {audio && tracks.length ? (
              <Text color="secondary" variant="caption-2">
                Аудиокнига: {tracks.length} {tracks.length === 1 ? 'дорожка' : 'дорожек'}
              </Text>
            ) : null}
          </section>
        ) : null}

        <section className="bt-shelf-book-section">
          <Text as="h4" variant="subheader-1">
            {shelfItem ? 'На полке' : 'Оценка'}
          </Text>
          <div className="bt-shelf-book-personal">
            <div className="bt-shelf-book-rating" role="group" aria-label="Оценка книги">
              <Text color="secondary">Оценка:</Text>
              {[1, 2, 3, 4, 5].map((value) => (
                <Button
                  key={value}
                  view="flat"
                  size="s"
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
            {book.reading_progress > 0 ? (
              <div className="bt-shelf-book-progress">
                <Text color="secondary">Прогресс чтения: {book.reading_progress}%</Text>
                <Progress value={book.reading_progress} theme="info" size="s" />
              </div>
            ) : null}
            {book.review ? (
              <div className="bt-shelf-book-review">
                <Text color="secondary">Моя заметка</Text>
                <Text as="p">{book.review}</Text>
              </div>
            ) : null}
            {book.custom_tags ? (
              <div className="bt-shelf-book-tags">
                {book.custom_tags
                  .split(',')
                  .map((tag) => tag.trim())
                  .filter(Boolean)
                  .map((tag) => (
                    <Label key={tag} size="s" theme="normal">
                      {tag}
                    </Label>
                  ))}
              </div>
            ) : null}
            {shelfItem?.added_at ? (
              <Text color="secondary" variant="caption-2">
                Добавлена на полку: {fmtDate(shelfItem.added_at)}
              </Text>
            ) : null}
          </div>
        </section>
      </Dialog.Body>
    </Dialog>
  );
}

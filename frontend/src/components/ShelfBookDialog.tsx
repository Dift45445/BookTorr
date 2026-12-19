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
  Text,
} from '@gravity-ui/uikit';
import {
  ArrowDownToLine,
  ArrowUpRightFromSquare,
  BookOpen,
  Heart,
  HeartFill,
  ListUl,
  MusicNote,
  Picture,
  Play,
  Star,
  StarFill,
  TrashBin,
} from '@gravity-ui/icons';
import {normalizeReaderFormat} from '../reader/types';
import {api, assetURL, errorMessage} from '../api';
import {useApp} from '../app-context';
import {setCoverVersion} from '../covers';
import type {ShelfItem} from '../types';
import {
  authorNames,
  bookDefaultSource,
  bookExt,
  bookFormatBadge,
  bookFormats,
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

export function ShelfBookDialog({
  item,
  open,
  onOpenChange,
  coverRect,
  onOpenSeries,
}: {
  item: ShelfItem | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  coverRect?: DOMRect | null;
  onOpenSeries: (seriesName: string) => Promise<void> | void;
}) {
  const {
    prefs,
    audioStatuses,
    openReader,
    openBookExternal,
    toggleFavorite,
    rateBook,
    removeShelf,
    downloadAudioBook,
    deleteOfflineAudio,
    openCatalogItem,
    loadShelf,
    toast,
  } = useApp();
  const {playBook, book: playingBook, playing: isPlayerPlaying} = useAudioPlayer();
  const coverRef = useRef<HTMLDivElement>(null);
  const coverInputRef = useRef<HTMLInputElement>(null);
  const [seriesBusy, setSeriesBusy] = useState(false);
  const [coverBusy, setCoverBusy] = useState(false);

  useEffect(() => {
    setSeriesBusy(false);
    setCoverBusy(false);
  }, [item?.book_id]);

  const uploadCover = async (event: React.ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0] || null;
    event.target.value = '';
    if (!file || !item) return;
    const okType =
      /^image\/(jpeg|png|webp)$/i.test(file.type) ||
      (file.type === '' && /\.(jpe?g|png|webp)$/i.test(file.name));
    if (!okType) {
      toast('Выберите изображение JPEG, PNG или WebP', 'danger');
      return;
    }
    if (file.size > 10 * 1024 * 1024) {
      toast('Обложка больше 10 МБ', 'danger');
      return;
    }
    setCoverBusy(true);
    try {
      const form = new FormData();
      form.append('cover', file);
      const result = await api<{ok: boolean; cover_version?: number}>(
        '/api/books/' + item.book_id + '/cover',
        {method: 'POST', body: form},
      );
      setCoverVersion(item.book_id, result.cover_version || Date.now());
      toast('Обложка обновлена', 'success');
      await loadShelf();
    } catch (err) {
      toast(errorMessage(err), 'danger', 6000);
    } finally {
      setCoverBusy(false);
    }
  };

  const openSeries = (seriesName: string) => {
    if (!seriesName || seriesBusy) return;
    setSeriesBusy(true);
    Promise.resolve(onOpenSeries(seriesName)).finally(() => setSeriesBusy(false));
  };

  useEffect(() => {
    if (!open || !item || !coverRect) return;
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
  }, [open, item?.book_id, coverRect]);

  if (!item) return null;
  const book = item.book;
  const authors = authorNames(book.authors);
  const codes = genreCodes(book.genre);
  const formats = bookFormats(book);
  const files = book.files || [];
  const tracks = book.tracks || [];
  const audio = hasAudio(book);
  const audioOnly = isAudioOnly(book);
  const isCurrentPlaying = playingBook?.id === book.id && isPlayerPlaying;
  const ext = bookExt(book);
  const hasFB2 = ext === 'fb2' || files.some((f) => String(f.ext || '').toLowerCase() === 'fb2');
  const shelfLocalExt = (() => {
    const base = String(item.local_path || '').split(/[\\/]/).pop() || '';
    const dot = base.lastIndexOf('.');
    return dot > 0 ? base.slice(dot + 1).toLowerCase() : '';
  })();
  const textExt = ext === 'audio' ? '' : ext || shelfLocalExt;
  const readerFormat = audioOnly
    ? null
    : shelfLocalExt
      ? normalizeReaderFormat(shelfLocalExt)
      : normalizeReaderFormat(ext);
  const liveAudio = audioStatuses[book.id];
  const audioStatus = liveAudio ? liveAudio.status : item.audio_status || 'absent';
  const audioProgress = liveAudio ? liveAudio.progress : item.audio_progress || 0;
  const audioBusy = audioStatus === 'downloading' || audioStatus === 'queued';
  const audioDownloadLabel = audioOnly ? 'Скачать' : 'Скачать аудио';
  const genreLabels = codes.map((code) => genreLabel(code));
  const hasBibliographic =
    Boolean(item.publisher || item.city || item.pub_year || item.isbn || item.translators || book.series);

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      maxWidth="l"
      className="bt-collection-dialog bt-shelf-book-dialog"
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
          <div className="bt-shelf-book-cover-col">
            <div className="bt-shelf-book-cover" ref={coverRef}>
              <BookCover src={bookCoverURL(book.id)} size="detail" alt={book.title} />
            </div>
            <input
              ref={coverInputRef}
              type="file"
              accept="image/jpeg,image/png,image/webp"
              hidden
              onChange={(event) => void uploadCover(event)}
            />
            <Button
              view="outlined"
              size="m"
              className="bt-shelf-book-cover-upload"
              loading={coverBusy}
              disabled={coverBusy}
              onClick={() => coverInputRef.current?.click()}
            >
              <Button.Icon>
                <Picture />
              </Button.Icon>
              Загрузить обложку
            </Button>
            <Text color="secondary" variant="caption-2" className="bt-shelf-book-cover-hint">
              JPEG, PNG или WebP до 10 МБ
            </Text>
          </div>
          <div className="bt-shelf-book-main">
            <Text as="h3" variant="header-2" className="bt-shelf-book-title">
              {book.title || book.file_name || 'Без названия'}
            </Text>
            {authors.length ? (
              <Text as="p" className="bt-shelf-book-authors">
                {authors.map((name, index) => (
                  <React.Fragment key={name + index}>
                    {index > 0 ? ', ' : ''}
                    <Button
                      view="flat"
                      size="xs"
                      className="bt-inline-button"
                      onClick={() => {
                        onOpenChange(false);
                        void openCatalogItem('author', name);
                      }}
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
              {genreLabels.map((label) => (
                <Label key={label} size="s" theme="info">
                  {label}
                </Label>
              ))}
              {book.is_favorite ? (
                <Label size="s" theme="utility" icon={<HeartFill width={12} height={12} />}>
                  В избранном
                </Label>
              ) : null}
            </div>
            {audioBusy ? (
              <div className="bt-book-fetch-progress" role="status">
                <Progress value={Math.round(audioProgress * 100)} theme="success" size="xs" />
                <Text color="secondary" variant="caption-2">
                  Аудио {Math.round(audioProgress * 100)}%
                </Text>
              </div>
            ) : null}
            <div className="bt-shelf-book-actions">
              {!audioOnly && textExt ? (
                <>
                  <Button
                    view="action"
                    size="l"
                    onClick={() => {
                      onOpenChange(false);
                      if (readerFormat) void openReader(book.id, undefined, readerFormat);
                      else void openBookExternal(book.id);
                    }}
                  >
                    <Button.Icon>
                      {readerFormat ? <BookOpen /> : <ArrowUpRightFromSquare />}
                    </Button.Icon>
                    Открыть
                  </Button>
                  {readerFormat ? (
                    <Button
                      view="outlined"
                      size="l"
                      onClick={() => void openBookExternal(book.id)}
                    >
                      <Button.Icon>
                        <ArrowUpRightFromSquare />
                      </Button.Icon>
                      Открыть во внешней читалке
                    </Button>
                  ) : null}
                </>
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
              {audio && audioStatus === 'ready' ? (
                <Button view="outlined" size="l" onClick={() => void deleteOfflineAudio(book.id)}>
                  <Button.Icon>
                    <TrashBin />
                  </Button.Icon>
                  Удалить копию
                </Button>
              ) : null}
              <Button
                view="outlined"
                size="l"
                onClick={() => void toggleFavorite(book)}
              >
                <Button.Icon>
                  {book.is_favorite ? <HeartFill /> : <Heart />}
                </Button.Icon>
                {book.is_favorite ? 'Убрать из избранного' : 'В избранное'}
              </Button>
              {hasFB2 ? (
                <Button
                  view="outlined"
                  size="l"
                  href={assetURL('/api/books/' + book.id + '/download?format=epub')}
                >
                  <Button.Icon>
                    <ArrowDownToLine />
                  </Button.Icon>
                  EPUB
                </Button>
              ) : null}
              <Button
                view="outlined-danger"
                size="l"
                onClick={() => {
                  onOpenChange(false);
                  void removeShelf(item);
                }}
              >
                <Button.Icon>
                  <TrashBin />
                </Button.Icon>
                Убрать с полки
              </Button>
            </div>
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

        {item.annotation ? (
          <section className="bt-shelf-book-section">
            <Text as="h4" variant="subheader-1">
              О книге
            </Text>
            <Text as="p" className="bt-shelf-book-annotation">
              {item.annotation}
            </Text>
          </section>
        ) : null}

        {hasBibliographic ? (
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
                {item.publisher ? (
                  <DefinitionList.Item name="Издательство">{item.publisher}</DefinitionList.Item>
                ) : null}
                {item.city ? (
                  <DefinitionList.Item name="Город">{item.city}</DefinitionList.Item>
                ) : null}
                {item.pub_year ? (
                  <DefinitionList.Item name="Год издания">{item.pub_year}</DefinitionList.Item>
                ) : null}
                {item.isbn ? (
                  <DefinitionList.Item name="ISBN">{item.isbn}</DefinitionList.Item>
                ) : null}
                {item.translators ? (
                  <DefinitionList.Item name="Переводчики">{item.translators}</DefinitionList.Item>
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
                const fileList = files.filter((f) => String(f.ext || '').toLowerCase() === format);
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
            На полке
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
                  onClick={() => {
                    void rateBook(book, value).catch((err) => toast(String(err), 'danger'));
                  }}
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
            <Text color="secondary" variant="caption-2">
              Добавлена на полку: {fmtDate(item.added_at)}
            </Text>
          </div>
        </section>
      </Dialog.Body>
    </Dialog>
  );
}

import React, {useEffect, useRef, useState} from 'react';
import {
  ActionTooltip,
  Button,
  Card,
  DefinitionList,
  Dialog,
  Label,
  Progress,
  Text,
} from '@gravity-ui/uikit';
import {
  ArrowDownToLine,
  BookOpen,
  Heart,
  HeartFill,
  ListUl,
  MusicNote,
  Star,
  StarFill,
  TrashBin,
} from '@gravity-ui/icons';
import {assetURL} from '../api';
import {useApp} from '../app-context';
import type {ShelfItem} from '../types';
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
import {BookCover, bookCoverURL} from './BookCover';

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
    openBook,
    toggleFavorite,
    rateBook,
    removeShelf,
    openPlaylistUrl,
    openCatalogItem,
    toast,
  } = useApp();
  const coverRef = useRef<HTMLDivElement>(null);
  const [seriesBusy, setSeriesBusy] = useState(false);

  useEffect(() => {
    setSeriesBusy(false);
  }, [item?.book_id]);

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
  const ext = bookExt(book);
  const hasFB2 = ext === 'fb2' || files.some((f) => String(f.ext || '').toLowerCase() === 'fb2');
  const shelfLocalExt = (() => {
    const base = String(item.local_path || '').split(/[\\/]/).pop() || '';
    const dot = base.lastIndexOf('.');
    return dot > 0 ? base.slice(dot + 1).toLowerCase() : '';
  })();
  const textExt = ext === 'audio' ? '' : ext || shelfLocalExt;
  const audioSource =
    (book.sources || []).find((src) => isAudioExt(String(src.ext || '').replace(/^\./, '')))?.source_id ||
    bookDefaultSource(book);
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
          <div className="bt-shelf-book-cover" ref={coverRef}>
            <BookCover src={bookCoverURL(book.id)} size="detail" alt={book.title} />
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
            <div className="bt-shelf-book-actions">
              {!audioOnly && textExt ? (
                <Button view="action" size="l" onClick={() => void openBook(book.id)}>
                  <Button.Icon>
                    <BookOpen />
                  </Button.Icon>
                  Открыть
                </Button>
              ) : null}
              {audio ? (
                <Button view="outlined" size="l" onClick={() => openPlaylistUrl(book.id, audioSource)}>
                  <Button.Icon>
                    <MusicNote />
                  </Button.Icon>
                  Слушать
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

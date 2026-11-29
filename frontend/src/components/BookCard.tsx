import React, {useEffect, useMemo, useState} from 'react';
import {Button, Card, Disclosure, Label, Menu, Text} from '@gravity-ui/uikit';
import {
  Book as BookIcon,
  Heart,
  HeartFill,
  MusicNote,
  Star,
  StarFill,
} from '@gravity-ui/icons';
import {assetURL} from '../api';
import {BookCover, bookCoverURL} from '../components/BookCover';
import {useApp} from '../app-context';
import type {Book, ShelfItem} from '../types';
import {
  authorNames,
  bookExt,
  bookFormats,
  fmtBytes,
  fmtDate,
  hasAudio,
  isAudioOnly,
  seriesSuffix,
} from '../utils';
import {genreCodes, genreLabel, langLabel} from '../genres';

export function BookCard({
  book,
  shelfItem,
}: {
  book: Book;
  shelfItem?: ShelfItem;
}) {
  const {
    prefs,
    fetchJobs,
    audioStatuses,
    toggleFavorite,
    rateBook,
    fetchBook,
    openBook,
    openCatalogItem,
    openPlaylistUrl,
    copyPlaylist,
    saveOfflineAudio,
    deleteOfflineAudio,
    shelf,
  } = useApp();
  const [coverFailed, setCoverFailed] = useState(false);
  const job = fetchJobs[book.id];
  const audio = hasAudio(book);
  const audioOnly = isAudioOnly(book);
  const ext = bookExt(book);
  const formats = bookFormats(book);
  const files = book.files || [];
  const tracks = book.tracks || [];
  const item = shelfItem || shelf.find((it) => it.book && it.book.id === book.id);
  const liveAudio = audioStatuses[book.id];
  const audioStatus = liveAudio ? liveAudio.status : item?.audio_status || 'absent';
  const audioProgress = liveAudio ? liveAudio.progress : item?.audio_progress || 0;
  const authors = authorNames(book.authors);
  const codes = genreCodes(book.genre).slice(0, 4);
  const primarySource = files.length ? files[0].source_id : 0;
  const hasFB2 = ext === 'fb2' || files.some((f) => String(f.ext || '').toLowerCase() === 'fb2');
  const download = assetURL('/api/books/' + book.id + '/download');
  const textExt = ext === 'audio' ? '' : ext;
  const downloadLabel = textExt ? 'Скачать ' + textExt.toUpperCase() : 'Скачать';
  const coverURL = bookCoverURL(book.id);

  useEffect(() => {
    setCoverFailed(false);
  }, [book.id]);

  const audioLabel = useMemo(() => {
    if (!audio) return '';
    if (audioStatus === 'ready') return 'Аудио офлайн';
    if (audioStatus === 'downloading' || audioStatus === 'queued') {
      return 'Аудио ' + Math.round(audioProgress * 100) + '%';
    }
    if (audioStatus === 'error') return 'Ошибка аудио';
    return '♪ Аудио' + (tracks.length ? ' (' + tracks.length + ' гл.)' : '');
  }, [audio, audioProgress, audioStatus, tracks.length]);

  return (
    <Card type="container" view="outlined" className="bt-book-card">
      <div className="bt-book-level bt-book-level-top">
        <div className="bt-book-cover-wrap">
          <BookCover src={coverURL} size="card" show={prefs.covers !== false} />
        </div>
        <div className="bt-book-title-wrap">
          <div className="bt-book-title-row">
            <Text as="h3" variant="subheader-2" className="bt-book-title">
              {audio ? <span className="bt-audio-note">♪</span> : null}
              {book.title || book.file_name || 'Без названия'}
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
          <div className="bt-book-labels">
            {formats.map((format) => (
              <Label key={format} size="xs" theme="normal">
                {format.toUpperCase()}
              </Label>
            ))}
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
            {book.on_shelf ? (
              <Label size="xs" theme="utility">
                на полке
              </Label>
            ) : null}
            {book.date ? (
              <Label size="xs" theme="normal">
                {book.date}
              </Label>
            ) : null}
            {book.user_rating ? (
              <Label size="xs" theme="warning">
                оценка {book.user_rating}/5
              </Label>
            ) : null}
          </div>
        </div>
      </div>

      <div className="bt-book-level bt-book-level-meta">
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
                {name}
              </Button>
            </React.Fragment>
          ))}
        </Text>
        <div className="bt-book-meta">
          {book.series ? (
            <>
              <Button
                view="flat"
                size="xs"
                className="bt-inline-button"
                onClick={() => void openCatalogItem('series', book.series)}
              >
                {book.series + seriesSuffix(book)}
              </Button>
              <span className="bt-meta-sep"> · </span>
            </>
          ) : null}
          {book.year ? <span>{book.year} · </span> : null}
          {book.lang ? <span>{langLabel(book.lang)} · </span> : null}
          <span>{fmtBytes(book.file_size)}</span>
          {files.length > 1 ? <span> · источников: {files.length}</span> : null}
        </div>
        {book.date ? <Text color="secondary" className="bt-book-date">{fmtDate(book.date)}</Text> : null}
      </div>

      <div className="bt-book-level bt-book-level-actions">
        <div className="bt-book-actions-primary">
          {textExt ? (
            job ? (
              <Button view="action" size="s" loading disabled>
                {job.pct > 0 ? job.pct + '%' : job.status === 'extracting' ? 'Извлекаем…' : 'Скачиваем…'}
              </Button>
            ) : book.on_shelf ? (
              <Button view="action" size="s" href={download}>
                {downloadLabel}
              </Button>
            ) : (
              <Button view="action" size="s" onClick={() => void fetchBook(book)}>
                {downloadLabel}
              </Button>
            )
          ) : null}
          {textExt && book.on_shelf ? (
            <Button view="outlined" size="s" onClick={() => void openBook(book.id)}>
              Открыть
            </Button>
          ) : null}
          {hasFB2 ? (
            <Button
              view="outlined"
              size="s"
              href={assetURL('/api/books/' + book.id + '/download?format=epub')}
              title="Скачать и конвертировать FB2 в EPUB"
            >
              В EPUB
            </Button>
          ) : null}
          {audio ? (
            <Button view="outlined" size="s" onClick={() => openPlaylistUrl(book.id)}>
              <Button.Icon>
                <MusicNote />
              </Button.Icon>
              Слушать
            </Button>
          ) : null}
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
          <Menu
            placement="bottom-end"
            trigger={
              <Menu.Trigger
                view="flat"
                size="s"
                icon="vertical"
                aria-label="Действия с книгой"
                title="Действия"
              />
            }
          >
            {audio ? (
              <Menu.Item onClick={() => openPlaylistUrl(book.id)}>Открыть в плеере (.m3u8)</Menu.Item>
            ) : null}
            {audio ? (
              <Menu.Item onClick={() => void copyPlaylist(book.id)}>Скопировать стрим-ссылку</Menu.Item>
            ) : null}
            {audio && audioStatus !== 'ready' && audioStatus !== 'downloading' && audioStatus !== 'queued' ? (
              <Menu.Item onClick={() => void saveOfflineAudio(book.id)}>Сохранить аудио офлайн</Menu.Item>
            ) : null}
            {audio && (audioStatus === 'ready' || audioStatus === 'downloading' || audioStatus === 'queued') ? (
              <Menu.Item onClick={() => void deleteOfflineAudio(book.id)}>Удалить офлайн-копию</Menu.Item>
            ) : null}
            {!audioOnly && book.on_shelf ? (
              <Menu.Item onClick={() => void openBook(book.id)}>Открыть в читалке</Menu.Item>
            ) : null}
            {files
              .filter((f) => f.source_id !== primarySource)
              .map((f) => (
                <Menu.Item
                  key={f.source_id}
                  href={assetURL('/api/books/' + book.id + '/download?source_id=' + f.source_id)}
                  title={f.file_name}
                >
                  Файл: {cleanName(f.file_name)} ({String(f.ext || '').toUpperCase()})
                </Menu.Item>
              ))}
            {audio && tracks.length ? <Menu.Divider /> : null}
            {audio && tracks.length
              ? tracks.map((track) => (
                  <Menu.Item
                    key={track.index}
                    href={assetURL(
                      '/api/books/' +
                        book.id +
                        '/audio/' +
                        track.index +
                        '/stream.' +
                        String(track.ext || 'mp3'),
                    )}
                  >
                    {track.index + 1}. {track.title || track.file_name || 'Глава'}
                  </Menu.Item>
                ))
              : null}
          </Menu>
        </div>
      </div>

      {book.sources && book.sources.length ? (
        <Disclosure
          size="m"
          className="bt-book-disclosure"
          summary={'Источники (' + book.sources.length + ')'}
        >
          <div className="bt-source-list">
            {book.sources.map((src) => (
              <div className="bt-source-row" key={src.source_id}>
                <Text className="bt-source-name">
                  {src.torrent_name || src.torrent_hash || 'источник'}
                </Text>
                <Text color="secondary" className="bt-source-meta">
                  {[
                    src.ext ? String(src.ext).replace(/^\./, '').toUpperCase() : '',
                    src.file_size ? fmtBytes(src.file_size) : '',
                    src.peers ? src.peers + ' пиров' : 'нет пиров',
                    'приоритет ' + (src.priority || 0),
                    src.cached ? 'в кэше' : '',
                  ]
                    .filter(Boolean)
                    .join(' · ')}
                </Text>
              </div>
            ))}
          </div>
        </Disclosure>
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
                  href={assetURL(
                    '/api/books/' +
                      book.id +
                      '/audio/' +
                      track.index +
                      '/stream.' +
                      String(track.ext || 'mp3'),
                  )}
                >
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
    </Card>
  );
}

function cleanName(name: string | null | undefined): string {
  const base = String(name || '').split(/[\\/]/).pop() || '';
  const dot = base.lastIndexOf('.');
  const trimmed = dot > 0 ? base.slice(0, dot) : base;
  return trimmed.length > 42 ? trimmed.slice(0, 40) + '…' : trimmed;
}

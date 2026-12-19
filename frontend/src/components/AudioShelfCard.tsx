import React, {useRef} from 'react';
import {Button, Card, Disclosure, Label, Progress, Text} from '@gravity-ui/uikit';
import {
  ArrowDownToLine,
  BookOpen,
  Heart,
  HeartFill,
  MusicNote,
  Play,
  TrashBin,
} from '@gravity-ui/icons';
import {useApp} from '../app-context';
import type {Book, ShelfItem} from '../types';
import {
  authorNames,
  bookFormats,
  bookSourceForExt,
  cleanFileName,
  fmtBytes,
  hasAudio,
  isAudioExt,
  isAudioOnly,
  plural,
} from '../utils';
import {langLabel} from '../genres';
import {BookCover, bookCoverURL} from './BookCover';
import {
  fmtAudioTime,
  getSavedAudioProgress,
  useAudioPlayer,
} from '../audio/AudioPlayerContext';

export function AudioShelfCard({
  item,
  onOpenDetails,
}: {
  item: ShelfItem;
  onOpenDetails?: (book: Book, shelfItem?: ShelfItem, coverRect?: DOMRect | null) => void;
}) {
  const {playBook, book: playingBook, playing: isPlayerPlaying, positions} = useAudioPlayer();
  const {
    prefs,
    audioStatuses,
    saveOfflineAudio,
    deleteOfflineAudio,
    copyPlaylist,
    openBook,
    toggleFavorite,
    removeShelf,
  } = useApp();
  const book = item.book;
  const coverRef = useRef<HTMLDivElement>(null);
  const title = book.title || book.file_name || 'Без названия';
  const authors = authorNames(book.authors);
  const tracks = book.tracks || [];
  const formats = bookFormats(book);
  const textFormats = formats.filter((format) => !isAudioExt(format));
  const audioOnly = isAudioOnly(book);
  const audio = hasAudio(book);
  const audioSource = bookSourceForExt(book, 'audio');
  const isCurrentPlaying = playingBook?.id === book.id && isPlayerPlaying;
  const savedProgress = getSavedAudioProgress(positions[String(book.id)], tracks);
  const textSource = textFormats.length ? bookSourceForExt(book, textFormats[0]) : undefined;
  const live = audioStatuses[book.id];
  const status = live ? live.status : item.audio_status || 'absent';
  const progress = live ? live.progress : item.audio_progress || 0;
  const done = live ? live.done_bytes : item.audio_done_bytes || 0;
  const total = live ? live.total_bytes : item.audio_total_bytes || 0;
  const busy = status === 'downloading' || status === 'queued';
  const trackBytes = tracks.reduce((sum, track) => sum + (Number(track.size) || 0), 0);
  const audioSize = trackBytes || book.file_size || 0;

  const openDetails = (event: React.MouseEvent) => {
    if (!onOpenDetails) return;
    const target = event.target as HTMLElement | null;
    if (target?.closest('button,a,input,select,textarea,label,[role="button"]')) return;
    onOpenDetails(book, item, coverRef.current?.getBoundingClientRect() || null);
  };

  return (
    <div className="bt-audio-card-shell" onClick={openDetails}>
    <Card view="raised" size="m" className="bt-audio-card bt-book-card--clickable">
      {prefs.audioProgressFill !== false && savedProgress && savedProgress.percent > 0 ? (
        <div
          className="bt-audio-water"
          style={{height: savedProgress.percent + '%'}}
          aria-hidden="true"
        />
      ) : null}
      <div className="bt-audio-card-main">
        <div className="bt-audio-cover" ref={coverRef}>
          {prefs.covers !== false ? (
            <BookCover src={bookCoverURL(book.id)} size="mini" alt={title} />
          ) : (
            <div className="bt-audio-cover-fallback" aria-hidden="true">
              <MusicNote width={22} height={22} />
            </div>
          )}
        </div>
        <div className="bt-audio-info">
          <div className="bt-audio-title-row">
            <Text as="h3" variant="subheader-2" className="bt-audio-title">
              {title}
            </Text>
            {book.is_favorite ? (
              <Label size="xs" theme="utility">
                В избранном
              </Label>
            ) : null}
          </div>
          <Text as="p" color="secondary" className="bt-audio-authors">
            {authors.join(', ') || 'Автор не указан'}
          </Text>
          <div className="bt-audio-meta">
            <Label size="xs" theme="success" icon={<MusicNote width={12} height={12} />}>
              Аудиокнига
            </Label>
            {textFormats.length ? (
              <Label size="xs" theme="info">
                {textFormats.map((format) => format.toUpperCase()).join(' + ')}
              </Label>
            ) : null}
            {tracks.length ? (
              <span>
                {tracks.length} {plural(tracks.length, 'глава', 'главы', 'глав')}
              </span>
            ) : null}
            {audioSize > 0 ? <span>{fmtBytes(audioSize)}</span> : null}
            {book.year ? <span>{book.year}</span> : null}
            {book.lang ? <span>{langLabel(book.lang)}</span> : null}
          </div>
          {savedProgress ? (
            <div
              className="bt-audio-listening"
              role="group"
              aria-label="Прогресс прослушивания"
            >
              <div className="bt-audio-listening-head">
                <Text color="secondary" variant="caption-2">
                  {isCurrentPlaying ? 'Слушаем' : 'Остановились'}: глава{' '}
                  {savedProgress.trackIndex + 1} · {fmtAudioTime(savedProgress.time)}
                </Text>
                <Text color="secondary" variant="caption-2">
                  {savedProgress.percent}%
                </Text>
              </div>
              <Progress value={savedProgress.percent} theme="info" size="xs" />
            </div>
          ) : null}
          <div className="bt-audio-actions">
            {audio ? (
              <Button view="action" size="s" onClick={() => playBook(book)} aria-pressed={isCurrentPlaying}>
                <Button.Icon>
                  <MusicNote />
                </Button.Icon>
                {isCurrentPlaying ? 'Воспроизводится' : 'Слушать'}
              </Button>
            ) : null}
            {status === 'absent' || status === 'error' ? (
              <Button view="outlined" size="s" onClick={() => void saveOfflineAudio(book.id)}>
                <Button.Icon>
                  <ArrowDownToLine />
                </Button.Icon>
                {status === 'error' ? 'Повторить' : audioOnly ? 'Скачать' : 'Скачать аудио'}
              </Button>
            ) : null}
            {status === 'ready' || busy ? (
              <Button view="outlined" size="s" onClick={() => void deleteOfflineAudio(book.id)}>
                <Button.Icon>
                  <TrashBin />
                </Button.Icon>
                {status === 'ready' ? 'Удалить копию' : 'Отменить'}
              </Button>
            ) : null}
            {textFormats.length ? (
              <Button view="outlined" size="s" onClick={() => void openBook(book.id, textSource)}>
                <Button.Icon>
                  <BookOpen />
                </Button.Icon>
                Открыть {textFormats[0].toUpperCase()}
              </Button>
            ) : null}
            <Button view="flat" size="s" onClick={() => void copyPlaylist(book.id, audioSource)}>
              Скопировать ссылку
            </Button>
          </div>
          {busy ? (
            <div className="bt-audio-progress" role="status">
              <Progress value={Math.round(progress * 100)} theme="success" size="s" />
              <Text color="secondary" variant="caption-2">
                {fmtBytes(done)} / {fmtBytes(total)} · {Math.round(progress * 100)}%
              </Text>
            </div>
          ) : null}
          {status === 'ready' ? (
            <Text color="positive" variant="caption-2" className="bt-audio-offline-ready">
              Офлайн-копия готова
            </Text>
          ) : null}
        </div>
        <div className="bt-audio-side">
          <Button
            view="flat"
            size="s"
            onClick={() => void toggleFavorite(book)}
            title={book.is_favorite ? 'Убрать из избранного' : 'Добавить в избранное'}
            aria-label="Избранное"
          >
            <Button.Icon>{book.is_favorite ? <HeartFill /> : <Heart />}</Button.Icon>
          </Button>
          <Button
            view="flat"
            size="s"
            className="bt-shelf-remove"
            onClick={() => void removeShelf(item)}
            title="Убрать с полки"
            aria-label="Убрать с полки"
          >
            <Button.Icon>
              <TrashBin />
            </Button.Icon>
          </Button>
        </div>
      </div>
      {tracks.length ? (
        <Disclosure
          size="m"
          className="bt-audio-disclosure"
          summary={'Список глав (' + tracks.length + ')'}
        >
          <div className="bt-audio-tracks" aria-label={'Главы аудиокниги ' + title}>
            {tracks.map((track) => (
              <div className="bt-audio-track" key={track.index}>
                <span className="bt-audio-track-index">
                  {String(track.index + 1).padStart(2, '0')}
                </span>
                <Button
                  view="flat"
                  size="s"
                  className="bt-audio-track-play"
                  onClick={() => playBook(book, track.index)}
                  title={'Слушать с главы ' + (track.index + 1)}
                >
                  <Button.Icon>
                    <Play width={14} height={14} />
                  </Button.Icon>
                  <span className="bt-audio-track-title">
                    {track.title || cleanFileName(track.file_name) || 'Глава ' + (track.index + 1)}
                  </span>
                </Button>
                {track.size ? (
                  <Text color="secondary" variant="caption-2" className="bt-audio-track-size">
                    {fmtBytes(track.size)}
                  </Text>
                ) : null}
              </div>
            ))}
          </div>
        </Disclosure>
      ) : null}
    </Card>
    </div>
  );
}

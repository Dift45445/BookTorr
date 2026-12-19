import React, {useEffect, useState} from 'react';
import {Button, Dialog, Label, Select, Slider, Text} from '@gravity-ui/uikit';
import {
  ArrowsExpand,
  ArrowUpRightFromSquare,
  BackwardStep,
  ForwardStep,
  ListUl,
  Pause,
  Play,
  Xmark,
} from '@gravity-ui/icons';
import {useIsMobile} from '../hooks';
import {fmtBytes} from '../utils';
import {BookCover, bookCoverURL} from '../components/BookCover';
import {AudioPlayerFullscreen} from './AudioPlayerFullscreen';
import {
  SLEEP_TIMER_MINUTES,
  SPEED_OPTIONS,
  audioTrackTitle,
  fmtAudioTime,
  useAudioPlayer,
  type SleepTimerMode,
} from './AudioPlayerContext';

export function AudioPlayerBar() {
  const {
    book,
    track,
    trackIndex,
    status,
    playing,
    buffering,
    currentTime,
    duration,
    speed,
    sleepMode,
    sleepRemaining,
    error,
    playTrack,
    toggle,
    next,
    prev,
    seek,
    skip,
    setSpeed,
    setSleepTimer,
    close,
    openExternal,
    retry,
  } = useAudioPlayer();
  const isMobile = useIsMobile();
  const [chaptersOpen, setChaptersOpen] = useState(false);
  const [fullscreenOpen, setFullscreenOpen] = useState(false);
  const [scrub, setScrub] = useState<number | null>(null);

  useEffect(() => {
    setScrub(null);
  }, [book?.id, trackIndex]);

  useEffect(() => {
    if (!book) {
      setChaptersOpen(false);
      setFullscreenOpen(false);
    }
  }, [book]);

  if (!book || !track) return null;

  const chapterTitle = audioTrackTitle(track, trackIndex);
  const displayTime = scrub !== null ? scrub : currentTime;
  const maxTime = duration > 0 ? duration : 1;
  const clampedTime = Math.max(0, Math.min(displayTime, maxTime));
  const hasNext = trackIndex < book.tracks.length - 1;

  const speedOptions = SPEED_OPTIONS.map((value) => ({
    value: String(value),
    content: value + '×',
  }));
  const sleepOptions = [
    {value: 'off', content: 'Сон: выкл'},
    ...SLEEP_TIMER_MINUTES.map((minutes) => ({
      value: String(minutes),
      content:
        sleepMode === String(minutes) && sleepRemaining !== null
          ? 'Сон: ' + fmtAudioTime(sleepRemaining)
          : 'Сон: ' + minutes + ' мин',
    })),
    {value: 'chapter', content: 'Сон: конец главы'},
  ];

  const onScrubUpdate = (value: number | [number, number]) => {
    const nextValue = typeof value === 'number' ? value : value[0];
    setScrub(Number.isFinite(nextValue) ? nextValue : 0);
  };
  const onScrubComplete = (value: number | [number, number]) => {
    const nextValue = typeof value === 'number' ? value : value[0];
    setScrub(null);
    if (Number.isFinite(nextValue)) seek(nextValue);
  };

  return (
    <>
      <div className="bt-player-bar" role="region" aria-label="Встроенный аудиоплеер">
        <div className="bt-player-track">
          <div className="bt-player-cover">
            <BookCover src={bookCoverURL(book.id)} size="mini" alt={book.title} />
          </div>
          <div className="bt-player-info">
            <div className="bt-player-title-row">
              <Text as="div" variant="subheader-2" className="bt-player-title" title={book.title}>
                {book.title}
              </Text>
              {buffering ? (
                <Label size="xs" theme="info">
                  Буферизация…
                </Label>
              ) : null}
            </div>
            <Text
              as="div"
              color="secondary"
              variant="caption-2"
              className="bt-player-sub"
              title={book.authors + ' · ' + chapterTitle}
            >
              {book.authors} · Глава {trackIndex + 1} из {book.tracks.length}: {chapterTitle}
            </Text>
            {error ? (
              <div className="bt-player-error-row">
                <Text color="danger" variant="caption-2" className="bt-player-error">
                  {error}
                </Text>
                <Button view="outlined" size="s" onClick={retry}>
                  Повторить
                </Button>
                <Button view="flat" size="s" onClick={openExternal}>
                  Внешний плеер
                </Button>
              </div>
            ) : null}
          </div>
        </div>

        <div className="bt-player-center">
          <div className="bt-player-controls">
            <Button
              view="flat"
              size="m"
              onClick={prev}
              title="Предыдущая глава"
              aria-label="Предыдущая глава"
            >
              <Button.Icon>
                <BackwardStep />
              </Button.Icon>
            </Button>
            <Button
              view="flat"
              size="s"
              className="bt-player-skip"
              onClick={() => skip(-15)}
              title="Назад на 15 секунд"
              aria-label="Назад на 15 секунд"
            >
              -15с
            </Button>
            <Button
              view="action"
              size="m"
              className="bt-player-play"
              onClick={toggle}
              title={playing ? 'Пауза' : 'Играть'}
              aria-label={playing ? 'Пауза' : 'Играть'}
              loading={status === 'loading'}
            >
              <Button.Icon>
                {playing ? <Pause width={22} height={22} /> : <Play width={22} height={22} />}
              </Button.Icon>
            </Button>
            <Button
              view="flat"
              size="s"
              className="bt-player-skip"
              onClick={() => skip(30)}
              title="Вперёд на 30 секунд"
              aria-label="Вперёд на 30 секунд"
            >
              +30с
            </Button>
            <Button
              view="flat"
              size="m"
              onClick={next}
              disabled={!hasNext}
              title="Следующая глава"
              aria-label="Следующая глава"
            >
              <Button.Icon>
                <ForwardStep />
              </Button.Icon>
            </Button>
          </div>
          <div className="bt-player-progress">
            <Text color="secondary" variant="caption-2" className="bt-player-time">
              {fmtAudioTime(displayTime)}
            </Text>
            <Slider
              size="s"
              min={0}
              max={maxTime}
              step={1}
              value={clampedTime}
              onUpdate={onScrubUpdate}
              onUpdateComplete={onScrubComplete}
              marks={0}
              tooltipDisplay="off"
              disabled={duration <= 0}
              aria-label="Позиция воспроизведения"
            />
            <Text color="secondary" variant="caption-2" className="bt-player-time">
              {duration > 0 ? fmtAudioTime(duration) : '--:--'}
            </Text>
          </div>
        </div>

        <div className="bt-player-side">
          <Select
            size="s"
            value={[String(speed)]}
            onUpdate={(value) => setSpeed(Number(value[0] || 1))}
            options={speedOptions}
            width={isMobile ? 76 : 86}
            aria-label="Скорость воспроизведения"
            title="Скорость воспроизведения"
          />
          <Select
            size="s"
            value={[sleepMode]}
            onUpdate={(value) => setSleepTimer((String(value[0] || 'off') as SleepTimerMode))}
            options={sleepOptions}
            width={isMobile ? 116 : 132}
            popupWidth={190}
            aria-label="Таймер сна"
            title="Таймер сна"
          />
          <Button
            view="flat"
            size="s"
            onClick={() => setFullscreenOpen(true)}
            title="На весь экран"
            aria-label="Развернуть на весь экран"
          >
            <Button.Icon>
              <ArrowsExpand />
            </Button.Icon>
          </Button>
          <Button
            view="flat"
            size="s"
            onClick={() => setChaptersOpen(true)}
            title="Список глав"
            aria-label="Список глав"
          >
            <Button.Icon>
              <ListUl />
            </Button.Icon>
          </Button>
          <Button
            view="flat"
            size="s"
            onClick={openExternal}
            title="Открыть во внешнем плеере"
            aria-label="Открыть во внешнем плеере"
          >
            <Button.Icon>
              <ArrowUpRightFromSquare />
            </Button.Icon>
          </Button>
          <Button
            view="flat"
            size="s"
            onClick={close}
            title="Закрыть плеер"
            aria-label="Закрыть плеер"
          >
            <Button.Icon>
              <Xmark />
            </Button.Icon>
          </Button>
        </div>
      </div>

      <Dialog
        open={chaptersOpen}
        onOpenChange={setChaptersOpen}
        maxWidth="m"
        className="bt-player-chapters-dialog"
        modalClassName="bt-player-chapters-modal"
        aria-label="Список глав"
      >
        <Dialog.Header
          caption={
            <div className="bt-player-chapters-caption">
              <Text as="span" variant="subheader-2">
                Главы
              </Text>
              <Text as="span" color="secondary" variant="caption-2">
                {book.title}
              </Text>
            </div>
          }
        />
        <Dialog.Body className="bt-player-chapters-body">
          <div className="bt-player-chapters-summary">
            <Text variant="body-1">{book.authors}</Text>
            <Text color="secondary" variant="caption-2">
              {book.tracks.length} глав · сейчас глава {trackIndex + 1} из {book.tracks.length}
            </Text>
          </div>
          <div className="bt-player-chapters" role="list" aria-label="Список глав">
            {book.tracks.map((item, index) => {
              const active = index === trackIndex;
              return (
                <Button
                  key={item.index + ':' + item.file_name}
                  view="flat"
                  size="s"
                  className={
                    active ? 'bt-player-chapter bt-player-chapter--active' : 'bt-player-chapter'
                  }
                  onClick={() => {
                    playTrack(index);
                    setChaptersOpen(false);
                  }}
                  title={audioTrackTitle(item, index)}
                  aria-current={active ? 'true' : undefined}
                >
                  <span className="bt-player-chapter-index">
                    {active ? (
                      playing ? (
                        <Pause width={13} height={13} />
                      ) : (
                        <Play width={13} height={13} />
                      )
                    ) : (
                      String(index + 1).padStart(2, '0')
                    )}
                  </span>
                  <span className="bt-player-chapter-title">
                    {audioTrackTitle(item, index)}
                  </span>
                  <span className="bt-player-chapter-meta">
                    {active ? (playing ? 'Играет' : 'Текущая') : fmtBytes(item.size || 0)}
                  </span>
                </Button>
              );
            })}
          </div>
        </Dialog.Body>
        <Dialog.Footer onClickButtonCancel={() => setChaptersOpen(false)} textButtonCancel="Закрыть" />
      </Dialog>

      <AudioPlayerFullscreen open={fullscreenOpen} onClose={() => setFullscreenOpen(false)} />
    </>
  );
}

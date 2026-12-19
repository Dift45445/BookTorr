import React, {useEffect, useState} from 'react';
import {Button, Card, Dialog, Label, Select, Slider, Text} from '@gravity-ui/uikit';
import {
  ArrowUpRightFromSquare,
  BackwardStep,
  ChevronDown,
  Eye,
  EyeClosed,
  ForwardStep,
  Pause,
  Play,
} from '@gravity-ui/icons';
import {fmtBytes} from '../utils';
import {BookCover, bookCoverURL} from '../components/BookCover';
import {
  SLEEP_TIMER_MINUTES,
  SPEED_OPTIONS,
  audioTrackTitle,
  fmtAudioTime,
  useAudioPlayer,
  type SleepTimerMode,
} from './AudioPlayerContext';

export function AudioPlayerFullscreen({
  open,
  onClose,
}: {
  open: boolean;
  onClose: () => void;
}) {
  const {
    book,
    track,
    trackIndex,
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
    openExternal,
    retry,
  } = useAudioPlayer();
  const [scrub, setScrub] = useState<number | null>(null);
  const [coverHidden, setCoverHidden] = useState(false);

  useEffect(() => {
    setScrub(null);
  }, [book?.id, trackIndex, open]);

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
    <Dialog
      open={open}
      onOpenChange={(nextOpen) => {
        if (!nextOpen) onClose();
      }}
      className="bt-player-fullscreen"
      modalClassName="bt-player-fullscreen-modal"
      hasCloseButton={false}
      contentOverflow="visible"
      aria-label="Полноэкранный аудиоплеер"
    >
      <Dialog.Body className="bt-player-fullscreen-body">
        <div className="bt-player-fs">
          <header className="bt-player-fs-top">
            <div className="bt-player-fs-top-title">
              <Text variant="subheader-2">BookTorr Player</Text>
              <Label size="xs" theme="normal">
                Аудиокнига
              </Label>
            </div>
            <div className="bt-player-fs-top-actions">
              {coverHidden ? (
                <Button
                  view="outlined"
                  size="m"
                  className="bt-player-fs-show-cover"
                  onClick={() => setCoverHidden(false)}
                  title="Показать обложку"
                  aria-label="Показать обложку"
                >
                  <Button.Icon>
                    <Eye />
                  </Button.Icon>
                  <span className="bt-player-fs-btn-label">Показать обложку</span>
                </Button>
              ) : null}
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
                <span className="bt-player-fs-btn-label">Внешний плеер</span>
              </Button>
              <Button
                view="outlined"
                size="m"
                onClick={onClose}
                title="Свернуть плеер"
                aria-label="Свернуть плеер"
              >
                <Button.Icon>
                  <ChevronDown />
                </Button.Icon>
                <span className="bt-player-fs-btn-label">Свернуть</span>
              </Button>
            </div>
          </header>

          <div className="bt-player-fs-main">
            <section
              className={
                coverHidden
                  ? 'bt-player-fs-left bt-player-fs-left--cover-hidden'
                  : 'bt-player-fs-left'
              }
            >
              {!coverHidden ? (
                <div className="bt-player-fs-cover">
                  <Card
                    view="raised"
                    type="action"
                    className="bt-player-fs-cover-card"
                    onClick={() => setCoverHidden(true)}
                    aria-label="Скрыть обложку"
                    title="Нажмите, чтобы скрыть обложку"
                  >
                    <BookCover src={bookCoverURL(book.id)} size="detail" alt={book.title} />
                    <span className="bt-player-fs-cover-hint">
                      <EyeClosed width={14} height={14} />
                      Скрыть обложку
                    </span>
                  </Card>
                </div>
              ) : null}
              <div className="bt-player-fs-meta">
                <Text as="h2" variant="header-1" className="bt-player-fs-title">
                  {book.title}
                </Text>
                <Text as="p" color="secondary" variant="body-2" className="bt-player-fs-author">
                  {book.authors}
                </Text>
                <div className="bt-player-fs-chapter-line">
                  <Text color="secondary" variant="caption-1">
                    Глава {trackIndex + 1} из {book.tracks.length}
                  </Text>
                  <Text variant="subheader-1" className="bt-player-fs-chapter-title">
                    {chapterTitle}
                  </Text>
                  {buffering ? (
                    <Label size="xs" theme="info">
                      Буферизация…
                    </Label>
                  ) : null}
                </div>
              </div>
            </section>

            <section className="bt-player-fs-right">
              <div className="bt-player-fs-progress">
                <Slider
                  size="m"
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
                <div className="bt-player-fs-times">
                  <Text color="secondary" variant="caption-2">
                    {fmtAudioTime(displayTime)}
                  </Text>
                  <Text color="secondary" variant="caption-2">
                    {duration > 0 ? fmtAudioTime(duration) : '--:--'}
                  </Text>
                </div>
              </div>

              <div className="bt-player-fs-controls">
                <Button
                  view="flat"
                  size="l"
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
                  size="m"
                  className="bt-player-fs-skip"
                  onClick={() => skip(-15)}
                  title="Назад на 15 секунд"
                  aria-label="Назад на 15 секунд"
                >
                  -15с
                </Button>
                <Button
                  view="action"
                  size="xl"
                  className="bt-player-fs-play"
                  onClick={toggle}
                  title={playing ? 'Пауза' : 'Играть'}
                  aria-label={playing ? 'Пауза' : 'Играть'}
                  loading={status === 'loading'}
                >
                  <Button.Icon>
                    {playing ? <Pause width={28} height={28} /> : <Play width={28} height={28} />}
                  </Button.Icon>
                </Button>
                <Button
                  view="flat"
                  size="m"
                  className="bt-player-fs-skip"
                  onClick={() => skip(30)}
                  title="Вперёд на 30 секунд"
                  aria-label="Вперёд на 30 секунд"
                >
                  +30с
                </Button>
                <Button
                  view="flat"
                  size="l"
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

              <div className="bt-player-fs-options">
                <Select
                  size="m"
                  value={[String(speed)]}
                  onUpdate={(value) => setSpeed(Number(value[0] || 1))}
                  options={speedOptions}
                  width={110}
                  aria-label="Скорость воспроизведения"
                />
                <Select
                  size="m"
                  value={[sleepMode]}
                  onUpdate={(value) => setSleepTimer(String(value[0] || 'off') as SleepTimerMode)}
                  options={sleepOptions}
                  width={190}
                  popupWidth={210}
                  aria-label="Таймер сна"
                />
              </div>

              {error ? (
                <div className="bt-player-fs-error">
                  <Text color="danger" variant="body-1" className="bt-player-fs-error-text">
                    {error}
                  </Text>
                  <Button view="outlined" size="m" onClick={retry}>
                    Повторить
                  </Button>
                  <Button view="flat" size="m" onClick={openExternal}>
                    Внешний плеер
                  </Button>
                </div>
              ) : null}

              <Card view="outlined" className="bt-player-fs-chapters-card">
                <div className="bt-player-fs-chapters-head">
                  <Text variant="subheader-2">Главы</Text>
                  <Text color="secondary" variant="caption-2">
                    {book.tracks.length}
                  </Text>
                </div>
                <div className="bt-player-fs-chapters" role="list" aria-label="Список глав">
                  {book.tracks.map((item, index) => {
                    const active = index === trackIndex;
                    return (
                      <Button
                        key={item.index + ':' + item.file_name}
                        view="flat"
                        size="s"
                        className={
                          active
                            ? 'bt-player-chapter bt-player-chapter--active'
                            : 'bt-player-chapter'
                        }
                        onClick={() => playTrack(index)}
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
                          {active ? 'Сейчас' : fmtBytes(item.size || 0)}
                        </span>
                      </Button>
                    );
                  })}
                </div>
              </Card>
            </section>
          </div>
        </div>
      </Dialog.Body>
    </Dialog>
  );
}

import React, {createContext, useCallback, useContext, useEffect, useMemo, useRef, useState} from 'react';
import {assetURL} from '../api';
import {bridge} from '../bridge';
import {useApp} from '../app-context';
import {AUDIO_PLAYER_BUILTIN, audioPlayerPreference} from '../prefs';
import type {AudioTrack, Book} from '../types';
import {authorNames, bookSourceForExt, cleanFileName} from '../utils';
import {
  AudioPlaybackEngine,
  type AudioEngineStatus,
  isAudioFormatSupported,
  normalizeAudioExt,
} from './engine';

export const SLEEP_TIMER_MINUTES = [15, 30, 45, 60, 90] as const;
export type SleepTimerMode = 'off' | 'chapter' | `${(typeof SLEEP_TIMER_MINUTES)[number]}`;

export const SPEED_OPTIONS = [0.5, 0.75, 1, 1.25, 1.5, 1.75, 2, 2.5, 3] as const;

const POSITIONS_KEY = 'booktorr.audio.positions.v1';
const SPEED_KEY = 'booktorr.audio.speed.v1';

export interface PlayerBook {
  id: number;
  title: string;
  authors: string;
  tracks: AudioTrack[];
}

export interface SavedAudioPosition {
  track: number;
  time: number;
  duration?: number;
  updatedAt: number;
}

export interface SavedAudioProgress {
  saved: SavedAudioPosition;
  trackIndex: number;
  time: number;
  duration: number;
  percent: number;
}

export interface AudioPlayerContextValue {
  book: PlayerBook | null;
  positions: Record<string, SavedAudioPosition>;
  trackIndex: number;
  track: AudioTrack | null;
  status: AudioEngineStatus;
  playing: boolean;
  buffering: boolean;
  currentTime: number;
  duration: number;
  speed: number;
  sleepMode: SleepTimerMode;
  sleepRemaining: number | null;
  error: string | null;
  playBook: (book: Book, trackIndex?: number) => void;
  playTrack: (index: number) => void;
  toggle: () => void;
  next: () => void;
  prev: () => void;
  seek: (time: number) => void;
  skip: (delta: number) => void;
  setSpeed: (speed: number) => void;
  setSleepTimer: (mode: SleepTimerMode) => void;
  close: () => void;
  openExternal: () => void;
  retry: () => void;
}

const AudioPlayerContext = createContext<AudioPlayerContextValue | null>(null);

export function fmtAudioTime(value: number | null | undefined): string {
  const seconds = Number.isFinite(Number(value)) ? Math.max(0, Math.floor(Number(value))) : 0;
  const h = Math.floor(seconds / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  const s = seconds % 60;
  const mm = h > 0 ? String(m).padStart(2, '0') : String(m);
  const ss = String(s).padStart(2, '0');
  return h > 0 ? h + ':' + mm + ':' + ss : mm + ':' + ss;
}

export function audioTrackTitle(track: AudioTrack | null | undefined, index: number): string {
  if (!track) return 'Глава ' + (index + 1);
  return track.title || cleanFileName(track.file_name) || 'Глава ' + (index + 1);
}

function readPositions(): Record<string, SavedAudioPosition> {
  try {
    const raw = window.localStorage.getItem(POSITIONS_KEY);
    const parsed = raw ? JSON.parse(raw) : null;
    if (!parsed || typeof parsed !== 'object') return {};
    const out: Record<string, SavedAudioPosition> = {};
    for (const [key, value] of Object.entries(parsed as Record<string, unknown>)) {
      if (!value || typeof value !== 'object') continue;
      const item = value as Partial<SavedAudioPosition>;
      const track = Math.max(0, Math.floor(Number(item.track) || 0));
      const time = Math.max(0, Number(item.time) || 0);
      const duration = Math.max(0, Number(item.duration) || 0);
      if (Number.isFinite(track) && Number.isFinite(time)) {
        out[key] = {
          track,
          time,
          duration: Number.isFinite(duration) ? duration : 0,
          updatedAt: Number(item.updatedAt) || 0,
        };
      }
    }
    return out;
  } catch {
    return {};
  }
}

function readSavedPosition(bookId: number): SavedAudioPosition | null {
  const saved = readPositions()[String(bookId)];
  return saved && (saved.track > 0 || saved.time > 1.5) ? saved : null;
}

function writeSavedPosition(
  bookId: number,
  track: number,
  time: number,
  duration = 0,
): Record<string, SavedAudioPosition> {
  const map = readPositions();
  const key = String(bookId);
  const trackIndex = Math.max(0, Math.floor(track));
  const existing = map[key];
  const nextDuration =
    duration > 0
      ? Math.round(duration * 10) / 10
      : existing && existing.track === trackIndex
        ? existing.duration || 0
        : 0;
  map[key] = {
    track: trackIndex,
    time: Math.max(0, Math.round(time * 10) / 10),
    duration: nextDuration,
    updatedAt: Date.now(),
  };
  try {
    window.localStorage.setItem(POSITIONS_KEY, JSON.stringify(map));
  } catch {
    // localStorage may be unavailable in private mode; position persistence is optional.
  }
  return map;
}

function clearSavedPosition(bookId: number): Record<string, SavedAudioPosition> {
  const map = readPositions();
  delete map[String(bookId)];
  try {
    window.localStorage.setItem(POSITIONS_KEY, JSON.stringify(map));
  } catch {
    // ignore
  }
  return map;
}

/**
 * Returns the saved position for a shelf/catalog card: chapter, time and a
 * listening percentage estimated from chapter sizes and the remembered
 * duration of the current chapter.
 */
export function getSavedAudioProgress(
  saved: SavedAudioPosition | undefined | null,
  tracks: AudioTrack[],
): SavedAudioProgress | null {
  if (!saved || !tracks.length) return null;
  if (saved.track <= 0 && saved.time <= 1.5) return null;
  if (!Number.isFinite(saved.track) || !Number.isFinite(saved.time)) return null;
  const trackIndex = Math.max(0, Math.min(tracks.length - 1, Math.floor(saved.track)));
  const time = Math.max(0, saved.time);
  const duration = Math.max(0, Number(saved.duration) || 0);
  const fraction = duration > 0 ? Math.min(1, Math.max(0, time / duration)) : 0;
  const sizes = tracks.map((track) => Math.max(0, Number(track.size) || 0));
  const totalSize = sizes.reduce((sum, value) => sum + value, 0);
  let ratio: number;
  if (totalSize > 0) {
    let before = 0;
    for (let index = 0; index < trackIndex; index++) before += sizes[index];
    ratio = (before + sizes[trackIndex] * fraction) / totalSize;
  } else {
    ratio = (trackIndex + fraction) / tracks.length;
  }
  const percent = Math.round(Math.min(1, Math.max(0, ratio)) * 100);
  return {saved: {...saved, track: trackIndex, time, duration}, trackIndex, time, duration, percent};
}

function readSavedSpeed(): number {
  try {
    const raw = Number(window.localStorage.getItem(SPEED_KEY));
    if (Number.isFinite(raw) && raw >= 0.5 && raw <= 3) return raw;
  } catch {
    // ignore
  }
  return 1;
}

function trackStreamURL(bookId: number, index: number, ext: string): string {
  const normalized = normalizeAudioExt(ext) || 'mp3';
  return assetURL('/api/books/' + bookId + '/audio/' + index + '/stream.' + normalized);
}

function bookCoverArtwork(bookId: number): string {
  return assetURL('/api/books/' + bookId + '/cover');
}

export function AudioPlayerProvider({children}: {children: React.ReactNode}) {
  const {toast, openPlaylistUrl, prefs} = useApp();
  const [book, setBook] = useState<PlayerBook | null>(null);
  const [trackIndex, setTrackIndex] = useState(0);
  const [status, setStatus] = useState<AudioEngineStatus>('idle');
  const [currentTime, setCurrentTime] = useState(0);
  const [duration, setDuration] = useState(0);
  const [speed, setSpeedState] = useState<number>(() => readSavedSpeed());
  const [sleepMode, setSleepModeState] = useState<SleepTimerMode>('off');
  const [sleepRemaining, setSleepRemaining] = useState<number | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [positions, setPositions] = useState<Record<string, SavedAudioPosition>>(() => readPositions());

  const engineRef = useRef<AudioPlaybackEngine | null>(null);
  if (!engineRef.current && typeof window !== 'undefined') {
    engineRef.current = new AudioPlaybackEngine();
  }
  const bookRef = useRef<PlayerBook | null>(null);
  const trackIndexRef = useRef(0);
  const statusRef = useRef<AudioEngineStatus>('idle');
  const currentTimeRef = useRef(0);
  const durationRef = useRef(0);
  const speedRef = useRef(speed);
  const sleepModeRef = useRef<SleepTimerMode>('off');
  const sleepEndsAtRef = useRef<number | null>(null);
  const lastSaveRef = useRef(0);
  const lastNativePushRef = useRef(0);
  const retryRef = useRef<{attempts: number; timer: number}>({attempts: 0, timer: 0});
  const actionsRef = useRef<{
    toggle: () => void;
    play: () => void;
    pause: () => void;
    next: () => void;
    prev: () => void;
    seek: (time: number) => void;
    skip: (delta: number) => void;
    close: () => void;
  }>({
    toggle: () => {},
    play: () => {},
    pause: () => {},
    next: () => {},
    prev: () => {},
    seek: () => {},
    skip: () => {},
    close: () => {},
  });

  const setEngineStatus = useCallback((next: AudioEngineStatus) => {
    statusRef.current = next;
    setStatus(next);
  }, []);

  const saveCurrentPosition = useCallback(
    (bookId?: number, track?: number, time?: number, durationOverride?: number) => {
      const activeBook = bookRef.current;
      const id = bookId ?? activeBook?.id;
      if (!id) return;
      const map = writeSavedPosition(
        id,
        track ?? trackIndexRef.current,
        time ?? currentTimeRef.current,
        durationOverride ?? durationRef.current,
      );
      setPositions(map);
      lastSaveRef.current = Date.now();
    },
    [],
  );

  const clearPositionState = useCallback((bookId: number) => {
    setPositions(clearSavedPosition(bookId));
  }, []);

  const pushNativeAudioSession = useCallback((force = false) => {
    const api = bridge();
    if (!api || typeof api.updateAudioSession !== 'function') return;
    const now = Date.now();
    if (!force && now - lastNativePushRef.current < 900) return;
    lastNativePushRef.current = now;
    const activeBook = bookRef.current;
    if (!activeBook) {
      try {
        api.updateAudioSession('', '', '', false, false, 0, 0, speedRef.current, false, false);
      } catch (err) {
        console.error(err);
      }
      return;
    }
    const idx = trackIndexRef.current;
    const track = activeBook.tracks[idx];
    const playing =
      statusRef.current === 'playing' || statusRef.current === 'buffering' || statusRef.current === 'loading';
    try {
      api.updateAudioSession(
        activeBook.title,
        activeBook.authors,
        audioTrackTitle(track, idx),
        playing,
        true,
        Math.round(currentTimeRef.current * 1000),
        Math.round(durationRef.current * 1000),
        speedRef.current,
        idx > 0,
        idx < activeBook.tracks.length - 1,
      );
    } catch (err) {
      console.error(err);
    }
  }, []);

  const loadTrack = useCallback(
    (bookData: PlayerBook, index: number, startTime: number, autoplay: boolean) => {
      const engine = engineRef.current;
      if (!engine || !bookData.tracks.length) return;
      const safeIndex = Math.max(0, Math.min(bookData.tracks.length - 1, index));
      const track = bookData.tracks[safeIndex];
      if (!track) return;
      const ext = normalizeAudioExt(track.ext);
      window.clearTimeout(retryRef.current.timer);
      retryRef.current.attempts = 0;
      setError(null);
      setCurrentTime(startTime);
      currentTimeRef.current = startTime;
      setDuration(0);
      durationRef.current = 0;
      trackIndexRef.current = safeIndex;
      setTrackIndex(safeIndex);
      if (!isAudioFormatSupported(ext)) {
        engine.stop();
        setEngineStatus('error');
        setError(
          'Формат ' +
            (ext ? ext.toUpperCase() : 'аудио') +
            ' не поддерживается встроенным плеером на этом устройстве',
        );
        pushNativeAudioSession(true);
        return;
      }
      saveCurrentPosition(bookData.id, safeIndex, startTime);
      const url = trackStreamURL(bookData.id, safeIndex, ext);
      engine.load(url, {startTime, autoplay, rate: speedRef.current});
      pushNativeAudioSession(true);
    },
    [pushNativeAudioSession, saveCurrentPosition, setEngineStatus],
  );

  const retry = useCallback(() => {
    const activeBook = bookRef.current;
    const engine = engineRef.current;
    if (!activeBook || !engine) return;
    const idx = trackIndexRef.current;
    const track = activeBook.tracks[idx];
    if (!track) return;
    const ext = normalizeAudioExt(track.ext);
    if (!isAudioFormatSupported(ext)) return;
    window.clearTimeout(retryRef.current.timer);
    retryRef.current.attempts = 0;
    setError(null);
    setEngineStatus('loading');
    engine.load(trackStreamURL(activeBook.id, idx, ext), {
      startTime: currentTimeRef.current,
      autoplay: true,
      rate: speedRef.current,
    });
    pushNativeAudioSession(true);
  }, [pushNativeAudioSession, setEngineStatus]);

  const handleEnded = useCallback(() => {
    const activeBook = bookRef.current;
    if (!activeBook) return;
    const idx = trackIndexRef.current;
    if (sleepModeRef.current === 'chapter') {
      sleepModeRef.current = 'off';
      setSleepModeState('off');
      setSleepRemaining(null);
      sleepEndsAtRef.current = null;
      toast('Таймер сна: глава завершена', 'info', 3000);
      if (idx + 1 < activeBook.tracks.length) {
        // Keep the next chapter ready but paused; pressing play continues
        // from the next chapter rather than replaying the finished one.
        loadTrack(activeBook, idx + 1, 0, false);
      } else {
        clearPositionState(activeBook.id);
        const engine = engineRef.current;
        if (engine) engine.seek(0);
        setCurrentTime(0);
        currentTimeRef.current = 0;
        pushNativeAudioSession(true);
      }
      return;
    }
    if (idx + 1 < activeBook.tracks.length) {
      loadTrack(activeBook, idx + 1, 0, true);
      return;
    }
    // The whole book is finished: reset the saved position so the next
    // "Слушать" starts from the beginning.
    clearPositionState(activeBook.id);
    const engine = engineRef.current;
    if (engine) engine.seek(0);
    setCurrentTime(0);
    currentTimeRef.current = 0;
    pushNativeAudioSession(true);
  }, [clearPositionState, loadTrack, pushNativeAudioSession, toast]);

  const handleEngineError = useCallback(
    (message: string) => {
      const activeBook = bookRef.current;
      const engine = engineRef.current;
      if (!activeBook || !engine) return;
      const idx = trackIndexRef.current;
      const track = activeBook.tracks[idx];
      if (!track) return;
      if (retryRef.current.attempts < 1) {
        retryRef.current.attempts += 1;
        const attemptTime = currentTimeRef.current;
        setError(null);
        setEngineStatus('buffering');
        window.clearTimeout(retryRef.current.timer);
        retryRef.current.timer = window.setTimeout(() => {
          const stillBook = bookRef.current;
          const stillEngine = engineRef.current;
          if (!stillBook || !stillEngine) return;
          const currentIdx = trackIndexRef.current;
          const currentTrack = stillBook.tracks[currentIdx];
          if (!currentTrack) return;
          const ext = normalizeAudioExt(currentTrack.ext);
          if (!isAudioFormatSupported(ext)) return;
          stillEngine.load(trackStreamURL(stillBook.id, currentIdx, ext), {
            startTime: attemptTime,
            autoplay: true,
            rate: speedRef.current,
          });
          pushNativeAudioSession(true);
        }, 1200);
        return;
      }
      setError(message);
      setEngineStatus('error');
      pushNativeAudioSession(true);
    },
    [pushNativeAudioSession, setEngineStatus],
  );

  const handleTime = useCallback(
    (time: number) => {
      currentTimeRef.current = time;
      setCurrentTime(time);
      const activeBook = bookRef.current;
      if (activeBook) {
        const now = Date.now();
        if (now - lastSaveRef.current >= 2000) {
          setPositions(
            writeSavedPosition(activeBook.id, trackIndexRef.current, time, durationRef.current),
          );
          lastSaveRef.current = now;
        }
      }
      if (Date.now() - lastNativePushRef.current >= 900) pushNativeAudioSession();
    },
    [pushNativeAudioSession],
  );

  const handleDuration = useCallback((value: number) => {
    durationRef.current = value;
    setDuration(value);
  }, []);

  const handleStatus = useCallback(
    (next: AudioEngineStatus) => {
      statusRef.current = next;
      setStatus(next);
      if (next === 'playing') {
        retryRef.current.attempts = 0;
        setError(null);
        saveCurrentPosition();
      } else if (next === 'paused') {
        saveCurrentPosition();
      }
      pushNativeAudioSession(true);
    },
    [pushNativeAudioSession, saveCurrentPosition],
  );

  useEffect(() => {
    const engine = engineRef.current;
    if (!engine) return;
    engine.setHandlers({
      onStatus: handleStatus,
      onTime: handleTime,
      onDuration: handleDuration,
      onEnded: handleEnded,
      onError: handleEngineError,
    });
    return () => {
      engine.setHandlers({});
    };
  }, [handleDuration, handleEnded, handleEngineError, handleStatus, handleTime]);

  useEffect(() => {
    const active = Boolean(book);
    document.body.classList.toggle('bt-has-audio-player', active);
    return () => {
      document.body.classList.remove('bt-has-audio-player');
    };
  }, [book]);

  // Sleep timer countdown.
  useEffect(() => {
    if (sleepMode === 'off' || sleepMode === 'chapter') {
      setSleepRemaining(null);
      return;
    }
    const endsAt = sleepEndsAtRef.current;
    if (!endsAt) return;
    const tick = () => {
      const left = Math.max(0, Math.ceil((endsAt - Date.now()) / 1000));
      setSleepRemaining(left);
      if (left <= 0) {
        engineRef.current?.pause();
        sleepModeRef.current = 'off';
        sleepEndsAtRef.current = null;
        setSleepModeState('off');
        toast('Таймер сна: воспроизведение приостановлено', 'info', 3000);
      }
    };
    tick();
    const timer = window.setInterval(tick, 1000);
    return () => window.clearInterval(timer);
  }, [sleepMode, toast]);

  // Persist position on page hide/unload.
  useEffect(() => {
    const onHide = () => {
      if (bookRef.current) saveCurrentPosition();
    };
    window.addEventListener('pagehide', onHide);
    window.addEventListener('beforeunload', onHide);
    return () => {
      window.removeEventListener('pagehide', onHide);
      window.removeEventListener('beforeunload', onHide);
    };
  }, [saveCurrentPosition]);

  // Cleanup on provider unmount.
  useEffect(() => {
    return () => {
      window.clearTimeout(retryRef.current.timer);
      engineRef.current?.destroy();
      document.body.classList.remove('bt-has-audio-player');
      const api = bridge();
      if (api && typeof api.updateAudioSession === 'function') {
        try {
          api.updateAudioSession('', '', '', false, false, 0, 0, 1, false, false);
        } catch {
          // ignore
        }
      }
    };
  }, []);

  // Native Android MediaSession/notification keepalive while playing.
  useEffect(() => {
    if (!book) return;
    pushNativeAudioSession(true);
    if (status !== 'playing' && status !== 'buffering') return;
    const timer = window.setInterval(() => pushNativeAudioSession(true), 1000);
    return () => window.clearInterval(timer);
  }, [book, status, trackIndex, pushNativeAudioSession]);

  const playBook = useCallback(
    (sourceBook: Book, startIndex?: number) => {
      if (audioPlayerPreference(prefs) !== AUDIO_PLAYER_BUILTIN) {
        const start =
          startIndex === undefined || startIndex === null
            ? undefined
            : Math.max(0, Math.floor(startIndex));
        const sourceId = start === undefined ? bookSourceForExt(sourceBook, 'audio') : undefined;
        openPlaylistUrl(sourceBook.id, sourceId, start);
        return;
      }
      const tracks = (sourceBook.tracks || []).slice();
      if (!tracks.length) {
        toast('В аудиокниге нет дорожек', 'danger', 4000);
        return;
      }
      const engine = engineRef.current;
      if (!engine) return;
      const playerBook: PlayerBook = {
        id: sourceBook.id,
        title: sourceBook.title || sourceBook.file_name || 'Без названия',
        authors: authorNames(sourceBook.authors).join(', ') || 'Автор не указан',
        tracks,
      };
      const current = bookRef.current;
      if (current && current.id === playerBook.id) {
        // Keep live track metadata fresh (e.g. tracks loaded after a shelf refresh).
        bookRef.current = {...current, tracks: playerBook.tracks, title: playerBook.title, authors: playerBook.authors};
        setBook(bookRef.current);
        if (startIndex !== undefined && startIndex !== null) {
          const idx = Math.max(0, Math.min(tracks.length - 1, Math.floor(startIndex)));
          if (
            idx === trackIndexRef.current &&
            statusRef.current !== 'idle' &&
            statusRef.current !== 'error'
          ) {
            engine.seek(0);
            setCurrentTime(0);
            currentTimeRef.current = 0;
            engine.play();
            return;
          }
          loadTrack(bookRef.current, idx, 0, true);
          return;
        }
        if (statusRef.current === 'error') {
          retry();
          return;
        }
        engine.play();
        return;
      }

      if (current) saveCurrentPosition(current.id);
      let index = 0;
      let startTime = 0;
      let resumed = false;
      if (startIndex !== undefined && startIndex !== null) {
        index = Math.max(0, Math.min(tracks.length - 1, Math.floor(startIndex)));
      } else {
        const saved = readSavedPosition(playerBook.id);
        if (saved && saved.track >= 0 && saved.track < tracks.length) {
          index = saved.track;
          startTime = Math.max(0, saved.time);
          resumed = startTime > 1.5 || index > 0;
        }
      }
      bookRef.current = playerBook;
      setBook(playerBook);
      setError(null);
      loadTrack(playerBook, index, startTime, true);
      if (resumed) {
        toast(
          'Продолжаем: глава ' + (index + 1) + ', ' + fmtAudioTime(startTime),
          'info',
          3000,
        );
      }
    },
    [loadTrack, openPlaylistUrl, prefs, retry, saveCurrentPosition, toast],
  );

  const toggle = useCallback(() => {
    const activeBook = bookRef.current;
    const engine = engineRef.current;
    if (!activeBook || !engine) return;
    if (statusRef.current === 'error') {
      retry();
      return;
    }
    engine.toggle();
  }, [retry]);

  const next = useCallback(() => {
    const activeBook = bookRef.current;
    if (!activeBook) return;
    const idx = trackIndexRef.current;
    if (idx + 1 < activeBook.tracks.length) {
      loadTrack(activeBook, idx + 1, 0, true);
    }
  }, [loadTrack]);

  const seekTo = useCallback((time: number) => {
    const engine = engineRef.current;
    if (!engine) return;
    const durationValue = durationRef.current;
    const target = Math.max(0, durationValue > 0 ? Math.min(time, durationValue) : time);
    engine.seek(target);
    currentTimeRef.current = target;
    setCurrentTime(target);
    if (bookRef.current) {
      saveCurrentPosition(bookRef.current.id, trackIndexRef.current, target);
    }
    pushNativeAudioSession(true);
  }, [pushNativeAudioSession, saveCurrentPosition]);

  const playTrack = useCallback(
    (index: number) => {
      const activeBook = bookRef.current;
      const engine = engineRef.current;
      if (!activeBook || !engine) return;
      const idx = Math.max(0, Math.min(activeBook.tracks.length - 1, Math.floor(index) || 0));
      if (idx === trackIndexRef.current && statusRef.current !== 'idle' && statusRef.current !== 'error') {
        seekTo(0);
        engine.play();
        return;
      }
      loadTrack(activeBook, idx, 0, true);
    },
    [loadTrack, seekTo],
  );

  const prev = useCallback(() => {
    const activeBook = bookRef.current;
    const engine = engineRef.current;
    if (!activeBook || !engine) return;
    if (currentTimeRef.current > 3) {
      seekTo(0);
      return;
    }
    const idx = trackIndexRef.current;
    if (idx > 0) {
      loadTrack(activeBook, idx - 1, 0, true);
    } else {
      seekTo(0);
    }
  }, [loadTrack, seekTo]);

  const skip = useCallback(
    (delta: number) => {
      const engine = engineRef.current;
      if (!engine) return;
      const base = currentTimeRef.current;
      const durationValue = durationRef.current;
      let target = base + delta;
      if (target < 0) target = 0;
      if (durationValue > 0 && target > durationValue) target = durationValue;
      seekTo(target);
    },
    [seekTo],
  );

  const setSpeed = useCallback((value: number) => {
    const nextSpeed = Math.min(3, Math.max(0.5, Number(value) || 1));
    speedRef.current = nextSpeed;
    setSpeedState(nextSpeed);
    engineRef.current?.setRate(nextSpeed);
    try {
      window.localStorage.setItem(SPEED_KEY, String(nextSpeed));
    } catch {
      // ignore
    }
    pushNativeAudioSession(true);
  }, [pushNativeAudioSession]);

  const setSleepTimer = useCallback(
    (mode: SleepTimerMode) => {
      sleepModeRef.current = mode;
      setSleepModeState(mode);
      if (mode === 'off' || mode === 'chapter') {
        sleepEndsAtRef.current = null;
        setSleepRemaining(null);
        return;
      }
      const minutes = Number(mode);
      if (!Number.isFinite(minutes) || minutes <= 0) return;
      const endsAt = Date.now() + minutes * 60 * 1000;
      sleepEndsAtRef.current = endsAt;
      setSleepRemaining(minutes * 60);
      toast('Таймер сна: ' + minutes + ' мин', 'info', 2500);
    },
    [toast],
  );

  const close = useCallback(() => {
    if (bookRef.current) {
      saveCurrentPosition(bookRef.current.id);
    }
    window.clearTimeout(retryRef.current.timer);
    engineRef.current?.stop();
    bookRef.current = null;
    setBook(null);
    setTrackIndex(0);
    trackIndexRef.current = 0;
    currentTimeRef.current = 0;
    durationRef.current = 0;
    setCurrentTime(0);
    setDuration(0);
    setError(null);
    setEngineStatus('idle');
    sleepModeRef.current = 'off';
    sleepEndsAtRef.current = null;
    setSleepModeState('off');
    setSleepRemaining(null);
    pushNativeAudioSession(true);
  }, [pushNativeAudioSession, saveCurrentPosition, setEngineStatus]);

  const openExternal = useCallback(() => {
    const activeBook = bookRef.current;
    if (!activeBook) return;
    openPlaylistUrl(activeBook.id, undefined, trackIndexRef.current);
  }, [openPlaylistUrl]);

  const playOnly = useCallback(() => {
    if (!bookRef.current) return;
    if (statusRef.current === 'error') {
      retry();
      return;
    }
    engineRef.current?.play();
  }, [retry]);

  const pauseOnly = useCallback(() => {
    engineRef.current?.pause();
  }, []);

  actionsRef.current = {
    toggle,
    play: playOnly,
    pause: pauseOnly,
    next,
    prev,
    seek: seekTo,
    skip,
    close,
  };

  // Web MediaSession (Chrome/Edge/WebView where available).
  useEffect(() => {
    if (typeof navigator === 'undefined' || !('mediaSession' in navigator)) return;
    const ms = navigator.mediaSession;
    const register = (action: MediaSessionAction, handler: MediaSessionActionHandler | null) => {
      try {
        ms.setActionHandler(action, handler);
      } catch {
        // Some actions are not supported by a given browser.
      }
    };
    register('play', () => actionsRef.current.play());
    register('pause', () => actionsRef.current.pause());
    register('stop', () => actionsRef.current.close());
    register('previoustrack', () => actionsRef.current.prev());
    register('nexttrack', () => actionsRef.current.next());
    register('seekbackward', (details) => {
      actionsRef.current.skip(-(Math.abs(details.seekOffset || 0) || 15));
    });
    register('seekforward', (details) => {
      actionsRef.current.skip(Math.abs(details.seekOffset || 0) || 30);
    });
    register('seekto', (details) => {
      if (typeof details.seekTime === 'number') actionsRef.current.seek(details.seekTime);
    });
    return () => {
      register('play', null);
      register('pause', null);
      register('stop', null);
      register('previoustrack', null);
      register('nexttrack', null);
      register('seekbackward', null);
      register('seekforward', null);
      register('seekto', null);
      try {
        ms.metadata = null;
        ms.playbackState = 'none';
      } catch {
        // ignore
      }
    };
  }, []);

  useEffect(() => {
    if (typeof navigator === 'undefined' || !('mediaSession' in navigator)) return;
    const ms = navigator.mediaSession;
    if (!book) {
      try {
        ms.metadata = null;
        ms.playbackState = 'none';
      } catch {
        // ignore
      }
      return;
    }
    const track = book.tracks[trackIndex] || null;
    try {
      ms.metadata = new MediaMetadata({
        title: audioTrackTitle(track, trackIndex),
        artist: book.authors,
        album: book.title,
        artwork: [{src: bookCoverArtwork(book.id), sizes: '512x512', type: 'image/jpeg'}],
      });
    } catch {
      // MediaMetadata may be unavailable in older WebViews.
    }
    try {
      const playing = status === 'playing' || status === 'buffering' || status === 'loading';
      ms.playbackState = playing ? 'playing' : status === 'idle' ? 'none' : 'paused';
    } catch {
      // ignore
    }
  }, [book, trackIndex, status]);

  useEffect(() => {
    if (typeof navigator === 'undefined' || !('mediaSession' in navigator)) return;
    const ms = navigator.mediaSession;
    if (!book || duration <= 0) return;
    try {
      if (typeof ms.setPositionState === 'function') {
        const position = Math.min(Math.max(0, currentTime), duration);
        ms.setPositionState({
          duration,
          playbackRate: speed,
          position,
        });
      }
    } catch {
      // Some browsers reject position state for live/unseekable streams.
    }
  }, [book, currentTime, duration, speed]);

  // Native Android MediaSession/notification commands.
  useEffect(() => {
    const handler = (command: string) => {
      if (typeof command !== 'string') return;
      if (command === 'play') actionsRef.current.play();
      else if (command === 'pause') actionsRef.current.pause();
      else if (command === 'toggle') actionsRef.current.toggle();
      else if (command === 'next') actionsRef.current.next();
      else if (command === 'prev') actionsRef.current.prev();
      else if (command === 'stop') actionsRef.current.close();
      else if (command.startsWith('seek:')) {
        const ms = Number(command.slice(5));
        if (Number.isFinite(ms)) actionsRef.current.seek(ms / 1000);
      } else if (command.startsWith('skip:')) {
        const sec = Number(command.slice(5));
        if (Number.isFinite(sec)) actionsRef.current.skip(sec);
      }
    };
    const host = window as typeof window & {__btAudioCommand?: (command: string) => void};
    host.__btAudioCommand = handler;
    return () => {
      if (host.__btAudioCommand === handler) delete host.__btAudioCommand;
    };
  }, []);

  const value = useMemo<AudioPlayerContextValue>(() => {
    const activeBook = book;
    const currentTrack = activeBook ? activeBook.tracks[trackIndex] || null : null;
    return {
      book: activeBook,
      positions,
      trackIndex,
      track: currentTrack,
      status,
      playing: status === 'playing' || status === 'buffering' || status === 'loading',
      buffering: status === 'buffering' || status === 'loading',
      currentTime,
      duration,
      speed,
      sleepMode,
      sleepRemaining,
      error,
      playBook,
      playTrack,
      toggle,
      next,
      prev,
      seek: seekTo,
      skip,
      setSpeed,
      setSleepTimer,
      close,
      openExternal,
      retry,
    };
  }, [
    book,
    positions,
    trackIndex,
    status,
    currentTime,
    duration,
    speed,
    sleepMode,
    sleepRemaining,
    error,
    playBook,
    playTrack,
    toggle,
    next,
    prev,
    seekTo,
    skip,
    setSpeed,
    setSleepTimer,
    close,
    openExternal,
    retry,
  ]);

  return <AudioPlayerContext.Provider value={value}>{children}</AudioPlayerContext.Provider>;
}

export function useAudioPlayer(): AudioPlayerContextValue {
  const ctx = useContext(AudioPlayerContext);
  if (!ctx) throw new Error('useAudioPlayer must be used within AudioPlayerProvider');
  return ctx;
}

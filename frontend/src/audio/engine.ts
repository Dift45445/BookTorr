/**
 * Lightweight audiobook playback engine on top of the native HTMLAudioElement.
 *
 * The browser / Android WebView decodes audio natively, so BookTorr does not
 * need a bundled decoder or a heavy JS audio library. All formats indexed by
 * BookTorr (mp3, m4b, m4a, ogg, opus, flac) are delegated to the platform
 * codecs; unsupported codecs are reported to the UI which can fall back to an
 * external player.
 */

export type AudioEngineStatus = 'idle' | 'loading' | 'playing' | 'paused' | 'buffering' | 'error';

export interface AudioEngineHandlers {
  onStatus?: (status: AudioEngineStatus) => void;
  onTime?: (time: number) => void;
  onDuration?: (duration: number) => void;
  onEnded?: () => void;
  onError?: (message: string) => void;
}

export const AUDIO_FORMAT_MIME: Record<string, string[]> = {
  mp3: ['audio/mpeg'],
  m4b: ['audio/mp4; codecs="mp4a.40.2"', 'audio/mp4'],
  m4a: ['audio/mp4; codecs="mp4a.40.2"', 'audio/mp4'],
  ogg: ['audio/ogg; codecs="vorbis"', 'audio/ogg; codecs="opus"', 'audio/ogg'],
  opus: ['audio/ogg; codecs="opus"', 'audio/ogg'],
  flac: ['audio/flac', 'audio/x-flac'],
};

let probeAudio: HTMLAudioElement | null = null;

export function normalizeAudioExt(ext: string): string {
  return String(ext || '').trim().toLowerCase().replace(/^\./, '');
}

/**
 * Checks whether the current WebView/browser can decode this audiobook
 * container/codec via its native <audio> implementation.
 */
export function isAudioFormatSupported(ext: string): boolean {
  if (typeof document === 'undefined') return true;
  const normalized = normalizeAudioExt(ext);
  const mimes = AUDIO_FORMAT_MIME[normalized];
  // Unknown extensions are left to the browser: it may still play them by
  // Content-Type sniffing, and the error event will surface a clear message.
  if (!mimes) return true;
  if (!probeAudio) {
    try {
      probeAudio = new Audio();
    } catch {
      return true;
    }
  }
  return mimes.some((mime) => {
    try {
      return probeAudio!.canPlayType(mime) !== '';
    } catch {
      return false;
    }
  });
}

export function audioErrorMessage(error: MediaError | null | undefined): string {
  switch (error?.code) {
    case 1:
      return 'Загрузка аудио прервана';
    case 2:
      return 'Ошибка сети при загрузке аудио';
    case 3:
      return 'Не удалось декодировать аудио';
    case 4:
      return 'Формат или источник аудио не поддерживается';
    default:
      return 'Не удалось воспроизвести аудио';
  }
}

export class AudioPlaybackEngine {
  private readonly audio: HTMLAudioElement;
  private handlers: AudioEngineHandlers = {};
  private pendingStart = 0;
  private pendingAutoplay = false;
  private currentSrc = '';
  private status: AudioEngineStatus = 'idle';

  constructor() {
    this.audio = new Audio();
    this.audio.preload = 'auto';
    // Keep the narrator's pitch when changing playback speed.
    const pitchable = this.audio as HTMLAudioElement & {
      preservesPitch?: boolean;
      webkitPreservesPitch?: boolean;
      mozPreservesPitch?: boolean;
    };
    pitchable.preservesPitch = true;
    pitchable.webkitPreservesPitch = true;
    pitchable.mozPreservesPitch = true;
    this.bindEvents();
  }

  setHandlers(handlers: AudioEngineHandlers): void {
    this.handlers = handlers;
  }

  getStatus(): AudioEngineStatus {
    return this.status;
  }

  private setStatus(status: AudioEngineStatus): void {
    if (this.status === status) return;
    this.status = status;
    this.handlers.onStatus?.(status);
  }

  private bindEvents(): void {
    const a = this.audio;
    a.addEventListener('loadstart', () => {
      if (this.currentSrc) this.setStatus('loading');
    });
    a.addEventListener('loadedmetadata', () => {
      const duration = this.finiteDuration();
      this.handlers.onDuration?.(duration);
      if (this.pendingStart > 0) {
        const start = duration > 0 ? Math.min(this.pendingStart, Math.max(0, duration - 0.5)) : this.pendingStart;
        this.pendingStart = 0;
        if (start > 0) {
          try {
            a.currentTime = start;
          } catch {
            // Ignore: some streams are not seekable until buffered; the
            // native player will continue from the beginning in that case.
          }
        }
      }
      if (this.pendingAutoplay) {
        this.pendingAutoplay = false;
        void this.play();
      } else if (this.status === 'loading') {
        this.setStatus('paused');
      }
    });
    a.addEventListener('durationchange', () => {
      this.handlers.onDuration?.(this.finiteDuration());
    });
    a.addEventListener('timeupdate', () => {
      if (Number.isFinite(a.currentTime)) this.handlers.onTime?.(a.currentTime);
    });
    a.addEventListener('playing', () => {
      this.setStatus('playing');
      this.handlers.onTime?.(a.currentTime);
    });
    a.addEventListener('canplay', () => {
      if (!a.paused && this.status === 'buffering') this.setStatus('playing');
    });
    a.addEventListener('waiting', () => {
      if (!a.paused) this.setStatus('buffering');
    });
    a.addEventListener('stalled', () => {
      if (!a.paused) this.setStatus('buffering');
    });
    a.addEventListener('pause', () => {
      if (this.status === 'playing' || this.status === 'buffering' || this.status === 'loading') {
        if (a.ended) return;
        this.setStatus('paused');
      }
    });
    a.addEventListener('play', () => {
      if (this.status !== 'playing') this.setStatus('buffering');
    });
    a.addEventListener('ended', () => {
      this.setStatus('paused');
      this.handlers.onEnded?.();
    });
    a.addEventListener('error', () => {
      if (!this.currentSrc) return;
      this.pendingAutoplay = false;
      this.setStatus('error');
      this.handlers.onError?.(audioErrorMessage(a.error));
    });
  }

  private finiteDuration(): number {
    const d = this.audio.duration;
    return Number.isFinite(d) && d > 0 ? d : 0;
  }

  /**
   * Loads a track URL and optionally starts playing at startTime seconds.
   */
  load(
    url: string,
    options: {startTime?: number; autoplay?: boolean; rate?: number} = {},
  ): void {
    const a = this.audio;
    this.currentSrc = url;
    this.pendingStart = Math.max(0, Number(options.startTime) || 0);
    this.pendingAutoplay = options.autoplay !== false;
    if (options.rate) this.setRate(options.rate);
    a.pause();
    a.src = url;
    this.setStatus('loading');
    a.load();
  }

  play(): void {
    if (!this.currentSrc) return;
    try {
      const result = this.audio.play();
      if (result && typeof result.catch === 'function') {
        void result.catch((err: unknown) => {
          const name = err && typeof err === 'object' && 'name' in err ? String((err as {name?: string}).name) : '';
          if (name === 'AbortError') return;
          if (name === 'NotAllowedError') {
            this.setStatus('paused');
            this.handlers.onError?.('Браузер заблокировал автозапуск — нажмите «Играть»');
            return;
          }
          if (this.currentSrc) {
            this.setStatus('error');
            this.handlers.onError?.(audioErrorMessage(this.audio.error));
          }
        });
      }
    } catch {
      this.setStatus('error');
      this.handlers.onError?.('Не удалось запустить воспроизведение');
    }
  }

  pause(): void {
    this.audio.pause();
  }

  toggle(): void {
    if (this.audio.paused) this.play();
    else this.pause();
  }

  seek(time: number): void {
    const target = Math.max(0, Number(time) || 0);
    if (this.audio.readyState >= 1) {
      const duration = this.finiteDuration();
      this.audio.currentTime = duration > 0 ? Math.min(target, duration) : target;
    } else {
      this.pendingStart = target;
    }
  }

  skip(delta: number): void {
    const duration = this.finiteDuration();
    const base = Number.isFinite(this.audio.currentTime) ? this.audio.currentTime : 0;
    let target = base + delta;
    if (target < 0) target = 0;
    if (duration > 0 && target > duration) target = duration;
    this.seek(target);
  }

  setRate(rate: number): void {
    const next = Math.min(3, Math.max(0.5, Number(rate) || 1));
    this.audio.defaultPlaybackRate = next;
    this.audio.playbackRate = next;
  }

  getCurrentTime(): number {
    const t = this.audio.currentTime;
    return Number.isFinite(t) ? t : 0;
  }

  getDuration(): number {
    return this.finiteDuration();
  }

  isPaused(): boolean {
    return this.audio.paused;
  }

  /** Stops playback and releases the network stream. */
  stop(): void {
    const a = this.audio;
    this.currentSrc = '';
    this.pendingStart = 0;
    this.pendingAutoplay = false;
    try {
      a.pause();
    } catch {
      // ignore
    }
    try {
      a.removeAttribute('src');
      a.load();
    } catch {
      // ignore
    }
    this.setStatus('idle');
  }

  destroy(): void {
    this.stop();
    this.handlers = {};
  }
}

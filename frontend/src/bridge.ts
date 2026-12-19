export interface StoredAuth {
  local_user?: string;
  local_pass?: string;
  local_enabled?: boolean;
  remote_user?: string;
  remote_pass?: string;
}

export interface NativePrefs {
  auto_start: boolean;
  wifi_only: boolean;
  stop_local_on_remote: boolean;
  background_server: boolean;
  remote_mode?: boolean;
  remote_url?: string;
  host_mode?: boolean;
}

export interface BookTorrBridge {
  getServerUrl(): string;
  getPlatform(): string;
  getNativePrefs(): string;
  getStoredAuth(): string;
  setAutoStart(enabled: boolean): void;
  setBackgroundServer(enabled: boolean): void;
  setWifiOnly(enabled: boolean): void;
  setStopLocalOnRemote(enabled: boolean): void;
  setLocalAuth(user: string, pass: string, enabled: boolean): void;
  setRemoteMode(remote: boolean, url: string, user: string, pass: string, token: string): void;
  startLanScan(timeoutMs: number): void;
  getLanScanResult(): string;
  getHostMode(): boolean;
  setHostMode(enabled: boolean): void;
  stopLocalServer(): void;
  startLocalServer(): void;
  restartLocalServer(): void;
  reconnect(): void;
  openBatterySettings(): void;
  openExternal(url: string): void;
  getAppVersion(): string;
  installUpdate(path: string): void;
  getInstalledAudioPlayers(): string;
  getInstalledBookReaders(): string;
  openAudio(url: string, packageName: string, sourceID?: number): void;
  updateAudioSession(
    title: string,
    artist: string,
    chapter: string,
    playing: boolean,
    active: boolean,
    positionMs: number,
    durationMs: number,
    speed: number,
    hasPrevious: boolean,
    hasNext: boolean,
  ): void;
  openBook(urlOrPath: string, mimeType: string, packageName: string): void;
  saveShelfBackup(json: string): string;
  openShelfFolder(): string;
  toast(message: string): void;
}

declare global {
  interface Window {
    BookTorr?: BookTorrBridge;
  }
}

export function bridge(): BookTorrBridge | null {
  return typeof window !== 'undefined' && window.BookTorr ? window.BookTorr : null;
}

export function bridgeAvailable(): boolean {
  const api = bridge();
  return !!(api && typeof api.getServerUrl === 'function');
}

export function isAndroidApp(): boolean {
  return bridgeAvailable();
}

export function loadNativePrefs(): NativePrefs {
  const result: NativePrefs = {
    auto_start: false,
    wifi_only: false,
    stop_local_on_remote: false,
    background_server: false,
  };
  const api = bridge();
  if (!api || typeof api.getNativePrefs !== 'function') return result;
  try {
    const data = JSON.parse(api.getNativePrefs() || '{}') as Record<string, unknown>;
    if (typeof data.auto_start === 'boolean') result.auto_start = data.auto_start;
    if (typeof data.wifi_only === 'boolean') result.wifi_only = data.wifi_only;
    if (typeof data.stop_local_on_remote === 'boolean') {
      result.stop_local_on_remote = data.stop_local_on_remote;
    }
    if (typeof data.background_server === 'boolean') {
      result.background_server = data.background_server;
    }
    if (typeof data.remote_mode === 'boolean') result.remote_mode = data.remote_mode;
    if (typeof data.remote_url === 'string') result.remote_url = data.remote_url;
    if (typeof data.host_mode === 'boolean') result.host_mode = data.host_mode;
  } catch (err) {
    console.error(err);
  }
  return result;
}

export function readStoredAuth(): StoredAuth {
  const api = bridge();
  if (!api || typeof api.getStoredAuth !== 'function') return {};
  try {
    const parsed = JSON.parse(api.getStoredAuth() || '{}');
    return parsed && typeof parsed === 'object' ? (parsed as StoredAuth) : {};
  } catch (err) {
    console.error(err);
    return {};
  }
}

export function callBridge<K extends keyof BookTorrBridge>(
  method: K,
  ...args: Parameters<BookTorrBridge[K]>
): ReturnType<BookTorrBridge[K]> | undefined {
  const api = bridge();
  if (!api) return undefined;
  const fn = api[method];
  if (typeof fn !== 'function') return undefined;
  try {
    return (fn as (...a: unknown[]) => ReturnType<BookTorrBridge[K]>).apply(api, args);
  } catch (err) {
    console.error(err);
    return undefined;
  }
}

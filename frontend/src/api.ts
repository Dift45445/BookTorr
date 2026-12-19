import type {Settings} from './types';
import {bridge, bridgeAvailable, readStoredAuth, type StoredAuth} from './bridge';

export interface RemoteConfig {
  mode: 'remote';
  url: string;
  user: string;
  pass: string;
  token: string;
}

export const REMOTE_STORAGE_KEY = 'booktorr.remote';

let settingsCache: Settings | null = null;
let mediaTokenCache = '';
let storedAuthCache: StoredAuth | null = null;

export function setApiSettings(settings: Settings | null): void {
  settingsCache = settings;
}

export function getApiSettings(): Settings | null {
  return settingsCache;
}

export function setMediaToken(token: string): void {
  mediaTokenCache = token;
}

export function getMediaToken(): string {
  if (mediaTokenCache) return mediaTokenCache;
  const cfg = remoteConfig();
  return cfg && cfg.token ? cfg.token : '';
}

export function getCachedStoredAuth(): StoredAuth {
  if (!storedAuthCache) storedAuthCache = readStoredAuth();
  return storedAuthCache;
}

export function updateCachedStoredAuth(patch: Partial<StoredAuth>): void {
  storedAuthCache = Object.assign({}, getCachedStoredAuth(), patch);
}

export function remoteConfig(): RemoteConfig | null {
  try {
    const raw = window.localStorage.getItem(REMOTE_STORAGE_KEY);
    if (!raw) return null;
    const cfg = JSON.parse(raw) as Partial<RemoteConfig> | null;
    if (!cfg || cfg.mode !== 'remote' || !cfg.url) return null;
    return {
      mode: 'remote',
      url: String(cfg.url),
      user: String(cfg.user || ''),
      pass: String(cfg.pass || ''),
      token: String(cfg.token || ''),
    };
  } catch (err) {
    return null;
  }
}

export function remoteBase(): string {
  const cfg = remoteConfig();
  if (!cfg) return '';
  return String(cfg.url || '').replace(/\/+$/, '');
}

export function apiURL(path: string): string {
  const base = remoteBase();
  if (!base) return path;
  if (/^https?:\/\//i.test(path)) return path;
  return base + (path.startsWith('/') ? path : '/' + path);
}

const MEDIA_PATH =
  /^\/api\/(?:books\/\d+\/(?:download|playlist\.m3u8|cover(?:\.jpg)?|audio\/)|shelf\/\d+\/cover|events)/;

export function assetURL(path: string): string {
  const url = apiURL(path);
  const token = getMediaToken();
  if (!token) return url;
  const clean = String(path).split('?')[0];
  if (!MEDIA_PATH.test(clean)) return url;
  if (/[?&]token=/.test(url)) return url;
  return url + (url.indexOf('?') >= 0 ? '&' : '?') + 'token=' + encodeURIComponent(token);
}

export function basicAuth(user: string, pass: string): string {
  const bytes = new TextEncoder().encode(user + ':' + (pass || ''));
  let binary = '';
  bytes.forEach((b) => {
    binary += String.fromCharCode(b);
  });
  return 'Basic ' + btoa(binary);
}

export function apiAuthHeader(): string {
  const cfg = remoteConfig();
  if (cfg && cfg.user) return basicAuth(cfg.user, cfg.pass);
  const native = getCachedStoredAuth();
  if (remoteBase() || pageIsRemoteServer()) {
    if (native.remote_user) return basicAuth(native.remote_user, native.remote_pass || '');
    return '';
  }
  const s = settingsCache;
  if (s && s.auth_enabled && s.auth_user) return basicAuth(s.auth_user, s.auth_pass || '');
  if (native.local_enabled && native.local_user) {
    return basicAuth(native.local_user, native.local_pass || '');
  }
  return '';
}

export function localServerURL(): string {
  const api = bridge();
  if (api && typeof api.getServerUrl === 'function') {
    try {
      const url = api.getServerUrl();
      if (url) return String(url).replace(/\/+$/, '');
    } catch (err) {
      console.error(err);
    }
  }
  // When the Web UI itself is served by the local server (even if the UI is
  // connected to a remote host), its origin is the correct local address.
  // This must not depend on the saved remote port (hosts may use different
  // ports).
  if (/^https?:$/.test(window.location.protocol) && isLocalHostname(window.location.hostname)) {
    return window.location.origin;
  }
  // The current settings belong to the remote host, so their listen_port is
  // not a reliable local port. The embedded/desktop local server defaults to
  // 8090 when the UI was loaded directly from a remote host.
  return 'http://127.0.0.1:8090';
}

export function isLocalHostname(hostname: string): boolean {
  return (
    hostname === '127.0.0.1' ||
    hostname === 'localhost' ||
    hostname === '::1' ||
    hostname === '[::1]'
  );
}

export function pageIsRemoteServer(): boolean {
  if (remoteBase()) return false;
  if (!/^https?:$/.test(window.location.protocol)) return false;
  return window.location.origin !== localServerURL();
}

export function activeRemote(): RemoteConfig | null {
  const cfg = remoteConfig();
  if (cfg) return cfg;
  if (pageIsRemoteServer()) {
    return {mode: 'remote', url: window.location.origin, user: '', pass: '', token: ''};
  }
  return null;
}

export function applyRemoteConfig(cfg: RemoteConfig | null): void {
  try {
    if (!cfg || cfg.mode !== 'remote' || !cfg.url) {
      window.localStorage.removeItem(REMOTE_STORAGE_KEY);
      return;
    }
    window.localStorage.setItem(
      REMOTE_STORAGE_KEY,
      JSON.stringify({
        mode: 'remote',
        url: cfg.url,
        user: cfg.user || '',
        pass: cfg.pass || '',
        token: cfg.token || '',
      }),
    );
  } catch (err) {
    console.error(err);
  }
}

export type ApiOptions = Omit<RequestInit, 'body'> & {body?: unknown};

export async function api<T = unknown>(path: string, opts: ApiOptions = {}): Promise<T> {
  const {body, ...rest} = opts;
  const init: RequestInit = Object.assign({}, rest);
  const headers = new Headers(opts.headers || {});
  if (body !== undefined && body !== null && !(body instanceof FormData)) {
    headers.set('Content-Type', 'application/json');
    init.body = JSON.stringify(body);
  } else if (body instanceof FormData) {
    init.body = body;
  }
  const auth = apiAuthHeader();
  if (auth) headers.set('Authorization', auth);
  init.headers = headers;
  const res = await fetch(apiURL(path), init);
  const ct = res.headers.get('content-type') || '';
  let data: unknown = null;
  if (ct.indexOf('application/json') >= 0) {
    data = await res.json().catch(() => null);
  }
  if (!res.ok) {
    const message =
      data && typeof data === 'object' && 'error' in data
        ? String((data as {error: unknown}).error)
        : res.status + ' ' + res.statusText;
    throw new Error(message);
  }
  return data as T;
}

export async function apiFetch(path: string, init: RequestInit = {}): Promise<Response> {
  const headers = new Headers(init.headers || {});
  const auth = apiAuthHeader();
  if (auth) headers.set('Authorization', auth);
  return fetch(apiURL(path), Object.assign({}, init, {headers}));
}

export function errorMessage(err: unknown): string {
  return err && typeof err === 'object' && 'message' in err
    ? String((err as {message: unknown}).message)
    : String(err);
}

export async function copyText(text: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(text);
  } catch (err) {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    try {
      document.execCommand('copy');
    } finally {
      document.body.removeChild(area);
    }
  }
}

export function triggerDownload(url: string, filename?: string): void {
  const link = document.createElement('a');
  link.href = url;
  if (filename) link.download = filename;
  link.rel = 'noopener';
  document.body.appendChild(link);
  link.click();
  link.remove();
}

export function openPlaylist(url: string, packageName?: string): void {
  const api = bridge();
  if (api && typeof api.openAudio === 'function') {
    try {
      api.openAudio(new URL(url, window.location.origin).href, packageName || '');
      return;
    } catch (err) {
      console.error(err);
    }
  }
  window.location.href = url;
}

export function bridgeIsAvailable(): boolean {
  return bridgeAvailable();
}

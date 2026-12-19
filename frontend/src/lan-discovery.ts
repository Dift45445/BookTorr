import {api} from './api';
import {bridge, callBridge} from './bridge';

export interface DiscoveredServer {
  id: string;
  name: string;
  host: string;
  port: number;
  url: string;
  auth_required: boolean;
  version?: string;
  platform?: string;
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => {
    window.setTimeout(resolve, ms);
  });
}

function normalizeServer(raw: unknown): DiscoveredServer | null {
  if (!raw || typeof raw !== 'object') return null;
  const item = raw as Record<string, unknown>;
  const url = String(item.url || '').trim().replace(/\/+$/, '');
  if (!/^https?:\/\//i.test(url)) return null;
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch (err) {
    return null;
  }
  const port = Number(item.port) || Number(parsed.port) || (parsed.protocol === 'https:' ? 443 : 80);
  const name = String(item.name || '').trim() || parsed.hostname || 'BookTorr';
  return {
    id: String(item.id || ''),
    name,
    host: String(item.host || parsed.hostname || ''),
    port,
    url,
    auth_required: !!item.auth_required,
    version: item.version ? String(item.version) : undefined,
    platform: item.platform ? String(item.platform).toLowerCase() : undefined,
  };
}

function normalizeServers(raw: unknown): DiscoveredServer[] {
  const list = Array.isArray(raw) ? raw : [];
  const seen = new Set<string>();
  const out: DiscoveredServer[] = [];
  for (const item of list) {
    const server = normalizeServer(item);
    if (!server || seen.has(server.url)) continue;
    seen.add(server.url);
    out.push(server);
  }
  return out;
}

async function scanWithServerApi(timeoutMs: number): Promise<DiscoveredServer[]> {
  const res = await api<{servers?: unknown}>('/api/discovery/scan', {
    method: 'POST',
    // The server-side scan itself waits up to ~2 seconds for LAN replies.
    signal: AbortSignal.timeout ? AbortSignal.timeout(timeoutMs + 6000) : undefined,
  });
  return normalizeServers(res && res.servers);
}

async function scanWithAndroidBridge(timeoutMs: number): Promise<DiscoveredServer[]> {
  callBridge('startLanScan', timeoutMs);
  const deadline = Date.now() + timeoutMs + 4000;
  while (Date.now() < deadline) {
    await sleep(150);
    const raw = callBridge('getLanScanResult');
    if (!raw) continue;
    let parsed: Record<string, unknown>;
    try {
      parsed = JSON.parse(String(raw)) as Record<string, unknown>;
    } catch (err) {
      continue;
    }
    const state = String(parsed.state || '');
    if (state === 'done') return normalizeServers(parsed.servers);
    if (state === 'error') {
      throw new Error(String(parsed.error || 'Не удалось просканировать локальную сеть'));
    }
  }
  throw new Error('Сканирование локальной сети не завершилось');
}

export async function scanLanServers(timeoutMs = 2400): Promise<DiscoveredServer[]> {
  const apiBridge = bridge();
  if (
    apiBridge &&
    typeof apiBridge.startLanScan === 'function' &&
    typeof apiBridge.getLanScanResult === 'function'
  ) {
    return scanWithAndroidBridge(timeoutMs);
  }
  return scanWithServerApi(timeoutMs);
}

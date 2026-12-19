import {apiAuthHeader, assetURL} from '../api';

export function readerDownloadUrl(bookId: number, sourceId?: number | null): string {
  const query = sourceId ? '?source_id=' + encodeURIComponent(String(sourceId)) : '';
  return assetURL('/api/books/' + encodeURIComponent(String(bookId)) + '/download' + query);
}

function authHeaders(init?: HeadersInit): Headers {
  const headers = new Headers(init || {});
  const auth = apiAuthHeader();
  if (auth && !headers.has('Authorization')) headers.set('Authorization', auth);
  return headers;
}

async function responseError(res: Response): Promise<Error> {
  let message = res.status + ' ' + res.statusText;
  try {
    const text = await res.text();
    if (text) {
      try {
        const parsed = JSON.parse(text);
        if (parsed && typeof parsed === 'object' && 'error' in parsed) {
          message = String((parsed as {error: unknown}).error);
        } else {
          message = text.slice(0, 300);
        }
      } catch {
        message = text.slice(0, 300);
      }
    }
  } catch {
    // ignore body read errors
  }
  return new Error(message);
}

export async function readerFetch(
  bookId: number,
  sourceId: number | null | undefined,
  init: RequestInit = {},
): Promise<Response> {
  const headers = authHeaders(init.headers);
  const res = await fetch(readerDownloadUrl(bookId, sourceId), {
    ...init,
    headers,
  });
  if (!res.ok) throw await responseError(res);
  return res;
}

export async function readerFetchBlob(
  bookId: number,
  sourceId: number | null | undefined,
  options: {
    signal?: AbortSignal;
    onProgress?: (loaded: number, total: number) => void;
  } = {},
): Promise<Blob> {
  const res = await readerFetch(bookId, sourceId, {signal: options.signal});
  const total = Number(res.headers.get('content-length') || 0);
  if (!res.body || !total || !options.onProgress) {
    return await res.blob();
  }
  const reader = res.body.getReader();
  const chunks: Uint8Array[] = [];
  let loaded = 0;
  for (;;) {
    const {done, value} = await reader.read();
    if (done) break;
    if (value) {
      chunks.push(value);
      loaded += value.byteLength;
      options.onProgress(loaded, total);
    }
  }
  return new Blob(chunks as BlobPart[], {type: res.headers.get('content-type') || 'application/octet-stream'});
}

export function readerDownloadFilename(bookId: number, title: string | undefined, format: string): string {
  const cleanTitle = (title || 'book-' + bookId).replace(/[\\/:*?"<>|]+/g, '_').slice(0, 80);
  return cleanTitle + '.' + format;
}

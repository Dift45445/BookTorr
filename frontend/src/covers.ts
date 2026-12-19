// Client-side cover revision store. The server returns a cover_version for
// each shelf item; bumping it changes the image URL so browser caches are
// bypassed right after the user uploads a new cover.
type CoverVersions = Record<string, number>;

let versions: CoverVersions = {};
const listeners = new Set<() => void>();

function emit(): void {
  listeners.forEach((listener) => listener());
}

export function subscribeCoverVersions(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function getCoverVersion(bookID: number | string): number {
  return versions[String(bookID)] || 0;
}

export function setCoverVersion(bookID: number | string, version: number | string | null | undefined): void {
  const numeric = Number(version);
  if (!Number.isFinite(numeric) || numeric <= 0) return;
  const key = String(bookID);
  if (versions[key] === numeric) return;
  versions = {...versions, [key]: numeric};
  emit();
}

export function setCoverVersionsFromShelf(
  items: Array<{book_id: number; cover_version?: number}> | null | undefined,
): void {
  if (!items || !items.length) return;
  let changed = false;
  const next = {...versions};
  for (const item of items) {
    const numeric = Number(item?.cover_version);
    if (!Number.isFinite(numeric) || numeric <= 0) continue;
    const key = String(item.book_id);
    if (next[key] === numeric) continue;
    next[key] = numeric;
    changed = true;
  }
  if (changed) {
    versions = next;
    emit();
  }
}

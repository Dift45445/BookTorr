import type {ReaderThemePalette} from '../types';

export function clamp(value: number, min: number, max: number): number {
  if (!Number.isFinite(value)) return min;
  return Math.min(max, Math.max(min, value));
}

export function clamp01(value: number): number {
  return clamp(Number.isFinite(value) ? value : 0, 0, 1);
}

/** Push the reader palette into CSS custom properties used by engines.css. */
export function applyPaletteVars(el: HTMLElement, palette: ReaderThemePalette): void {
  if (!el || !palette) return;
  el.style.setProperty('--bt-reader-bg', palette.background);
  el.style.setProperty('--bt-reader-paper', palette.paper);
  el.style.setProperty('--bt-reader-ink', palette.ink);
  el.style.setProperty('--bt-reader-muted', palette.muted);
  el.style.setProperty('--bt-reader-border', palette.border);
  el.style.setProperty('--bt-reader-panel', palette.panel);
  el.style.setProperty('--bt-reader-panel-border', palette.panelBorder);
  el.style.setProperty('--bt-reader-accent', palette.accent);
  el.style.setProperty('--bt-reader-accent-contrast', palette.accentContrast);
  el.style.setProperty('--bt-reader-selection', palette.selection);
  el.style.setProperty('--bt-reader-shadow', palette.shadow);
  el.style.background = palette.background;
  el.style.color = palette.ink;
}

export function isAbortLike(err: unknown): boolean {
  if (!err) return false;
  if (typeof err === 'object') {
    const name = String((err as {name?: unknown}).name || '');
    if (name === 'AbortError') return true;
    const message = String((err as {message?: unknown}).message || '');
    if (/abort/i.test(message) && !/aborted\(/i.test(message)) return true;
  }
  return false;
}

export function errorToMessage(err: unknown): string {
  if (!err) return '';
  if (typeof err === 'string') return err;
  if (typeof err === 'object' && 'message' in err) return String((err as {message?: unknown}).message || '');
  return String(err);
}

export interface UIPrefs {
  theme: string;
  covers: boolean;
  torrentsAlpha: boolean;
  stopLocal: boolean;
}

export const UI_STORAGE_KEY = 'booktorr.ui';
export const DEFAULT_UI: UIPrefs = {
  theme: 'light',
  covers: true,
  torrentsAlpha: false,
  stopLocal: false,
};

export function uiPrefs(): UIPrefs {
  try {
    const raw = window.localStorage.getItem(UI_STORAGE_KEY);
    const parsed = raw ? JSON.parse(raw) : null;
    return Object.assign({}, DEFAULT_UI, parsed && typeof parsed === 'object' ? parsed : {});
  } catch (err) {
    return Object.assign({}, DEFAULT_UI);
  }
}

export function setUIPrefs(patch: Partial<UIPrefs>): UIPrefs {
  const next = Object.assign({}, uiPrefs(), patch);
  try {
    window.localStorage.setItem(UI_STORAGE_KEY, JSON.stringify(next));
  } catch (err) {
    console.error(err);
  }
  return next;
}

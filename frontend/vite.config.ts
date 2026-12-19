import {defineConfig, type Plugin} from 'vite';
import react from '@vitejs/plugin-react';

/**
 * foliate-js 1.0.1 has two transient-document races in its paginator:
 * - `setStylesImportant` dereferences a null element if the iframe document is
 *   still the empty initial document when a ResizeObserver fires;
 * - `View.render/expand`, `#replaceBackground` and the inner `destroy` assume
 *   `documentElement`/`body` are already present.
 * Rapidly closing/reopening a book or resizing the reader can hit them. Patch
 * the dependency during bundling until the upstream package ships guards.
 */
function foliatePaginatorGuard(): Plugin {
  return {
    name: 'booktorr-foliate-paginator-guard',
    enforce: 'pre',
    transform(code, id) {
      const normalized = id.replace(/\\/g, '/');
      if (!normalized.endsWith('/foliate-js/paginator.js')) return null;
      let next = code;
      next = next.replace(
        'const setStylesImportant = (el, styles) => {\n    const { style } = el',
        'const setStylesImportant = (el, styles) => {\n    if (!el || !el.style) return\n    const { style } = el',
      );
      next = next.replace(
        'render(layout) {\n        if (!layout || !this.document) return',
        'render(layout) {\n        if (!layout || !this.document?.documentElement || !this.document?.body) return',
      );
      next = next.replace(
        'expand() {\n        const { documentElement } = this.document',
        'expand() {\n        const documentElement = this.document?.documentElement\n        if (!documentElement || !this.document?.body) return',
      );
      next = next.replace(
        '    #getVisibleRange() {\n        if (this.scrolled) return getVisibleRange(this.#view.document,\n            this.start + this.#margin, this.end - this.#margin, this.#getRectMapper())\n        const size = this.#rtl ? -this.size : this.size\n        return getVisibleRange(this.#view.document,\n            this.start - size, this.end - size, this.#getRectMapper())\n    }',
        '    #getVisibleRange() {\n        const doc = this.#view?.document\n        if (!doc?.body) return null\n        if (this.scrolled) return getVisibleRange(doc,\n            this.start + this.#margin, this.end - this.#margin, this.#getRectMapper())\n        const size = this.#rtl ? -this.size : this.size\n        return getVisibleRange(doc,\n            this.start - size, this.end - size, this.#getRectMapper())\n    }',
      );
      next = next.replace(
        '    #afterScroll(reason) {\n        const range = this.#getVisibleRange()\n        this.#lastVisibleRange = range',
        '    #afterScroll(reason) {\n        const range = this.#getVisibleRange()\n        if (!range) return\n        this.#lastVisibleRange = range',
      );
      next = next.replace(
        "#replaceBackground(background, columnCount) {\n        const doc = this.#view?.document\n        if (!doc) return",
        "#replaceBackground(background, columnCount) {\n        const doc = this.#view?.document\n        if (!doc?.documentElement || !doc.defaultView) return",
      );
      next = next.replace(
        'destroy() {\n        if (this.document) this.#observer.unobserve(this.document.body)',
        'destroy() {\n        if (this.document?.body) this.#observer.unobserve(this.document.body)',
      );
      next = next.replace(
        'destroy() {\n        this.#observer.unobserve(this)\n        this.#view.destroy()',
        'destroy() {\n        this.#observer.unobserve(this)\n        this.#view?.destroy()',
      );
      if (next === code) {
        this.warn('foliate paginator guard patch did not match; check foliate-js version');
        return null;
      }
      return {code: next, map: null};
    },
  };
}

export default defineConfig({
  base: './',
  plugins: [foliatePaginatorGuard(), react()],
  build: {
    outDir: '../web/static',
    emptyOutDir: true,
    assetsDir: 'assets',
    sourcemap: false,
  },
});

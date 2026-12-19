// Minimal ambient typings for the untyped `foliate-js` ESM package.
// Only the surface consumed by the BookTorr reader engines is declared.

declare module 'foliate-js/view.js' {
  export interface FoliateTocItem {
    label?: string | null;
    href?: string | null;
    subitems?: FoliateTocItem[] | null;
    id?: number;
  }

  export interface FoliateSection {
    id: string | number;
    load?: () => string | Promise<string>;
    unload?: () => void;
    createDocument?: () => Document | Promise<Document>;
    size?: number;
    linear?: string;
    cfi?: string;
    pageSpread?: string;
    resolveHref?: (href: string) => string;
  }

  export interface FoliateResolvedNavigation {
    index: number;
    anchor?: number | ((doc: Document) => Node | Range | null);
  }

  export interface FoliateBook {
    sections: FoliateSection[];
    toc?: FoliateTocItem[] | null;
    pageList?: FoliateTocItem[] | null;
    landmarks?: unknown[] | null;
    metadata?: Record<string, unknown> | null;
    rendition?: {
      layout?: string;
      spread?: string;
      viewport?: string | Record<string, unknown>;
      [key: string]: unknown;
    } | null;
    dir?: string;
    transformTarget?: EventTarget | null;
    resolveHref?: (
      href: string,
    ) => FoliateResolvedNavigation | null | undefined | Promise<FoliateResolvedNavigation | null | undefined>;
    resolveCFI?: (cfi: string) => FoliateResolvedNavigation | null | undefined;
    splitTOCHref?: (href: string) => unknown[] | Promise<unknown[]>;
    getTOCFragment?: (doc: Document, id: unknown) => Node | null | undefined;
    isExternal?: (href: string) => boolean;
    destroy?: () => void;
    getCover?: () => Promise<Blob | null>;
    [key: string]: unknown;
  }

  export interface FoliateRelocateDetail {
    fraction?: number;
    size?: number;
    index?: number;
    reason?: string;
    section?: {current?: number; total?: number};
    location?: {current?: number; next?: number; total?: number};
    time?: {section?: number; total?: number};
    tocItem?: {id?: number; label?: string; href?: string} | null;
    pageItem?: {id?: number; label?: string; href?: string} | null;
    cfi?: string;
    range?: Range | null;
  }

  export interface FoliateLoadDetail {
    doc: Document;
    index: number;
  }

  export interface FoliateRenderer extends HTMLElement {
    setStyles?: (styles: string | [string, string]) => void;
    getContents?: () => Array<{doc?: Document; index?: number; overlayer?: unknown}>;
    next?: (distance?: number) => Promise<void>;
    prev?: (distance?: number) => Promise<void>;
    goTo?: (target: unknown) => Promise<void>;
    scrollToAnchor?: (anchor: unknown, select?: boolean) => Promise<void>;
  }

  export interface FoliateSearchExcerpt {
    pre?: string;
    match?: string;
    post?: string;
  }

  export interface FoliateSearchSubitem {
    cfi: string;
    excerpt: string | FoliateSearchExcerpt;
  }

  export interface FoliateSearchSectionResult {
    label?: string;
    subitems?: FoliateSearchSubitem[];
  }

  export interface FoliateSearchSingleResult {
    cfi?: string;
    excerpt?: string | FoliateSearchExcerpt;
    progress?: number;
  }

  export type FoliateSearchYield =
    | 'done'
    | {progress: number}
    | FoliateSearchSectionResult
    | FoliateSearchSingleResult;

  export interface FoliateSearchOptions {
    query: string;
    index?: number;
    matchCase?: boolean;
    matchDiacritics?: boolean;
    matchWholeWords?: boolean;
    [key: string]: unknown;
  }

  export class View extends HTMLElement {
    book: FoliateBook;
    renderer: FoliateRenderer;
    isFixedLayout: boolean;
    lastLocation?: FoliateRelocateDetail | null;
    language?: {canonical?: string; direction?: string; isCJK?: boolean};
    history?: unknown;
    open(book: FoliateBook | File | Blob | string): Promise<void>;
    close(): void;
    init(options?: {
      lastLocation?: string | {fraction: number} | null;
      showTextStart?: boolean;
    }): Promise<void>;
    goTo(target: string | number | {fraction: number}): Promise<FoliateResolvedNavigation | undefined>;
    goToFraction(fraction: number): Promise<void>;
    goToTextStart(): Promise<void>;
    next(distance?: number): Promise<void>;
    prev(distance?: number): Promise<void>;
    getCFI(index: number, range?: Range): string;
    resolveNavigation(target: unknown): FoliateResolvedNavigation | undefined;
    resolveCFI(cfi: string): FoliateResolvedNavigation | undefined;
    getSectionFractions(): number[];
    getProgressOf(index: number, range?: Range): {tocItem?: FoliateTocItem | null; pageItem?: FoliateTocItem | null};
    search(options: FoliateSearchOptions): AsyncGenerator<FoliateSearchYield, void, void>;
    clearSearch(): void;
    addAnnotation(annotation: {value: string}, remove?: boolean): Promise<unknown>;
    deleteAnnotation(annotation: {value: string}): Promise<unknown>;
    select(target: unknown): Promise<void>;
    deselect(): void;
  }

  export function makeBook(file: File | Blob | string): Promise<FoliateBook>;

  export class ResponseError extends Error {}
  export class NotFoundError extends Error {}
  export class UnsupportedTypeError extends Error {}
}

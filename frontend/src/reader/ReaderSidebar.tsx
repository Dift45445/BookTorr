import React, {useCallback, useEffect, useMemo, useRef, useState} from 'react';
import {Button, Label, Progress, Spin, Text, TextInput} from '@gravity-ui/uikit';
import {ChevronDown, ChevronRight, Magnifier, Xmark} from '@gravity-ui/icons';
import {BookCover, bookCoverURL} from '../components/BookCover';
import {errorMessage} from '../api';
import {plural} from '../utils';
import {readerFormatLabel} from './types';
import {readerPercentText} from './positions';
import type {
  ReaderBookInfo,
  ReaderEngine,
  ReaderLocation,
  ReaderSearchResult,
  ReaderTocItem,
} from './types';

export interface ReaderTocPanelProps {
  bookInfo: ReaderBookInfo | null;
  bookId: number;
  location: ReaderLocation | null;
  percent: number;
  isMobile: boolean;
  onSelect: (item: ReaderTocItem) => void;
  onClose: () => void;
}

export interface ReaderSearchPanelProps {
  engine: ReaderEngine | null;
  isMobile: boolean;
  onSelect: (result: ReaderSearchResult) => void;
  onClose: () => void;
}

interface FlatTocEntry {
  key: string;
  item: ReaderTocItem;
  level: number;
  ancestors: string[];
}

function tocItemKey(parent: string, index: number, item: ReaderTocItem): string {
  return parent + '/' + index + ':' + (item.id || item.href || item.label || '');
}

function flattenToc(
  items: ReaderTocItem[],
  parent = '',
  level = 0,
  ancestors: string[] = [],
  out: FlatTocEntry[] = [],
): FlatTocEntry[] {
  items.forEach((item, index) => {
    const key = tocItemKey(parent, index, item);
    out.push({key, item, level, ancestors});
    if (item.children && item.children.length) {
      flattenToc(item.children, key, level + 1, [...ancestors, key], out);
    }
  });
  return out;
}

function hrefCandidates(href?: string): string[] {
  const value = String(href || '').trim();
  if (!value) return [];
  const list = [value, value.replace(/^#/, '')];
  try {
    const decoded = decodeURIComponent(value);
    list.push(decoded, decoded.replace(/^#/, ''));
  } catch {
    // keep raw variants
  }
  const hashIndex = value.indexOf('#');
  if (hashIndex >= 0 && hashIndex < value.length - 1) {
    list.push(value.slice(hashIndex + 1));
  }
  return list;
}

function tocHrefMatches(tocHref: string, itemHref: string): boolean {
  const a = hrefCandidates(tocHref);
  const b = new Set(hrefCandidates(itemHref));
  if (!a.length || !b.size) return false;
  return a.some((candidate) => b.has(candidate));
}

function PanelHeader({
  title,
  isMobile,
  onClose,
}: {
  title: string;
  isMobile: boolean;
  onClose: () => void;
}) {
  return (
    <div className="bt-reader-panel-head">
      {!isMobile ? (
        <Text as="h2" variant="header-1" className="bt-reader-panel-title">
          {title}
        </Text>
      ) : (
        <span className="bt-reader-panel-head-spacer" aria-hidden="true" />
      )}
      <Button
        view="flat"
        size="m"
        className="bt-reader-panel-close"
        onClick={onClose}
        title="Закрыть"
        aria-label="Закрыть"
      >
        <Button.Icon>
          <Xmark />
        </Button.Icon>
      </Button>
    </div>
  );
}

export function ReaderTocPanel({
  bookInfo,
  bookId,
  location,
  percent,
  isMobile,
  onSelect,
  onClose,
}: ReaderTocPanelProps) {
  const toc = bookInfo?.toc || [];
  const flat = useMemo(() => flattenToc(toc), [toc]);
  const [collapsed, setCollapsed] = useState<Set<string>>(() => new Set());

  const activeKey = useMemo(() => {
    if (!flat.length) return '';
    const tocHref = location?.tocHref || '';
    if (tocHref) {
      for (const entry of flat) {
        if (tocHrefMatches(tocHref, entry.item.href)) return entry.key;
      }
    }
    const chapter = String(
      location?.chapterTitle || location?.chapterLabel || location?.label || '',
    )
      .trim()
      .toLowerCase();
    if (chapter) {
      for (const entry of flat) {
        const label = String(entry.item.label || '').trim().toLowerCase();
        if (label && (label === chapter || (label.length >= 4 && chapter.startsWith(label)))) {
          return entry.key;
        }
      }
    }
    return '';
  }, [flat, location?.tocHref, location?.chapterTitle, location?.chapterLabel, location?.label]);

  // Make sure the active chapter is always visible inside a collapsed branch.
  useEffect(() => {
    if (!activeKey) return;
    const entry = flat.find((item) => item.key === activeKey);
    if (!entry || !entry.ancestors.length) return;
    setCollapsed((prev) => {
      let changed = false;
      const next = new Set(prev);
      for (const key of entry.ancestors) {
        if (next.delete(key)) changed = true;
      }
      return changed ? next : prev;
    });
  }, [activeKey, flat]);

  const toggle = useCallback((key: string) => {
    setCollapsed((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }, []);

  const title = bookInfo?.title || 'Книга';
  const author = bookInfo?.author || '';
  const format = bookInfo?.format;
  const clampedPercent = Math.max(0, Math.min(100, Number.isFinite(percent) ? percent : 0));
  const currentChapter =
    location?.chapterTitle || location?.chapterLabel || location?.label || '';
  const coverSrc = bookInfo?.coverUrl || bookCoverURL(bookId);

  const renderItems = (items: ReaderTocItem[], parent = '', level = 0): React.ReactNode =>
    items.map((item, index) => {
      const key = tocItemKey(parent, index, item);
      const children = item.children || [];
      const hasChildren = children.length > 0;
      const expanded = hasChildren && !collapsed.has(key);
      const active = activeKey === key;
      return (
        <React.Fragment key={key}>
          <div
            className={'bt-reader-toc-row' + (active ? ' bt-reader-toc-row--active' : '')}
            role="listitem"
            style={{paddingLeft: Math.min(level, 8) * 14}}
          >
            {hasChildren ? (
              <Button
                view="flat"
                size="s"
                className="bt-reader-toc-toggle"
                onClick={() => toggle(key)}
                aria-label={expanded ? 'Свернуть подраздел' : 'Развернуть подраздел'}
                aria-expanded={expanded}
              >
                <Button.Icon>
                  {expanded ? <ChevronDown /> : <ChevronRight />}
                </Button.Icon>
              </Button>
            ) : (
              <span className="bt-reader-toc-toggle-spacer" aria-hidden="true" />
            )}
            <Button
              view="flat"
              size="m"
              className="bt-reader-toc-item"
              onClick={() => onSelect(item)}
              aria-current={active ? 'location' : undefined}
              title={item.label}
            >
              <span className="bt-reader-toc-label">{item.label || 'Без названия'}</span>
            </Button>
          </div>
          {expanded ? renderItems(children, key, level + 1) : null}
        </React.Fragment>
      );
    });

  return (
    <div className="bt-reader-panel bt-reader-toc">
      <PanelHeader title="Оглавление" isMobile={isMobile} onClose={onClose} />

      <div className="bt-reader-panel-scroll">
        <div className="bt-reader-toc-book">
          <div className="bt-reader-toc-cover">
            <BookCover src={coverSrc} size="compact" alt={title} />
          </div>
          <div className="bt-reader-toc-meta">
            <Text variant="subheader-2" ellipsisLines={2} className="bt-reader-toc-title">
              {title}
            </Text>
            {author ? (
              <Text
                variant="caption-1"
                color="secondary"
                ellipsisLines={1}
                className="bt-reader-toc-author"
              >
                {author}
              </Text>
            ) : null}
            {format ? (
              <div className="bt-reader-toc-labels">
                <Label size="xs" theme="normal">
                  {readerFormatLabel(format)}
                </Label>
              </div>
            ) : null}
            <div className="bt-reader-toc-progress">
              <Progress
                value={clampedPercent}
                size="xs"
                className="bt-reader-accent-progress"
              />
              <Text variant="caption-2" color="secondary" className="bt-reader-toc-progress-text">
                {readerPercentText(clampedPercent)}
                {currentChapter ? ' · ' + currentChapter : ''}
              </Text>
            </div>
          </div>
        </div>

        {toc.length ? (
          <div className="bt-reader-toc-list" role="list" aria-label="Главы книги">
            {renderItems(toc)}
          </div>
        ) : (
          <div className="bt-reader-empty">
            <Text variant="subheader-2">Оглавление не найдено</Text>
            <Text variant="body-2" color="secondary">
              В этой книге нет глав или оглавление не распознано.
            </Text>
          </div>
        )}
      </div>
    </div>
  );
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function highlightExcerpt(text: string, query: string): React.ReactNode {
  const source = text || '…';
  const trimmed = query.trim();
  if (!trimmed) return source;
  const terms = Array.from(
    new Set(
      trimmed
        .split(/\s+/)
        .map((term) => escapeRegExp(term))
        .filter(Boolean),
    ),
  ).sort((a, b) => b.length - a.length);
  if (!terms.length) return source;
  let re: RegExp;
  try {
    re = new RegExp('(' + terms.join('|') + ')', 'gi');
  } catch {
    return source;
  }
  const parts = source.split(re);
  if (parts.length <= 1) return source;
  return parts.map((part, index) =>
    index % 2 === 1 ? (
      <mark key={index} className="bt-reader-search-mark">
        {part}
      </mark>
    ) : (
      <React.Fragment key={index}>{part}</React.Fragment>
    ),
  );
}

function progressFraction(value: number): number {
  if (!Number.isFinite(value)) return 0;
  const scaled = value > 1 ? value / 100 : value;
  return Math.max(0, Math.min(1, scaled));
}

export function ReaderSearchPanel({
  engine,
  isMobile,
  onSelect,
  onClose,
}: ReaderSearchPanelProps) {
  const [query, setQuery] = useState('');
  const [searchedQuery, setSearchedQuery] = useState('');
  const [results, setResults] = useState<ReaderSearchResult[] | null>(null);
  const [searching, setSearching] = useState(false);
  const [progress, setProgress] = useState(0);
  const [error, setError] = useState('');
  const abortRef = useRef<AbortController | null>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const queryRef = useRef('');
  queryRef.current = query;

  const cancelCurrent = useCallback(() => {
    if (abortRef.current) {
      abortRef.current.abort();
      abortRef.current = null;
    }
  }, []);

  useEffect(() => {
    if (isMobile) return undefined;
    const timer = window.setTimeout(() => {
      try {
        inputRef.current?.focus({preventScroll: true});
      } catch {
        inputRef.current?.focus();
      }
    }, 140);
    return () => window.clearTimeout(timer);
  }, [isMobile]);

  useEffect(
    () => () => {
      if (abortRef.current) {
        abortRef.current.abort();
        abortRef.current = null;
      }
    },
    [],
  );

  const runSearch = useCallback(
    async (rawQuery?: string) => {
      const q = String(rawQuery ?? queryRef.current).trim();
      if (!q) {
        setResults(null);
        setSearchedQuery('');
        setError('');
        return;
      }
      const search = engine?.search;
      if (!engine || typeof search !== 'function') {
        setResults(null);
        setSearchedQuery(q);
        setError('Поиск недоступен для этой книги');
        return;
      }
      cancelCurrent();
      const controller = new AbortController();
      abortRef.current = controller;
      setSearching(true);
      setProgress(0);
      setError('');
      setResults(null);
      setSearchedQuery(q);
      try {
        const found = await search.call(engine, q, controller.signal, (value: number) => {
          if (!controller.signal.aborted) setProgress(progressFraction(value));
        });
        if (controller.signal.aborted || abortRef.current !== controller) return;
        setResults(Array.isArray(found) ? found : []);
        setProgress(1);
      } catch (err) {
        if (controller.signal.aborted || abortRef.current !== controller) return;
        setError(errorMessage(err) || 'Не удалось выполнить поиск');
        setResults([]);
      } finally {
        if (abortRef.current === controller) {
          abortRef.current = null;
          setSearching(false);
        }
      }
    },
    [cancelCurrent, engine],
  );

  const handleQueryUpdate = useCallback(
    (value: string) => {
      setQuery(value);
      if (searching) {
        cancelCurrent();
        setSearching(false);
        setProgress(0);
      }
      if (!value.trim()) {
        setResults(null);
        setSearchedQuery('');
        setError('');
        try {
          engine?.clearSearch?.();
        } catch (err) {
          console.error(err);
        }
      }
    },
    [cancelCurrent, engine, searching],
  );

  const percent = Math.round(progress * 100);
  const highlightQuery = searchedQuery || query;
  const resultCount = results ? results.length : 0;

  return (
    <div className="bt-reader-panel bt-reader-search">
      <PanelHeader title="Поиск по книге" isMobile={isMobile} onClose={onClose} />

      <div className="bt-reader-search-form" role="search">
        <TextInput
          controlRef={inputRef}
          className="bt-reader-search-input"
          size={isMobile ? 'l' : 'm'}
          value={query}
          onUpdate={handleQueryUpdate}
          placeholder="Поиск по книге"
          hasClear
          startContent={<Magnifier width={16} height={16} />}
          onKeyDown={(event) => {
            if (event.key === 'Enter') {
              event.preventDefault();
              void runSearch();
            }
          }}
          aria-label="Поиск по книге"
        />
        <Button
          view="action"
          size={isMobile ? 'l' : 'm'}
          className="bt-reader-search-submit"
          onClick={() => void runSearch()}
          disabled={!query.trim()}
          aria-label="Найти"
        >
          Найти
        </Button>
      </div>

      <div className="bt-reader-panel-scroll bt-reader-search-scroll">
        {searching ? (
          <div className="bt-reader-search-status" role="status" aria-live="polite">
            <div className="bt-reader-search-status-row">
              <Spin size="s" />
              <Text variant="body-2" color="secondary">
                {percent > 0 ? 'Поиск по книге… ' + percent + '%' : 'Ищем по книге…'}
              </Text>
            </div>
            <Progress
              value={percent}
              size="xs"
              className="bt-reader-accent-progress"
            />
          </div>
        ) : null}

        {!searching && error ? (
          <div className="bt-reader-empty" role="alert">
            <Text variant="subheader-2">Поиск не удался</Text>
            <Text variant="body-2" color="secondary">
              {error}
            </Text>
          </div>
        ) : null}

        {!searching && !error && results !== null ? (
          <>
            <Text variant="caption-1" color="secondary" className="bt-reader-search-count" role="status">
              {resultCount > 0
                ? 'Найдено: ' + resultCount + ' ' + plural(resultCount, 'совпадение', 'совпадения', 'совпадений')
                : 'Совпадений нет'}
            </Text>
            {resultCount > 0 ? (
              <div className="bt-reader-search-results">
                {results.map((result, index) => {
                  const fraction =
                    typeof result.fraction === 'number' && Number.isFinite(result.fraction)
                      ? Math.max(0, Math.min(1, result.fraction))
                      : null;
                  return (
                    <Button
                      key={result.id || result.locator || String(index)}
                      view="flat"
                      size="m"
                      className="bt-reader-search-item"
                      onClick={() => onSelect(result)}
                    >
                      <span className="bt-reader-search-excerpt">
                        {highlightExcerpt(result.excerpt, highlightQuery)}
                      </span>
                      {result.chapterTitle || fraction !== null || typeof result.page === 'number' ? (
                        <span className="bt-reader-search-meta">
                          {result.chapterTitle ? (
                            <span className="bt-reader-search-chapter">{result.chapterTitle}</span>
                          ) : null}
                          {typeof result.page === 'number' ? (
                            <span className="bt-reader-search-percent">
                              {fraction !== null
                                ? readerPercentText(fraction * 100)
                                : 'с. ' + result.page}
                            </span>
                          ) : fraction !== null ? (
                            <span className="bt-reader-search-percent">
                              {readerPercentText(fraction * 100)}
                            </span>
                          ) : null}
                        </span>
                      ) : null}
                    </Button>
                  );
                })}
              </div>
            ) : (
              <div className="bt-reader-empty">
                <Text variant="subheader-2">Ничего не найдено</Text>
                <Text variant="body-2" color="secondary">
                  Попробуйте изменить запрос или проверить раскладку клавиатуры.
                </Text>
              </div>
            )}
          </>
        ) : null}

        {!searching && !error && results === null ? (
          <div className="bt-reader-empty bt-reader-empty--hint">
            <Magnifier width={22} height={22} />
            <Text variant="subheader-2">Поиск по тексту книги</Text>
            <Text variant="body-2" color="secondary">
              Введите слово или фразу и нажмите Enter — читалка найдёт совпадения и покажет главы.
            </Text>
          </div>
        ) : null}
      </div>
    </div>
  );
}

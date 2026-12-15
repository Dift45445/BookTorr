import React, {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ChangeEvent,
} from 'react';
import {
  ActionTooltip,
  Alert,
  Button,
  Card,
  Flex,
  Label,
  Menu,
  MenuDivider,
  MenuItem,
  MenuTrigger,
  SegmentedRadioGroup,
  Spin,
  Text,
  TextInput,
} from '@gravity-ui/uikit';
import {
  ArrowRight,
  ArrowRotateRight,
  ArrowUpArrowDown,
  Database,
  FolderOpen,
  LayoutColumns3,
  LayoutList,
  Magnifier,
  PersonPlus,
  Sliders,
} from '@gravity-ui/icons';
import {api, assetURL, errorMessage} from '../api';
import {BookCover, bookCoverURL} from '../components/BookCover';
import {BookCard} from '../components/BookCard';
import {CollectionDialog} from '../components/CollectionDialog';
import {ShelfBookDialog} from '../components/ShelfBookDialog';
import {ShelfCollectionCard} from '../components/ShelfCollectionCard';
import {ShelfCollectionDialog} from '../components/ShelfCollectionDialog';
import {ShelfSeriesSuggestionCard} from '../components/ShelfSeriesSuggestionCard';
import {ShelfSortSettingsDialog} from '../components/ShelfSortSettingsDialog';
import {useApp} from '../app-context';
import {useIsMobile} from '../hooks';
import {authorNames} from '../utils';
import {EmptyState} from '../components/ui';
import {LiveLibImportDialog} from '../components/LiveLibImportDialog';
import {clampShelfCoverScale, type BooksView} from '../prefs';
import {
  filterShelf,
  groupShelf,
  parseShelfCollectionRules,
  shelfCollectionItems,
  type ShelfGroup,
  type ShelfOrder,
} from '../shelf-utils';
import type {Collection, ShelfCollection, ShelfItem, ShelfResponse} from '../types';

type ShelfTab = 'books' | 'favorites' | 'authors' | 'collections';
type SortSettingsTab = 'order' | 'years' | 'collections';

function findScrollParent(element: HTMLElement): HTMLElement | null {
  let node: HTMLElement | null = element.parentElement;
  while (node && node !== document.body && node !== document.documentElement) {
    const style = window.getComputedStyle(node);
    const overflowY = style.overflowY;
    if ((overflowY === 'auto' || overflowY === 'scroll' || overflowY === 'overlay') && node.scrollHeight > node.clientHeight + 1) {
      return node;
    }
    node = node.parentElement;
  }
  return null;
}

export function ShelfPage() {
  const app = useApp();
  const {shelf, loadShelf, updateShelfOrder, openShelfFolder, toast, prefs, updatePrefs, shelfCollectionsVersion} =
    app;
  const isMobile = useIsMobile();
  const [busy, setBusy] = useState(false);
  const [tab, setTab] = useState<ShelfTab>('books');
  const [importFile, setImportFile] = useState<File | null>(null);
  const [importOpen, setImportOpen] = useState(false);
  const importInput = useRef<HTMLInputElement>(null);

  const [searchQuery, setSearchQuery] = useState('');
  const [searchItems, setSearchItems] = useState<ShelfItem[] | null>(null);
  const [searchLoading, setSearchLoading] = useState(false);
  const [searchError, setSearchError] = useState('');

  const [collections, setCollections] = useState<ShelfCollection[]>([]);
  const [activeCollectionId, setActiveCollectionId] = useState<number | null>(null);
  const [activeShelfCollection, setActiveShelfCollection] = useState<ShelfCollection | null>(null);
  const [assemblingSeriesKey, setAssemblingSeriesKey] = useState<string | null>(null);

  const [sortMode, setSortMode] = useState(false);
  const [sortSettingsOpen, setSortSettingsOpen] = useState(false);
  const [sortSettingsPreselect, setSortSettingsPreselect] = useState<number | null>(null);
  const [sortSettingsInitialTab, setSortSettingsInitialTab] = useState<SortSettingsTab | undefined>(
    undefined,
  );
  const [order, setOrder] = useState<ShelfOrder>('manual');
  const [groupBy, setGroupBy] = useState<ShelfGroup>('none');
  const [yearDecade, setYearDecade] = useState('all');
  const [sortSelectedId, setSortSelectedId] = useState<number | null>(null);

  const [detailsItem, setDetailsItem] = useState<ShelfItem | null>(null);
  const [detailsCoverRect, setDetailsCoverRect] = useState<DOMRect | null>(null);
  const [seriesCollection, setSeriesCollection] = useState<Collection | null>(null);

  // Drag-and-drop state for manual reordering (long press on a card).
  const [dragBookId, setDragBookId] = useState<number | null>(null);
  const [dragPreviewIds, setDragPreviewIds] = useState<number[] | null>(null);
  const dragBookIdRef = useRef<number | null>(null);
  const dragCleanupRef = useRef<(() => void) | null>(null);
  const suppressSortTapRef = useRef(0);
  const pendingFlipRef = useRef<Map<number, DOMRect> | null>(null);
  const pendingDropRef = useRef<{bookId: number; rect: DOMRect} | null>(null);
  const shelfRef = useRef(shelf);
  shelfRef.current = shelf;

  const coverScale = clampShelfCoverScale(prefs.shelfCoverScale);
  const shelfStyle = {'--bt-cover-scale': String(coverScale)} as React.CSSProperties;

  const loadCollections = useCallback(async () => {
    try {
      const data = await api<{collections: ShelfCollection[]}>('/api/shelf-collections');
      setCollections(data.collections || []);
    } catch (err) {
      console.error(err);
    }
  }, []);

  const onImportFile = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0] || null;
    event.target.value = '';
    if (!file) return;
    setImportFile(file);
    setImportOpen(true);
  };

  useEffect(() => {
    void loadShelf();
    void loadCollections();
  }, [loadShelf, loadCollections, shelfCollectionsVersion]);

  useEffect(() => {
    const q = searchQuery.trim();
    if (!q) {
      setSearchItems(null);
      setSearchLoading(false);
      setSearchError('');
      return;
    }
    let cancelled = false;
    setSearchLoading(true);
    setSearchError('');
    const timer = window.setTimeout(async () => {
      try {
        const data = await api<ShelfResponse>('/api/shelf?q=' + encodeURIComponent(q));
        if (!cancelled) setSearchItems(data.items || []);
      } catch (err) {
        if (!cancelled) setSearchError(errorMessage(err));
      } finally {
        if (!cancelled) setSearchLoading(false);
      }
    }, 250);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [searchQuery, shelf]);

  useEffect(() => {
    return () => {
      dragCleanupRef.current?.();
    };
  }, []);

  const refresh = async () => {
    setBusy(true);
    try {
      await loadShelf();
      await loadCollections();
      toast('Полка обновлена', 'success');
    } finally {
      setBusy(false);
    }
  };

  const activeCollection = useMemo(
    () => collections.find((collection) => collection.id === activeCollectionId) || null,
    [collections, activeCollectionId],
  );

  // Smart suggestion: cycles with two or more shelf books that do not have a
  // dedicated user collection yet.
  const seriesSuggestions = useMemo(() => {
    const groups = new Map<string, {key: string; name: string; items: ShelfItem[]}>();
    for (const item of shelf) {
      const raw = String(item.book.series || '').trim();
      if (!raw) continue;
      const key = raw.toLocaleLowerCase('ru');
      let group = groups.get(key);
      if (!group) {
        group = {key, name: raw, items: []};
        groups.set(key, group);
      }
      group.items.push(item);
    }
    const result: Array<{key: string; name: string; items: ShelfItem[]}> = [];
    for (const group of groups.values()) {
      if (group.items.length < 2) continue;
      const lower = group.name.toLocaleLowerCase('ru');
      const already = collections.some((collection) => {
        const nameMatches = collection.name.trim().toLocaleLowerCase('ru') === lower;
        if (nameMatches) {
          if (collection.kind === 'smart') return true;
          const ids = new Set(collection.book_ids || []);
          return group.items.every((item) => ids.has(item.book_id));
        }
        if (collection.kind === 'smart') {
          const rules = parseShelfCollectionRules(collection);
          if ((rules.series || '').trim().toLocaleLowerCase('ru') === lower) return true;
        }
        return false;
      });
      if (!already) result.push(group);
    }
    return result.sort(
      (a, b) => b.items.length - a.items.length || a.name.localeCompare(b.name, 'ru'),
    );
  }, [shelf, collections]);

  const baseItems = searchQuery.trim() ? searchItems || [] : shelf;
  const filteredItems = useMemo(
    () => filterShelf(baseItems, {yearDecade, collection: activeCollection}),
    [baseItems, yearDecade, activeCollection],
  );

  const manualEnabled =
    sortMode &&
    order === 'manual' &&
    groupBy === 'none' &&
    yearDecade === 'all' &&
    !activeCollectionId &&
    !searchQuery.trim();

  const displayShelf = useMemo(() => {
    if (!manualEnabled || !dragPreviewIds) return shelf;
    const byId = new Map(shelf.map((item) => [item.book_id, item]));
    const next: ShelfItem[] = [];
    const seen = new Set<number>();
    for (const id of dragPreviewIds) {
      const item = byId.get(id);
      if (item && !seen.has(id)) {
        next.push(item);
        seen.add(id);
      }
    }
    for (const item of shelf) {
      if (!seen.has(item.book_id)) next.push(item);
    }
    return next;
  }, [shelf, manualEnabled, dragPreviewIds]);

  const sortSections = useMemo(() => {
    if (!sortMode) return [];
    if (manualEnabled) return groupShelf(displayShelf, 'manual', 'none');
    const items = filterShelf(shelf, {yearDecade, collection: activeCollection});
    return groupShelf(items, order, groupBy);
  }, [sortMode, manualEnabled, displayShelf, shelf, yearDecade, activeCollection, order, groupBy]);

  const sortSelectedItem = sortSelectedId
    ? shelf.find((item) => item.book_id === sortSelectedId) || null
    : null;

  const liveDetailsItem = detailsItem
    ? shelf.find((item) => item.book_id === detailsItem.book_id) || detailsItem
    : null;

  const captureSortRects = () => {
    const rects = new Map<number, DOMRect>();
    document
      .querySelectorAll<HTMLElement>('.bt-sort-item[data-sort-book-id]')
      .forEach((element) => {
        const id = Number(element.dataset.sortBookId);
        if (Number.isFinite(id)) rects.set(id, element.getBoundingClientRect());
      });
    return rects;
  };

  // FLIP: cards that change place after a reorder slide instead of jumping.
  useLayoutEffect(() => {
    if (!sortMode) return;
    const rects = pendingFlipRef.current;
    if (rects) {
      pendingFlipRef.current = null;
      document
        .querySelectorAll<HTMLElement>('.bt-sort-item[data-sort-book-id]')
        .forEach((element) => {
          const id = Number(element.dataset.sortBookId);
          if (clickDragActive(id)) return;
          const old = rects.get(id);
          if (!old) return;
          const now = element.getBoundingClientRect();
          const dy = old.top - now.top;
          if (Math.abs(dy) < 0.5) return;
          element.animate(
            [{transform: `translateY(${dy}px)`}, {transform: 'none'}],
            {duration: 190, easing: 'cubic-bezier(0.2, 0.7, 0.2, 1)'},
          );
        });
    }
    const drop = pendingDropRef.current;
    if (drop && dragBookId === null) {
      pendingDropRef.current = null;
      const element = document.querySelector<HTMLElement>(
        '.bt-sort-item[data-sort-book-id="' + drop.bookId + '"]',
      );
      if (element) {
        const now = element.getBoundingClientRect();
        const dx = drop.rect.left - now.left;
        const dy = drop.rect.top - now.top;
        if (Math.hypot(dx, dy) >= 1) {
          element.animate(
            [
              {transform: `translate(${dx}px, ${dy}px) scale(1.02)`, opacity: 0.9},
              {transform: 'none', opacity: 1},
            ],
            {duration: 200, easing: 'cubic-bezier(0.2, 0.7, 0.2, 1)'},
          );
        }
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dragPreviewIds, shelf, sortMode, dragBookId]);

  function clickDragActive(id: number): boolean {
    return dragBookIdRef.current !== null && dragBookIdRef.current === id && dragPreviewIds !== null;
  }

  const moveSelected = (insertIndex: number) => {
    if (!sortSelectedId || !manualEnabled) return;
    const ids = shelf.map((item) => item.book_id);
    const from = ids.indexOf(sortSelectedId);
    if (from < 0) return;
    const without = ids.filter((id) => id !== sortSelectedId);
    const adjusted = from < insertIndex ? insertIndex - 1 : insertIndex;
    if (adjusted === from) {
      setSortSelectedId(null);
      return;
    }
    without.splice(adjusted, 0, sortSelectedId);
    setSortSelectedId(null);
    void updateShelfOrder(without);
  };

  const cancelDrag = () => {
    const cleanup = dragCleanupRef.current;
    if (cleanup) cleanup();
  };

  const handleSortPointerDown = (event: React.PointerEvent<HTMLDivElement>, item: ShelfItem) => {
    if (!manualEnabled || dragCleanupRef.current) return;
    if (event.pointerType === 'mouse' && event.button !== 0) return;
    const target = event.target as HTMLElement | null;
    if (target?.closest('button, a, input, textarea, select, label')) return;

    const element = event.currentTarget;
    const pointerId = event.pointerId;
    const startX = event.clientX;
    const startY = event.clientY;
    const startIds = shelfRef.current.map((entry) => entry.book_id);
    let lastX = startX;
    let lastY = startY;
    let active = false;
    let ghost: HTMLElement | null = null;
    let offsetX = 0;
    let offsetY = 0;
    let previewIds: number[] | null = null;
    let raf = 0;
    let timer: number | null = null;
    let scrollParent: HTMLElement | null = null;

    function preventTouchMove(ev: TouchEvent) {
      if (ev.cancelable) ev.preventDefault();
    }

    function cleanupBase() {
      if (timer !== null) {
        window.clearTimeout(timer);
        timer = null;
      }
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
      window.removeEventListener('pointercancel', onCancel);
      window.removeEventListener('touchmove', preventTouchMove);
      if (raf) {
        window.cancelAnimationFrame(raf);
        raf = 0;
      }
      document.body.classList.remove('bt-shelf-reordering');
      if (ghost && ghost.parentNode) ghost.parentNode.removeChild(ghost);
      ghost = null;
      dragCleanupRef.current = null;
    }

    function moveGhost() {
      if (!ghost) return;
      const left = lastX - offsetX;
      const top = lastY - offsetY;
      ghost.style.transform = `translate3d(${left}px, ${top}px, 0) scale(1.02)`;
    }

    function updateTarget() {
      if (!active) return;
      const current = previewIds || startIds;
      const others = current.filter((id) => id !== item.book_id);
      const elements = new Map<number, HTMLElement>();
      document
        .querySelectorAll<HTMLElement>('.bt-sort-item[data-sort-book-id]')
        .forEach((node) => {
          const id = Number(node.dataset.sortBookId);
          if (Number.isFinite(id)) elements.set(id, node);
        });
      let insertAt = others.length;
      for (let i = 0; i < others.length; i++) {
        const node = elements.get(others[i]);
        if (!node) continue;
        const rect = node.getBoundingClientRect();
        if (lastY < rect.top + rect.height / 2) {
          insertAt = i;
          break;
        }
      }
      const next = others.slice();
      next.splice(insertAt, 0, item.book_id);
      if (next.length === current.length && next.every((id, i) => id === current[i])) return;
      pendingFlipRef.current = captureSortRects();
      previewIds = next;
      setDragPreviewIds(next);
    }

    function autoScrollTick() {
      if (!active) return;
      const edge = 90;
      let moved = false;
      if (scrollParent) {
        const rect = scrollParent.getBoundingClientRect();
        let delta = 0;
        if (lastY < rect.top + edge) {
          delta = -Math.ceil((rect.top + edge - lastY) / 7);
        } else if (lastY > rect.bottom - edge) {
          delta = Math.ceil((lastY - (rect.bottom - edge)) / 7);
        }
        if (delta) {
          const before = scrollParent.scrollTop;
          scrollParent.scrollTop += delta;
          moved = scrollParent.scrollTop !== before;
        }
      } else {
        let delta = 0;
        if (lastY < edge) delta = -Math.ceil((edge - lastY) / 7);
        else if (lastY > window.innerHeight - edge) {
          delta = Math.ceil((lastY - (window.innerHeight - edge)) / 7);
        }
        if (delta) {
          const before = window.scrollY;
          window.scrollBy(0, delta);
          moved = window.scrollY !== before;
        }
      }
      if (moved) updateTarget();
      raf = window.requestAnimationFrame(autoScrollTick);
    }

    function activate() {
      if (!active) {
        active = true;
        timer = null;
        suppressSortTapRef.current = Date.now() + 1000;
        setSortSelectedId(null);
        const rect = element.getBoundingClientRect();
        offsetX = lastX - rect.left;
        offsetY = lastY - rect.top;
        const clone = element.cloneNode(true) as HTMLElement;
        clone.classList.remove('bt-sort-item', 'bt-sort-item--dragging');
        clone.classList.add('bt-sort-drag-ghost');
        clone.removeAttribute('data-sort-book-id');
        clone.removeAttribute('tabindex');
        clone.setAttribute('aria-hidden', 'true');
        clone.style.width = rect.width + 'px';
        clone.style.height = rect.height + 'px';
        document.body.appendChild(clone);
        ghost = clone;
        moveGhost();
        document.body.classList.add('bt-shelf-reordering');
        window.addEventListener('touchmove', preventTouchMove, {passive: false});
        dragBookIdRef.current = item.book_id;
        previewIds = startIds;
        setDragBookId(item.book_id);
        setDragPreviewIds(startIds);
        scrollParent = findScrollParent(element);
        updateTarget();
        raf = window.requestAnimationFrame(autoScrollTick);
      }
    }

    function finishActive() {
      const finalIds = previewIds || startIds;
      const ghostRect = ghost ? ghost.getBoundingClientRect() : null;
      cleanupBase();
      suppressSortTapRef.current = Date.now() + 400;
      if (ghostRect) pendingDropRef.current = {bookId: item.book_id, rect: ghostRect};
      dragBookIdRef.current = null;
      const changed =
        finalIds.length !== startIds.length || finalIds.some((id, index) => id !== startIds[index]);
      setDragBookId(null);
      setSortSelectedId(null);
      setDragPreviewIds(null);
      if (changed) void updateShelfOrder(finalIds);
    }

    function cancelActive() {
      cleanupBase();
      suppressSortTapRef.current = Date.now() + 400;
      dragBookIdRef.current = null;
      pendingFlipRef.current = null;
      setDragBookId(null);
      setDragPreviewIds(null);
    }

    function onMove(ev: PointerEvent) {
      if (ev.pointerId !== pointerId) return;
      lastX = ev.clientX;
      lastY = ev.clientY;
      if (!active) {
        if (Math.hypot(lastX - startX, lastY - startY) > 8) cleanupBase();
        return;
      }
      if (ev.cancelable) ev.preventDefault();
      moveGhost();
      updateTarget();
    }

    function onUp(ev: PointerEvent) {
      if (ev.pointerId !== pointerId) return;
      if (active) finishActive();
      else cleanupBase();
    }

    function onCancel(ev: PointerEvent) {
      if (ev.pointerId !== pointerId) return;
      if (active) cancelActive();
      else cleanupBase();
    }

    window.addEventListener('pointermove', onMove, {passive: false});
    window.addEventListener('pointerup', onUp);
    window.addEventListener('pointercancel', onCancel);
    timer = window.setTimeout(activate, event.pointerType === 'mouse' ? 180 : 320);
    dragCleanupRef.current = () => {
      if (active) cancelActive();
      else cleanupBase();
    };
  };

  const enterSortMode = () => {
    setSearchQuery('');
    setSortMode(true);
    setSortSelectedId(null);
  };

  const exitSortMode = () => {
    cancelDrag();
    setSortMode(false);
    setSortSelectedId(null);
  };

  const openSortSettings = (
    preselect?: number | null,
    initialTab?: SortSettingsTab,
  ) => {
    cancelDrag();
    setSortSettingsPreselect(preselect || null);
    setSortSettingsInitialTab(initialTab);
    setSortSettingsOpen(true);
  };

  const openDetails = (item: ShelfItem, coverRect?: DOMRect | null) => {
    setDetailsItem(item);
    setDetailsCoverRect(coverRect || null);
  };

  const openSeries = useCallback(
    async (seriesName: string) => {
      try {
        const collection = await api<Collection>(
          '/api/series?name=' + encodeURIComponent(seriesName),
        );
        setDetailsItem(null);
        setDetailsCoverRect(null);
        setSeriesCollection(collection);
      } catch (err) {
        const message = errorMessage(err);
        toast(
          /not found/i.test(message) ? 'Цикл не найден в каталоге' : message,
          'danger',
          6000,
        );
      }
    },
    [toast],
  );

  const assembleSeriesCollection = useCallback(
    async (name: string, bookIds: number[], reveal: boolean) => {
      const trimmed = name.trim();
      if (!trimmed) return;
      const uniqueIds = Array.from(new Set(bookIds.filter((id) => id > 0)));
      if (!uniqueIds.length) {
        toast('На полке пока нет книг этого цикла — сначала скачайте книги', 'info');
        return;
      }
      const lower = trimmed.toLocaleLowerCase('ru');
      const existing = collections.find(
        (collection) => collection.name.trim().toLocaleLowerCase('ru') === lower,
      );
      const smartExisting = collections.find(
        (collection) =>
          collection.kind === 'smart' &&
          (parseShelfCollectionRules(collection).series || '').trim().toLocaleLowerCase('ru') ===
            lower,
      );
      try {
        if (existing) {
          if (existing.kind === 'smart') {
            toast('Коллекция «' + existing.name + '» уже есть в разделе «Коллекции»', 'info');
          } else {
            const currentIds = existing.book_ids || [];
            const merged = Array.from(new Set([...currentIds, ...uniqueIds]));
            if (merged.length === currentIds.length) {
              toast('Коллекция «' + existing.name + '» уже актуальна', 'info');
            } else {
              await api('/api/shelf-collections/' + existing.id, {
                method: 'PUT',
                body: {name: existing.name, kind: 'static', rules: '{}', book_ids: merged},
              });
              await loadCollections();
              toast('Коллекция «' + existing.name + '» дополнена', 'success');
            }
          }
        } else if (smartExisting) {
          toast('Коллекция «' + smartExisting.name + '» уже есть в разделе «Коллекции»', 'info');
        } else {
          await api('/api/shelf-collections', {
            method: 'POST',
            body: {name: trimmed, kind: 'static', rules: '{}', book_ids: uniqueIds},
          });
          await loadCollections();
          toast('Коллекция «' + trimmed + '» собрана и добавлена в раздел «Коллекции»', 'success');
        }
        if (reveal) {
          setSeriesCollection(null);
          setTab('collections');
        }
      } catch (err) {
        toast(errorMessage(err), 'danger', 6000);
      }
    },
    [collections, loadCollections, toast],
  );

  const assembleSuggestion = async (suggestion: {key: string; name: string; items: ShelfItem[]}) => {
    if (assemblingSeriesKey) return;
    setAssemblingSeriesKey(suggestion.key);
    try {
      await assembleSeriesCollection(
        suggestion.name,
        suggestion.items.map((item) => item.book_id),
        false,
      );
    } finally {
      setAssemblingSeriesKey(null);
    }
  };

  const filterChips = (
    <div className="bt-shelf-chips" aria-label="Фильтры полки">
      <Button
        view={!activeCollectionId ? 'action' : 'outlined'}
        size="s"
        onClick={() => setActiveCollectionId(null)}
      >
        Все книги
      </Button>
      {collections.map((collection) => {
        const count = shelfCollectionItems(shelf, collection).length;
        return (
          <Button
            key={collection.id}
            view={activeCollectionId === collection.id ? 'action' : 'outlined'}
            size="s"
            onClick={() =>
              setActiveCollectionId(activeCollectionId === collection.id ? null : collection.id)
            }
          >
            {collection.name} · {count}
          </Button>
        );
      })}
      {yearDecade !== 'all' ? (
        <Label
          type="close"
          size="s"
          theme="info"
          onCloseClick={() => setYearDecade('all')}
          closeButtonLabel="Сбросить фильтр по годам"
        >
          Годы: {yearDecade}-е
        </Label>
      ) : null}
    </div>
  );

  return (
    <div className="bt-page">
      <Card view="raised" className="bt-shelf-header">
        <div className="bt-shelf-header-top">
          <div className="bt-shelf-heading">
            <Text as="h1" variant="header-2" className="bt-title">
              Моя полка
            </Text>
            <Text as="p" color="secondary" className="bt-subtitle">
              Скачанные книги, избранное и любимые авторы.
            </Text>
          </div>
          <div className="bt-shelf-head-actions">
            <input
              ref={importInput}
              type="file"
              accept=".csv,text/csv"
              hidden
              onChange={onImportFile}
            />
            <Menu
              size="m"
              placement="bottom-end"
              trigger={
                <MenuTrigger
                  view="outlined"
                  size={isMobile ? 'l' : 'm'}
                  className="bt-shelf-menu-button"
                  aria-label="Действия полки"
                />
              }
            >
              <MenuItem
                icon={<Database width={16} height={16} />}
                onClick={() => importInput.current?.click()}
              >
                Добавить CSV LiveLib
              </MenuItem>
              <MenuDivider />
              <MenuItem
                icon={<FolderOpen width={16} height={16} />}
                onClick={() => void openShelfFolder()}
              >
                Открыть папку книг
              </MenuItem>
              <MenuItem
                icon={<ArrowRotateRight width={16} height={16} />}
                disabled={busy}
                onClick={() => void refresh()}
              >
                Обновить полку
              </MenuItem>
            </Menu>
          </div>
        </div>

        <div className="bt-shelf-header-tabs">
          <SegmentedRadioGroup
            value={tab}
            onUpdate={(value) => {
              cancelDrag();
              setTab(value as ShelfTab);
              setSortMode(false);
              setSortSelectedId(null);
            }}
            options={[
              {value: 'books', content: 'Книги'},
              {value: 'favorites', content: 'Избранное'},
              {value: 'authors', content: 'Любимые авторы'},
              {value: 'collections', content: 'Коллекции'},
            ]}
            className="bt-shelf-tabs"
          />
        </div>

        {tab === 'books' && !sortMode ? (
          <div className="bt-shelf-header-tools">
            <div className="bt-shelf-toolbar-row">
              <TextInput
                size="l"
                value={searchQuery}
                onUpdate={setSearchQuery}
                placeholder="Поиск по полке: название, автор, аннотация…"
                aria-label="Поиск по полке"
                startContent={<Magnifier width={16} height={16} />}
                hasClear
                className="bt-shelf-search"
              />
              <div className="bt-shelf-view-controls">
                <SegmentedRadioGroup
                  size="s"
                  value={prefs.shelfView}
                  onUpdate={(value) => updatePrefs({shelfView: value as BooksView})}
                  options={[
                    {
                      value: 'grid',
                      content: (
                        <span className="bt-view-option">
                          <LayoutColumns3 width={14} height={14} />
                          Плитки
                        </span>
                      ),
                    },
                    {
                      value: 'list',
                      content: (
                        <span className="bt-view-option">
                          <LayoutList width={14} height={14} />
                          Список
                        </span>
                      ),
                    },
                  ]}
                  aria-label="Вид карточек на полке"
                  className="bt-shelf-view-toggle"
                />
                <ActionTooltip title="Сортировать полку">
                  <Button
                    view="outlined"
                    size="s"
                    className="bt-shelf-sort-button"
                    aria-label="Сортировать полку"
                    onClick={enterSortMode}
                  >
                    <Button.Icon>
                      <ArrowUpArrowDown />
                    </Button.Icon>
                  </Button>
                </ActionTooltip>
              </div>
            </div>
            {searchQuery.trim() ? (
              <Text color="secondary" className="bt-shelf-search-meta">
                {searchLoading && searchItems === null
                  ? 'Ищем по полке…'
                  : 'Найдено ' +
                    filteredItems.length +
                    ' из ' +
                    shelf.length +
                    (activeCollection || yearDecade !== 'all' ? ' (с учётом фильтра)' : '')}
              </Text>
            ) : null}
            {searchError ? (
              <Alert theme="danger" view="outlined" title="Ошибка поиска" message={searchError} />
            ) : null}
          </div>
        ) : null}
      </Card>

      {tab === 'books' ? (
        <>
          {collections.length || activeCollection || yearDecade !== 'all' ? filterChips : null}
          {!sortMode ? (
            <div className="bt-shelf-books" style={shelfStyle}>
              {searchLoading && searchQuery.trim() && searchItems === null ? (
                <Card view="outlined" className="bt-shelf-search-loading">
                  <Spin size="m" />
                  <Text color="secondary">Ищем по названию, автору и аннотации…</Text>
                </Card>
              ) : filteredItems.length ? (
                <div
                  className={
                    prefs.shelfView === 'list'
                      ? 'bt-book-grid bt-book-grid--list'
                      : 'bt-book-grid'
                  }
                >
                  {filteredItems.map((item) => (
                    <BookCard
                      key={item.id}
                      book={item.book}
                      shelfItem={item}
                      onOpenDetails={openDetails}
                      onOpenSeries={openSeries}
                      searchQuery={searchQuery}
                    />
                  ))}
                </div>
              ) : (
                <EmptyState
                  title={
                    searchQuery.trim()
                      ? 'Ничего не найдено'
                      : activeCollection
                        ? 'В коллекции пока нет книг'
                        : yearDecade !== 'all'
                          ? 'Нет книг за выбранные годы'
                          : 'Полка пуста'
                  }
                >
                  {searchQuery.trim()
                    ? 'Попробуйте изменить запрос или очистить поиск.'
                    : activeCollection || yearDecade !== 'all'
                      ? 'Сбросьте фильтр, чтобы увидеть все книги на полке.'
                      : 'Найдите книгу в каталоге и нажмите «Скачать».'}
                </EmptyState>
              )}
            </div>
          ) : (
            <>
              <div className="bt-sort-toolbar">
                <div className="bt-sort-toolbar-info">
                  <Text variant="subheader-1">Сортировка полки</Text>
                  <Text color="secondary" variant="caption-2">
                    {manualEnabled
                      ? dragBookId !== null
                        ? 'Отпустите книгу, чтобы закрепить новое место'
                        : 'Зажмите книгу и перетащите её на нужное место'
                      : 'Ручная перестановка доступна в «Мой порядок» без фильтров и группировки'}
                  </Text>
                </div>
                <div className="bt-sort-toolbar-actions">
                  <Button
                    view="outlined"
                    size={isMobile ? 'm' : 's'}
                    onClick={() => openSortSettings()}
                  >
                    <Button.Icon>
                      <Sliders />
                    </Button.Icon>
                    Настроить
                  </Button>
                  <Button view="action" size={isMobile ? 'm' : 's'} onClick={exitSortMode}>
                    Готово
                  </Button>
                </div>
              </div>
              <div className="bt-shelf-books" style={shelfStyle}>
                {sortSections.map((section) => (
                  <section key={section.key} className="bt-sort-group">
                    {section.label ? (
                      <div className="bt-sort-group-head">
                        <Text variant="subheader-2">{section.label}</Text>
                        <Label size="xs" theme="normal">
                          {section.items.length}
                        </Label>
                      </div>
                    ) : null}
                    <div className="bt-sort-list">
                      {section.items.map((item) => (
                        <div
                          key={item.book_id}
                          className={
                            'bt-sort-item' +
                            (dragBookId === item.book_id ? ' bt-sort-item--dragging' : '')
                          }
                          data-sort-book-id={manualEnabled ? item.book_id : undefined}
                          onPointerDown={
                            manualEnabled
                              ? (event) => handleSortPointerDown(event, item)
                              : undefined
                          }
                          onContextMenu={
                            manualEnabled ? (event) => event.preventDefault() : undefined
                          }
                          onDragStart={manualEnabled ? (event) => event.preventDefault() : undefined}
                        >
                          <BookCard
                            book={item.book}
                            shelfItem={item}
                            sortMode
                            sortSelected={sortSelectedId === item.book_id}
                            onSortTap={
                              manualEnabled
                                ? (target) => {
                                    if (Date.now() < suppressSortTapRef.current) return;
                                    setSortSelectedId((current) =>
                                      current === target.book_id ? null : target.book_id,
                                    );
                                  }
                                : undefined
                            }
                            searchQuery={searchQuery}
                          />
                        </div>
                      ))}
                    </div>
                  </section>
                ))}
              </div>
              {sortSelectedItem && manualEnabled && dragBookId === null ? (
                <div className="bt-sort-selection-bar" role="status">
                  <Text className="bt-sort-selection-title">
                    Выбрано: {sortSelectedItem.book.title || sortSelectedItem.book.file_name}
                  </Text>
                  <div className="bt-sort-selection-actions">
                    <Button view="outlined" size="s" onClick={() => moveSelected(0)}>
                      В начало
                    </Button>
                    <Button view="outlined" size="s" onClick={() => moveSelected(shelf.length)}>
                      В конец
                    </Button>
                    <Button
                      view="outlined"
                      size="s"
                      onClick={() => openSortSettings(sortSelectedItem.book_id)}
                    >
                      В коллекцию
                    </Button>
                    <Button view="flat" size="s" onClick={() => setSortSelectedId(null)}>
                      Отмена
                    </Button>
                  </div>
                </div>
              ) : null}
            </>
          )}
        </>
      ) : null}

      {tab === 'collections' ? (
        <div className="bt-shelf-books" style={shelfStyle}>
          {seriesSuggestions.length ? (
            <section className="bt-shelf-suggestions">
              <div className="bt-shelf-suggestions-head">
                <Text as="h2" variant="subheader-1">
                  Циклы на полке
                </Text>
                <Text as="p" color="secondary" variant="caption-2">
                  Книги одного цикла можно объединить в коллекцию
                </Text>
              </div>
              <div className="bt-book-grid bt-shelf-suggestions-grid">
                {seriesSuggestions.map((suggestion) => (
                  <ShelfSeriesSuggestionCard
                    key={suggestion.key}
                    name={suggestion.name}
                    items={suggestion.items}
                    busy={assemblingSeriesKey === suggestion.key}
                    onOpen={() => void openSeries(suggestion.name)}
                    onAssemble={() => void assembleSuggestion(suggestion)}
                  />
                ))}
              </div>
            </section>
          ) : null}
          <div className="bt-shelf-collections-bar">
            <Text color="secondary">Мои коллекции</Text>
            <Button
              view="outlined"
              size={isMobile ? 'm' : 's'}
              onClick={() => openSortSettings(null, 'collections')}
            >
              <Button.Icon>
                <Sliders />
              </Button.Icon>
              {collections.length ? 'Настроить коллекции' : 'Создать коллекцию'}
            </Button>
          </div>
          {collections.length ? (
            <div className="bt-book-grid bt-shelf-collections-grid">
              {collections.map((collection) => (
                <ShelfCollectionCard
                  key={collection.id}
                  collection={collection}
                  items={shelfCollectionItems(shelf, collection)}
                  onOpen={setActiveShelfCollection}
                />
              ))}
            </div>
          ) : (
            <EmptyState title="Коллекций пока нет">
              Создайте коллекцию из книг на полке: «Сортировка полки» → «Настроить» → «Коллекции».
            </EmptyState>
          )}
        </div>
      ) : null}

      {tab === 'favorites' ? <FavoritesTab /> : null}
      {tab === 'authors' ? <AuthorsTab /> : null}

      <LiveLibImportDialog
        file={importFile}
        open={importOpen}
        onOpenChange={(open) => {
          setImportOpen(open);
          if (!open) setImportFile(null);
        }}
      />

      <ShelfSortSettingsDialog
        open={sortSettingsOpen}
        onOpenChange={setSortSettingsOpen}
        shelf={shelf}
        collections={collections}
        onCollectionsChanged={loadCollections}
        order={order}
        onOrderChange={setOrder}
        groupBy={groupBy}
        onGroupByChange={setGroupBy}
        yearDecade={yearDecade}
        onYearDecadeChange={setYearDecade}
        activeCollectionId={activeCollectionId}
        onActiveCollectionChange={setActiveCollectionId}
        preselectBookId={sortSettingsPreselect}
        initialTab={sortSettingsInitialTab}
      />

      <ShelfBookDialog
        item={liveDetailsItem}
        open={Boolean(liveDetailsItem)}
        onOpenChange={(open) => {
          if (!open) {
            setDetailsItem(null);
            setDetailsCoverRect(null);
          }
        }}
        coverRect={detailsCoverRect}
        onOpenSeries={openSeries}
      />

      <CollectionDialog
        collection={seriesCollection}
        open={Boolean(seriesCollection)}
        onOpenChange={(open) => {
          if (!open) setSeriesCollection(null);
        }}
      />

      <ShelfCollectionDialog
        collection={activeShelfCollection}
        shelf={shelf}
        open={Boolean(activeShelfCollection)}
        onOpenChange={(open) => {
          if (!open) setActiveShelfCollection(null);
        }}
      />
    </div>
  );
}

function FavoritesTab() {
  const app = useApp();
  const {favorites, loadFavorites} = app;
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    void loadFavorites();
  }, [loadFavorites]);

  const refresh = async () => {
    setBusy(true);
    try {
      await loadFavorites();
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <div className="bt-shelf-toolbar">
        <Button view="outlined" loading={busy} onClick={() => void refresh()}>
          Обновить
        </Button>
      </div>
      {favorites.length ? (
        <div className="bt-favorites-list">
          {favorites.map((book) => (
            <Card key={book.id} view="raised" size="m" className="bt-favorites-card">
              <BookCover src={bookCoverURL(book.id)} size="compact" show={app.prefs.covers !== false} />
              <div className="bt-favorites-center">
                <Text as="h3" variant="subheader-2" className="bt-book-title">
                  {book.title || book.file_name}
                </Text>
                <Text as="p" className="bt-book-authors">
                  {authorNames(book.authors).join(', ')}
                </Text>
              </div>
              <div className="bt-favorites-actions">
                <Button view="action" size="s" onClick={() => void app.openBook(book.id)}>
                  Открыть
                </Button>
                <Button
                  view="outlined"
                  size="s"
                  onClick={() => void app.toggleFavorite(book)}
                >
                  Убрать
                </Button>
                <Button
                  view="outlined"
                  size="s"
                  href={assetURL('/api/books/' + book.id + '/download')}
                >
                  <Button.Icon>
                    <ArrowRight />
                  </Button.Icon>
                  Скачать
                </Button>
              </div>
            </Card>
          ))}
        </div>
      ) : (
        <EmptyState title="В избранном пока пусто">
          Нажмите «В избранное» на карточке книги в поиске.
        </EmptyState>
      )}
    </>
  );
}

function AuthorsTab() {
  const app = useApp();
  const {favoriteAuthors, loadAuthors, addFavoriteAuthor, removeFavoriteAuthor, openCatalogItem} = app;
  const [authorInput, setAuthorInput] = useState('');
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    void loadAuthors();
  }, [loadAuthors]);

  const addAuthor = async (name: string) => {
    if (!name.trim()) return;
    await addFavoriteAuthor(name.trim());
    setAuthorInput('');
  };

  return (
    <>
      <Card view="outlined" style={{padding: 16}}>
        <Flex gap="spacing-3" alignItems="center" wrap>
          <TextInput
            size="l"
            value={authorInput}
            onUpdate={setAuthorInput}
            placeholder="Имя автора, например: Иван Иванов"
            aria-label="Любимый автор"
            startContent={<PersonPlus width={16} height={16} />}
            style={{flex: 1, minWidth: 200}}
          />
          <Button view="action" size="l" type="submit" loading={busy} onClick={() => void addAuthor(authorInput)}>
            Добавить
          </Button>
        </Flex>
      </Card>

      <Card view="outlined" className="bt-authors-list">
        {favoriteAuthors.length ? (
          <div className="bt-authors-items">
            {favoriteAuthors.map((author, index) => {
              const countLabel = author.book_count ? author.book_count + ' книг' : 'любимый автор';
              return (
                <div key={author.author_name} className="bt-authors-item">
                  <Flex alignItems="center" justifyContent="space-between" gap="spacing-4" className="bt-authors-row">
                    <Flex direction="column" gap="spacing-1" style={{minWidth: 0, flex: 1}}>
                      <Text variant="subheader-2" ellipsis>{author.author_name}</Text>
                      <Text variant="body-1" color="secondary">{countLabel}</Text>
                    </Flex>
                    <Flex alignItems="center" gap="spacing-2" style={{flexShrink: 0}} className="bt-authors-actions">
                      <Button
                        view="outlined"
                        size="m"
                        onClick={() => void openCatalogItem('author', author.author_name)}
                      >
                        Книги
                      </Button>
                      <Button
                        view="flat"
                        size="m"
                        onClick={() => void removeFavoriteAuthor(author.author_name)}
                      >
                        Удалить
                      </Button>
                    </Flex>
                  </Flex>
                </div>
              );
            })}
          </div>
        ) : (
          <div className="bt-authors-empty">
            <Text color="secondary">Пока нет любимых авторов.</Text>
          </div>
        )}
      </Card>
    </>
  );
}


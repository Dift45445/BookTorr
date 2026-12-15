import {authorNames, seriesSuffix} from './utils';
import {genreCodes, genreLabel} from './genres';
import type {ShelfCollection, ShelfCollectionRules, ShelfItem} from './types';

export type ShelfOrder = 'manual' | 'author' | 'title' | 'year' | 'added' | 'series';
export type ShelfGroup = 'none' | 'author' | 'genre' | 'year' | 'series';

export const SHELF_ORDER_OPTIONS = [
  {value: 'manual', content: 'Мой порядок'},
  {value: 'author', content: 'По автору'},
  {value: 'title', content: 'По названию'},
  {value: 'year', content: 'По году'},
  {value: 'added', content: 'По дате добавления'},
  {value: 'series', content: 'По серии'},
];

export const SHELF_GROUP_OPTIONS = [
  {value: 'none', content: 'Без групп'},
  {value: 'author', content: 'По автору'},
  {value: 'genre', content: 'По жанру'},
  {value: 'year', content: 'По году'},
  {value: 'series', content: 'По серии'},
];

export function parseShelfCollectionRules(collection: ShelfCollection): ShelfCollectionRules {
  try {
    const parsed = JSON.parse(collection.rules || '{}');
    return parsed && typeof parsed === 'object' ? (parsed as ShelfCollectionRules) : {};
  } catch (err) {
    return {};
  }
}

export function shelfCollectionItems(shelf: ShelfItem[], collection: ShelfCollection): ShelfItem[] {
  if (collection.kind !== 'smart') {
    const ids = new Set(collection.book_ids || []);
    return shelf.filter((item) => ids.has(item.book_id));
  }
  const rules = parseShelfCollectionRules(collection);
  const author = (rules.author || '').trim().toLowerCase();
  const series = (rules.series || '').trim().toLowerCase();
  const yearFrom = Number(rules.year_from) || 0;
  const yearTo = Number(rules.year_to) || 0;
  const minRating = Number(rules.min_rating) || 0;
  return shelf.filter((item) => {
    const book = item.book;
    if (author && !authorNames(book.authors).some((name) => name.toLowerCase().includes(author))) {
      return false;
    }
    if (rules.genre && !genreCodes(book.genre).includes(rules.genre)) return false;
    if (series && !(book.series || '').toLowerCase().includes(series)) return false;
    if (yearFrom && (!book.year || book.year < yearFrom)) return false;
    if (yearTo && (!book.year || book.year > yearTo)) return false;
    if (rules.favorite && !book.is_favorite) return false;
    if (minRating && (book.user_rating || 0) < minRating) return false;
    return true;
  });
}

export function shelfDecades(shelf: ShelfItem[]): Array<{decade: number; count: number}> {
  const counts = new Map<number, number>();
  for (const item of shelf) {
    const year = Number(item.book.year) || 0;
    if (year < 1000) continue;
    const decade = Math.floor(year / 10) * 10;
    counts.set(decade, (counts.get(decade) || 0) + 1);
  }
  return Array.from(counts.entries())
    .map(([decade, count]) => ({decade, count}))
    .sort((a, b) => b.decade - a.decade);
}

export function filterShelf(
  shelf: ShelfItem[],
  options: {
    yearDecade: string;
    collection: ShelfCollection | null;
  },
): ShelfItem[] {
  let items = shelf;
  if (options.collection) {
    items = shelfCollectionItems(items, options.collection);
  }
  if (options.yearDecade !== 'all') {
    const decade = Number(options.yearDecade);
    if (Number.isFinite(decade)) {
      items = items.filter((item) => {
        const year = Number(item.book.year) || 0;
        return year >= decade && year < decade + 10;
      });
    }
  }
  return items;
}

function compareShelfItems(order: ShelfOrder) {
  return (a: ShelfItem, b: ShelfItem): number => {
    const ab = a.book;
    const bb = b.book;
    switch (order) {
      case 'author':
        return (ab.authors || '').localeCompare(bb.authors || '', 'ru', {sensitivity: 'base'});
      case 'title':
        return (ab.title || '').localeCompare(bb.title || '', 'ru', {numeric: true, sensitivity: 'base'});
      case 'year':
        return (Number(bb.year) || 0) - (Number(ab.year) || 0);
      case 'added':
        return String(b.added_at || '').localeCompare(String(a.added_at || ''));
      case 'series':
        return (
          (ab.series || '').localeCompare(bb.series || '', 'ru', {sensitivity: 'base'}) ||
          (Number(ab.series_no) || 0) - (Number(bb.series_no) || 0)
        );
      default:
        return 0;
    }
  };
}

export function sortShelf(items: ShelfItem[], order: ShelfOrder): ShelfItem[] {
  if (order === 'manual') return items.slice();
  return items.slice().sort(compareShelfItems(order));
}

export function groupKeyFor(item: ShelfItem, group: ShelfGroup): {key: string; label: string} {
  const book = item.book;
  switch (group) {
    case 'author': {
      const name = authorNames(book.authors)[0] || 'Автор не указан';
      return {key: 'author:' + name, label: name};
    }
    case 'genre': {
      const code = genreCodes(book.genre)[0] || '';
      const label = code ? genreLabel(code) : 'Жанр не указан';
      return {key: 'genre:' + (code || 'none'), label};
    }
    case 'year': {
      const label = book.year ? String(book.year) : 'Год не указан';
      return {key: 'year:' + label, label};
    }
    case 'series': {
      const label = book.series ? book.series + seriesSuffix(book) : 'Без серии';
      return {key: 'series:' + label, label};
    }
    default:
      return {key: 'all', label: ''};
  }
}

export interface ShelfSectionGroup {
  key: string;
  label: string;
  items: ShelfItem[];
}

export function groupShelf(items: ShelfItem[], order: ShelfOrder, group: ShelfGroup): ShelfSectionGroup[] {
  const ordered = sortShelf(items, order);
  if (group === 'none') {
    return [{key: 'all', label: '', items: ordered}];
  }
  const groups = new Map<string, ShelfSectionGroup>();
  for (const item of ordered) {
    const {key, label} = groupKeyFor(item, group);
    const existing = groups.get(key);
    if (existing) existing.items.push(item);
    else groups.set(key, {key, label, items: [item]});
  }
  const sections = Array.from(groups.values());
  if (group === 'year') {
    sections.sort((a, b) => {
      const ay = Number(a.label) || 0;
      const by = Number(b.label) || 0;
      return by - ay;
    });
  } else {
    sections.sort((a, b) => a.label.localeCompare(b.label, 'ru', {sensitivity: 'base'}));
  }
  return sections;
}

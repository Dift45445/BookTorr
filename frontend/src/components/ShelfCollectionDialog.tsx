import React, {useEffect, useMemo, useState} from 'react';
import {Button, Dialog, Label, Select, Text, TextInput} from '@gravity-ui/uikit';
import {ArrowDownToLine, CircleCheck, Magnifier} from '@gravity-ui/icons';
import {assetURL} from '../api';
import {useApp} from '../app-context';
import {useIsMobile} from '../hooks';
import {langLabel} from '../genres';
import {shelfCollectionItems} from '../shelf-utils';
import {
  authorNames,
  bookFormats,
  bookSourceForExt,
  fmtBytes,
  plural,
  seriesSuffix,
} from '../utils';
import type {ShelfCollection, ShelfItem} from '../types';
import {BookCover, bookCoverURL} from './BookCover';
import {CollectionArtwork} from './CollectionSpotlight';
import {EmptyState} from './ui';

const SORT_OPTIONS = [
  {value: 'shelf', content: 'Как на полке'},
  {value: 'title', content: 'По названию'},
  {value: 'author', content: 'По автору'},
  {value: 'year', content: 'Сначала новые'},
];

function formatLabel(ext: string): string {
  return ext === 'audio' ? 'Аудио' : ext.toUpperCase();
}

function collectionYears(items: ShelfItem[]): string {
  let min = 0;
  let max = 0;
  for (const item of items) {
    const year = Number(item.book.year) || 0;
    if (year <= 0) continue;
    if (!min || year < min) min = year;
    if (!max || year > max) max = year;
  }
  if (!min && !max) return '';
  if (!max || min === max) return String(min || max);
  return min + '–' + max;
}

export function ShelfCollectionDialog({
  collection,
  shelf,
  open,
  onOpenChange,
}: {
  collection: ShelfCollection | null;
  shelf: ShelfItem[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const {openBook} = useApp();
  const isMobile = useIsMobile();
  const [query, setQuery] = useState('');
  const [sort, setSort] = useState('shelf');

  useEffect(() => {
    if (!open) return;
    setQuery('');
    setSort('shelf');
  }, [collection?.id, open]);

  const allItems = useMemo(
    () => (collection ? shelfCollectionItems(shelf, collection) : []),
    [shelf, collection],
  );

  const items = useMemo(() => {
    const q = query.trim().toLowerCase();
    let list = allItems;
    if (q) {
      list = list.filter((item) => {
        const book = item.book;
        return [book.title, book.authors, book.series, item.annotation]
          .filter(Boolean)
          .some((value) => String(value).toLowerCase().includes(q));
      });
    }
    if (sort === 'title') {
      list = list.slice().sort((a, b) =>
        (a.book.title || '').localeCompare(b.book.title || '', 'ru', {numeric: true, sensitivity: 'base'}),
      );
    } else if (sort === 'author') {
      list = list.slice().sort((a, b) =>
        (a.book.authors || '').localeCompare(b.book.authors || '', 'ru', {sensitivity: 'base'}),
      );
    } else if (sort === 'year') {
      list = list.slice().sort((a, b) => (Number(b.book.year) || 0) - (Number(a.book.year) || 0));
    }
    return list;
  }, [allItems, query, sort]);

  if (!collection) return null;
  const years = collectionYears(allItems);

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      maxWidth="l"
      className="bt-collection-dialog"
      modalClassName="bt-collection-dialog-modal"
      hasCloseButton
    >
      <Dialog.Header
        insertBefore={<CollectionArtwork size="s" />}
        caption={
          <div className="bt-collection-dialog-caption">
            <Text as="h2" variant="subheader-2">
              {collection.name}
            </Text>
            <div className="bt-collection-dialog-meta">
              <Label size="xs" theme={collection.kind === 'smart' ? 'info' : 'normal'}>
                {collection.kind === 'smart' ? 'Умная коллекция' : 'Коллекция'}
              </Label>
              <Label size="xs" theme="normal">
                {allItems.length} {plural(allItems.length, 'книга', 'книги', 'книг')}
              </Label>
              {years ? (
                <Label size="xs" theme="normal">
                  {years}
                </Label>
              ) : null}
            </div>
          </div>
        }
      />
      <Dialog.Body className="bt-collection-dialog-body">
        <div className="bt-collection-toolbar">
          <TextInput
            value={query}
            onUpdate={setQuery}
            size={isMobile ? 'l' : 'm'}
            placeholder="Поиск по коллекции"
            aria-label="Поиск по коллекции"
            startContent={<Magnifier width={16} height={16} />}
            hasClear
            className="bt-collection-search"
          />
          <Select
            value={[sort]}
            onUpdate={(value) => setSort(value[0] || 'shelf')}
            size={isMobile ? 'l' : 'm'}
            options={SORT_OPTIONS}
            width={isMobile ? undefined : 210}
            aria-label="Сортировка коллекции"
          />
          <Text color="secondary" className="bt-collection-total">
            {items.length} {plural(items.length, 'книга', 'книги', 'книг')}
          </Text>
        </div>

        {items.length === 0 ? (
          <EmptyState
            title={allItems.length ? 'Ничего не найдено' : 'В коллекции пока нет книг'}
          >
            {allItems.length
              ? 'Попробуйте изменить запрос или очистить поиск.'
              : 'Добавьте книги в коллекцию в разделе «Сортировка полки» → «Настроить» → «Коллекции».'}
          </EmptyState>
        ) : (
          <div className="bt-collection-book-list">
            {items.map((item) => {
              const book = item.book;
              const formats = bookFormats(book);
              const sourceID = bookSourceForExt(book, formats[0] || '');
              const authors = authorNames(book.authors).join(', ');
              return (
                <div className="bt-collection-book-row bt-shelf-collection-row" key={item.id}>
                  <div className="bt-collection-book-cover">
                    <BookCover src={bookCoverURL(book.id)} size="compact" alt={book.title} />
                  </div>
                  <div className="bt-collection-book-main">
                    <div className="bt-collection-book-titleline">
                      <Text variant="body-2" className="bt-collection-book-title">
                        {book.title || book.file_name || 'Без названия'}
                      </Text>
                      <Label
                        size="xs"
                        theme="success"
                        icon={<CircleCheck width={12} height={12} />}
                      >
                        На полке
                      </Label>
                    </div>
                    <Text as="p" color="secondary" className="bt-collection-book-author">
                      {authors}
                    </Text>
                    <div className="bt-collection-book-meta">
                      {book.series ? (
                        <span>{book.series + seriesSuffix(book)}</span>
                      ) : null}
                      {book.year ? <span>{book.year}</span> : null}
                      {book.lang ? <span>{langLabel(book.lang)}</span> : null}
                      {formats.length ? <span>{formats.map(formatLabel).join(' · ')}</span> : null}
                      <span>{fmtBytes(book.file_size)}</span>
                    </div>
                  </div>
                  <div className="bt-collection-book-actions">
                    <Button
                      view="outlined"
                      size={isMobile ? 'l' : 's'}
                      onClick={() => void openBook(book.id)}
                    >
                      Открыть
                    </Button>
                    <Button
                      view="flat"
                      size={isMobile ? 'l' : 's'}
                      href={assetURL('/api/books/' + book.id + '/download?source_id=' + sourceID)}
                      title="Скачать файл"
                      aria-label={'Скачать файл ' + book.title}
                    >
                      <Button.Icon>
                        <ArrowDownToLine width={16} height={16} />
                      </Button.Icon>
                    </Button>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </Dialog.Body>
      <Dialog.Footer
        renderButtons={() => (
          <div className="bt-collection-dialog-footer bt-shelf-collection-footer">
            <Button view="outlined" size={isMobile ? 'l' : 'm'} onClick={() => onOpenChange(false)}>
              Готово
            </Button>
          </div>
        )}
      />
    </Dialog>
  );
}

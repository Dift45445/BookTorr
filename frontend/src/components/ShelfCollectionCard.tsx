import React from 'react';
import {Button, Card, Label, Text} from '@gravity-ui/uikit';
import {useApp} from '../app-context';
import {plural} from '../utils';
import type {ShelfCollection, ShelfItem} from '../types';
import {BookCover, bookCoverURL} from './BookCover';

export function ShelfCollectionCard({
  collection,
  items,
  onOpen,
}: {
  collection: ShelfCollection;
  items: ShelfItem[];
  onOpen: (collection: ShelfCollection) => void;
}) {
  const {prefs} = useApp();
  const covers = items.slice(0, 3);
  const count = items.length;
  const countClass = ' bt-shelf-stack--' + Math.max(1, covers.length);
  const open = () => onOpen(collection);

  return (
    <div
      className="bt-book-card-shell bt-book-card-shell--clickable"
      onClick={(event) => {
        const target = event.target as HTMLElement | null;
        if (target?.closest('button,a,input,select,textarea,label')) return;
        open();
      }}
      onKeyDown={(event) => {
        if (event.key === 'Enter' || event.key === ' ') {
          event.preventDefault();
          open();
        }
      }}
      role="button"
      tabIndex={0}
      aria-label={'Открыть коллекцию ' + collection.name}
    >
      <Card
        type="container"
        view="raised"
        size="m"
        className="bt-book-card bt-shelf-collection-card"
      >
        <div className="bt-book-cover-wrap">
          <div className={'bt-shelf-stack' + countClass}>
            {covers.length ? (
              covers.map((item, index) => (
                <div
                  key={item.book_id}
                  className="bt-shelf-stack-item"
                  style={{zIndex: index + 1}}
                >
                  <BookCover
                    src={bookCoverURL(item.book.id)}
                    size="card"
                    show={prefs.covers !== false}
                    alt={item.book.title}
                  />
                </div>
              ))
            ) : (
              <div className="bt-shelf-stack-item">
                <BookCover src="" size="card" show={prefs.covers !== false} alt={collection.name} />
              </div>
            )}
          </div>
        </div>

        <div className="bt-book-main">
          <Text as="h3" variant="subheader-2" className="bt-book-title">
            {collection.name}
          </Text>
          <Text as="p" className="bt-book-authors">
            {count} {plural(count, 'книга', 'книги', 'книг')} ·{' '}
            {collection.kind === 'smart' ? 'умная' : 'обычная'}
          </Text>
          <div className="bt-book-labels">
            <Label size="xs" theme={collection.kind === 'smart' ? 'info' : 'normal'}>
              {collection.kind === 'smart' ? 'Умная' : 'Коллекция'}
            </Label>
          </div>
          <div className="bt-book-actions">
            <div className="bt-book-actions-primary">
              <Button view="action" size="s" onClick={open}>
                Открыть
              </Button>
            </div>
          </div>
        </div>
      </Card>
    </div>
  );
}

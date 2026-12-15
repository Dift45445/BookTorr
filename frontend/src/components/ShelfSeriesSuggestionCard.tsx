import React from 'react';
import {Button, Card, Label, Text} from '@gravity-ui/uikit';
import {Bookmark} from '@gravity-ui/icons';
import {useApp} from '../app-context';
import {plural} from '../utils';
import type {ShelfItem} from '../types';
import {BookCover, bookCoverURL} from './BookCover';

export function ShelfSeriesSuggestionCard({
  name,
  items,
  busy,
  onOpen,
  onAssemble,
}: {
  name: string;
  items: ShelfItem[];
  busy?: boolean;
  onOpen: () => void;
  onAssemble: () => void;
}) {
  const {prefs} = useApp();
  const covers = items.slice(0, 3);
  const count = items.length;
  const countClass = ' bt-shelf-stack--' + Math.max(1, covers.length);

  return (
    <div
      className="bt-book-card-shell bt-book-card-shell--clickable"
      onClick={(event) => {
        const target = event.target as HTMLElement | null;
        if (target?.closest('button,a,input,select,textarea,label')) return;
        onOpen();
      }}
      onKeyDown={(event) => {
        if (event.key === 'Enter' || event.key === ' ') {
          event.preventDefault();
          onOpen();
        }
      }}
      role="button"
      tabIndex={0}
      aria-label={'Открыть цикл ' + name}
    >
      <Card
        type="container"
        view="raised"
        size="m"
        className="bt-book-card bt-shelf-collection-card bt-shelf-suggestion-card"
      >
        <div className="bt-book-cover-wrap">
          <div className={'bt-shelf-stack' + countClass}>
            {covers.map((item, index) => (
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
            ))}
          </div>
        </div>

        <div className="bt-book-main">
          <Text as="h3" variant="subheader-2" className="bt-book-title">
            {name}
          </Text>
          <Text as="p" className="bt-book-authors">
            {count} {plural(count, 'книга', 'книги', 'книг')} на полке · цикл
          </Text>
          <div className="bt-book-labels">
            <Label size="xs" theme="info">
              Цикл книг
            </Label>
          </div>
          <div className="bt-book-actions">
            <div className="bt-book-actions-primary">
              <Button view="action" size="s" loading={busy} onClick={onAssemble}>
                <Button.Icon>
                  <Bookmark />
                </Button.Icon>
                Добавить коллекцию
              </Button>
            </div>
          </div>
        </div>
      </Card>
    </div>
  );
}

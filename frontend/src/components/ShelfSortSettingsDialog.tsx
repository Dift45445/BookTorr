import React, {useEffect, useMemo, useState} from 'react';
import {
  Button,
  Card,
  Checkbox,
  Dialog,
  Label,
  SegmentedRadioGroup,
  Select,
  Tab,
  TabList,
  Text,
  TextInput,
} from '@gravity-ui/uikit';
import {Plus, TrashBin} from '@gravity-ui/icons';
import {api, errorMessage} from '../api';
import {useApp} from '../app-context';
import {useIsMobile} from '../hooks';
import {genreCodes, genreLabel} from '../genres';
import {authorNames, plural} from '../utils';
import type {ShelfCollection, ShelfCollectionRules, ShelfItem} from '../types';
import {
  SHELF_GROUP_OPTIONS,
  SHELF_ORDER_OPTIONS,
  shelfCollectionItems,
  shelfDecades,
  type ShelfGroup,
  type ShelfOrder,
} from '../shelf-utils';

type SettingsTab = 'order' | 'years' | 'collections';

export function ShelfSortSettingsDialog({
  open,
  onOpenChange,
  shelf,
  collections,
  onCollectionsChanged,
  order,
  onOrderChange,
  groupBy,
  onGroupByChange,
  yearDecade,
  onYearDecadeChange,
  activeCollectionId,
  onActiveCollectionChange,
  preselectBookId,
  initialTab,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  shelf: ShelfItem[];
  collections: ShelfCollection[];
  onCollectionsChanged: () => Promise<void>;
  order: ShelfOrder;
  onOrderChange: (order: ShelfOrder) => void;
  groupBy: ShelfGroup;
  onGroupByChange: (group: ShelfGroup) => void;
  yearDecade: string;
  onYearDecadeChange: (decade: string) => void;
  activeCollectionId: number | null;
  onActiveCollectionChange: (id: number | null) => void;
  preselectBookId?: number | null;
  initialTab?: SettingsTab;
}) {
  const {confirm, toast} = useApp();
  const isMobile = useIsMobile();
  const [tab, setTab] = useState<SettingsTab>(initialTab || 'order');
  const [name, setName] = useState('');
  const [kind, setKind] = useState<'static' | 'smart'>('static');
  const [selectedBooks, setSelectedBooks] = useState<Set<number>>(new Set());
  const [author, setAuthor] = useState('');
  const [genre, setGenre] = useState('');
  const [series, setSeries] = useState('');
  const [yearFrom, setYearFrom] = useState('');
  const [yearTo, setYearTo] = useState('');
  const [favoriteOnly, setFavoriteOnly] = useState(false);
  const [minRating, setMinRating] = useState('0');
  const [creating, setCreating] = useState(false);

  const decades = useMemo(() => shelfDecades(shelf), [shelf]);
  const authorOptions = useMemo(() => {
    const values = new Set<string>();
    for (const item of shelf) {
      for (const authorName of authorNames(item.book.authors)) values.add(authorName);
    }
    return Array.from(values).sort((a, b) => a.localeCompare(b, 'ru'));
  }, [shelf]);
  const genreOptions = useMemo(() => {
    const values = new Set<string>();
    for (const item of shelf) {
      for (const code of genreCodes(item.book.genre)) values.add(code);
    }
    return Array.from(values)
      .sort((a, b) => genreLabel(a).localeCompare(genreLabel(b), 'ru'))
      .map((code) => ({value: code, content: genreLabel(code)}));
  }, [shelf]);
  const seriesOptions = useMemo(() => {
    const values = new Set<string>();
    for (const item of shelf) {
      if (item.book.series) values.add(item.book.series);
    }
    return Array.from(values).sort((a, b) => a.localeCompare(b, 'ru'));
  }, [shelf]);

  useEffect(() => {
    if (!open) return;
    setTab(initialTab || (preselectBookId ? 'collections' : 'order'));
    setName('');
    setKind('static');
    setSelectedBooks(preselectBookId ? new Set([preselectBookId]) : new Set());
    setAuthor('');
    setGenre('');
    setSeries('');
    setYearFrom('');
    setYearTo('');
    setFavoriteOnly(false);
    setMinRating('0');
  }, [open, preselectBookId, initialTab]);

  const toggleBook = (bookId: number, checked: boolean) => {
    setSelectedBooks((prev) => {
      const next = new Set(prev);
      if (checked) next.add(bookId);
      else next.delete(bookId);
      return next;
    });
  };

  const createCollection = async () => {
    const trimmed = name.trim();
    if (!trimmed || creating) return;
    const rules: ShelfCollectionRules = {};
    if (kind === 'smart') {
      if (author) rules.author = author;
      if (genre) rules.genre = genre;
      if (series) rules.series = series;
      const from = Number(yearFrom);
      const to = Number(yearTo);
      if (Number.isFinite(from) && from > 0) rules.year_from = from;
      if (Number.isFinite(to) && to > 0) rules.year_to = to;
      if (favoriteOnly) rules.favorite = true;
      const min = Number(minRating);
      if (min > 0) rules.min_rating = min;
    }
    setCreating(true);
    try {
      await api('/api/shelf-collections', {
        method: 'POST',
        body: {
          name: trimmed,
          kind,
          rules: kind === 'smart' ? JSON.stringify(rules) : '{}',
          book_ids: kind === 'static' ? Array.from(selectedBooks) : [],
        },
      });
      toast('Коллекция создана', 'success');
      setName('');
      setSelectedBooks(new Set());
      setAuthor('');
      setGenre('');
      setSeries('');
      setYearFrom('');
      setYearTo('');
      setFavoriteOnly(false);
      setMinRating('0');
      await onCollectionsChanged();
    } catch (err) {
      toast(errorMessage(err), 'danger', 6000);
    } finally {
      setCreating(false);
    }
  };

  const deleteCollection = async (collection: ShelfCollection) => {
    const ok = await confirm({
      title: 'Удалить коллекцию?',
      message:
        'Коллекция «' + collection.name + '» будет удалена. Книги останутся на полке.',
      confirmLabel: 'Удалить',
      danger: true,
    });
    if (!ok) return;
    try {
      await api('/api/shelf-collections/' + collection.id, {method: 'DELETE'});
      if (activeCollectionId === collection.id) onActiveCollectionChange(null);
      await onCollectionsChanged();
      toast('Коллекция удалена', 'success');
    } catch (err) {
      toast(errorMessage(err), 'danger', 6000);
    }
  };

  const manualBlocked = order !== 'manual' || groupBy !== 'none' || yearDecade !== 'all' || activeCollectionId !== null;
  const buttonSize = isMobile ? 'l' : 'm';

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      maxWidth="l"
      className="bt-collection-dialog bt-sort-settings-dialog"
      modalClassName="bt-collection-dialog-modal"
      hasCloseButton
    >
      <Dialog.Header
        caption={
          <div className="bt-collection-dialog-caption">
            <Text as="h2" variant="subheader-2">
              Настроить полку
            </Text>
            <Text as="p" color="secondary" className="bt-collection-dialog-subtitle">
              Порядок, фильтр по годам и коллекции
            </Text>
          </div>
        }
      />
      <Dialog.Body className="bt-collection-dialog-body bt-sort-settings-body">
        <TabList value={tab} onUpdate={(value) => setTab(value as SettingsTab)} size="m">
          <Tab value="order">Порядок</Tab>
          <Tab value="years">Годы</Tab>
          <Tab value="collections">Коллекции</Tab>
        </TabList>

        {tab === 'order' ? (
          <div className="bt-sort-settings-pane">
            <Select
              size={isMobile ? 'l' : 'm'}
              label="Порядок книг"
              value={[order]}
              onUpdate={(value) => onOrderChange((value[0] || 'manual') as ShelfOrder)}
              options={SHELF_ORDER_OPTIONS}
              width="max"
            />
            <Select
              size={isMobile ? 'l' : 'm'}
              label="Группировка"
              value={[groupBy]}
              onUpdate={(value) => onGroupByChange((value[0] || 'none') as ShelfGroup)}
              options={SHELF_GROUP_OPTIONS}
              width="max"
            />
            {manualBlocked ? (
              <Card view="outlined" className="bt-sort-settings-note">
                <Text color="secondary">
                  Перестановка тапом доступна в режиме «Мой порядок» без группировки, фильтра по
                  годам и активной коллекции. Сейчас выбран другой режим просмотра.
                </Text>
              </Card>
            ) : (
              <Text color="secondary" variant="caption-2">
                В режиме «Мой порядок» зажмите книгу и перетащите её на нужное место.
              </Text>
            )}
          </div>
        ) : null}

        {tab === 'years' ? (
          <div className="bt-sort-settings-pane">
            <Text color="secondary">
              Показать книги на полке за выбранное десятилетие.
            </Text>
            {decades.length ? (
              <div className="bt-sort-year-chips">
                <Button
                  view={yearDecade === 'all' ? 'action' : 'outlined'}
                  size={isMobile ? 'm' : 's'}
                  onClick={() => onYearDecadeChange('all')}
                >
                  Все годы
                </Button>
                {decades.map(({decade, count}) => (
                  <Button
                    key={decade}
                    view={yearDecade === String(decade) ? 'action' : 'outlined'}
                    size={isMobile ? 'm' : 's'}
                    onClick={() => onYearDecadeChange(String(decade))}
                  >
                    {decade}-е · {count}
                  </Button>
                ))}
              </div>
            ) : (
              <Text color="secondary">У книг на полке не указаны годы.</Text>
            )}
          </div>
        ) : null}

        {tab === 'collections' ? (
          <div className="bt-sort-settings-pane">
            {collections.length ? (
              <div className="bt-sort-collections-list">
                {collections.map((collection) => {
                  const count = shelfCollectionItems(shelf, collection).length;
                  const active = activeCollectionId === collection.id;
                  return (
                    <Card
                      key={collection.id}
                      view="outlined"
                      className={
                        'bt-sort-collection-row' + (active ? ' bt-sort-collection-row--active' : '')
                      }
                    >
                      <div className="bt-sort-collection-info">
                        <Text variant="subheader-2">{collection.name}</Text>
                        <div className="bt-sort-collection-meta">
                          <Label size="xs" theme={collection.kind === 'smart' ? 'info' : 'normal'}>
                            {collection.kind === 'smart' ? 'Умная' : 'Обычная'}
                          </Label>
                          <Text color="secondary" variant="caption-2">
                            {count} {plural(count, 'книга', 'книги', 'книг')}
                          </Text>
                        </div>
                      </div>
                      <div className="bt-sort-collection-actions">
                        <Button
                          view={active ? 'action' : 'outlined'}
                          size={isMobile ? 'm' : 's'}
                          onClick={() => {
                            onActiveCollectionChange(active ? null : collection.id);
                            onOpenChange(false);
                          }}
                        >
                          {active ? 'Скрыть' : 'Показать'}
                        </Button>
                        <Button
                          view="flat"
                          size={isMobile ? 'm' : 's'}
                          onClick={() => void deleteCollection(collection)}
                          aria-label={'Удалить коллекцию ' + collection.name}
                        >
                          <Button.Icon>
                            <TrashBin />
                          </Button.Icon>
                        </Button>
                      </div>
                    </Card>
                  );
                })}
              </div>
            ) : (
              <Text color="secondary">Коллекций пока нет. Создайте первую ниже.</Text>
            )}

            <Card view="outlined" className="bt-sort-collection-create">
              <Text variant="subheader-2">Новая коллекция</Text>
              <TextInput
                size={buttonSize}
                value={name}
                onUpdate={setName}
                label="Название"
                placeholder="Например, «На отпуск»"
              />
              <SegmentedRadioGroup
                value={kind}
                onUpdate={(value) => setKind(value as 'static' | 'smart')}
                options={[
                  {value: 'static', content: 'Обычная'},
                  {value: 'smart', content: 'Умная'},
                ]}
              />
              {kind === 'static' ? (
                <>
                  <Text color="secondary" variant="caption-2">
                    Отметьте книги, которые войдут в коллекцию.
                  </Text>
                  <div className="bt-sort-collection-books">
                    {shelf.map((item) => (
                      <Checkbox
                        key={item.book_id}
                        size={isMobile ? 'l' : 'm'}
                        checked={selectedBooks.has(item.book_id)}
                        onUpdate={(checked) => toggleBook(item.book_id, checked)}
                        content={
                          (item.book.title || item.book.file_name || 'Без названия') +
                          (item.book.authors ? ' — ' + authorNames(item.book.authors).join(', ') : '')
                        }
                      />
                    ))}
                  </div>
                </>
              ) : (
                <div className="bt-sort-smart-grid">
                  <Select
                    size={isMobile ? 'l' : 'm'}
                    label="Автор"
                    value={[author]}
                    onUpdate={(value) => setAuthor(value[0] || '')}
                    options={[{value: '', content: 'Любой'}, ...authorOptions.map((value) => ({value, content: value}))]}
                    width="max"
                    filterable
                  />
                  <Select
                    size={isMobile ? 'l' : 'm'}
                    label="Жанр"
                    value={[genre]}
                    onUpdate={(value) => setGenre(value[0] || '')}
                    options={[{value: '', content: 'Любой'}, ...genreOptions]}
                    width="max"
                    filterable
                  />
                  <Select
                    size={isMobile ? 'l' : 'm'}
                    label="Серия"
                    value={[series]}
                    onUpdate={(value) => setSeries(value[0] || '')}
                    options={[{value: '', content: 'Любая'}, ...seriesOptions.map((value) => ({value, content: value}))]}
                    width="max"
                    filterable
                  />
                  <div className="bt-sort-smart-years">
                    <TextInput
                      size={isMobile ? 'l' : 'm'}
                      value={yearFrom}
                      onUpdate={setYearFrom}
                      label="Год от"
                      type="number"
                      placeholder="2020"
                    />
                    <TextInput
                      size={isMobile ? 'l' : 'm'}
                      value={yearTo}
                      onUpdate={setYearTo}
                      label="Год до"
                      type="number"
                      placeholder="2026"
                    />
                  </div>
                  <Select
                    size={isMobile ? 'l' : 'm'}
                    label="Оценка не ниже"
                    value={[minRating]}
                    onUpdate={(value) => setMinRating(value[0] || '0')}
                    options={[
                      {value: '0', content: 'Любая'},
                      {value: '3', content: '3 и выше'},
                      {value: '4', content: '4 и выше'},
                      {value: '5', content: '5'},
                    ]}
                    width="max"
                  />
                  <Checkbox
                    size={isMobile ? 'l' : 'm'}
                    checked={favoriteOnly}
                    onUpdate={setFavoriteOnly}
                    content="Только избранные книги"
                  />
                </div>
              )}
              <Button
                view="action"
                size={buttonSize}
                loading={creating}
                disabled={!name.trim() || creating}
                onClick={() => void createCollection()}
              >
                <Button.Icon>
                  <Plus />
                </Button.Icon>
                Создать коллекцию
              </Button>
            </Card>
          </div>
        ) : null}
      </Dialog.Body>
      <Dialog.Footer
        renderButtons={() => (
          <div className="bt-sort-settings-footer">
            <Button view="outlined" size={buttonSize} onClick={() => onOpenChange(false)}>
              Готово
            </Button>
          </div>
        )}
      />
    </Dialog>
  );
}

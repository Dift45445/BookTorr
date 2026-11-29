import React, {useEffect, useState} from 'react';
import {
  Button,
  Card,
  Disclosure,
  Flex,
  Label,
  Menu,
  Progress,
  SegmentedRadioGroup,
  Text,
  TextInput,
} from '@gravity-ui/uikit';
import {
  ArrowRight,
  FolderOpen,
  MusicNote,
  PersonPlus,
} from '@gravity-ui/icons';
import {assetURL} from '../api';
import {BookCover, bookCoverURL} from '../components/BookCover';
import {useApp} from '../app-context';
import type {Book, FavoriteAuthor, ShelfItem} from '../types';
import {
  authorNames,
  bookExt,
  fmtBytes,
  hasAudio,
  isAudioOnly,
  offlineAudioLabel,
  seriesSuffix,
} from '../utils';
import {genreCodes, genreLabel, langLabel} from '../genres';
import {EmptyState, PageHead} from '../components/ui';

type ShelfTab = 'books' | 'favorites' | 'authors';

export function ShelfPage() {
  const app = useApp();
  const {shelf, loadShelf, openShelfFolder, toast} = app;
  const [busy, setBusy] = useState(false);
  const [tab, setTab] = useState<ShelfTab>('books');

  useEffect(() => {
    void loadShelf();
  }, [loadShelf]);

  const refresh = async () => {
    setBusy(true);
    try {
      await loadShelf();
      toast('Полка обновлена', 'success');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="bt-page">
      <PageHead
        title="Моя полка"
        subtitle="Скачанные книги, избранное и любимые авторы."
        actions={
          <>
            <Button view="outlined" onClick={() => void openShelfFolder()}>
              <Button.Icon>
                <FolderOpen />
              </Button.Icon>
              Открыть папку книг
            </Button>
            <Button view="outlined" loading={busy} onClick={() => void refresh()}>
              Обновить
            </Button>
          </>
        }
      />

      <SegmentedRadioGroup
        value={tab}
        onUpdate={(value) => setTab(value as ShelfTab)}
        options={[
          {value: 'books', content: 'Книги'},
          {value: 'favorites', content: 'Избранное'},
          {value: 'authors', content: 'Любимые авторы'},
        ]}
        className="bt-shelf-tabs"
      />

      {tab === 'books' ? (
        <>
          {shelf.length ? (
            <div className="bt-shelf-list">
              {shelf.map((item) => (
                <ShelfCard key={item.id} item={item} />
              ))}
            </div>
          ) : (
            <EmptyState title="Полка пуста">
              Найдите книгу в каталоге и нажмите «Скачать».
            </EmptyState>
          )}
        </>
      ) : null}

      {tab === 'favorites' ? <FavoritesTab /> : null}
      {tab === 'authors' ? <AuthorsTab /> : null}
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
            <Card key={book.id} view="outlined" className="bt-favorites-card">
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

function ShelfCard({item}: {item: ShelfItem}) {
  const {
    prefs,
    audioStatuses,
    openBook,
    removeShelf,
    openPlaylistUrl,
    copyPlaylist,
    saveOfflineAudio,
    deleteOfflineAudio,
    openCatalogItem,
    loadSearch,
  } = useApp();
  const [coverFailed, setCoverFailed] = useState(false);
  const book = item.book;
  const ext = bookExt(book);
  const audio = hasAudio(book);
  const audioOnly = isAudioOnly(book);
  const live = audioStatuses[book.id];
  const status = live ? live.status : item.audio_status || 'absent';
  const progress = live ? live.progress : item.audio_progress || 0;
  const done = live ? live.done_bytes : item.audio_done_bytes || 0;
  const total = live ? live.total_bytes : item.audio_total_bytes || 0;
  const authors = authorNames(book.authors);
  const codes = genreCodes(book.genre).slice(0, 4);
  const tracks = book.tracks || [];
  const coverURL = bookCoverURL(book.id);
  const offlineText = offlineAudioLabel({
    ...item,
    audio_status: status,
    audio_progress: progress,
  });

  useEffect(() => {
    setCoverFailed(false);
  }, [item.id]);

  return (
    <Card type="container" view="outlined" className="bt-shelf-card">
      <div className="bt-shelf-cover-wrap">
        <BookCover src={coverURL} size="compact" show={prefs.covers !== false} />
      </div>
      <div className="bt-shelf-body">
        <div className="bt-book-title-row">
          <Text as="h3" variant="subheader-2" className="bt-book-title">
            {audio ? <span className="bt-audio-note">♪</span> : null}
            {book.title || book.file_name}
          </Text>
          <Label size="xs" theme="success">
            на полке
          </Label>
        </div>

        <Text as="p" className="bt-book-authors">
          {authors.map((name, index) => (
            <React.Fragment key={name + index}>
              {index > 0 ? ', ' : ''}
              <Button
                view="flat"
                size="xs"
                className="bt-inline-button"
                onClick={() => void openCatalogItem('author', name)}
              >
                {name}
              </Button>
            </React.Fragment>
          ))}
        </Text>

        <div className="bt-book-meta">
          {book.series ? (
            <>
              <Button
                view="flat"
                size="xs"
                className="bt-inline-button"
                onClick={() => void openCatalogItem('series', book.series)}
              >
                {book.series + seriesSuffix(book)}
              </Button>
              <span className="bt-meta-sep"> · </span>
            </>
          ) : null}
          {book.year ? <span>{book.year} · </span> : null}
          {book.lang ? <span>{langLabel(book.lang)} · </span> : null}
          <span>{fmtBytes(book.file_size)}</span>
        </div>

        <div className="bt-book-labels">
          <Label size="xs" theme="normal">
            {String(ext || '').toUpperCase()}
          </Label>
          {codes.map((code) => (
            <Label
              key={code}
              size="xs"
              theme="info"
              interactive
              onClick={() => void openCatalogItem('genre', code)}
            >
              {genreLabel(code)}
            </Label>
          ))}
          {audio ? (
            <Label size="xs" theme="success" icon={<MusicNote width={12} height={12} />}>
              {status === 'ready'
                ? 'Аудио офлайн'
                : status === 'downloading' || status === 'queued'
                  ? 'Аудио ' + Math.round(progress * 100) + '%'
                  : '♪ Аудио'}
            </Label>
          ) : null}
        </div>

        {audio && status !== 'absent' ? (
          <div className="bt-offline-box">
            <Text
              color={status === 'error' ? 'danger' : status === 'ready' ? 'positive' : 'secondary'}
              className="bt-offline-status"
            >
              {offlineText}
            </Text>
            {status === 'downloading' || status === 'queued' ? (
              <Progress value={Math.round(progress * 100)} theme="success" size="s" />
            ) : null}
            {total > 0 ? (
              <Text color="secondary" className="bt-offline-bytes">
                {fmtBytes(done)} / {fmtBytes(total)}
              </Text>
            ) : null}
          </div>
        ) : null}

        {item.annotation ? (
          <Text as="p" color="secondary" className="bt-shelf-annotation">
            {item.annotation}
          </Text>
        ) : null}

        <div className="bt-book-actions">
          <div className="bt-book-actions-primary">
            {!audioOnly ? (
              <>
                <Button view="action" size="s" onClick={() => void openBook(book.id)}>
                  Открыть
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
                {ext === 'fb2' ? (
                  <Button
                    view="outlined"
                    size="s"
                    href={assetURL('/api/books/' + book.id + '/download?format=epub')}
                  >
                    В EPUB
                  </Button>
                ) : null}
              </>
            ) : null}
            {audio ? (
              <Button view="outlined" size="s" onClick={() => openPlaylistUrl(book.id)}>
                <Button.Icon>
                  <MusicNote />
                </Button.Icon>
                Слушать
              </Button>
            ) : null}
            <Button
              view="outlined-danger"
              size="s"
              onClick={() => void removeShelf(item)}
            >
              Удалить
            </Button>
          </div>
          <div className="bt-book-actions-side">
            {audio ? (
              <Menu
                placement="bottom-end"
                trigger={
                  <Menu.Trigger
                    view="flat"
                    size="s"
                    icon="vertical"
                    aria-label="Действия с аудио"
                    title="Аудио"
                  />
                }
              >
                <Menu.Item onClick={() => openPlaylistUrl(book.id)}>
                  Открыть в плеере (.m3u8)
                </Menu.Item>
                <Menu.Item onClick={() => void copyPlaylist(book.id)}>
                  Скопировать стрим-ссылку
                </Menu.Item>
                {status !== 'ready' && status !== 'downloading' && status !== 'queued' ? (
                  <Menu.Item onClick={() => void saveOfflineAudio(book.id)}>
                    Сохранить аудио офлайн
                  </Menu.Item>
                ) : null}
                {status === 'ready' || status === 'downloading' || status === 'queued' ? (
                  <Menu.Item onClick={() => void deleteOfflineAudio(book.id)}>
                    Удалить офлайн-копию
                  </Menu.Item>
                ) : null}
                {tracks.length ? <Menu.Divider /> : null}
                {tracks.map((track) => (
                  <Menu.Item
                    key={track.index}
                    href={assetURL(
                      '/api/books/' +
                        book.id +
                        '/audio/' +
                        track.index +
                        '/stream.' +
                        String(track.ext || 'mp3'),
                    )}
                  >
                    {track.index + 1}. {track.title || track.file_name || 'Глава'}
                  </Menu.Item>
                ))}
              </Menu>
            ) : null}
          </div>
        </div>

        {audio && tracks.length ? (
          <Disclosure size="m" summary={'Список глав (' + tracks.length + ')'}>
            <div className="bt-track-list">
              {tracks.map((track) => (
                <div className="bt-track-row" key={track.index}>
                  <Button
                    view="flat"
                    size="s"
                    href={assetURL(
                      '/api/books/' +
                        book.id +
                        '/audio/' +
                        track.index +
                        '/stream.' +
                        String(track.ext || 'mp3'),
                    )}
                  >
                    {track.index + 1}. {track.title || track.file_name || 'Глава'}
                  </Button>
                  <Text color="secondary" className="bt-track-size">
                    {fmtBytes(track.size || 0)}
                  </Text>
                </div>
              ))}
            </div>
          </Disclosure>
        ) : null}
      </div>
    </Card>
  );
}
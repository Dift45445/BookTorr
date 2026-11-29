import React, {useMemo, useRef, useState} from 'react';
import {
  Button,
  Card,
  Dialog,
  Label,
  Progress,
  Select,
  Text,
  TextInput,
} from '@gravity-ui/uikit';
import {
  ArrowRight,
  ArrowRotateRight,
  CloudArrowUpIn,
  Database,
  FileArrowDown,
  FileArrowUp,
  Link,
  Plus,
  TrashBin,
} from '@gravity-ui/icons';
import {errorMessage} from '../api';
import {useApp} from '../app-context';
import type {Torrent, TorrentStatus} from '../types';
import {fmtBytes, fmtDate, torrentProgress, STATUS_LABELS} from '../utils';
import {EmptyState, PageHead} from '../components/ui';

const PRIORITIES = [0, 1, 2, 3, 5, 10];

const STATUS_THEME: Record<TorrentStatus, 'normal' | 'info' | 'success' | 'warning' | 'danger'> = {
  PENDING: 'warning',
  GETTING_INFO: 'info',
  INDEXING: 'info',
  INDEXED: 'success',
  NEEDS_EXTERNAL_INPX: 'warning',
  ERROR: 'danger',
};

export function TorrentsPage() {
  const app = useApp();
  const {
    torrents,
    cacheBytes,
    dbBytes,
    loadTorrents,
    addMagnet,
    uploadTorrent,
    deleteTorrent,
    setTorrentPriority,
    clearCache,
    vacuum,
    browseTorrent,
    prefs,
    toast,
    isAndroid,
  } = app;
  const [magnet, setMagnet] = useState('');
  const [adding, setAdding] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [cacheBusy, setCacheBusy] = useState(false);
  const [vacuumBusy, setVacuumBusy] = useState(false);
  const [inpxHash, setInpxHash] = useState('');
  const [inpxFile, setInpxFile] = useState<File | null>(null);
  const [inpxBusy, setInpxBusy] = useState(false);
  const [replaceHash, setReplaceHash] = useState('');
  const [replaceMagnet, setReplaceMagnet] = useState('');
  const [replaceFile, setReplaceFile] = useState<File | null>(null);
  const [replaceBusy, setReplaceBusy] = useState(false);
  const torrentInput = useRef<HTMLInputElement>(null);
  const inpxInput = useRef<HTMLInputElement>(null);
  const replaceInput = useRef<HTMLInputElement>(null);
  const [dragActive, setDragActive] = useState(false);
  const [dropName, setDropName] = useState('');

  const sorted = useMemo(() => {
    const list = torrents.slice();
    if (prefs.torrentsAlpha) {
      list.sort((a, b) =>
        String(a.name || '').localeCompare(String(b.name || ''), 'ru', {
          numeric: true,
          sensitivity: 'base',
        }),
      );
    }
    return list;
  }, [prefs.torrentsAlpha, torrents]);

  const submitMagnet = async (event: React.FormEvent) => {
    event.preventDefault();
    const uri = magnet.trim();
    if (!uri) return;
    setAdding(true);
    try {
      if (await addMagnet(uri)) setMagnet('');
    } finally {
      setAdding(false);
    }
  };

  const pickTorrent = async (file: File | null) => {
    if (!file) return;
    setDropName(file.name);
    setUploading(true);
    try {
      if (await uploadTorrent(file)) {
        if (torrentInput.current) torrentInput.current.value = '';
      }
    } finally {
      setUploading(false);
    }
  };

  const onDropZoneClick = () => torrentInput.current?.click();

  const onDragEnter = (event: React.DragEvent) => {
    event.preventDefault();
    setDragActive(true);
  };

  const onDragOver = (event: React.DragEvent) => {
    event.preventDefault();
    setDragActive(true);
  };

  const onDragLeave = (event: React.DragEvent) => {
    event.preventDefault();
    if (event.currentTarget === event.relatedTarget) return;
    setDragActive(false);
  };

  const onDrop = (event: React.DragEvent) => {
    event.preventDefault();
    setDragActive(false);
    const file = Array.from(event.dataTransfer.files || []).find((candidate) =>
      /\.torrent$/i.test(candidate.name),
    );
    if (!file) {
      toast('Перетащите файл .torrent', 'danger');
      return;
    }
    setDropName(file.name);
    void pickTorrent(file);
  };

  const openReplace = (torrent: Torrent) => {
    setReplaceHash(torrent.info_hash);
    setReplaceMagnet('');
    setReplaceFile(null);
    if (replaceInput.current) replaceInput.current.value = '';
  };

  const applyInpx = async () => {
    if (!inpxFile) return;
    setInpxBusy(true);
    try {
      await app.attachInpx(inpxHash, inpxFile);
      setInpxHash('');
      setInpxFile(null);
      if (inpxInput.current) inpxInput.current.value = '';
    } catch (err) {
      toast(errorMessage(err), 'danger', 6000);
    } finally {
      setInpxBusy(false);
    }
  };

  const applyReplace = async () => {
    if (!replaceMagnet.trim() && !replaceFile) {
      toast('Вставьте magnet или выберите .torrent', 'danger');
      return;
    }
    setReplaceBusy(true);
    try {
      await app.replaceTorrent(replaceHash, replaceMagnet.trim(), replaceFile);
      setReplaceHash('');
      setReplaceMagnet('');
      setReplaceFile(null);
      if (replaceInput.current) replaceInput.current.value = '';
    } catch (err) {
      toast(errorMessage(err), 'danger', 6000);
      void loadTorrents();
    } finally {
      setReplaceBusy(false);
    }
  };

  return (
    <div className="bt-page">
      <PageHead
        title="Торренты"
        subtitle="Добавляйте magnet-ссылки и .torrent файлы, следите за индексацией и сидингом."
      />

      <Card view="outlined" className="bt-torrent-add">
        <Text variant="subheader-1">Добавить раздачу</Text>
        <form className="bt-magnet-row" onSubmit={(event) => void submitMagnet(event)}>
          <TextInput
            size="l"
            value={magnet}
            onUpdate={setMagnet}
            placeholder="magnet:?xt=urn:btih:…"
            aria-label="Magnet-ссылка"
            startContent={<Link width={16} height={16} />}
            hasClear
          />
          <Button view="action" size="l" type="submit" loading={adding}>
            <Button.Icon>
              <Plus />
            </Button.Icon>
            Добавить magnet
          </Button>
        </form>
        {isAndroid ? (
          <div className="bt-android-torrent-pick">
            <input
              ref={torrentInput}
              type="file"
              accept=".torrent,application/x-bittorrent"
              hidden
              onChange={(event) => void pickTorrent(event.target.files?.[0] || null)}
            />
            <Button
              view="action"
              size="l"
              className="bt-android-torrent-button"
              onClick={onDropZoneClick}
              loading={uploading}
            >
              <Button.Icon>
                <FileArrowUp />
              </Button.Icon>
              Выбрать .torrent файл
            </Button>
            {dropName ? (
              <Text color="secondary" className="bt-dropzone-file">
                {uploading ? 'Загружаем: ' : 'Выбран файл: '}
                {dropName}
              </Text>
            ) : null}
          </div>
        ) : (
          <div
            className={'bt-dropzone' + (dragActive ? ' bt-dropzone--active' : '')}
            onClick={onDropZoneClick}
            onDragEnter={onDragEnter}
            onDragOver={onDragOver}
            onDragLeave={onDragLeave}
            onDrop={onDrop}
            role="button"
            tabIndex={0}
            aria-label="Перетащите .torrent файл сюда или нажмите для выбора"
            onKeyDown={(event) => {
              if (event.key === 'Enter' || event.key === ' ') {
                event.preventDefault();
                onDropZoneClick();
              }
            }}
          >
            <input
              ref={torrentInput}
              type="file"
              accept=".torrent,application/x-bittorrent"
              hidden
              onChange={(event) => void pickTorrent(event.target.files?.[0] || null)}
            />
            <CloudArrowUpIn width={22} height={22} className="bt-dropzone-icon" />
            <Text as="p" variant="subheader-2" className="bt-dropzone-title">
              Перетащите .torrent файл сюда или нажмите для выбора
            </Text>
            <Text color="secondary" className="bt-dropzone-sub">
              Поддерживаются файлы .torrent (можно выбрать один или несколько)
            </Text>
            {dropName ? (
              <Text color="secondary" className="bt-dropzone-file">
                {uploading ? 'Загружаем: ' : 'Выбран файл: '}
                {dropName}
              </Text>
            ) : null}
          </div>
        )}
      </Card>

      <div className="bt-torrent-toolbar">
        <Label theme="info" size="m" icon={<Database width={14} height={14} />}>
          Кэш: {fmtBytes(cacheBytes)}
        </Label>
        <Label theme="normal" size="m" icon={<Database width={14} height={14} />}>
          БД: {fmtBytes(dbBytes)}
        </Label>
        <Button
          view="outlined"
          loading={cacheBusy}
          onClick={async () => {
            setCacheBusy(true);
            try {
              await clearCache();
            } finally {
              setCacheBusy(false);
            }
          }}
        >
          <Button.Icon>
            <TrashBin />
          </Button.Icon>
          Очистить кэш торрентов
        </Button>
        <Button
          view="outlined"
          loading={vacuumBusy}
          onClick={async () => {
            setVacuumBusy(true);
            try {
              await vacuum();
            } finally {
              setVacuumBusy(false);
            }
          }}
        >
          <Button.Icon>
            <ArrowRotateRight />
          </Button.Icon>
          Оптимизировать базу (Vacuum)
        </Button>
        <Button view="flat" onClick={() => void loadTorrents()}>
          Обновить
        </Button>
      </div>

      {sorted.length ? (
        <div className="bt-torrent-list">
          {sorted.map((torrent) => {
            const status = (torrent.status || 'PENDING') as TorrentStatus;
            const pct = torrentProgress(torrent);
            const done = status === 'INDEXED' || status === 'NEEDS_EXTERNAL_INPX';
            const current = Number(torrent.priority) || 0;
            const priorities = PRIORITIES.includes(current)
              ? PRIORITIES
              : PRIORITIES.concat(current).sort((a, b) => a - b);
            const canAttach = status !== 'INDEXING' && status !== 'GETTING_INFO';
            return (
              <Card type="container" view="outlined" className="bt-torrent-card" key={torrent.info_hash}>
                <div className="bt-torrent-top">
                  <div className="bt-torrent-head">
                    <Text as="h3" variant="subheader-2" className="bt-torrent-name">
                      {torrent.name || 'Без названия'}
                    </Text>
                    <div className="bt-torrent-meta">
                      <Text as="code" variant="code-1" color="secondary" className="bt-torrent-hash">
                        {torrent.info_hash}
                      </Text>
                      {torrent.added_at ? (
                        <>
                          <span className="bt-torrent-meta-sep" aria-hidden="true">
                            •
                          </span>
                          <Text color="secondary" className="bt-torrent-date">
                            добавлен {fmtDate(torrent.added_at)}
                          </Text>
                        </>
                      ) : null}
                    </div>
                  </div>
                  <Label theme={STATUS_THEME[status] || 'normal'} size="m">
                    {STATUS_LABELS[status] || status}
                  </Label>
                </div>

                <Progress
                  value={pct}
                  theme={done ? 'success' : 'default'}
                  size="s"
                  className="bt-torrent-progress"
                />

                <div className="bt-torrent-stats">
                  <span>
                    Книг: <b>{torrent.book_count || 0}</b>
                  </span>
                  <span>
                    Пиров: <b>{torrent.peers || 0}</b>
                  </span>
                  <span>
                    Скачано: <b>{fmtBytes(torrent.completed)} / {fmtBytes(torrent.length)}</b>
                  </span>
                  <span>
                    Отдано: <b>{fmtBytes(torrent.uploaded)}</b>
                  </span>
                  {torrent.seeding ? (
                    <Label size="xs" theme="success">
                      сидируется
                    </Label>
                  ) : null}
                </div>

                {torrent.index_message && status !== 'INDEXED' ? (
                  <Text as="p" color="secondary" className="bt-torrent-message">
                    {torrent.index_message}
                  </Text>
                ) : null}

                <div className="bt-torrent-actions">
                  <label className="bt-priority">
                    <Text color="secondary">Приоритет</Text>
                    <Select
                      value={[String(current)]}
                      onUpdate={(value) =>
                        void setTorrentPriority(torrent.info_hash, Number(value[0] || 0))
                      }
                      options={priorities.map((p) => ({value: String(p), content: String(p)}))}
                      width={90}
                      aria-label="Приоритет раздачи"
                    />
                  </label>
                  {status === 'INDEXED' && torrent.book_count ? (
                    <Button
                      view="action"
                      size="s"
                      onClick={() => void browseTorrent(torrent.info_hash)}
                    >
                      <Button.Icon>
                        <ArrowRight />
                      </Button.Icon>
                      В каталог
                    </Button>
                  ) : null}
                  {canAttach ? (
                    <Button
                      view="outlined"
                      size="s"
                      onClick={() => {
                        setInpxHash(torrent.info_hash);
                        setInpxFile(null);
                        if (inpxInput.current) inpxInput.current.value = '';
                      }}
                    >
                      <Button.Icon>
                        <FileArrowDown />
                      </Button.Icon>
                      {status === 'INDEXED' ? 'Заменить .inpx' : 'Прикрепить .inpx'}
                    </Button>
                  ) : null}
                  <Button
                    view="outlined"
                    size="s"
                    onClick={() => openReplace(torrent)}
                  >
                    Обновить раздачу
                  </Button>
                  <Button
                    view="outlined-danger"
                    size="s"
                    onClick={() => void deleteTorrent(torrent.info_hash)}
                  >
                    <Button.Icon>
                      <TrashBin />
                    </Button.Icon>
                    Удалить
                  </Button>
                </div>
              </Card>
            );
          })}
        </div>
      ) : (
        <EmptyState title="Раздач пока нет">
          Вставьте magnet-ссылку или загрузите .torrent файл выше.
        </EmptyState>
      )}

      <Dialog open={Boolean(inpxHash)} onOpenChange={(open) => !open && setInpxHash('')} maxWidth="s">
        <Dialog.Header caption="Прикрепить .inpx индекс" />
        <Dialog.Body>
          <div className="bt-dialog-body">
            <Text color="secondary">
              Для архивных раздач без встроенного индекса. Файл свяжется с раздачей по info hash.
            </Text>
            <Text as="code" variant="code-1" color="secondary">
              {inpxHash}
            </Text>
            <input
              ref={inpxInput}
              type="file"
              accept=".inpx,application/zip"
              hidden
              onChange={(event) => setInpxFile(event.target.files?.[0] || null)}
            />
            <div className="bt-file-row">
              <Button view="outlined" onClick={() => inpxInput.current?.click()}>
                <Button.Icon>
                  <FileArrowUp />
                </Button.Icon>
                Выбрать .inpx
              </Button>
              <Text color="secondary">{inpxFile?.name || 'файл не выбран'}</Text>
            </div>
          </div>
        </Dialog.Body>
        <Dialog.Footer
          onClickButtonCancel={() => setInpxHash('')}
          onClickButtonApply={() => void applyInpx()}
          textButtonCancel="Отмена"
          textButtonApply="Индексировать"
          loading={inpxBusy}
          propsButtonApply={{disabled: !inpxFile}}
        />
      </Dialog>

      <Dialog
        open={Boolean(replaceHash)}
        onOpenChange={(open) => !open && setReplaceHash('')}
        maxWidth="m"
      >
        <Dialog.Header caption="Обновить раздачу" />
        <Dialog.Body>
          <div className="bt-dialog-body">
            <Text color="secondary">
              Текущая раздача:{' '}
              <Text as="span" color="primary">
                {torrents.find((t) => t.info_hash === replaceHash)?.name || replaceHash}
              </Text>
            </Text>
            <Text as="code" variant="code-1" color="secondary">
              {replaceHash}
            </Text>
            <Text color="secondary">
              Новая версия сначала добавится и проиндексируется. Старая удалится только после
              успешной индексации; книги на полке сохранятся.
            </Text>
            <TextInput
              value={replaceMagnet}
              onUpdate={(value) => {
                setReplaceMagnet(value);
                if (value.trim()) {
                  setReplaceFile(null);
                  if (replaceInput.current) replaceInput.current.value = '';
                }
              }}
              placeholder="magnet:?xt=urn:btih:…"
              aria-label="Magnet-ссылка новой версии"
            />
            <input
              ref={replaceInput}
              type="file"
              accept=".torrent,application/x-bittorrent"
              hidden
              onChange={(event) => {
                const file = event.target.files?.[0] || null;
                setReplaceFile(file);
                if (file) setReplaceMagnet('');
              }}
            />
            <div className="bt-file-row">
              <Button view="outlined" onClick={() => replaceInput.current?.click()}>
                <Button.Icon>
                  <FileArrowUp />
                </Button.Icon>
                Выбрать .torrent
              </Button>
              <Text color="secondary">{replaceFile?.name || 'файл не выбран'}</Text>
            </div>
          </div>
        </Dialog.Body>
        <Dialog.Footer
          onClickButtonCancel={() => setReplaceHash('')}
          onClickButtonApply={() => void applyReplace()}
          textButtonCancel="Отмена"
          textButtonApply="Обновить"
          loading={replaceBusy}
          propsButtonApply={{disabled: !replaceMagnet.trim() && !replaceFile}}
        />
      </Dialog>
    </div>
  );
}

import React, {useMemo, useRef, useState} from 'react';
import {
  Alert,
  Button,
  Card,
  Checkbox,
  ClipboardButton,
  Dialog,
  Label,
  Progress,
  SegmentedRadioGroup,
  Select,
  Spin,
  Text,
  TextInput,
} from '@gravity-ui/uikit';
import {
  ArrowRight,
  ArrowRotateRight,
  ChevronDown,
  ChevronRight,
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
import {useIsMobile} from '../hooks';
import {Col, Grid, Row} from '../page-constructor-grid';
import type {Torrent, TorrentStatus, TorrentUpdatePreview} from '../types';
import {fmtBytes, fmtDate, torrentProgress, STATUS_LABELS, plural} from '../utils';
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

const ACTION_LABELS = {
  attach: 'Прикрепить как дополнение',
  replace: 'Заменить основную раздачу',
} as const;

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
    previewTorrentUpdate,
    applyTorrentUpdate,
    prefs,
    toast,
    isAndroid,
  } = app;
  const [magnet, setMagnet] = useState('');
  const [adding, setAdding] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [cacheBusy, setCacheBusy] = useState(false);
  const [vacuumBusy, setVacuumBusy] = useState(false);
  const isMobile = useIsMobile();
  const [inpxHash, setInpxHash] = useState('');
  const [inpxFile, setInpxFile] = useState<File | null>(null);
  const [inpxBusy, setInpxBusy] = useState(false);
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(new Set());
  const [updateHash, setUpdateHash] = useState('');
  const [updateName, setUpdateName] = useState('');
  const [updateMagnet, setUpdateMagnet] = useState('');
  const [updateFile, setUpdateFile] = useState<File | null>(null);
  const [updateBusy, setUpdateBusy] = useState(false);
  const [updateError, setUpdateError] = useState('');
  const [preview, setPreview] = useState<TorrentUpdatePreview | null>(null);
  const [action, setAction] = useState<'attach' | 'replace'>('attach');
  const [deleteAbsorbed, setDeleteAbsorbed] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<Torrent | null>(null);
  const [deletePurge, setDeletePurge] = useState(false);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const torrentInput = useRef<HTMLInputElement>(null);
  const inpxInput = useRef<HTMLInputElement>(null);
  const updateInput = useRef<HTMLInputElement>(null);
  const [dragActive, setDragActive] = useState(false);
  const [dropName, setDropName] = useState('');

  const roots = useMemo(() => {
    const list = torrents.filter((t) => !t.parent_id);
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

  const toggleExpanded = (hash: string) => {
    setCollapsed((prev) => {
      const next = new Set(prev);
      if (next.has(hash)) next.delete(hash);
      else next.add(hash);
      return next;
    });
  };

  const openInpxDialog = (hash: string) => {
    setInpxHash(hash);
    setInpxFile(null);
    if (inpxInput.current) inpxInput.current.value = '';
  };

  const findTorrentInfo = (hash: string): Torrent | null => {
    for (const item of torrents) {
      if (item.info_hash === hash) return item;
      const child = (item.children || []).find((entry) => entry.info_hash === hash);
      if (child) return child;
    }
    return null;
  };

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

  const closeUpdate = () => {
    setUpdateHash('');
    setUpdateName('');
    setUpdateMagnet('');
    setUpdateFile(null);
    setPreview(null);
    setUpdateError('');
    setDeleteAbsorbed(false);
    if (updateInput.current) updateInput.current.value = '';
  };

  const openUpdate = (torrent: Torrent) => {
    setUpdateHash(torrent.info_hash);
    setUpdateName(torrent.name || torrent.info_hash);
    setUpdateMagnet('');
    setUpdateFile(null);
    setPreview(null);
    setUpdateError('');
    setAction('attach');
    setDeleteAbsorbed(false);
    if (updateInput.current) updateInput.current.value = '';
  };

  const runPreview = async () => {
    if (!updateFile || updateMagnet.trim()) return;
    setUpdateBusy(true);
    setUpdateError('');
    try {
      const data = await previewTorrentUpdate(updateHash, updateFile);
      setPreview(data);
      if (data.recommendation === 'replace' || data.recommendation === 'attach') {
        setAction(data.recommendation);
      } else {
        setAction('attach');
      }
    } catch (err) {
      const message = errorMessage(err);
      setUpdateError(message);
      toast(message, 'danger', 6000);
    } finally {
      setUpdateBusy(false);
    }
  };

  const applyUpdate = async () => {
    if (!updateHash) return;
    const magnet = updateMagnet.trim();
    if (magnet) {
      setUpdateBusy(true);
      setUpdateError('');
      try {
        await app.replaceTorrent(updateHash, magnet, null);
        closeUpdate();
        await loadTorrents();
      } catch (err) {
        const message = errorMessage(err);
        setUpdateError(message);
        toast(message, 'danger', 6000);
        void loadTorrents();
      } finally {
        setUpdateBusy(false);
      }
      return;
    }
    if (!updateFile) return;
    setUpdateBusy(true);
    setUpdateError('');
    try {
      const absorbed = preview?.absorbed_children || [];
      const res = await applyTorrentUpdate(updateHash, updateFile, action, absorbed, deleteAbsorbed);
      toast(
        res.action === 'replace'
          ? 'Раздача заменена' + (res.info_hash ? ': ' + String(res.info_hash).slice(0, 12) + '…' : '')
          : 'Дополнение прикреплено' +
              (res.info_hash ? ': ' + String(res.info_hash).slice(0, 12) + '…' : '') +
              ' — индексация начнётся автоматически',
        'success',
        6000,
      );
      closeUpdate();
      await loadTorrents();
    } catch (err) {
      const message = errorMessage(err);
      setUpdateError(message);
      toast(message, 'danger', 6000);
      void loadTorrents();
    } finally {
      setUpdateBusy(false);
    }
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

  const openDeleteRoot = (torrent: Torrent) => {
    setDeleteTarget(torrent);
    setDeletePurge(false);
  };

  const confirmDeleteRoot = async () => {
    if (!deleteTarget) return;
    const children = deleteTarget.children?.length || 0;
    setDeleteBusy(true);
    try {
      const res = await deleteTorrent(deleteTarget.info_hash, children, {
        purge: deletePurge,
        skipConfirm: true,
      });
      if (res.ok) {
        setDeleteTarget(null);
      }
    } finally {
      setDeleteBusy(false);
    }
  };

  const deleteChild = async (child: Torrent) => {
    const ok = await app.confirm({
      title: 'Удалить дополнение?',
      message: 'Дополнение «' + (child.name || child.info_hash) + '» будет удалено полностью. Книги на «Моей полке» останутся.',
      confirmLabel: 'Удалить',
      danger: true,
    });
    if (!ok) return;
    await deleteTorrent(child.info_hash, 0);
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

      {roots.length ? (
        <div className="bt-torrent-list">
          {roots.map((torrent) => {
            const status = (torrent.status || 'PENDING') as TorrentStatus;
            const pct = torrentProgress(torrent);
            const busy = status === 'PENDING' || status === 'GETTING_INFO' || status === 'INDEXING';
            const done = status === 'INDEXED' || status === 'NEEDS_EXTERNAL_INPX';
            const current = Number(torrent.priority) || 0;
            const priorities = PRIORITIES.includes(current)
              ? PRIORITIES
              : PRIORITIES.concat(current).sort((a, b) => a - b);
            const canAttach = status !== 'INDEXING' && status !== 'GETTING_INFO';
            const children = torrent.children || [];
            const childrenSize = children.reduce((sum, child) => sum + (Number(child.length) || 0), 0);
            const childrenBooks = children.reduce((sum, child) => sum + (Number(child.book_count) || 0), 0);
            const childrenAttention = children.filter(
              (child) => (child.status || 'PENDING') !== 'INDEXED',
            ).length;
            const isOpen = !collapsed.has(torrent.info_hash);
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
                      <ClipboardButton
                        text={torrent.info_hash}
                        size="s"
                        view="flat"
                        className="bt-torrent-copy"
                      />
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
                    <span className="bt-torrent-status">
                      {busy ? <Spin size="xs" /> : null}
                      {STATUS_LABELS[status] || status}
                    </span>
                  </Label>
                </div>

                <Progress
                  value={pct}
                  theme={done ? 'success' : 'default'}
                  size="s"
                  loading={busy}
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
                  {children.length ? (
                    <>
                      <Label
                        size="xs"
                        theme={childrenAttention ? 'warning' : 'success'}
                        className="bt-branch-count"
                      >
                        +{children.length}
                      </Label>
                      <span className="bt-branch-meta">
                        дополнения: {fmtBytes(childrenSize)} · {childrenBooks}{' '}
                        {plural(childrenBooks, 'книга', 'книги', 'книг')}
                        {childrenAttention
                          ? ' · требуют внимания: ' + childrenAttention
                          : ' · все проиндексированы'}
                      </span>
                    </>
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
                      size={isMobile ? 'l' : 'm'}
                      value={[String(current)]}
                      onUpdate={(value) =>
                        void setTorrentPriority(torrent.info_hash, Number(value[0] || 0))
                      }
                      options={priorities.map((p) => ({value: String(p), content: String(p)}))}
                      width={isMobile ? 112 : 90}
                      aria-label="Приоритет раздачи"
                    />
                  </label>
                  {status === 'INDEXED' && torrent.book_count ? (
                    <Button
                      view="action"
                      size={isMobile ? 'l' : 's'}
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
                      size={isMobile ? 'l' : 's'}
                      onClick={() => openInpxDialog(torrent.info_hash)}
                    >
                      <Button.Icon>
                        <FileArrowDown />
                      </Button.Icon>
                      {status === 'INDEXED' ? 'Заменить .inpx' : 'Прикрепить .inpx'}
                    </Button>
                  ) : null}
                  <Button
                    view="outlined"
                    size={isMobile ? 'l' : 's'}
                    onClick={() => openUpdate(torrent)}
                  >
                    Обновить раздачу
                  </Button>
                  <Button
                    view="outlined-danger"
                    size={isMobile ? 'l' : 's'}
                    onClick={() => openDeleteRoot(torrent)}
                  >
                    <Button.Icon>
                      <TrashBin />
                    </Button.Icon>
                    Удалить
                  </Button>
                  {children.length ? (
                    <Button
                      view="flat"
                      size={isMobile ? 'l' : 's'}
                      className="bt-branch-toggle"
                      onClick={() => toggleExpanded(torrent.info_hash)}
                      aria-expanded={isOpen}
                    >
                      <Button.Icon>
                        {isOpen ? <ChevronDown /> : <ChevronRight />}
                      </Button.Icon>
                      {isOpen ? 'Скрыть дополнения' : 'Показать дополнения'}
                    </Button>
                  ) : null}
                </div>

                {children.length && isOpen ? (
                  <div className="bt-branch-list" role="list" aria-label="Дополнения раздачи">
                    {children.map((child) => {
                      const childStatus = (child.status || 'PENDING') as TorrentStatus;
                      const childBusy =
                        childStatus === 'PENDING' ||
                        childStatus === 'GETTING_INFO' ||
                        childStatus === 'INDEXING';
                      const childCanAttach =
                        childStatus !== 'INDEXING' && childStatus !== 'GETTING_INFO';
                      const childProgress = Math.round(
                        Math.max(0, Math.min(1, Number(child.index_progress) || 0)) * 100,
                      );
                      const childBooks = Number(child.book_count) || 0;
                      return (
                        <Card
                          type="container"
                          view="outlined"
                          className="bt-branch-card"
                          key={child.info_hash}
                          role="listitem"
                        >
                          <div className="bt-branch-head">
                            <div className="bt-branch-title-wrap">
                              <Text as="span" variant="body-2" className="bt-branch-name">
                                {child.name || child.info_hash}
                              </Text>
                              <div className="bt-branch-hashline">
                                <Text
                                  as="code"
                                  variant="code-1"
                                  color="secondary"
                                  className="bt-branch-hash"
                                >
                                  {child.info_hash}
                                </Text>
                                <ClipboardButton
                                  text={child.info_hash}
                                  size={isMobile ? 'l' : 's'}
                                  view="flat"
                                  className="bt-torrent-copy"
                                />
                              </div>
                            </div>
                            <Label theme={STATUS_THEME[childStatus] || 'normal'} size="s">
                              <span className="bt-torrent-status">
                                {childBusy ? <Spin size="xs" /> : null}
                                {STATUS_LABELS[childStatus] || childStatus}
                              </span>
                            </Label>
                          </div>
                          <div className="bt-branch-stats">
                            <Label size="xs" theme="normal">
                              {fmtBytes(child.length || 0)}
                            </Label>
                            <Label size="xs" theme="normal">
                              {childBooks} {plural(childBooks, 'книга', 'книги', 'книг')}
                            </Label>
                            {child.added_at ? (
                              <Text color="secondary" variant="caption-2">
                                добавлен {fmtDate(child.added_at)}
                              </Text>
                            ) : null}
                          </div>
                          {childBusy ? (
                            <Progress
                              value={childProgress}
                              size="s"
                              theme="info"
                              loading={childStatus === 'INDEXING'}
                            />
                          ) : null}
                          {child.index_message && childStatus !== 'INDEXED' ? (
                            <Text
                              as="p"
                              color={childStatus === 'ERROR' ? 'danger' : 'secondary'}
                              className="bt-branch-message"
                            >
                              {child.index_message}
                            </Text>
                          ) : null}
                          {childStatus === 'NEEDS_EXTERNAL_INPX' ? (
                            <Alert
                              theme="warning"
                              view="outlined"
                              title="Нужен .inpx индекс"
                              message="Архивный торрент-дополнение не содержит встроенного индекса. Прикрепите .inpx, чтобы книги попали в каталог."
                            />
                          ) : null}
                          <div className="bt-branch-actions">
                            {childStatus === 'INDEXED' && childBooks > 0 ? (
                              <Button
                                view="action"
                                size={isMobile ? 'l' : 's'}
                                onClick={() => void browseTorrent(child.info_hash)}
                              >
                                <Button.Icon>
                                  <ArrowRight />
                                </Button.Icon>
                                В каталог
                              </Button>
                            ) : null}
                            {childCanAttach ? (
                              <Button
                                view={childStatus === 'NEEDS_EXTERNAL_INPX' ? 'action' : 'outlined'}
                                size={isMobile ? 'l' : 's'}
                                onClick={() => openInpxDialog(child.info_hash)}
                              >
                                <Button.Icon>
                                  <FileArrowDown />
                                </Button.Icon>
                                {childStatus === 'INDEXED' ? 'Заменить .inpx' : 'Прикрепить .inpx'}
                              </Button>
                            ) : null}
                            <Button
                              view="outlined-danger"
                              size={isMobile ? 'l' : 's'}
                              className="bt-branch-delete"
                              onClick={() => void deleteChild(child)}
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
                ) : null}
              </Card>
            );
          })}
        </div>
      ) : (
        <EmptyState title="Раздач пока нет">
          Вставьте magnet-ссылку или загрузите .torrent файл выше.
        </EmptyState>
      )}

      <Dialog
        open={Boolean(inpxHash)}
        onOpenChange={(open) => {
          if (!open) {
            setInpxHash('');
            setInpxFile(null);
          }
        }}
        maxWidth="l"
        className="bt-collection-dialog bt-update-dialog"
        modalClassName="bt-collection-dialog-modal"
        hasCloseButton
      >
        <Dialog.Header
          insertBefore={
            <div className="bt-livelib-header-icon" aria-hidden="true">
              <FileArrowDown width={20} height={20} />
            </div>
          }
          caption={
            <div className="bt-collection-dialog-caption">
              <Text as="h2" variant="subheader-2">
                {findTorrentInfo(inpxHash)?.status === 'INDEXED'
                  ? 'Заменить .inpx индекс'
                  : 'Прикрепить .inpx индекс'}
              </Text>
              <Text as="p" color="secondary" className="bt-collection-dialog-subtitle">
                {findTorrentInfo(inpxHash)?.name || inpxHash}
              </Text>
            </div>
          }
        />
        <Dialog.Body className="bt-collection-dialog-body bt-update-body">
          <Alert
            theme="info"
            view="outlined"
            title="Для архивных раздач"
            message="Файл .inpx свяжется с раздачей по info hash и проиндексирует архивы. Для торрентов с обычными FB2/EPUB файлами индекс не нужен."
          />
          <Card view="outlined" className="bt-update-current">
            <div className="bt-update-current-head">
              <Text variant="body-2">{findTorrentInfo(inpxHash)?.name || 'Раздача'}</Text>
              <Label theme="normal" size="s">
                .inpx
              </Label>
            </div>
            <div className="bt-update-hashline">
              <Text as="code" variant="code-1" color="secondary" className="bt-update-hash">
                {inpxHash}
              </Text>
              <ClipboardButton text={inpxHash} size={isMobile ? 'l' : 's'} view="flat" />
            </div>
          </Card>
          <Card view="outlined" className="bt-update-file">
            <div className="bt-update-file-info">
              <FileArrowUp width={22} height={22} />
              <div className="bt-update-file-text">
                <Text variant="body-2">{inpxFile ? inpxFile.name : 'Файл .inpx не выбран'}</Text>
                <Text color="secondary" variant="caption-2">
                  {inpxFile ? fmtBytes(inpxFile.size || 0) : 'Выберите индексный файл .inpx'}
                </Text>
              </div>
            </div>
            <input
              ref={inpxInput}
              type="file"
              accept=".inpx,application/zip"
              hidden
              onChange={(event) => setInpxFile(event.target.files?.[0] || null)}
            />
            <Button
              view="outlined"
              size={isMobile ? 'l' : 'm'}
              onClick={() => inpxInput.current?.click()}
            >
              <Button.Icon>
                <FileArrowUp />
              </Button.Icon>
              {inpxFile ? 'Выбрать другой' : 'Выбрать .inpx'}
            </Button>
          </Card>
        </Dialog.Body>
        <Dialog.Footer
          renderButtons={() => (
            <div className="bt-update-footer">
              <div className="bt-update-footer-actions">
                <Button
                  view="outlined"
                  size={isMobile ? 'l' : 'm'}
                  onClick={() => {
                    setInpxHash('');
                    setInpxFile(null);
                  }}
                >
                  Отмена
                </Button>
                <Button
                  view="action"
                  size={isMobile ? 'l' : 'm'}
                  loading={inpxBusy}
                  disabled={!inpxFile || inpxBusy}
                  onClick={() => void applyInpx()}
                >
                  Индексировать
                </Button>
              </div>
            </div>
          )}
        />
      </Dialog>

      <Dialog
        open={Boolean(updateHash)}
        onOpenChange={(open) => {
          if (!open) closeUpdate();
        }}
        maxWidth="l"
        className="bt-collection-dialog bt-update-dialog"
        modalClassName="bt-collection-dialog-modal"
        hasCloseButton
      >
        <Dialog.Header
          insertBefore={
            <div className="bt-livelib-header-icon" aria-hidden="true">
              <ArrowRotateRight width={20} height={20} />
            </div>
          }
          caption={
            <div className="bt-collection-dialog-caption">
              <Text as="h2" variant="subheader-2">
                Обновить раздачу
              </Text>
              <Text as="p" color="secondary" className="bt-collection-dialog-subtitle">
                {updateName || updateHash}
              </Text>
            </div>
          }
        />
        <Dialog.Body className="bt-collection-dialog-body bt-update-body">
          <Card view="outlined" className="bt-update-current">
            <div className="bt-update-current-head">
              <Text variant="subheader-2" className="bt-update-current-name">
                {updateName && updateName !== updateHash ? updateName : 'Текущая раздача'}
              </Text>
              <Label theme="info" size="s">
                Основная раздача
              </Label>
            </div>
            <div className="bt-update-hashline">
              <Text as="code" variant="code-1" color="secondary" className="bt-update-hash">
                {updateHash}
              </Text>
              <ClipboardButton text={updateHash} size={isMobile ? 'l' : 's'} view="flat" />
            </div>
            <Text color="secondary" variant="caption-2">
              Выберите новый .torrent или вставьте magnet. Сервер сравнит файлы и покажет, что
              изменится. Замена по magnet выполняется сразу, без предпросмотра.
            </Text>
          </Card>

          {updateError ? (
            <Alert
              theme="danger"
              view="outlined"
              title="Не удалось выполнить операцию"
              message={updateError}
            />
          ) : null}

          <div className="bt-update-form">
            <TextInput
              size={isMobile ? 'l' : 'm'}
              value={updateMagnet}
              onUpdate={(value) => {
                setUpdateMagnet(value);
                setUpdateError('');
                if (value.trim()) {
                  setUpdateFile(null);
                  setPreview(null);
                  if (updateInput.current) updateInput.current.value = '';
                }
              }}
              label="Magnet-ссылка"
              placeholder="magnet:?xt=urn:btih:…"
              aria-label="Magnet-ссылка новой версии"
              hasClear
            />
            <div className="bt-update-or">
              <Text color="secondary" variant="caption-2">
                или файл .torrent
              </Text>
            </div>
            <Card view="outlined" className="bt-update-file">
              <div className="bt-update-file-info">
                <FileArrowUp width={22} height={22} />
                <div className="bt-update-file-text">
                  <Text variant="body-2">
                    {updateFile ? updateFile.name : 'Новый .torrent не выбран'}
                  </Text>
                  <Text color="secondary" variant="caption-2">
                    {updateFile
                      ? fmtBytes(updateFile.size || 0)
                      : 'Можно прикрепить как дополнение или заменить основную раздачу'}
                  </Text>
                </div>
              </div>
              <input
                ref={updateInput}
                type="file"
                accept=".torrent,application/x-bittorrent"
                hidden
                onChange={(event) => {
                  const file = event.target.files?.[0] || null;
                  setUpdateFile(file);
                  setUpdateMagnet('');
                  setPreview(null);
                  setUpdateError('');
                }}
              />
              <Button
                view="outlined"
                size={isMobile ? 'l' : 'm'}
                onClick={() => updateInput.current?.click()}
              >
                <Button.Icon>
                  <FileArrowUp />
                </Button.Icon>
                {updateFile ? 'Выбрать другой' : 'Выбрать .torrent'}
              </Button>
            </Card>
            <Button
              view="outlined"
              size={isMobile ? 'l' : 'm'}
              className="bt-update-preview"
              loading={updateBusy && !preview && !updateMagnet.trim()}
              disabled={!updateFile || Boolean(updateMagnet.trim()) || updateBusy}
              onClick={() => void runPreview()}
            >
              <Button.Icon>
                <ArrowRotateRight />
              </Button.Icon>
              Сравнить и показать изменения
            </Button>
          </div>

          {preview ? (
            <div className="bt-update-preview-block">
              <Alert
                theme={
                  preview.recommendation === 'replace'
                    ? 'success'
                    : preview.recommendation === 'attach'
                      ? 'info'
                      : 'warning'
                }
                title={
                  preview.recommendation === 'replace'
                    ? 'Рекомендуется заменить основную раздачу'
                    : preview.recommendation === 'attach'
                      ? 'Рекомендуется прикрепить как дополнение'
                      : 'Неоднозначно — выберите действие сами'
                }
                message={
                  'Совпадение со старой базой: ' +
                  (preview.old_coverage || 0).toFixed(1) +
                  '%; новые файлы: ' +
                  (preview.new_coverage || 0).toFixed(1) +
                  '%. Добавляется ' +
                  fmtBytes(preview.added_bytes || 0) +
                  ' в ' +
                  (preview.added_files || []).length +
                  ' ' +
                  plural((preview.added_files || []).length, 'файле', 'файлах', 'файлах') +
                  '.' +
                  (preview.absorbed_children && preview.absorbed_children.length
                    ? ' Поглощаются дополнения: ' + preview.absorbed_children.length + '.'
                    : '')
                }
              />
              <Grid containerClass="bt-update-grid">
                <Row>
                  <Col sizes={{all: 6, md: 3}}>
                    <Card view="outlined" size="m" className="bt-livelib-stat">
                      <Text color="secondary" variant="caption-1">
                        Совпадение со старой базой
                      </Text>
                      <Text variant="subheader-2">{(preview.old_coverage || 0).toFixed(1)}%</Text>
                    </Card>
                  </Col>
                  <Col sizes={{all: 6, md: 3}}>
                    <Card view="outlined" size="m" className="bt-livelib-stat">
                      <Text color="secondary" variant="caption-1">
                        Новые файлы
                      </Text>
                      <Text variant="subheader-2">{(preview.new_coverage || 0).toFixed(1)}%</Text>
                    </Card>
                  </Col>
                  <Col sizes={{all: 6, md: 3}}>
                    <Card view="outlined" size="m" className="bt-livelib-stat">
                      <Text color="secondary" variant="caption-1">
                        Добавится
                      </Text>
                      <Text variant="subheader-2">{fmtBytes(preview.added_bytes || 0)}</Text>
                    </Card>
                  </Col>
                  <Col sizes={{all: 6, md: 3}}>
                    <Card view="outlined" size="m" className="bt-livelib-stat">
                      <Text color="secondary" variant="caption-1">
                        Новых файлов
                      </Text>
                      <Text variant="subheader-2">{(preview.added_files || []).length}</Text>
                    </Card>
                  </Col>
                </Row>
              </Grid>
              <div className="bt-update-action-block">
                <Text color="secondary" variant="caption-2">
                  Что сделать с новой раздачей
                </Text>
                <SegmentedRadioGroup
                  value={action}
                  onUpdate={(value) => setAction(value as 'attach' | 'replace')}
                  options={[
                    {value: 'attach', content: ACTION_LABELS.attach},
                    {value: 'replace', content: ACTION_LABELS.replace},
                  ]}
                  className="bt-update-action-group"
                />
                <Alert
                  theme={action === 'attach' ? 'info' : 'warning'}
                  view="outlined"
                  title={
                    action === 'attach'
                      ? 'Новый торрент станет дополнением'
                      : 'Новая раздача заменит основную'
                  }
                  message={
                    action === 'attach'
                      ? 'Его файлы и книги войдут в общий каталог под основной раздачей. Если это архивный торрент без встроенного .inpx, после прикрепления появится статус «Нужен .inpx» — индекс можно будет прикрепить в списке дополнений.'
                      : 'Основная раздача будет заменена новой. Не поглощённые дополнения останутся привязанными к новой раздаче.'
                  }
                />
              </div>
              {preview.absorbed_children && preview.absorbed_children.length ? (
                <Card view="outlined" className="bt-update-absorbed">
                  <Text variant="subheader-2">
                    Поглощаются дополнения: {preview.absorbed_children.length}
                  </Text>
                  <div className="bt-update-absorbed-list">
                    {preview.absorbed_children.map((hash) => {
                      const child = findTorrentInfo(hash);
                      return (
                        <div key={hash} className="bt-update-absorbed-row">
                          <Text variant="body-1">{child?.name || 'Дополнение'}</Text>
                          <Text as="code" variant="code-1" color="secondary">
                            {hash}
                          </Text>
                        </div>
                      );
                    })}
                  </div>
                  <Checkbox
                    size={isMobile ? 'l' : 'm'}
                    checked={deleteAbsorbed}
                    onUpdate={setDeleteAbsorbed}
                    content="Удалить поглощённые дополнения вместе со старой раздачей"
                  />
                </Card>
              ) : null}
            </div>
          ) : null}
        </Dialog.Body>
        <Dialog.Footer
          renderButtons={() => (
            <div className="bt-update-footer">
              <Text color="secondary" variant="caption-2" className="bt-update-footer-hint">
                {updateMagnet.trim()
                  ? 'Замена по magnet выполнится сразу'
                  : preview
                    ? action === 'attach'
                      ? 'Будет создано дополнение к основной раздаче'
                      : 'Основная раздача будет заменена'
                    : 'Сначала выберите файл и нажмите «Сравнить»'}
              </Text>
              <div className="bt-update-footer-actions">
                <Button
                  view="outlined"
                  size={isMobile ? 'l' : 'm'}
                  onClick={closeUpdate}
                  disabled={updateBusy}
                >
                  Отмена
                </Button>
                <Button
                  view="action"
                  size={isMobile ? 'l' : 'm'}
                  loading={updateBusy && Boolean(updateMagnet.trim() || preview)}
                  disabled={updateBusy || !(updateMagnet.trim() || (updateFile && preview))}
                  onClick={() => void applyUpdate()}
                >
                  {updateMagnet.trim()
                    ? 'Заменить magnet'
                    : action === 'attach' && preview
                      ? 'Прикрепить дополнение'
                      : preview
                        ? 'Заменить раздачу'
                        : 'Применить'}
                </Button>
              </div>
            </div>
          )}
        />
      </Dialog>

      <Dialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => {
          if (!open) {
            setDeleteTarget(null);
            setDeletePurge(false);
          }
        }}
        maxWidth="m"
      >
        <Dialog.Header caption="Удалить раздачу?" />
        <Dialog.Body>
          <div className="bt-dialog-body">
            <Text color="secondary">
              Раздача:{' '}
              <Text as="span" color="primary">
                {deleteTarget?.name || deleteTarget?.info_hash || ''}
              </Text>
            </Text>
            {deleteTarget?.children?.length ? (
              <Alert
                theme="warning"
                title={'Вместе с раздачей будут удалены дополнения: ' + deleteTarget.children.length}
                message="Дополнения — это отдельные .torrent-ветки, привязанные к этой раздаче."
              />
            ) : null}
            <Checkbox
              checked={deletePurge}
              onUpdate={setDeletePurge}
              content="Очистить каталог и кэш этой раздачи и сжать базу данных"
            />
            {deletePurge ? (
              <Alert
                theme="warning"
                title="Очистка каталога и базы"
                message="Книги этой раздачи будут удалены из каталога, кэш очищен, база сжата (VACUUM). Скачанные книги на «Моей полке» и их файлы сохранятся."
              />
            ) : (
              <Text color="secondary">
                Книги и данные «Моей полки» останутся. База данных не будет сжиматься.
              </Text>
            )}
          </div>
        </Dialog.Body>
        <Dialog.Footer
          onClickButtonCancel={() => {
            setDeleteTarget(null);
            setDeletePurge(false);
          }}
          onClickButtonApply={() => void confirmDeleteRoot()}
          textButtonCancel="Отмена"
          textButtonApply="Удалить"
          loading={deleteBusy}
        />
      </Dialog>
    </div>
  );
}
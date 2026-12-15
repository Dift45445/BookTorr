import React, {useEffect, useState} from 'react';
import {
  Alert,
  Button,
  Card,
  Dialog,
  Disclosure,
  Label,
  Progress,
  Skeleton,
  Text,
} from '@gravity-ui/uikit';
import {FileArrowUp} from '@gravity-ui/icons';
import {Col, Grid, Row} from '../page-constructor-grid';
import {api, errorMessage} from '../api';
import {useApp} from '../app-context';
import type {LiveLibImportPreview} from '../types';
import {plural} from '../utils';

function formatImportBytes(value: number): string {
  const n = Math.max(0, Number(value) || 0);
  if (n < 1024 * 1024) {
    return Math.round(n / 1024).toLocaleString('ru-RU') + ' КБ';
  }
  const mb = n / (1024 * 1024);
  if (mb >= 1024) {
    return (
      (mb / 1024).toLocaleString('ru-RU', {minimumFractionDigits: 1, maximumFractionDigits: 1}) +
      ' ГБ'
    );
  }
  return mb.toLocaleString('ru-RU', {minimumFractionDigits: 1, maximumFractionDigits: 1}) + ' МБ';
}

function useIsMobile(): boolean {
  const [isMobile, setIsMobile] = useState(() =>
    typeof window === 'undefined' ? false : window.matchMedia('(max-width: 767px)').matches,
  );
  useEffect(() => {
    const media = window.matchMedia('(max-width: 767px)');
    const onChange = (event: MediaQueryListEvent) => setIsMobile(event.matches);
    setIsMobile(media.matches);
    media.addEventListener('change', onChange);
    return () => media.removeEventListener('change', onChange);
  }, []);
  return isMobile;
}

export function LiveLibImportDialog({
  file,
  open,
  onOpenChange,
}: {
  file: File | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const {
    collectionJobs,
    startLiveLibImport,
    cancelCollectionFetch,
    loadShelf,
    toast,
  } = useApp();
  const isMobile = useIsMobile();
  const [preview, setPreview] = useState<LiveLibImportPreview | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [starting, setStarting] = useState(false);
  const [jobId, setJobId] = useState('');
  const [unmatchedOpen, setUnmatchedOpen] = useState(false);

  const job = jobId ? collectionJobs[jobId] : null;
  const jobRunning = job?.status === 'running';
  const jobStatus = job?.status || '';

  useEffect(() => {
    if (!open || !file) return;
    let cancelled = false;
    setPreview(null);
    setError('');
    setJobId('');
    setUnmatchedOpen(false);
    setLoading(true);
    const form = new FormData();
    form.append('file', file, file.name || 'livelib.csv');
    api<LiveLibImportPreview>('/api/shelf/import/livelib/preview', {
      method: 'POST',
      body: form,
    })
      .then((data) => {
        if (!cancelled) setPreview(data);
      })
      .catch((err) => {
        if (!cancelled) setError(errorMessage(err));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, file]);

  useEffect(() => {
    if (!jobId || !job) return;
    if (job.status === 'done' || job.status === 'cancelled') {
      void loadShelf();
    }
  }, [jobId, jobStatus, loadShelf]);

  const handleStart = async () => {
    if (!preview || starting || jobRunning || preview.downloadable <= 0) return;
    setStarting(true);
    try {
      const data = await startLiveLibImport(preview.import_id);
      setJobId(data.job_id);
      toast('Загрузка книг началась', 'info');
    } catch (err) {
      toast(errorMessage(err), 'danger', 7000);
    } finally {
      setStarting(false);
    }
  };

  const handleCancel = async () => {
    if (!job) return;
    try {
      await cancelCollectionFetch(job.job_id);
      toast('Загрузка книг остановлена', 'info');
    } catch (err) {
      toast(errorMessage(err), 'danger', 7000);
    }
  };

  const buttonSize = isMobile ? 'l' : 'm';
  const jobPct = job && job.total > 0 ? Math.round((job.done / job.total) * 100) : 0;
  const downloadLabel =
    'Будет добавлено на полку: ' +
    (preview ? preview.downloadable : 0) +
    ' ' +
    plural(preview ? preview.downloadable : 0, 'книга', 'книги', 'книг');

  const footer = () => {
    if (jobId) {
      if (jobRunning) {
        return (
          <div className="bt-collection-dialog-footer bt-livelib-footer">
            <div className="bt-collection-job bt-livelib-job">
              <div className="bt-collection-job-head">
                <Text variant="body-2">Добавляем книги на полку</Text>
                <Text color="secondary">
                  {job?.done || 0} / {job?.total || 0}
                </Text>
              </div>
              <Progress value={jobPct} size="s" theme="info" />
              <div className="bt-collection-job-foot">
                <Text color="secondary" className="bt-collection-job-title">
                  {job?.current_title || 'Подготовка…'}
                </Text>
                <Button view="flat" size={buttonSize} onClick={() => void handleCancel()}>
                  Отмена
                </Button>
              </div>
            </div>
          </div>
        );
      }
      return (
        <div className="bt-livelib-footer-actions">
          <Button view="action" size={buttonSize} onClick={() => onOpenChange(false)}>
            Закрыть
          </Button>
        </div>
      );
    }
    if (loading || error || !preview) {
      return (
        <div className="bt-livelib-footer-actions">
          <Button view="outlined" size={buttonSize} onClick={() => onOpenChange(false)}>
            Отмена
          </Button>
        </div>
      );
    }
    return (
      <div className="bt-collection-dialog-footer bt-livelib-footer">
        <div className="bt-collection-selection">
          <Text>{downloadLabel}</Text>
          {preview.total_bytes > 0 ? (
            <Text color="secondary">≈ {formatImportBytes(preview.total_bytes)}</Text>
          ) : null}
        </div>
        <div className="bt-collection-footer-actions">
          <Button view="outlined" size={buttonSize} onClick={() => onOpenChange(false)}>
            Отмена
          </Button>
          <Button
            view="action"
            size={buttonSize}
            loading={starting}
            disabled={starting || preview.downloadable <= 0}
            onClick={() => void handleStart()}
          >
            Добавить на полку
          </Button>
        </div>
      </div>
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      maxWidth="l"
      className="bt-collection-dialog bt-livelib-dialog"
      modalClassName="bt-collection-dialog-modal"
      hasCloseButton
    >
      <Dialog.Header
        insertBefore={
          <div className="bt-livelib-header-icon" aria-hidden="true">
            <FileArrowUp width={20} height={20} />
          </div>
        }
        caption={
          <div className="bt-collection-dialog-caption">
            <Text as="h2" variant="subheader-2">
              Импорт книг из LiveLib
            </Text>
            <Text as="p" color="secondary" className="bt-collection-dialog-subtitle">
              {file?.name || 'CSV-файл'} · сопоставление с проиндексированными торрентами
            </Text>
          </div>
        }
      />
      <Dialog.Body className="bt-collection-dialog-body bt-livelib-body">
        {loading ? (
          <div className="bt-livelib-loading" aria-busy="true">
            <Skeleton variant="text" width="85%" />
            <Skeleton variant="text" width="60%" />
            <Grid containerClass="bt-livelib-grid">
              <Row>
                {[0, 1, 2, 3].map((index) => (
                  <Col key={index} sizes={{all: 6, md: 3}}>
                    <Skeleton variant="rect" height={72} className="bt-livelib-stat-skeleton" />
                  </Col>
                ))}
              </Row>
            </Grid>
          </div>
        ) : error ? (
          <Alert
            theme="danger"
            view="outlined"
            title="Не удалось обработать CSV"
            message={error}
          />
        ) : preview ? (
          jobId ? (
            jobStatus === 'done' ? (
              <Alert
                theme={(job?.failed || 0) > 0 ? 'warning' : 'success'}
                view="outlined"
                title={
                  job?.failed
                    ? 'Импорт завершён с ошибками'
                    : 'Книги добавлены на полку'
                }
                message={
                  'Добавлено: ' +
                  (job?.added || 0) +
                  ', пропущено: ' +
                  (job?.skipped || 0) +
                  (job?.ambiguous
                    ? ' (из них ' + job.ambiguous + ' с несколькими изданиями)'
                    : '') +
                  ', ошибок: ' +
                  (job?.failed || 0) +
                  '.'
                }
              />
            ) : jobStatus === 'cancelled' ? (
              <Alert
                theme="info"
                view="outlined"
                title="Загрузка остановлена"
                message={
                  'Успели добавить книг: ' +
                  (job?.added || 0) +
                  ' из ' +
                  (job?.total || 0) +
                  '. Уже добавленные книги остались на полке.'
                }
              />
            ) : (
              <Card view="outlined" className="bt-livelib-job-card">
                <Text variant="subheader-2">Добавляем книги на полку</Text>
                <Text color="secondary">
                  {job?.done || 0} из {job?.total || 0}
                </Text>
                <Progress value={jobPct} size="m" theme="info" />
                <Text color="secondary" variant="caption-2">
                  {job?.current_title || 'Подготовка…'}
                </Text>
              </Card>
            )
          ) : (
            <>
              <div className="bt-livelib-summary">
                <Text variant="body-2">
                  {preview.matched} из {preview.unique} уникальных книг сопоставлены,{' '}
                  {preview.unmatched} уникальных книг не сопоставлены — в основном новые книги,
                  которых нет в проиндексированном торренте.
                </Text>
                <Text variant="body-2">
                  Суммарно {formatImportBytes(preview.total_bytes)}, в среднем{' '}
                  {formatImportBytes(preview.avg_bytes)}.
                </Text>
              </div>

              <Grid containerClass="bt-livelib-grid">
                <Row>
                  <Col sizes={{all: 6, md: 3}}>
                    <Card view="outlined" size="m" className="bt-livelib-stat">
                      <Text color="secondary" variant="caption-1">
                        Сопоставлено
                      </Text>
                      <Text variant="subheader-2">
                        {preview.matched} из {preview.unique}
                      </Text>
                    </Card>
                  </Col>
                  <Col sizes={{all: 6, md: 3}}>
                    <Card view="outlined" size="m" className="bt-livelib-stat">
                      <Text color="secondary" variant="caption-1">
                        Не найдено
                      </Text>
                      <Text variant="subheader-2">{preview.unmatched}</Text>
                    </Card>
                  </Col>
                  <Col sizes={{all: 6, md: 3}}>
                    <Card view="outlined" size="m" className="bt-livelib-stat">
                      <Text color="secondary" variant="caption-1">
                        Объём
                      </Text>
                      <Text variant="subheader-2">{formatImportBytes(preview.total_bytes)}</Text>
                    </Card>
                  </Col>
                  <Col sizes={{all: 6, md: 3}}>
                    <Card view="outlined" size="m" className="bt-livelib-stat">
                      <Text color="secondary" variant="caption-1">
                        В среднем
                      </Text>
                      <Text variant="subheader-2">{formatImportBytes(preview.avg_bytes)}</Text>
                    </Card>
                  </Col>
                </Row>
              </Grid>

              {preview.duplicates > 0 ? (
                <Text color="secondary" variant="caption-2">
                  Дубликатов в файле: {preview.duplicates} — объединены при импорте.
                </Text>
              ) : null}

              {preview.downloadable <= 0 ? (
                <Alert
                  theme="warning"
                  view="outlined"
                  title="Добавлять нечего"
                  message={
                    preview.matched === 0
                      ? 'Ни одна книга из CSV не сопоставилась с проиндексированными торрентами.'
                      : 'Все сопоставленные книги уже на полке или требуют выбора издания.'
                  }
                />
              ) : null}

              {preview.ambiguous > 0 ? (
                <Alert
                  theme="warning"
                  view="outlined"
                  title="Не все книги можно добавить"
                  message={
                    preview.ambiguous +
                    ' ' +
                    plural(preview.ambiguous, 'книга', 'книги', 'книг') +
                    ' с несколькими изданиями будут пропущены, чтобы не скачать не тот перевод.'
                  }
                />
              ) : null}

              {preview.on_shelf > 0 ? (
                <Alert
                  theme="info"
                  view="outlined"
                  title="Часть книг уже на полке"
                  message={
                    preview.on_shelf +
                    ' ' +
                    plural(preview.on_shelf, 'книга', 'книги', 'книг') +
                    ' уже есть на полке — они будут пропущены.'
                  }
                />
              ) : null}

              {preview.unmatched_items && preview.unmatched_items.length > 0 ? (
                <Disclosure
                  size="l"
                  expanded={unmatchedOpen}
                  onUpdate={setUnmatchedOpen}
                  className="bt-livelib-unmatched"
                  summary={
                    <span className="bt-disclosure-summary">
                      <span>
                        Не найдено в торрентах: {preview.unmatched}{' '}
                        {plural(preview.unmatched, 'книга', 'книги', 'книг')}
                      </span>
                      <Label size="xs" theme="normal">
                        показать список
                      </Label>
                    </span>
                  }
                >
                  <div className="bt-livelib-unmatched-list">
                    {preview.unmatched_items.map((item, index) => (
                      <Text key={item.title + '|' + item.author + '|' + index} variant="body-1">
                        {item.title}
                        {item.author ? ' — ' + item.author : ''}
                      </Text>
                    ))}
                  </div>
                </Disclosure>
              ) : null}
            </>
          )
        ) : null}
      </Dialog.Body>
      <Dialog.Footer renderButtons={footer} />
    </Dialog>
  );
}

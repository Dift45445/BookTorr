import React, {useEffect, useMemo, useRef, useState} from 'react';
import {Button, Card, Dialog, Label, Progress, Select, Text, TextInput} from '@gravity-ui/uikit';
import {
  ArrowRotateRight,
  Cpu,
  Database,
  FileArrowDown,
  FolderOpen,
  Pencil,
  Picture,
  TrashBin,
} from '@gravity-ui/icons';
import {Chart, FORMAT_UNITS_BYTES, type ChartData} from '@gravity-ui/charts';
import {activeRemote, errorMessage} from '../../api';
import {useApp} from '../../app-context';
import {useIsMobile} from '../../hooks';
import {Col, Grid, Row} from '../../page-constructor-grid';
import {SettingRow, SettingsSection} from '../../components/ui';
import {fmtBytes} from '../../utils';

const CACHE_PRESETS = [128, 256, 512, 1024, 2048];

export function DataSection() {
  const {
    settings,
    putSettings,
    loadSettings,
    refreshSettings,
    connection,
    clearCache,
    vacuum,
    openShelfFolder,
    exportShelf,
    importShelfFile,
    loadShelf,
    toast,
    isAndroid,
  } = useApp();
  const isMobile = useIsMobile();
  const remote = activeRemote();
  const [cacheLimitBusy, setCacheLimitBusy] = useState(false);
  const [streamCacheBusy, setStreamCacheBusy] = useState(false);
  const [streamRamLimitBusy, setStreamRamLimitBusy] = useState(false);
  const [clearCacheBusy, setClearCacheBusy] = useState(false);
  const [vacuumBusy, setVacuumBusy] = useState(false);
  const [backupOpen, setBackupOpen] = useState(false);
  const [importBusy, setImportBusy] = useState(false);
  const importInput = useRef<HTMLInputElement>(null);
  const [dirDialog, setDirDialog] = useState<'books' | 'covers' | null>(null);
  const [dirValue, setDirValue] = useState('');
  const [dirBusy, setDirBusy] = useState(false);

  const online = connection === 'online' || connection === 'remote';
  useEffect(() => {
    if (!online) return;
    let cancelled = false;
    const tick = () => {
      if (cancelled || document.visibilityState === 'hidden') return;
      void refreshSettings();
    };
    tick();
    const timer = window.setInterval(tick, 2000);
    const onVisibility = () => {
      if (document.visibilityState === 'visible') tick();
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [online, refreshSettings]);

  const cacheValue = Number(settings?.cache_limit_mb || 512);
  const cacheOptions = (CACHE_PRESETS.includes(cacheValue)
    ? CACHE_PRESETS
    : CACHE_PRESETS.concat(cacheValue).sort((a, b) => a - b)
  ).map((value) => ({
    value: String(value),
    content: value >= 1024 ? value / 1024 + ' ГБ' : value + ' МБ',
  }));
  const streamCacheMode = settings?.stream_cache_mode === 'disk' ? 'disk' : 'ram';
  const streamRamBytes = settings?.stream_ram_bytes || 0;
  const streamRamLimit = settings?.stream_ram_limit_bytes || 64 * 1024 * 1024;
  const streamRamLimitMB = Math.max(1, Math.round(streamRamLimit / (1024 * 1024)));
  const streamRamMinMB = settings?.stream_ram_limit_min_mb || 64;
  const streamRamMaxMB = settings?.stream_ram_limit_max_mb || (isAndroid ? 256 : 512);
  const streamCacheOptions = [
    {value: 'ram', content: 'ОЗУ'},
    {value: 'disk', content: 'ПЗУ'},
  ];
  const streamRamPresets = [64, 128, 192, 256, 384, 512].filter(
    (value) => value >= streamRamMinMB && value <= streamRamMaxMB,
  );
  if (!streamRamPresets.includes(streamRamLimitMB)) {
    streamRamPresets.push(streamRamLimitMB);
    streamRamPresets.sort((a, b) => a - b);
  }
  const streamRamOptions = streamRamPresets.map((value) => ({
    value: String(value),
    content: value + ' МБ',
  }));

  const diskFree = settings?.disk_free_bytes || 0;
  const diskTotal = settings?.disk_total_bytes || 0;
  const diskUsedPercent =
    diskTotal > 0 ? Math.round(((diskTotal - diskFree) / diskTotal) * 100) : 0;
  const diskTheme = diskFree < 1 << 30 ? 'danger' : diskUsedPercent >= 90 ? 'warning' : 'success';
  const dbBytes = settings?.db_bytes || 0;
  const cacheBytes = settings?.cache_bytes || 0;
  const shelfBytes = settings?.shelf_bytes || 0;
  const coversBytes = settings?.covers_bytes || 0;
  const dataBytes =
    settings?.data_bytes !== undefined
      ? settings.data_bytes
      : dbBytes + cacheBytes + shelfBytes + coversBytes;
  const booksDir = settings?.books_dir || settings?.default_books_dir || '';
  const coversDir = settings?.covers_dir || settings?.default_covers_dir || '';
  const defaultBooksDir = settings?.default_books_dir || booksDir;
  const defaultCoversDir = settings?.default_covers_dir || coversDir;
  const storageStats = [
    {label: 'База данных', value: dbBytes},
    {label: 'Кэш торрентов', value: cacheBytes},
    {label: 'Книги на полке', value: shelfBytes},
    {label: 'Обложки', value: coversBytes},
    {label: 'Всего данных', value: dataBytes},
  ];
  const hasMemoryData = dbBytes + cacheBytes + shelfBytes + coversBytes > 0;
  const openDirDialog = (kind: 'books' | 'covers') => {
    setDirDialog(kind);
    setDirValue(kind === 'books' ? booksDir : coversDir);
  };
  const saveDirDialog = async () => {
    if (!dirDialog) return;
    const value = dirValue.trim();
    setDirBusy(true);
    try {
      const payload = dirDialog === 'books' ? {books_dir: value} : {covers_dir: value};
      await putSettings(payload);
      setDirDialog(null);
      toast(
        dirDialog === 'books'
          ? 'Папка книг и аудиокниг изменена'
          : 'Папка обложек изменена',
        'success',
      );
      await loadShelf();
    } catch (err) {
      toast(errorMessage(err), 'danger', 7000);
    } finally {
      setDirBusy(false);
    }
  };
  const memoryChartData = useMemo<ChartData>(
    () => ({
      legend: {
        enabled: true,
        position: 'bottom',
        itemDistance: 14,
        rowGap: 4,
      },
      tooltip: {
        valueFormat: {type: 'number', precision: 1, units: FORMAT_UNITS_BYTES},
      },
      series: {
        data: [
          {
            type: 'pie',
            innerRadius: '58%',
            radius: '90%',
            dataLabels: {enabled: false},
            data: [
              {name: 'База данных', value: dbBytes},
              {name: 'Кэш торрентов', value: cacheBytes},
              {name: 'Книги на полке', value: shelfBytes},
              {name: 'Обложки', value: coversBytes},
            ],
          },
        ],
      },
    }),
    [dbBytes, cacheBytes, shelfBytes, coversBytes],
  );
  const streamRamFree = Math.max(0, streamRamLimit - streamRamBytes);
  const ramCacheChartData = useMemo<ChartData>(
    () => ({
      legend: {
        enabled: true,
        position: 'bottom',
        itemDistance: 14,
        rowGap: 4,
      },
      tooltip: {
        valueFormat: {type: 'number', precision: 1, units: FORMAT_UNITS_BYTES},
      },
      series: {
        data: [
          {
            type: 'pie',
            innerRadius: '58%',
            radius: '90%',
            dataLabels: {enabled: false},
            data: [
              {name: 'Занято', value: streamRamBytes},
              {name: 'Свободно', value: streamRamFree},
            ],
          },
        ],
      },
    }),
    [streamRamBytes, streamRamFree],
  );

  return (
    <SettingsSection title="Данные">
      <SettingRow
        title="Свободное место на диске"
        subtitle={
          diskTotal > 0
            ? fmtBytes(diskFree) + ' свободно из ' + fmtBytes(diskTotal)
            : fmtBytes(diskFree) + ' свободно'
        }
        icon={<Database width={18} height={18} />}
        control={
          diskTotal > 0 ? (
            <div className="bt-disk-indicator">
              <Progress value={diskUsedPercent} theme={diskTheme} size="s" />
              <Label theme={diskTheme}>{diskUsedPercent}%</Label>
            </div>
          ) : (
            <Text color="secondary">нет данных</Text>
          )
        }
      />
      <Card view="outlined" className="bt-storage-summary">
        <div className="bt-storage-summary-head">
          <div>
            <Text variant="subheader-2">Память устройства</Text>
            <Text color="secondary" variant="caption-2" className="bt-storage-caption">
              Распределение данных BookTorr
            </Text>
          </div>
          <Text color="secondary">
            {diskTotal > 0
              ? fmtBytes(diskFree) + ' свободно из ' + fmtBytes(diskTotal)
              : fmtBytes(diskFree) + ' свободно'}
          </Text>
        </div>
        <div className="bt-memory-chart-layout">
          <div className="bt-memory-chart-block">
            {hasMemoryData ? (
              <div className="bt-memory-chart">
                <Chart data={memoryChartData} lang="ru" />
              </div>
            ) : (
              <div className="bt-memory-chart-empty">
                <Text color="secondary">Данных для графика пока нет</Text>
              </div>
            )}
          </div>
          <Grid containerClass="bt-storage-grid bt-memory-stats">
            <Row>
              {storageStats.map((stat) => (
                <Col key={stat.label} sizes={{all: 6, md: 6}}>
                  <div className="bt-storage-stat">
                    <Text color="secondary" variant="caption-1">
                      {stat.label}
                    </Text>
                    <Text variant="subheader-2">{fmtBytes(stat.value)}</Text>
                  </div>
                </Col>
              ))}
            </Row>
          </Grid>
        </div>
        {remote ? (
          <Text color="secondary" variant="caption-2" className="bt-storage-note">
            Показатели памяти, диска и размеров папок относятся к подключённому серверу BookTorr.
            Изменения путей, кэша и обслуживания выполняются на нём же.
          </Text>
        ) : isAndroid ? (
          <Text color="secondary" variant="caption-2" className="bt-storage-note">
            Кэш торрентов и база данных удаляются вместе с приложением. Скачанные книги
            дополнительно сохраняются в Downloads/BookTorr и остаются после удаления.
          </Text>
        ) : null}
      </Card>
      <SettingRow
        stack
        title="Размер кэша торрентов"
        subtitle={'Занято: ' + fmtBytes(settings?.cache_bytes || 0)}
        icon={<Database width={18} height={18} />}
        control={
          <Select
            size={isMobile ? 'l' : 'm'}
            value={[String(cacheValue)]}
            onUpdate={(value) => {
              const next = Number(value[0] || 0);
              if (!next || next === cacheValue) return;
              setCacheLimitBusy(true);
              void putSettings({cache_limit_mb: next})
                .then(() => toast('Лимит кэша: ' + next + ' МБ', 'success'))
                .catch(() => {
                  void loadSettings();
                })
                .finally(() => setCacheLimitBusy(false));
            }}
            options={cacheOptions}
            width={isMobile ? 'max' : 130}
            aria-label="Размер кэша торрентов"
            disabled={cacheLimitBusy}
          />
        }
      />
      <SettingRow
        stack
        title="Кэш аудиостриминга"
        subtitle={
          streamCacheMode === 'ram'
            ? 'ОЗУ · занято ' + fmtBytes(streamRamBytes) + ' из ' + fmtBytes(streamRamLimit)
            : 'ПЗУ · torrent_cache'
        }
        icon={<Cpu width={18} height={18} />}
        control={
          <Select
            size={isMobile ? 'l' : 'm'}
            value={[streamCacheMode]}
            onUpdate={(value) => {
              const next = String(value[0] || 'ram');
              if (next === streamCacheMode) return;
              setStreamCacheBusy(true);
              void putSettings({stream_cache_mode: next})
                .then(() =>
                  toast(next === 'ram' ? 'Кэш аудиостриминга: ОЗУ' : 'Кэш аудиостриминга: ПЗУ', 'success'),
                )
                .catch(() => {
                  void loadSettings();
                })
                .finally(() => setStreamCacheBusy(false));
            }}
            options={streamCacheOptions}
            width={isMobile ? 'max' : 150}
            aria-label="Кэш аудиостриминга"
            disabled={streamCacheBusy}
          />
        }
      />
      {streamCacheMode === 'ram' ? (
        <>
          <SettingRow
            stack
            title="Размер кэша ОЗУ"
            subtitle={streamRamMinMB + '–' + streamRamMaxMB + ' МБ'}
            icon={<Cpu width={18} height={18} />}
            control={
              <Select
                size={isMobile ? 'l' : 'm'}
                value={[String(streamRamLimitMB)]}
                onUpdate={(value) => {
                  const next = Number(value[0] || 0);
                  if (!next || next === streamRamLimitMB) return;
                  setStreamRamLimitBusy(true);
                  void putSettings({stream_ram_limit_mb: next})
                    .then(() => toast('Размер кэша ОЗУ: ' + next + ' МБ', 'success'))
                    .catch(() => {
                      void loadSettings();
                    })
                    .finally(() => setStreamRamLimitBusy(false));
                }}
                options={streamRamOptions}
                width={isMobile ? 'max' : 130}
                aria-label="Размер кэша ОЗУ"
                disabled={streamRamLimitBusy}
              />
            }
          />
          <Card view="outlined" className="bt-stream-cache-card">
            <div className="bt-stream-cache-head">
              <Text variant="subheader-2">Кэш ОЗУ</Text>
              <Text color="secondary">
                {fmtBytes(streamRamBytes)} из {fmtBytes(streamRamLimit)}
              </Text>
            </div>
            <div className="bt-stream-cache-chart">
              <Chart data={ramCacheChartData} lang="ru" />
            </div>
          </Card>
        </>
      ) : null}
      <SettingRow
        title="Очистить кэш торрентов"
        subtitle={'Удалить неиспользуемые куски раздач · занято ' + fmtBytes(settings?.cache_bytes || 0)}
        icon={<TrashBin width={18} height={18} />}
        onClick={async () => {
          setClearCacheBusy(true);
          try {
            await clearCache();
            await loadSettings();
          } finally {
            setClearCacheBusy(false);
          }
        }}
        control={clearCacheBusy ? <Text color="secondary">Очищаем…</Text> : undefined}
      />
      <SettingRow
        title="Оптимизировать и сжать базу данных"
        subtitle={'База: ' + fmtBytes(settings?.db_bytes || 0)}
        icon={<ArrowRotateRight width={18} height={18} />}
        onClick={async () => {
          setVacuumBusy(true);
          try {
            await vacuum();
            await loadSettings();
          } finally {
            setVacuumBusy(false);
          }
        }}
        control={vacuumBusy ? <Text color="secondary">Оптимизируем…</Text> : undefined}
      />
      <SettingRow
        title="Резервная копия полки"
        subtitle="Экспорт в JSON и импорт статусов чтения без дубликатов"
        icon={<FileArrowDown width={18} height={18} />}
        onClick={() => setBackupOpen(true)}
      />
      <SettingRow
        stack={isMobile}
        title="Папка книг и аудиокниг"
        subtitle={booksDir + ' · ' + fmtBytes(shelfBytes)}
        hint="Скачанные книги, аудиокниги и офлайн-копии"
        icon={<FolderOpen width={18} height={18} />}
        control={
          <>
            <Button
              view="outlined"
              size={isMobile ? 'l' : 'm'}
              onClick={() => void openShelfFolder()}
            >
              <Button.Icon>
                <FolderOpen />
              </Button.Icon>
              Открыть
            </Button>
            <Button
              view="outlined"
              size={isMobile ? 'l' : 'm'}
              onClick={() => openDirDialog('books')}
            >
              <Button.Icon>
                <Pencil />
              </Button.Icon>
              Изменить
            </Button>
          </>
        }
      />
      <SettingRow
        stack={isMobile}
        title="Папка обложек"
        subtitle={coversDir + ' · ' + fmtBytes(coversBytes)}
        hint="Обложки книг и аудиокниг, включая загруженные вручную"
        icon={<Picture width={18} height={18} />}
        control={
          <Button
            view="outlined"
            size={isMobile ? 'l' : 'm'}
            onClick={() => openDirDialog('covers')}
          >
            <Button.Icon>
              <Pencil />
            </Button.Icon>
            Изменить
          </Button>
        }
      />

      <Dialog
        open={Boolean(dirDialog)}
        onOpenChange={(open) => {
          if (!open && !dirBusy) setDirDialog(null);
        }}
        maxWidth="m"
      >
        <Dialog.Header
          caption={dirDialog === 'books' ? 'Папка книг и аудиокниг' : 'Папка обложек'}
        />
        <Dialog.Body>
          <div className="bt-dialog-body">
            <Text color="secondary">
              {dirDialog === 'books'
                ? 'Куда сохранять скачанные книги, аудиокниги и офлайн-копии. Текущие файлы будут перенесены в новую папку.'
                : 'Где хранить обложки книг и аудиокниг. Текущие обложки будут перенесены в новую папку.'}
            </Text>
            <TextInput
              size={isMobile ? 'l' : 'm'}
              value={dirValue}
              onUpdate={setDirValue}
              label="Путь на устройстве"
              placeholder={dirDialog === 'books' ? defaultBooksDir : defaultCoversDir}
              autoFocus
              disabled={dirBusy}
              onKeyDown={(event) => {
                if (event.key === 'Enter' && !dirBusy) void saveDirDialog();
              }}
            />
            <Text color="secondary" variant="caption-2">
              По умолчанию: {dirDialog === 'books' ? defaultBooksDir : defaultCoversDir}
            </Text>
            <div className="bt-head-actions">
              <Button
                view="flat"
                size={isMobile ? 'l' : 'm'}
                disabled={dirBusy}
                onClick={() =>
                  setDirValue(dirDialog === 'books' ? defaultBooksDir : defaultCoversDir)
                }
              >
                По умолчанию
              </Button>
            </div>
          </div>
        </Dialog.Body>
        <Dialog.Footer
          onClickButtonCancel={() => {
            if (!dirBusy) setDirDialog(null);
          }}
          onClickButtonApply={() => void saveDirDialog()}
          textButtonCancel="Отмена"
          textButtonApply="Сохранить"
          loading={dirBusy}
          propsButtonApply={{disabled: dirBusy}}
          propsButtonCancel={{disabled: dirBusy}}
        />
      </Dialog>

      <Dialog open={backupOpen} onOpenChange={setBackupOpen} maxWidth="s">
        <Dialog.Header caption="Резервная копия полки" />
        <Dialog.Body>
          <div className="bt-dialog-body">
            <Text color="secondary">
              Экспорт сохранит полку в JSON. Импорт сольёт статусы чтения и избранное без
              дубликатов.
            </Text>
            <div className="bt-head-actions">
              <Button view="action" onClick={() => void exportShelf()}>
                <Button.Icon>
                  <FileArrowDown />
                </Button.Icon>
                Экспортировать полку
              </Button>
              <input
                ref={importInput}
                type="file"
                accept=".json,application/json"
                hidden
                onChange={async (event) => {
                  const file = event.target.files?.[0] || null;
                  event.target.value = '';
                  if (!file) return;
                  setImportBusy(true);
                  try {
                    await importShelfFile(file);
                    await Promise.all([loadShelf(), loadSettings()]);
                    setBackupOpen(false);
                  } finally {
                    setImportBusy(false);
                  }
                }}
              />
              <Button view="outlined" loading={importBusy} onClick={() => importInput.current?.click()}>
                <Button.Icon>
                  <FileArrowDown />
                </Button.Icon>
                Импортировать полку
              </Button>
            </div>
          </div>
        </Dialog.Body>
        <Dialog.Footer onClickButtonCancel={() => setBackupOpen(false)} textButtonCancel="Закрыть" />
      </Dialog>
    </SettingsSection>
  );
}

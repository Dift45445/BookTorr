import React, {useEffect, useRef, useState} from 'react';
import {
  Button,
  Card,
  Dialog,
  Label,
  Progress,
  Select,
  Switch,
  Text,
  TextInput,
} from '@gravity-ui/uikit';
import {
  ArrowRotateRight,
  CircleXmark,
  Database,
  FileArrowDown,
  FolderOpen,
  TrashBin,
} from '@gravity-ui/icons';
import {activeRemote, errorMessage} from '../../api';
import {useApp} from '../../app-context';
import {useIsMobile} from '../../hooks';
import {Col, Grid, Row} from '../../page-constructor-grid';
import {SettingRow, SettingsSection} from '../../components/ui';
import {fmtBytes} from '../../utils';

const CACHE_PRESETS = [128, 256, 512, 1024, 2048];

export function ServerDataSection() {
  const {
    settings,
    putSettings,
    loadSettings,
    clearCache,
    vacuum,
    openShelfFolder,
    exportShelf,
    importShelfFile,
    loadShelf,
    restartServer,
    stopServer,
    confirm,
    toast,
    isAndroid,
  } = useApp();
  const remote = activeRemote();
  const isMobile = useIsMobile();
  const [cacheLimitBusy, setCacheLimitBusy] = useState(false);
  const [clearCacheBusy, setClearCacheBusy] = useState(false);
  const [vacuumBusy, setVacuumBusy] = useState(false);
  const [btPort, setBtPort] = useState(String(settings?.torrent_bt_port ?? 42069));
  const [btPortBusy, setBtPortBusy] = useState(false);
  const [upnpBusy, setUpnpBusy] = useState(false);
  const [backupOpen, setBackupOpen] = useState(false);
  const [importBusy, setImportBusy] = useState(false);
  const importInput = useRef<HTMLInputElement>(null);

  useEffect(() => {
    setBtPort(String(settings?.torrent_bt_port ?? 42069));
  }, [settings?.torrent_bt_port]);

  const cacheValue = Number(settings?.cache_limit_mb || 512);
  const cacheOptions = (CACHE_PRESETS.includes(cacheValue)
    ? CACHE_PRESETS
    : CACHE_PRESETS.concat(cacheValue).sort((a, b) => a - b)
  ).map((value) => ({
    value: String(value),
    content: value >= 1024 ? value / 1024 + ' ГБ' : value + ' МБ',
  }));

  const diskFree = settings?.disk_free_bytes || 0;
  const diskTotal = settings?.disk_total_bytes || 0;
  const diskUsedPercent = diskTotal > 0 ? Math.round(((diskTotal - diskFree) / diskTotal) * 100) : 0;
  const diskTheme = diskFree < 1 << 30 ? 'danger' : diskUsedPercent >= 90 ? 'warning' : 'success';
  const dbBytes = settings?.db_bytes || 0;
  const cacheBytes = settings?.cache_bytes || 0;
  const shelfBytes = settings?.shelf_bytes || 0;
  const dataBytes =
    settings?.data_bytes !== undefined ? settings.data_bytes : dbBytes + cacheBytes + shelfBytes;
  const storageStats = [
    {label: 'База данных', value: dbBytes},
    {label: 'Кэш торрентов', value: cacheBytes},
    {label: 'Книги на полке', value: shelfBytes},
    {label: 'Всего данных', value: dataBytes},
  ];

  const saveBTPort = async () => {
    const value = Number(btPort);
    if (!Number.isInteger(value) || value < 0 || value > 65535) {
      toast('Порт BitTorrent должен быть числом от 0 до 65535', 'danger');
      return;
    }
    if (value === settings?.torrent_bt_port) return;
    setBtPortBusy(true);
    try {
      await putSettings({torrent_bt_port: value});
      toast('Порт BitTorrent сохранён; применится после перезапуска сервера', 'success', 6000);
    } catch (err) {
      toast(errorMessage(err), 'danger', 6000);
      setBtPort(String(settings?.torrent_bt_port ?? 42069));
    } finally {
      setBtPortBusy(false);
    }
  };

  const toggleUPnP = async (checked: boolean) => {
    setUpnpBusy(true);
    try {
      await putSettings({torrent_bt_upnp: checked});
      toast(
        'UPnP ' + (checked ? 'включён' : 'выключен') + '; применится после перезапуска сервера',
        'info',
        6000,
      );
    } catch (err) {
      toast(errorMessage(err), 'danger', 6000);
    } finally {
      setUpnpBusy(false);
    }
  };

  return (
    <SettingsSection title="Данные и сервер">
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
          <Text variant="subheader-2">Память устройства</Text>
          <Text color="secondary">
            {diskTotal > 0
              ? fmtBytes(diskFree) + ' свободно из ' + fmtBytes(diskTotal)
              : fmtBytes(diskFree) + ' свободно'}
          </Text>
        </div>
        <Grid containerClass="bt-storage-grid">
          <Row>
            {storageStats.map((stat) => (
              <Col key={stat.label} sizes={{all: 6, md: 3}}>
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
        {isAndroid ? (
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
        stack
        title="Порт BitTorrent"
        subtitle="0 — случайный порт. Новое значение применится после перезапуска сервера"
        icon={<ArrowRotateRight width={18} height={18} />}
        control={
          <TextInput
            size={isMobile ? 'l' : 's'}
            value={btPort}
            onUpdate={setBtPort}
            onBlur={() => void saveBTPort()}
            onKeyDown={(event) => {
              if (event.key === 'Enter') {
                event.preventDefault();
                void saveBTPort();
              }
            }}
            disabled={btPortBusy}
            style={{width: isMobile ? '100%' : 110}}
            aria-label="Порт BitTorrent"
          />
        }
      />
      <SettingRow
        title="UPnP / NAT-PMP"
        subtitle="Проброс порта на роутере; применится после перезапуска сервера"
        icon={<ArrowRotateRight width={18} height={18} />}
        control={
          <Switch
            size={isMobile ? 'l' : 'm'}
            checked={!!settings?.torrent_bt_upnp}
            disabled={upnpBusy}
            onUpdate={(checked) => void toggleUPnP(checked)}
          />
        }
      />
      {remote ? (
        <div className="bt-settings-note">
          Перезапуск и остановка сервера доступны только на локальном устройстве.
        </div>
      ) : (
        <>
          <SettingRow
            title="Перезапустить сервер"
            subtitle="Применить настройки торрент-движка и перезапустить BookTorr"
            icon={<ArrowRotateRight width={18} height={18} />}
            onClick={async () => {
              const ok = await confirm({
                title: 'Перезапустить сервер?',
                message: 'Активные загрузки и индексация приостановятся и продолжатся после запуска.',
                confirmLabel: 'Перезапустить',
              });
              if (ok) await restartServer();
            }}
          />
          <SettingRow
            title="Остановить сервер"
            subtitle="Завершить локальный BookTorr; данные и полка сохранятся"
            icon={<CircleXmark width={18} height={18} />}
            onClick={async () => {
              const ok = await confirm({
                title: 'Остановить сервер?',
                message: 'Интерфейс перестанет отвечать до следующего запуска.',
                confirmLabel: 'Остановить',
                danger: true,
              });
              if (ok) await stopServer();
            }}
          />
        </>
      )}
      <SettingRow
        title="Резервная копия полки"
        subtitle="Экспорт в JSON и импорт статусов чтения без дубликатов"
        icon={<FileArrowDown width={18} height={18} />}
        onClick={() => setBackupOpen(true)}
      />
      <SettingRow
        title="Папка хранения книг"
        subtitle={
          isAndroid
            ? 'Download/BookTorr · ' + fmtBytes(settings?.shelf_bytes || 0)
            : 'Моя полка: ' + fmtBytes(settings?.shelf_bytes || 0)
        }
        icon={<FolderOpen width={18} height={18} />}
        onClick={() => void openShelfFolder()}
      />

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

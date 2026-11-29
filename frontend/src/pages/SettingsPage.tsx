import React, {useRef, useState} from 'react';
import {
  Button,
  Card,
  Dialog,
  Select,
  Switch,
  Text,
  TextInput,
} from '@gravity-ui/uikit';
import {
  ArrowRight,
  ArrowRotateLeft,
  ArrowRotateRight,
  CircleInfo,
  CircleXmark,
  CloudSlash,
  Database,
  Display,
  FileArrowDown,
  FolderOpen,
  Key,
  LayoutList,
  Link,
  Lock,
  Signal,
  Speedometer,
  Thunderbolt,
  TrashBin,
} from '@gravity-ui/icons';
import {activeRemote, localServerURL} from '../api';
import {callBridge} from '../bridge';
import {useApp} from '../app-context';
import {fmtBytes} from '../utils';
import {
  AddressRows,
  ConnectionBadge,
  PageHead,
  SettingRow,
  SettingsSection,
} from '../components/ui';

const CACHE_PRESETS = [128, 256, 512, 1024, 2048];

export function SettingsPage() {
  const app = useApp();
  const {
    settings,
    loadSettings,
    putSettings,
    connectionError,
    prefs,
    updatePrefs,
    nativePrefs,
    setNativePref,
    isAndroid,
    clearCache,
    vacuum,
    openShelfFolder,
    exportShelf,
    importShelfFile,
    runSpeedtest,
    speedtestResult,
    submitServerURL,
    submitAuth,
    reconnect,
    toast,
    loadShelf,
  } = app;
  const remote = activeRemote();
  const port = settings?.listen_port || 8090;
  const currentURL = remote ? remote.url : localServerURL();
  const [reloadBusy, setReloadBusy] = useState(false);
  const [speedBusy, setSpeedBusy] = useState(false);
  const [cacheBusy, setCacheBusy] = useState(false);
  const [vacuumBusy, setVacuumBusy] = useState(false);
  const [serverDialogOpen, setServerDialogOpen] = useState(false);
  const [serverURL, setServerURL] = useState(currentURL);
  const [authDialogOpen, setAuthDialogOpen] = useState(false);
  const [authEnabled, setAuthEnabled] = useState(!!settings?.auth_enabled);
  const [localUser, setLocalUser] = useState(settings?.auth_user || '');
  const [localPass, setLocalPass] = useState(settings?.auth_pass || '');
  const [remoteUser, setRemoteUser] = useState(remote?.user || settings?.remote_user || '');
  const [remotePass, setRemotePass] = useState(remote?.pass || settings?.remote_pass || '');
  const [backupOpen, setBackupOpen] = useState(false);
  const [importBusy, setImportBusy] = useState(false);
  const importInput = useRef<HTMLInputElement>(null);

  const networkEntries: Array<[string, string]> = [
    ['Компьютер', 'http://127.0.0.1:' + port],
    ...((settings?.lan_ips || []).map((ip) => ['Телефон', 'http://' + ip + ':' + port] as [string, string])),
    ...((settings?.opds_urls || []).map((url) => ['OPDS', url] as [string, string])),
  ];

  const openServerDialog = () => {
    setServerURL(currentURL);
    setServerDialogOpen(true);
  };

  const openAuthDialog = () => {
    setAuthEnabled(!!settings?.auth_enabled);
    setLocalUser(settings?.auth_user || '');
    setLocalPass(settings?.auth_pass || '');
    setRemoteUser(remote?.user || settings?.remote_user || '');
    setRemotePass(remote?.pass || settings?.remote_pass || '');
    setAuthDialogOpen(true);
  };

  const applyServerURL = async () => {
    const value = serverURL.trim();
    try {
      const parsed = new URL(value);
      if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') throw new Error();
    } catch (err) {
      toast('Адрес должен начинаться с http:// или https://', 'danger');
      return;
    }
    setServerDialogOpen(false);
    await submitServerURL(value);
  };

  const applyAuth = async () => {
    if (!remote) {
      if (authEnabled && (!localUser.trim() || !localPass)) {
        toast('Укажите логин и пароль локального сервера', 'danger');
        return;
      }
    } else if (!remoteUser.trim() || !remotePass) {
      toast('Укажите логин и пароль удалённого сервера', 'danger');
      return;
    }
    setAuthDialogOpen(false);
    await submitAuth({
      enabled: authEnabled,
      localUser: localUser.trim(),
      localPass,
      remoteUser: remoteUser.trim(),
      remotePass,
    });
  };

  const cacheValue = Number(settings?.cache_limit_mb || 512);
  const cacheOptions = (CACHE_PRESETS.includes(cacheValue)
    ? CACHE_PRESETS
    : CACHE_PRESETS.concat(cacheValue).sort((a, b) => a - b)
  ).map((value) => ({value: String(value), content: value >= 1024 ? value / 1024 + ' ГБ' : value + ' МБ'}));

  const authValue = remote
    ? remote.user
      ? 'Пользователь: ' + remote.user
      : 'Без авторизации'
    : settings?.auth_enabled
      ? 'Включена · ' + (settings.auth_user || 'пользователь')
      : 'Отключена';

  return (
    <div className="bt-page">
      <PageHead
        title="Настройки"
        subtitle="Подключение, приложение и сервер."
        actions={
          <Button
            view="outlined"
            loading={reloadBusy}
            onClick={async () => {
              setReloadBusy(true);
              try {
                await loadSettings();
              } finally {
                setReloadBusy(false);
              }
            }}
          >
            Обновить
          </Button>
        }
      />

      <Card view="outlined" className="bt-connection-card">
        <div className="bt-connection-text">
          <Text variant="subheader-1">
            {connectionError ? 'Нет связи' : remote ? 'Удалённый сервер' : 'Локальный узел'}
          </Text>
          <Text color="secondary">{currentURL.replace(/^https?:\/\//, '')}</Text>
        </div>
        <ConnectionBadge />
        <Button view="outlined" onClick={reconnect}>
          Переподключить
        </Button>
      </Card>

      <SettingsSection title="Настройки приложения">
        <SettingRow
          title="Установить URL-адрес BookTorr"
          subtitle={currentURL}
          icon={<Link width={18} height={18} />}
          onClick={openServerDialog}
        />
        <SettingRow
          title="Тест скорости до BookTorr"
          subtitle={speedtestResult || 'Проверка скорости соединения с BookTorr'}
          icon={<Speedometer width={18} height={18} />}
          onClick={async () => {
            setSpeedBusy(true);
            try {
              await runSpeedtest();
            } finally {
              setSpeedBusy(false);
            }
          }}
          control={speedBusy ? <Text color="secondary">Проверяем…</Text> : undefined}
        />
        <SettingRow
          title="Авторизация на сервере"
          subtitle={authValue}
          icon={<Key width={18} height={18} />}
          onClick={openAuthDialog}
        />
        <SettingRow
          title="Локальный BookTorr с авторизацией"
          subtitle={
            settings?.auth_local
              ? 'Требовать авторизацию даже с 127.0.0.1'
              : 'Локальные запросы без пароля'
          }
          icon={<Lock width={18} height={18} />}
          control={
            <Switch
              checked={!!settings?.auth_local}
              onUpdate={(checked) => {
                void putSettings({auth_local: checked})
                  .then(() => toast('Настройка авторизации обновлена', 'success'))
                  .catch(() => {
                    void loadSettings();
                  });
              }}
            />
          }
        />
        <SettingRow
          title="Отключение локального сервиса при смене сервера"
          subtitle={
            nativePrefs.stop_local_on_remote
              ? 'Локальный сервер будет отключён при переключении на удалённый'
              : 'Локальный сервер останется запущенным'
          }
          icon={<CloudSlash width={18} height={18} />}
          control={
            <Switch
              checked={!!nativePrefs.stop_local_on_remote}
              onUpdate={(checked) => setNativePref({stop_local_on_remote: checked})}
            />
          }
        />
        {isAndroid ? (
          <SettingRow
            title="Запускать сервер при загрузке"
            subtitle={
              nativePrefs.auto_start ? 'Запускать сервер при загрузке' : 'Не запускать при загрузке'
            }
            icon={<ArrowRotateRight width={18} height={18} />}
            control={
              <Switch
                checked={!!nativePrefs.auto_start}
                onUpdate={(checked) => setNativePref({auto_start: checked})}
              />
            }
          />
        ) : null}
        {isAndroid ? (
          <SettingRow
            title="Только по Wi-Fi для локального движка"
            subtitle={
              nativePrefs.wifi_only
                ? 'Только Wi-Fi; мобильные данные не расходуются'
                : 'Разрешить работу в любой сети'
            }
            icon={<Signal width={18} height={18} />}
            control={
              <Switch
                checked={!!nativePrefs.wifi_only}
                onUpdate={(checked) => setNativePref({wifi_only: checked})}
              />
            }
          />
        ) : null}
        <SettingRow
          title="Показывать обложки"
          subtitle={prefs.covers !== false ? 'Обложки в каталоге и на полке' : 'Обложки скрыты'}
          icon={<Display width={18} height={18} />}
          control={
            <Switch
              checked={prefs.covers !== false}
              onUpdate={(checked) => updatePrefs({covers: checked})}
            />
          }
        />
        <SettingRow
          title="Список торрентов по алфавиту"
          subtitle={
            prefs.torrentsAlpha
              ? 'Сортировать по названию'
              : 'Сортировать по времени добавления'
          }
          icon={<LayoutList width={18} height={18} />}
          control={
            <Switch
              checked={!!prefs.torrentsAlpha}
              onUpdate={(checked) => updatePrefs({torrentsAlpha: checked})}
            />
          }
        />
        {isAndroid ? (
          <SettingRow
            title="Выбор внешнего плеера или читалки"
            subtitle="Удалить действие по умолчанию"
            icon={<ArrowRotateLeft width={18} height={18} />}
            onClick={() => {
              callBridge('clearDefaultApps');
              toast('Действие по умолчанию сброшено', 'success');
            }}
          />
        ) : null}
        {isAndroid ? (
          <SettingRow
            title="Показать настройки энергосбережения"
            subtitle="Открыть настройки экономии заряда батареи"
            icon={<Thunderbolt width={18} height={18} />}
            onClick={() => callBridge('openBatterySettings')}
          />
        ) : null}
        {isAndroid ? (
          <SettingRow
            title="Остановить локальный сервер"
            subtitle="Завершить встроенный BookTorr на этом устройстве"
            icon={<CircleXmark width={18} height={18} />}
            onClick={() => {
              callBridge('stopLocalServer');
              toast('Локальный сервер остановлен', 'success');
            }}
          />
        ) : null}
        <SettingRow
          title="Версия приложения и сетевые адреса"
          subtitle={
            'BookTorr 1.0 · порт ' +
            port +
            (settings?.opds_only ? ' · только OPDS' : '')
          }
          icon={<CircleInfo width={18} height={18} />}
          control={null}
        />
        <Card view="outlined" className="bt-network-card">
          <AddressRows entries={networkEntries} />
        </Card>
      </SettingsSection>

      <SettingsSection title="Настройки сервера BookTorr">
        <SettingRow
          title="Размер кэша торрентов"
          subtitle={'Занято: ' + fmtBytes(settings?.cache_bytes || 0)}
          icon={<Database width={18} height={18} />}
          control={
            <Select
              value={[String(cacheValue)]}
              onUpdate={(value) => {
                const next = Number(value[0] || 0);
                if (!next || next === cacheValue) return;
                setCacheBusy(true);
                void putSettings({cache_limit_mb: next})
                  .then(() => toast('Лимит кэша: ' + next + ' МБ', 'success'))
                  .catch(() => {
                    void loadSettings();
                  })
                  .finally(() => setCacheBusy(false));
              }}
              options={cacheOptions}
              width={130}
              aria-label="Размер кэша торрентов"
              disabled={cacheBusy}
            />
          }
        />
        <SettingRow
          title="Очистить кэш торрентов"
          subtitle={'Удалить неиспользуемые куски раздач · занято ' + fmtBytes(settings?.cache_bytes || 0)}
          icon={<TrashBin width={18} height={18} />}
          onClick={async () => {
            setCacheBusy(true);
            try {
              await clearCache();
              await loadSettings();
            } finally {
              setCacheBusy(false);
            }
          }}
          control={cacheBusy ? <Text color="secondary">Очищаем…</Text> : undefined}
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
          title="Папка хранения"
          subtitle={'Моя полка: ' + fmtBytes(settings?.shelf_bytes || 0)}
          icon={<FolderOpen width={18} height={18} />}
          onClick={() => void openShelfFolder()}
        />
      </SettingsSection>

      <Dialog open={serverDialogOpen} onOpenChange={setServerDialogOpen} maxWidth="m">
        <Dialog.Header caption="URL-адрес BookTorr" />
        <Dialog.Body>
          <div className="bt-dialog-body">
            <Text color="secondary">
              Укажите локальный или внешний адрес. Все запросы, обложки и аудиопотоки пойдут на
              него.
            </Text>
            <TextInput
              value={serverURL}
              onUpdate={setServerURL}
              type="url"
              placeholder="http://127.0.0.1:8090"
              autoFocus
              onKeyDown={(event) => {
                if (event.key === 'Enter') {
                  event.preventDefault();
                  void applyServerURL();
                }
              }}
            />
            <div className="bt-quick-links">
              {[
                ['Этот сервер', currentURL],
                ['Локальный', localServerURL()],
                ['127.0.0.1', 'http://127.0.0.1:' + port],
                ...((settings?.lan_ips || []).map(
                  (ip) => ['Телефон', 'http://' + ip + ':' + port] as [string, string],
                )),
                ...(remote ? [['Внешний', remote.url] as [string, string]] : []),
              ]
                .filter(
                  (entry, index, list) =>
                    entry[1] && list.findIndex((item) => item[1] === entry[1]) === index,
                )
                .map(([label, url]) => (
                  <Button key={label + url} view="outlined" size="s" onClick={() => setServerURL(url)}>
                    {label}
                  </Button>
                ))}
            </div>
            <AddressRows
              entries={[
                ['Компьютер', 'http://127.0.0.1:' + port],
                ...((settings?.lan_ips || []).map(
                  (ip) => ['Телефон', 'http://' + ip + ':' + port] as [string, string],
                )),
              ]}
            />
          </div>
        </Dialog.Body>
        <Dialog.Footer
          onClickButtonCancel={() => setServerDialogOpen(false)}
          onClickButtonApply={() => void applyServerURL()}
          textButtonCancel="Отмена"
          textButtonApply="Применить"
        />
      </Dialog>

      <Dialog open={authDialogOpen} onOpenChange={setAuthDialogOpen} maxWidth="m">
        <Dialog.Header caption="Авторизация" />
        <Dialog.Body>
          <div className="bt-dialog-body">
            <Text color="secondary">
              Логин и пароль текущего сервера. Для удалённого сервера можно указать отдельные
              данные.
            </Text>
            <Switch
              checked={authEnabled}
              onUpdate={setAuthEnabled}
              disabled={!!remote}
              content="Требовать авторизацию на локальном сервере"
            />
            <Text color="secondary" className="bt-dialog-note">
              {remote
                ? 'Локальные логин и пароль можно изменить после переключения на локальный сервер.'
                : 'Эти данные защищают встроенный сервер BookTorr.'}
            </Text>
            <TextInput
              value={localUser}
              onUpdate={setLocalUser}
              label="Пользователь локального сервера"
              autoComplete="username"
              disabled={!!remote}
            />
            <TextInput
              type="password"
              value={localPass}
              onUpdate={setLocalPass}
              label="Пароль локального сервера"
              autoComplete="current-password"
              disabled={!!remote}
            />
            <TextInput
              value={remoteUser}
              onUpdate={setRemoteUser}
              label="Пользователь удалённого сервера"
              autoComplete="off"
            />
            <TextInput
              type="password"
              value={remotePass}
              onUpdate={setRemotePass}
              label="Пароль удалённого сервера"
              autoComplete="off"
            />
          </div>
        </Dialog.Body>
        <Dialog.Footer
          onClickButtonCancel={() => setAuthDialogOpen(false)}
          onClickButtonApply={() => void applyAuth()}
          textButtonCancel="Отмена"
          textButtonApply="Сохранить"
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
              <Button
                view="action"
                onClick={() => void exportShelf()}
              >
                <Button.Icon>
                  <ArrowRight />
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
              <Button
                view="outlined"
                loading={importBusy}
                onClick={() => importInput.current?.click()}
              >
                <Button.Icon>
                  <FileArrowDown />
                </Button.Icon>
                Импортировать полку
              </Button>
            </div>
          </div>
        </Dialog.Body>
        <Dialog.Footer
          onClickButtonCancel={() => setBackupOpen(false)}
          textButtonCancel="Закрыть"
        />
      </Dialog>
    </div>
  );
}

import React, {useEffect, useMemo, useRef, useState} from 'react';
import {Button, Card, Dialog, Label, Progress, Switch, Text, TextInput} from '@gravity-ui/uikit';
import {BroadcastSignal, Key, Link, Persons, Speedometer} from '@gravity-ui/icons';
import {activeRemote, basicAuth, errorMessage, localServerURL} from '../../api';
import {useApp} from '../../app-context';
import {useIsMobile} from '../../hooks';
import {callBridge} from '../../bridge';
import {scanLanServers, type DiscoveredServer} from '../../lan-discovery';
import type {Settings} from '../../types';
import {AddressRows, ConnectionBadge, SettingRow, SettingsSection} from '../../components/ui';

type ProbeResult =
  | {status: 'ok'; settings: Settings}
  | {status: 'unauthorized'}
  | {status: 'error'; error: string};

async function probeServer(
  server: DiscoveredServer,
  credentials?: {user: string; pass: string},
): Promise<ProbeResult> {
  const headers: Record<string, string> = {};
  if (credentials && credentials.user) {
    headers.Authorization = basicAuth(credentials.user, credentials.pass);
  }
  const controller = new AbortController();
  const timer = window.setTimeout(() => controller.abort(), 8000);
  try {
    const res = await fetch(server.url + '/api/settings', {
      headers,
      cache: 'no-store',
      signal: controller.signal,
    });
    if (res.status === 401) return {status: 'unauthorized'};
    if (!res.ok) return {status: 'error', error: 'HTTP ' + res.status};
    const settings = (await res.json()) as Settings;
    return {status: 'ok', settings};
  } catch (err) {
    const message =
      err && typeof err === 'object' && (err as Error).name === 'AbortError'
        ? 'Сервер не ответил вовремя'
        : errorMessage(err);
    return {status: 'error', error: message || 'Сервер недоступен'};
  } finally {
    window.clearTimeout(timer);
  }
}

function normalizedURL(url: string): string {
  return String(url || '')
    .trim()
    .replace(/\/+$/, '')
    .toLowerCase();
}

function clientsLabel(count: number): string {
  const mod10 = count % 10;
  const mod100 = count % 100;
  if (mod10 === 1 && mod100 !== 11) return count + ' клиент';
  if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return count + ' клиента';
  return count + ' клиентов';
}

function platformLabel(platform?: string): string {
  switch ((platform || '').toLowerCase()) {
    case 'windows':
      return 'Windows';
    case 'linux':
      return 'Linux';
    case 'android':
      return 'Android';
    case 'darwin':
    case 'macos':
    case 'ios':
      return 'macOS';
    case 'freebsd':
      return 'FreeBSD';
    default:
      return platform || 'BookTorr';
  }
}

export function ConnectionSection() {
  const isMobile = useIsMobile();
  const {
    settings,
    putSettings,
    connectionError,
    speedtestResult,
    speedtestMbps,
    runSpeedtest,
    submitServerURL,
    submitAuth,
    reconnect,
    restartServer,
    refreshSettings,
    confirm,
    isAndroid,
    toast,
  } = useApp();
  const remote = activeRemote();
  const port = settings?.listen_port || 8090;
  const currentURL = remote ? remote.url : localServerURL();
  const hostMode = !!settings?.host_mode;
  const [speedBusy, setSpeedBusy] = useState(false);
  const [hostBusy, setHostBusy] = useState(false);
  const [serverDialogOpen, setServerDialogOpen] = useState(false);
  const [serverURL, setServerURL] = useState(currentURL);
  const [authDialogOpen, setAuthDialogOpen] = useState(false);
  const [authEnabled, setAuthEnabled] = useState(!!settings?.auth_enabled);
  const [authLocal, setAuthLocal] = useState(settings?.auth_local !== false);
  const [localUser, setLocalUser] = useState(settings?.auth_user || '');
  const [localPass, setLocalPass] = useState(settings?.auth_pass || '');
  const [remoteUser, setRemoteUser] = useState(remote?.user || settings?.remote_user || '');
  const [remotePass, setRemotePass] = useState(remote?.pass || settings?.remote_pass || '');
  const [scanState, setScanState] = useState<'idle' | 'scanning' | 'done' | 'error'>('idle');
  const [scanError, setScanError] = useState('');
  const [foundServers, setFoundServers] = useState<DiscoveredServer[]>([]);
  const [connectBusyURL, setConnectBusyURL] = useState('');
  const [connectTarget, setConnectTarget] = useState<DiscoveredServer | null>(null);
  const [connectUser, setConnectUser] = useState('');
  const [connectPass, setConnectPass] = useState('');
  const [connectError, setConnectError] = useState('');
  const [connectBusy, setConnectBusy] = useState(false);
  const scanSeq = useRef(0);
  const connectedClients = Math.max(0, Number(settings?.connected_clients || 0));

  useEffect(() => {
    const timer = window.setInterval(() => {
      if (document.visibilityState !== 'hidden') void refreshSettings();
    }, 4000);
    return () => window.clearInterval(timer);
  }, [refreshSettings]);

  const isCurrentServer = (server: DiscoveredServer): boolean => {
    if (settings?.instance_id && server.id && settings.instance_id === server.id) return true;
    return normalizedURL(server.url) === normalizedURL(currentURL);
  };

  const networkEntries: Array<[string, string]> = useMemo(() => {
    if (remote) {
      const entries: Array<[string, string]> = [['Подключённый сервер', remote.url]];
      for (const ip of settings?.lan_ips || []) {
        entries.push(['Адрес сервера', 'http://' + ip + ':' + port]);
      }
      for (const url of settings?.opds_urls || []) {
        // Host loopback URLs are meaningless on the client device.
        if (/^https?:\/\/(127\.0\.0\.1|localhost|\[::1\])(:|\/|$)/i.test(url)) continue;
        if (!entries.some((item) => item[1] === url)) entries.push(['OPDS сервера', url]);
      }
      return entries;
    }
    const entries: Array<[string, string]> = [['Это устройство', 'http://127.0.0.1:' + port]];
    if (hostMode) {
      for (const ip of settings?.lan_ips || []) {
        entries.push(['Это устройство (LAN)', 'http://' + ip + ':' + port]);
      }
      for (const url of settings?.opds_urls || []) {
        entries.push(['OPDS', url]);
      }
    } else {
      entries.push(['OPDS (локально)', 'http://127.0.0.1:' + port + '/opds']);
    }
    return entries;
  }, [hostMode, port, remote, settings?.lan_ips, settings?.opds_urls]);

  const authValue = remote
    ? remote.user
      ? 'Пользователь: ' + remote.user
      : 'Без авторизации'
    : settings?.auth_enabled
      ? 'Включена · ' + (settings.auth_user || 'пользователь')
      : 'Отключена';

  const openServerDialog = () => {
    setServerURL(currentURL);
    setServerDialogOpen(true);
  };

  const openAuthDialog = () => {
    setAuthEnabled(!!settings?.auth_enabled);
    setAuthLocal(settings?.auth_local !== false);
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
    if (remote) {
      if (!remoteUser.trim() || !remotePass) {
        toast('Укажите логин и пароль удалённого сервера', 'danger');
        return;
      }
    } else if (authEnabled && (!localUser.trim() || !localPass)) {
      toast('Укажите логин и пароль локального сервера', 'danger');
      return;
    }
    setAuthDialogOpen(false);
    await submitAuth({
      enabled: authEnabled,
      authLocal,
      localUser: localUser.trim(),
      localPass,
      remoteUser: remoteUser.trim(),
      remotePass,
    });
  };

  const toggleHostMode = async (checked: boolean) => {
    if (hostBusy || !settings) return;
    if (!checked) {
      const ok = await confirm({
        title: 'Выключить хост локальной сети?',
        message:
          'Другие устройства в этой сети потеряют доступ к BookTorr и перестанут находить его при сканировании. Локальный интерфейс на этом устройстве продолжит работать.',
        confirmLabel: 'Выключить',
        danger: true,
      });
      if (!ok) return;
    }
    setHostBusy(true);
    try {
      await putSettings({host_mode: checked});
      if (isAndroid) callBridge('setHostMode', checked);
      toast(
        checked
          ? 'Хост локальной сети включён — перезапускаем сервер…'
          : 'Хост локальной сети выключен — перезапускаем сервер…',
        'info',
        5000,
      );
      await restartServer();
    } catch (err) {
      toast(errorMessage(err), 'danger', 6000);
      setHostBusy(false);
    }
  };

  const runScan = async () => {
    const seq = ++scanSeq.current;
    setScanState('scanning');
    setScanError('');
    setFoundServers([]);
    try {
      const servers = await scanLanServers(2400);
      if (seq !== scanSeq.current) return;
      setFoundServers(servers);
      setScanState('done');
      if (servers.length === 0) {
        toast('Серверы BookTorr в локальной сети не найдены', 'info');
      }
    } catch (err) {
      if (seq !== scanSeq.current) return;
      const message = errorMessage(err);
      setScanError(message);
      setScanState('error');
      toast(message, 'danger', 6000);
    }
  };

  const openDiscoveredAuth = (server: DiscoveredServer) => {
    setConnectTarget(server);
    setConnectUser('');
    setConnectPass('');
    setConnectError('');
  };

  const connectDiscovered = async (server: DiscoveredServer) => {
    if (isCurrentServer(server)) return;
    if (server.auth_required) {
      openDiscoveredAuth(server);
      return;
    }
    setConnectBusyURL(server.url);
    try {
      const probe = await probeServer(server);
      if (probe.status === 'unauthorized') {
        openDiscoveredAuth(server);
        toast('Сервер требует авторизацию', 'info');
        return;
      }
      if (probe.status === 'error') {
        toast('Сервер недоступен: ' + probe.error, 'danger', 6000);
        return;
      }
      await submitServerURL(server.url, {
        user: '',
        pass: '',
        token: probe.settings.auth_token || '',
      });
    } catch (err) {
      toast(errorMessage(err), 'danger', 6000);
    } finally {
      setConnectBusyURL('');
    }
  };

  const applyDiscoveredAuth = async () => {
    const server = connectTarget;
    if (!server) return;
    const user = connectUser.trim();
    const pass = connectPass;
    if (!user || !pass) {
      setConnectError('Укажите логин и пароль');
      return;
    }
    setConnectBusy(true);
    setConnectError('');
    try {
      const probe = await probeServer(server, {user, pass});
      if (probe.status === 'unauthorized') {
        setConnectError('Неверный логин или пароль');
        return;
      }
      if (probe.status === 'error') {
        setConnectError('Сервер недоступен: ' + probe.error);
        return;
      }
      setConnectTarget(null);
      await submitServerURL(server.url, {
        user,
        pass,
        token: probe.settings.auth_token || '',
      });
    } catch (err) {
      setConnectError(errorMessage(err));
    } finally {
      setConnectBusy(false);
    }
  };

  const rawQuickLinks: Array<[string, string]> = [
    ['Текущий сервер', currentURL],
  ];
  if (remote) {
    rawQuickLinks.push(['Локальный (это устройство)', localServerURL()]);
    rawQuickLinks.push(['Внешний', remote.url]);
  } else {
    rawQuickLinks.push(['127.0.0.1', 'http://127.0.0.1:' + port]);
  }
  if (hostMode && !remote) {
    for (const ip of settings?.lan_ips || []) {
      rawQuickLinks.push(['LAN', 'http://' + ip + ':' + port]);
    }
  }
  const quickLinks = rawQuickLinks.filter(
    (entry, index, list) =>
      entry[1] && list.findIndex((item) => item[1] === entry[1]) === index,
  );

  return (
    <SettingsSection title="Подключение">
      <Card view="outlined" className="bt-connection-card">
        <div className="bt-connection-text">
          <Text variant="subheader-1">
            {connectionError ? 'Нет связи' : remote ? 'Удалённый сервер' : 'Локальный узел'}
          </Text>
          <Text color="secondary">{currentURL.replace(/^https?:\/\//, '')}</Text>
          {remote ? (
            <Text color="secondary" variant="caption-2" className="bt-connection-scope">
              Настройки, скорость, ОЗУ и диск относятся к подключённому серверу BookTorr
            </Text>
          ) : null}
        </div>
        <ConnectionBadge />
        <Button view="outlined" onClick={reconnect}>
          Переподключить
        </Button>
      </Card>

      {!remote ? (
        <SettingRow
          title="Локальный сервер (хост)"
          subtitle={
            hostMode
              ? 'Включён — другие устройства в этой сети видят BookTorr и могут подключиться к его библиотеке'
              : 'Выключен — BookTorr доступен только на этом устройстве'
          }
          hint={
            hostMode
              ? settings?.auth_enabled
                ? 'Подключение с других устройств — только по логину и паролю'
                : 'Авторизация выключена: подключиться сможет любой в этой сети'
              : 'Включите, чтобы открыть доступ к библиотеке с телефона, компьютера или планшета; при первом запуске разрешите BookTorr в брандмауэре'
          }
          icon={<BroadcastSignal width={18} height={18} />}
          control={
            <Switch
              size={isMobile ? 'l' : 'm'}
              checked={hostMode}
              disabled={hostBusy || !settings}
              onUpdate={(checked) => void toggleHostMode(checked)}
              aria-label="Локальный сервер (хост)"
            />
          }
        />
      ) : (
        <SettingRow
          title="Хост подключённого сервера"
          subtitle={
            hostMode
              ? 'Включён на внешнем сервере — другие устройства также могут подключиться к нему'
              : 'Выключен на внешнем сервере'
          }
          hint="При подключении к другому хосту локальный сервер этого устройства автоматически перестаёт быть хостом. Включить его снова можно на самом устройстве (ссылка «Локальный (это устройство)»)."
          icon={<BroadcastSignal width={18} height={18} />}
          control={
            <Label theme={hostMode ? 'success' : 'normal'}>
              {hostMode ? 'Включён' : 'Выключен'}
            </Label>
          }
        />
      )}

      <SettingRow
        title="Подключённые клиенты"
        subtitle={
          remote
            ? connectedClients > 0
              ? 'На подключённом сервере сейчас: ' + clientsLabel(connectedClients)
              : 'На подключённом сервере сейчас нет подключённых клиентов'
            : connectedClients > 0
              ? 'Подключено к этому серверу: ' + clientsLabel(connectedClients)
              : 'Пока никто не подключён'
        }
        hint={
          remote
            ? 'Счётчик обновляется автоматически; учитываются другие устройства, подключённые к хосту'
            : 'Учитываются другие устройства, подключённые к этому серверу как к хосту'
        }
        icon={<Persons width={18} height={18} />}
        control={
          <Label theme={connectedClients > 0 ? 'success' : 'normal'}>{connectedClients}</Label>
        }
      />

      <Card view="outlined" className="bt-lan-card">
        <div className="bt-lan-head">
          <div className="bt-lan-head-text">
            <Text variant="subheader-2">Серверы BookTorr в локальной сети</Text>
            <Text color="secondary" variant="caption-2">
              Найдите запущенный BookTorr на компьютере, Raspberry Pi или другом устройстве и
              подключитесь к его библиотеке
            </Text>
          </div>
          <Button
            view="action"
            size={isMobile ? 'l' : 'm'}
            loading={scanState === 'scanning'}
            disabled={scanState === 'scanning'}
            onClick={() => void runScan()}
          >
            <Button.Icon>
              <BroadcastSignal />
            </Button.Icon>
            {scanState === 'scanning' ? 'Поиск…' : 'Сканировать сеть'}
          </Button>
        </div>
        {scanState === 'scanning' ? (
          <div className="bt-lan-status">
            <Progress value={100} loading size="s" />
            <Text color="secondary">Отправляем запрос в локальную сеть…</Text>
          </div>
        ) : null}
        {scanState === 'error' && scanError ? (
          <Text color="danger" className="bt-lan-message">
            {scanError}
          </Text>
        ) : null}
        {scanState === 'idle' ? (
          <Text color="secondary" variant="caption-2" className="bt-lan-message">
            Сканирование находит BookTorr-серверы в локальной сети. Если на сервере включены
            логин и пароль, подключение возможно только после их ввода. При подключении к
            другому серверу локальный сервер этого устройства автоматически отключается как хост.
          </Text>
        ) : null}
        {scanState === 'done' && foundServers.length === 0 ? (
          <Text color="secondary" className="bt-lan-message">
            Серверы не найдены. Убедитесь, что на другом устройстве включён «Хост локальной сети», а
            устройства подключены к одной сети Wi-Fi или LAN.
          </Text>
        ) : null}
        {foundServers.length > 0 ? (
          <div className="bt-lan-results">
            {foundServers.map((server) => {
              const current = isCurrentServer(server);
              return (
                <div className="bt-lan-server" key={server.url}>
                  <div className="bt-lan-server-main">
                    <div className="bt-lan-server-title">
                      <Text variant="subheader-1">{server.name}</Text>
                      {current ? <Label theme="info">Текущий</Label> : null}
                      <Label theme={server.auth_required ? 'warning' : 'success'}>
                        {server.auth_required ? 'Нужен логин и пароль' : 'Без пароля'}
                      </Label>
                    </div>
                    <Text as="code" variant="code-1" className="bt-lan-server-url">
                      {server.url.replace(/^https?:\/\//, '')}
                    </Text>
                    <Text color="secondary" variant="caption-2">
                      {platformLabel(server.platform)}
                      {server.version ? ' · BookTorr ' + server.version : ''}
                    </Text>
                  </div>
                  <Button
                    view={current ? 'outlined' : 'action'}
                    size={isMobile ? 'l' : 'm'}
                    disabled={current || connectBusy || connectBusyURL === server.url}
                    loading={connectBusyURL === server.url}
                    onClick={() => void connectDiscovered(server)}
                  >
                    {current
                      ? 'Текущий сервер'
                      : server.auth_required
                        ? 'Войти и подключиться'
                        : 'Подключиться'}
                  </Button>
                </div>
              );
            })}
          </div>
        ) : null}
      </Card>

      <SettingRow
        title="URL-адрес BookTorr"
        subtitle={currentURL}
        icon={<Link width={18} height={18} />}
        onClick={openServerDialog}
      />
      <SettingRow
        title={
          remote ? 'Тест скорости до подключённого сервера' : 'Тест скорости до BookTorr'
        }
        subtitle={
          speedtestResult ||
          (remote
            ? 'Проверка скорости соединения с внешним сервером BookTorr'
            : 'Проверка скорости соединения с локальным сервером BookTorr')
        }
        icon={<Speedometer width={18} height={18} />}
        onClick={async () => {
          setSpeedBusy(true);
          try {
            await runSpeedtest();
          } finally {
            setSpeedBusy(false);
          }
        }}
        control={
          <div className="bt-speedtest-meter">
            <Progress
              value={Math.min(100, Math.max(0, speedtestMbps))}
              theme="success"
              size="s"
              loading={speedBusy}
            />
            <Label theme={speedtestMbps > 0 ? 'success' : 'normal'}>
              {speedtestMbps > 0 ? speedtestMbps.toFixed(1) + ' МБ/с' : '—'}
            </Label>
          </div>
        }
      />
      <SettingRow
        title="Авторизация на сервере"
        subtitle={authValue}
        icon={<Key width={18} height={18} />}
        onClick={openAuthDialog}
      />
      <Card view="outlined" className="bt-network-card">
        <div className="bt-network-head">
          <Text variant="subheader-2">
            {remote ? 'Адреса подключённого сервера' : 'Адреса для подключения'}
          </Text>
          <Text color="secondary" variant="caption-2" className="bt-network-head-sub">
            {remote
              ? 'Эти адреса принадлежат внешнему серверу BookTorr, к которому вы подключены'
              : hostMode
                ? 'Откройте нужный адрес на телефоне или другом устройстве в этой же сети'
                : 'Хост локальной сети выключен — включите его, чтобы открыть BookTorr с других устройств'}
          </Text>
        </div>
        <AddressRows entries={networkEntries} />
      </Card>

      <Dialog open={serverDialogOpen} onOpenChange={setServerDialogOpen} maxWidth="m">
        <Dialog.Header caption="URL-адрес BookTorr" />
        <Dialog.Body>
          <div className="bt-dialog-body">
            <Text color="secondary">
              Укажите локальный или внешний адрес. Все запросы, обложки и аудиопотоки пойдут на
              него.
            </Text>
            <TextInput
              size={isMobile ? 'l' : 'm'}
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
              {quickLinks.map(([label, url]) => (
                <Button
                  key={label + url}
                  view="outlined"
                  size={isMobile ? 'm' : 's'}
                  onClick={() => setServerURL(url)}
                >
                  {label}
                </Button>
              ))}
            </div>
            <AddressRows entries={networkEntries} />
          </div>
        </Dialog.Body>
        <Dialog.Footer
          onClickButtonCancel={() => setServerDialogOpen(false)}
          onClickButtonApply={() => void applyServerURL()}
          textButtonCancel="Отмена"
          textButtonApply="Применить"
        />
      </Dialog>

      <Dialog
        open={Boolean(connectTarget)}
        onOpenChange={(open) => {
          if (!open) {
            setConnectTarget(null);
            setConnectError('');
          }
        }}
        maxWidth="s"
      >
        <Dialog.Header caption="Подключение к BookTorr" />
        <Dialog.Body>
          <div className="bt-dialog-body">
            {connectTarget ? (
              <Text color="secondary">
                {connectTarget.name} · {connectTarget.url.replace(/^https?:\/\//, '')}
              </Text>
            ) : null}
            <Text color="secondary">
              На сервере включена авторизация. Введите логин и пароль BookTorr этого сервера.
            </Text>
            <TextInput
              size={isMobile ? 'l' : 'm'}
              value={connectUser}
              onUpdate={(value) => {
                setConnectUser(value);
                if (connectError) setConnectError('');
              }}
              label="Логин"
              autoComplete="username"
              autoFocus
            />
            <TextInput
              size={isMobile ? 'l' : 'm'}
              type="password"
              value={connectPass}
              onUpdate={(value) => {
                setConnectPass(value);
                if (connectError) setConnectError('');
              }}
              label="Пароль"
              autoComplete="current-password"
              onKeyDown={(event) => {
                if (event.key === 'Enter') {
                  event.preventDefault();
                  void applyDiscoveredAuth();
                }
              }}
            />
            {connectError ? <Text color="danger">{connectError}</Text> : null}
          </div>
        </Dialog.Body>
        <Dialog.Footer
          onClickButtonCancel={() => {
            setConnectTarget(null);
            setConnectError('');
          }}
          onClickButtonApply={() => void applyDiscoveredAuth()}
          textButtonCancel="Отмена"
          textButtonApply={connectBusy ? 'Подключение…' : 'Подключиться'}
        />
      </Dialog>

      <Dialog open={authDialogOpen} onOpenChange={setAuthDialogOpen} maxWidth="m">
        <Dialog.Header caption="Авторизация" />
        <Dialog.Body>
          <div className="bt-dialog-body">
            {remote ? (
              <>
                <Text color="secondary">
                  Логин и пароль удалённого сервера. Локальные данные можно изменить после
                  переключения на локальный сервер.
                </Text>
                <TextInput
                  size={isMobile ? 'l' : 'm'}
                  value={remoteUser}
                  onUpdate={setRemoteUser}
                  label="Пользователь удалённого сервера"
                  autoComplete="off"
                />
                <TextInput
                  size={isMobile ? 'l' : 'm'}
                  type="password"
                  value={remotePass}
                  onUpdate={setRemotePass}
                  label="Пароль удалённого сервера"
                  autoComplete="off"
                />
              </>
            ) : (
              <>
                <Text color="secondary">
                  Эти данные защищают встроенный сервер BookTorr.
                </Text>
                <Switch
                  size={isMobile ? 'l' : 'm'}
                  checked={authEnabled}
                  onUpdate={setAuthEnabled}
                  content="Требовать авторизацию"
                />
                {authEnabled ? (
                  <Switch
                    size={isMobile ? 'l' : 'm'}
                    checked={authLocal}
                    onUpdate={setAuthLocal}
                    content="Требовать авторизацию даже с 127.0.0.1"
                  />
                ) : null}
                <TextInput
                  size={isMobile ? 'l' : 'm'}
                  value={localUser}
                  onUpdate={setLocalUser}
                  label="Пользователь локального сервера"
                  autoComplete="username"
                />
                <TextInput
                  size={isMobile ? 'l' : 'm'}
                  type="password"
                  value={localPass}
                  onUpdate={setLocalPass}
                  label="Пароль локального сервера"
                  autoComplete="current-password"
                />
              </>
            )}
          </div>
        </Dialog.Body>
        <Dialog.Footer
          onClickButtonCancel={() => setAuthDialogOpen(false)}
          onClickButtonApply={() => void applyAuth()}
          textButtonCancel="Отмена"
          textButtonApply="Сохранить"
        />
      </Dialog>
    </SettingsSection>
  );
}

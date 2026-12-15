import React, {useState} from 'react';
import {Button, Card, Dialog, Label, Progress, Switch, Text, TextInput} from '@gravity-ui/uikit';
import {Key, Link, Speedometer} from '@gravity-ui/icons';
import {activeRemote, localServerURL} from '../../api';
import {useApp} from '../../app-context';
import {useIsMobile} from '../../hooks';
import {AddressRows, ConnectionBadge, SettingRow, SettingsSection} from '../../components/ui';

export function ConnectionSection() {
  const isMobile = useIsMobile();
  const {
    settings,
    connectionError,
    speedtestResult,
    speedtestMbps,
    runSpeedtest,
    submitServerURL,
    submitAuth,
    reconnect,
    toast,
  } = useApp();
  const remote = activeRemote();
  const port = settings?.listen_port || 8090;
  const currentURL = remote ? remote.url : localServerURL();
  const [speedBusy, setSpeedBusy] = useState(false);
  const [serverDialogOpen, setServerDialogOpen] = useState(false);
  const [serverURL, setServerURL] = useState(currentURL);
  const [authDialogOpen, setAuthDialogOpen] = useState(false);
  const [authEnabled, setAuthEnabled] = useState(!!settings?.auth_enabled);
  const [authLocal, setAuthLocal] = useState(settings?.auth_local !== false);
  const [localUser, setLocalUser] = useState(settings?.auth_user || '');
  const [localPass, setLocalPass] = useState(settings?.auth_pass || '');
  const [remoteUser, setRemoteUser] = useState(remote?.user || settings?.remote_user || '');
  const [remotePass, setRemotePass] = useState(remote?.pass || settings?.remote_pass || '');

  const networkEntries: Array<[string, string]> = [
    ['Компьютер', 'http://127.0.0.1:' + port],
    ...((settings?.lan_ips || []).map(
      (ip) => ['Телефон', 'http://' + ip + ':' + port] as [string, string],
    )),
    ...((settings?.opds_urls || []).map((url) => ['OPDS', url] as [string, string])),
  ];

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

  return (
    <SettingsSection title="Подключение">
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
      <SettingRow
        title="URL-адрес BookTorr"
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

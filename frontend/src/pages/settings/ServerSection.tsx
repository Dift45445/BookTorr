import React, {useEffect, useState} from 'react';
import {Switch, TextInput} from '@gravity-ui/uikit';
import {ArrowRotateRight, Server} from '@gravity-ui/icons';
import {activeRemote, errorMessage} from '../../api';
import {useApp} from '../../app-context';
import {useIsMobile} from '../../hooks';
import {SettingRow, SettingsSection} from '../../components/ui';

export function ServerSection() {
  const {
    settings,
    putSettings,
    restartServer,
    stopServer,
    confirm,
    toast,
    isAndroid,
  } = useApp();
  const remote = activeRemote();
  const isMobile = useIsMobile();
  const [btPort, setBtPort] = useState(String(settings?.torrent_bt_port ?? 42069));
  const [btPortBusy, setBtPortBusy] = useState(false);
  const [upnpBusy, setUpnpBusy] = useState(false);
  const [serverRunning, setServerRunning] = useState(true);
  const [serverBusy, setServerBusy] = useState(false);

  useEffect(() => {
    setBtPort(String(settings?.torrent_bt_port ?? 42069));
  }, [settings?.torrent_bt_port]);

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

  const handleServerToggle = async (checked: boolean) => {
    if (checked) {
      if (serverRunning || !isAndroid) return;
      setServerBusy(true);
      try {
        await restartServer();
        setServerRunning(true);
      } finally {
        setServerBusy(false);
      }
      return;
    }
    const ok = await confirm({
      title: 'Остановить сервер?',
      message: 'Интерфейс перестанет отвечать до следующего запуска. Данные и полка сохранятся.',
      confirmLabel: 'Остановить',
      danger: true,
    });
    if (!ok) return;
    setServerBusy(true);
    try {
      await stopServer();
      setServerRunning(false);
    } finally {
      setServerBusy(false);
    }
  };

  const serverSubtitle = serverRunning
    ? 'Включён — выключите переключатель, чтобы остановить BookTorr; данные и полка сохранятся'
    : isAndroid
      ? 'Сервер остановлен — включите переключатель, чтобы запустить его снова'
      : 'Сервер остановлен — запустите BookTorr заново, чтобы открыть настройки';

  return (
    <SettingsSection title="Сервер">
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
            title="Локальный сервер"
            subtitle={serverSubtitle}
            icon={<Server width={18} height={18} />}
            control={
              <Switch
                size={isMobile ? 'l' : 'm'}
                checked={serverRunning}
                disabled={serverBusy || (!serverRunning && !isAndroid)}
                onUpdate={(checked) => void handleServerToggle(checked)}
                aria-label="Локальный сервер"
              />
            }
          />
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
        </>
      )}
    </SettingsSection>
  );
}

import React from 'react';
import {Switch} from '@gravity-ui/uikit';
import {ArrowRotateRight, CloudSlash, Signal, Thunderbolt} from '@gravity-ui/icons';
import {callBridge} from '../../bridge';
import {useApp} from '../../app-context';
import {useIsMobile} from '../../hooks';
import {SettingRow, SettingsSection} from '../../components/ui';

export function AndroidSection() {
  const {isAndroid, nativePrefs, setNativePref} = useApp();
  const isMobile = useIsMobile();

  if (!isAndroid) return null;

  return (
    <SettingsSection title="Android">
      <SettingRow
        title="Локальный сервер в фоне"
        subtitle={
          nativePrefs.background_server
            ? 'Сервер, индексация и загрузки продолжаются при свёрнутом приложении'
            : 'Сервер работает только при открытом приложении; в фоне останавливается и не расходует батарею'
        }
        hint={
          nativePrefs.background_server
            ? 'Wake-lock берётся только на время загрузки, индексации или отдачи; отдача ограничена 256 КБ/с'
            : 'Загрузка книг продолжится, пока приложение открыто'
        }
        icon={<ArrowRotateRight width={18} height={18} />}
        control={
          <Switch
            size={isMobile ? 'l' : 'm'}
            checked={!!nativePrefs.background_server}
            onUpdate={(checked) =>
              setNativePref(
                checked
                  ? {background_server: true}
                  : {background_server: false, auto_start: false},
              )
            }
          />
        }
      />
      <SettingRow
        title="Запускать сервер при загрузке"
        subtitle={
          !nativePrefs.background_server
            ? 'Доступно при включённой фоновой работе сервера'
            : nativePrefs.auto_start
              ? 'Запускать сервер при загрузке'
              : 'Не запускать при загрузке'
        }
        icon={<ArrowRotateRight width={18} height={18} />}
        control={
          <Switch
            size={isMobile ? 'l' : 'm'}
            disabled={!nativePrefs.background_server}
            checked={!!nativePrefs.auto_start}
            onUpdate={(checked) => setNativePref({auto_start: checked})}
          />
        }
      />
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
            size={isMobile ? 'l' : 'm'}
            checked={!!nativePrefs.wifi_only}
            onUpdate={(checked) => setNativePref({wifi_only: checked})}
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
            size={isMobile ? 'l' : 'm'}
            checked={!!nativePrefs.stop_local_on_remote}
            onUpdate={(checked) => setNativePref({stop_local_on_remote: checked})}
          />
        }
      />
      <SettingRow
        title="Настройки энергосбережения"
        subtitle="Открыть системные настройки экономии заряда"
        icon={<Thunderbolt width={18} height={18} />}
        onClick={() => callBridge('openBatterySettings')}
      />
    </SettingsSection>
  );
}

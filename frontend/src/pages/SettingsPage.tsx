import React, {useState} from 'react';
import {Button, Card, Text} from '@gravity-ui/uikit';
import {
  ArrowLeft,
  ArrowRotateRight,
  ChevronRight,
  Database,
  Display,
  Link,
  Server,
  Smartphone,
} from '@gravity-ui/icons';
import {activeRemote} from '../api';
import {useApp} from '../app-context';
import {useIsMobile} from '../hooks';
import {PageHead} from '../components/ui';
import {UpdateSection} from './settings/UpdateSection';
import {ConnectionSection} from './settings/ConnectionSection';
import {InterfaceSection} from './settings/InterfaceSection';
import {AndroidSection} from './settings/AndroidSection';
import {DataSection} from './settings/DataSection';
import {ServerSection} from './settings/ServerSection';

type SettingsSectionID = 'updates' | 'connection' | 'interface' | 'android' | 'data' | 'server';

interface SettingsNavItem {
  id: SettingsSectionID;
  title: string;
  description: string;
  icon: React.ReactNode;
  androidOnly?: boolean;
}

const SETTINGS_SECTIONS: SettingsNavItem[] = [
  {
    id: 'updates',
    title: 'Обновление',
    description: 'Автоматическая проверка, загрузка обновлений и сведения о программе',
    icon: <ArrowRotateRight width={22} height={22} />,
  },
  {
    id: 'connection',
    title: 'Подключение',
    description: 'Адрес BookTorr, авторизация, скорость соединения и адреса для подключения',
    icon: <Link width={22} height={22} />,
  },
  {
    id: 'interface',
    title: 'Интерфейс',
    description: 'Обложки, уведомления, читалка, аудиоплеер и размер обложек на полке',
    icon: <Display width={22} height={22} />,
  },
  {
    id: 'android',
    title: 'Android',
    description: 'Фоновая работа сервера, Wi-Fi и энергосбережение',
    icon: <Smartphone width={22} height={22} />,
    androidOnly: true,
  },
  {
    id: 'data',
    title: 'Данные',
    description: 'Память устройства, кэш, база данных, папки книг и обложек, резервная копия',
    icon: <Database width={22} height={22} />,
  },
  {
    id: 'server',
    title: 'Сервер',
    description: 'Порт BitTorrent, UPnP, перезапуск и остановка локального сервера',
    icon: <Server width={22} height={22} />,
  },
];

export function SettingsPage() {
  const {loadSettings, isAndroid} = useApp();
  const isMobile = useIsMobile();
  const remote = activeRemote();
  const [reloadBusy, setReloadBusy] = useState(false);
  const [activeSection, setActiveSection] = useState<SettingsSectionID | null>(null);

  const refreshButton = (
    <Button
      view="outlined"
      size={isMobile ? 'l' : 'm'}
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
  );

  // Android-specific server controls belong to the device itself; hide them
  // when the UI is connected to an external BookTorr host.
  const sections = SETTINGS_SECTIONS.filter(
    (item) => !item.androidOnly || (isAndroid && !remote),
  );
  const active = sections.find((item) => item.id === activeSection) || null;

  if (!active) {
    return (
      <div className="bt-page bt-settings-page">
        <PageHead
          title="Настройки"
          subtitle="Выберите раздел, чтобы открыть его настройки."
          actions={refreshButton}
        />
        <div className="bt-settings-nav-grid">
          {sections.map((item) => (
            <Card
              key={item.id}
              type="action"
              view="outlined"
              size="l"
              className="bt-settings-nav-card"
              onClick={() => setActiveSection(item.id)}
            >
              <span className="bt-settings-nav-icon" aria-hidden="true">
                {item.icon}
              </span>
              <span className="bt-settings-nav-text">
                <Text as="span" variant="subheader-1" className="bt-settings-nav-title">
                  {item.title}
                </Text>
                <Text as="span" color="secondary" variant="body-1" className="bt-settings-nav-desc">
                  {item.description}
                </Text>
              </span>
              <span className="bt-settings-nav-chevron" aria-hidden="true">
                <ChevronRight width={18} height={18} />
              </span>
            </Card>
          ))}
        </div>
      </div>
    );
  }

  return (
    <div className="bt-page bt-settings-page">
      <PageHead
        title="Настройки"
        subtitle={active.description}
        actions={
          <>
            <Button
              view="outlined"
              size={isMobile ? 'l' : 'm'}
              onClick={() => setActiveSection(null)}
            >
              <Button.Icon>
                <ArrowLeft />
              </Button.Icon>
              К разделам
            </Button>
            {refreshButton}
          </>
        }
      />
      {active.id === 'updates' ? <UpdateSection /> : null}
      {active.id === 'connection' ? <ConnectionSection /> : null}
      {active.id === 'interface' ? <InterfaceSection /> : null}
      {active.id === 'android' ? <AndroidSection /> : null}
      {active.id === 'data' ? <DataSection /> : null}
      {active.id === 'server' ? <ServerSection /> : null}
    </div>
  );
}

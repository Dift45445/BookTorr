import React, {useState} from 'react';
import {Button} from '@gravity-ui/uikit';
import {useApp} from '../app-context';
import {useIsMobile} from '../hooks';
import {PageHead} from '../components/ui';
import {UpdateSection} from './settings/UpdateSection';
import {ConnectionSection} from './settings/ConnectionSection';
import {AppSection} from './settings/AppSection';
import {ShelfSection} from './settings/ShelfSection';
import {AndroidSection} from './settings/AndroidSection';
import {ServerDataSection} from './settings/ServerDataSection';
import {AboutSection} from './settings/AboutSection';

export function SettingsPage() {
  const {loadSettings} = useApp();
  const isMobile = useIsMobile();
  const [reloadBusy, setReloadBusy] = useState(false);

  return (
    <div className="bt-page bt-settings-page">
      <PageHead
        title="Настройки"
        subtitle="Обновления, подключение, приложение и сервер."
        actions={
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
        }
      />
      <UpdateSection />
      <ConnectionSection />
      <AppSection />
      <ShelfSection />
      <AndroidSection />
      <ServerDataSection />
      <AboutSection />
    </div>
  );
}

import React from 'react';
import {DefinitionList, Text} from '@gravity-ui/uikit';
import {useApp} from '../../app-context';
import {SettingsSection} from '../../components/ui';

export function AboutSection() {
  const {versionInfo, settings} = useApp();
  const port = settings?.listen_port || 8090;
  const build =
    versionInfo
      ? [
          versionInfo.commit && versionInfo.commit !== 'dev' ? versionInfo.commit : '',
          versionInfo.build_date || '',
        ]
          .filter(Boolean)
          .join(' · ') || 'локальная сборка'
      : 'неизвестна';

  return (
    <SettingsSection title="О программе">
      <div className="settings-definition-list">
        <DefinitionList direction="horizontal" responsive>
          <DefinitionList.Item name="Версия">
            {versionInfo?.display || 'неизвестна'}
          </DefinitionList.Item>
          <DefinitionList.Item name="Канал">
            {versionInfo?.channel ? (
              <Text variant="code-1" color="secondary">
                {versionInfo.channel}
              </Text>
            ) : (
              '—'
            )}
          </DefinitionList.Item>
          <DefinitionList.Item name="Сборка">{build}</DefinitionList.Item>
          <DefinitionList.Item name="Платформа">
            {versionInfo?.platform || '—'}
          </DefinitionList.Item>
          <DefinitionList.Item name="Сервер">
            {'Порт ' + port + (settings?.opds_only ? ' · только OPDS' : ' · Web UI + OPDS')}
          </DefinitionList.Item>
        </DefinitionList>
      </div>
    </SettingsSection>
  );
}

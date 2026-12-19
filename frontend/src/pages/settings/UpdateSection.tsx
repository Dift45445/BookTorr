import React from 'react';
import {Alert, Button, Card, Label, Progress, Spin, Switch, Text} from '@gravity-ui/uikit';
import {ArrowRotateRight, FileArrowDown} from '@gravity-ui/icons';
import {activeRemote} from '../../api';
import {useApp} from '../../app-context';
import {useIsMobile} from '../../hooks';
import {Col, Grid, Row} from '../../page-constructor-grid';
import {SettingRow, SettingsSection} from '../../components/ui';
import {fmtBytes} from '../../utils';
import {AboutSection} from './AboutSection';
import {fmtReleaseDate} from './utils';

export function UpdateSection() {
  const isMobile = useIsMobile();
  const {
    prefs,
    updatePrefs,
    isAndroid,
    versionInfo,
    updateCheck,
    updateDownload,
    updateChecking,
    updateBusy,
    checkForUpdates,
    downloadUpdate,
    applyUpdate,
  } = useApp();

  const updatePercent =
    updateDownload && updateDownload.total_bytes
      ? Math.min(100, Math.round(((updateDownload.done_bytes || 0) / updateDownload.total_bytes) * 100))
      : 0;
  const updateReady = updateDownload?.status === 'ready';
  const updateDownloading = updateDownload?.status === 'downloading';
  const remote = activeRemote();
  const selfHostAndroid = isAndroid && !remote;
  const currentVersion = versionInfo?.display || updateCheck?.current_version || 'неизвестна';
  const currentChannel = versionInfo?.channel || updateCheck?.current_channel || '—';

  return (
    <>
    <SettingsSection title="Обновление">
      <SettingRow
        title="Автоматически проверять обновления"
        subtitle="Проверка выполняется в фоне; скачивание и установка — только после подтверждения"
        icon={<ArrowRotateRight width={18} height={18} />}
        control={
          <Switch
            size={isMobile ? 'l' : 'm'}
            checked={prefs.autoCheckUpdates !== false}
            onUpdate={(checked) => updatePrefs({autoCheckUpdates: checked})}
          />
        }
      />
      <SettingRow
        title="Проверить обновления сейчас"
        subtitle={
          updateChecking
            ? 'Проверяем GitHub Releases…'
            : updateCheck?.available
              ? 'Доступна версия ' + (updateCheck.latest_version || '')
              : updateCheck?.error
                ? 'Не удалось проверить обновления'
                : updateCheck
                  ? 'Установлена последняя версия'
                  : 'Проверка ещё не выполнялась'
        }
        icon={<ArrowRotateRight width={18} height={18} />}
        onClick={() => void checkForUpdates(false)}
        control={updateChecking ? <Spin size="s" /> : undefined}
      />

      {updateCheck?.available ? (
        <Card view="outlined" className="bt-update-panel bt-update-card">
          <div className="bt-update-head">
            <div className="bt-update-head-main">
              <Text variant="subheader-2">
                Доступно обновление {updateCheck.latest_version}
              </Text>
              <Text color="secondary">
                {updateCheck.released_at
                  ? 'Опубликовано ' + fmtReleaseDate(updateCheck.released_at)
                  : 'Новая версия BookTorr'}
                {updateCheck.latest_channel ? ' · канал ' + updateCheck.latest_channel : ''}
              </Text>
            </div>
            <div className="bt-update-badges">
              {updateCheck.mandatory ? <Label theme="warning">рекомендуется</Label> : null}
              <Label theme="info">{updateCheck.platform || 'all'}</Label>
            </div>
          </div>

          <Grid containerClass="bt-update-grid">
            <Row>
              <Col sizes={{all: 6, md: 3}}>
                <div className="bt-update-stat">
                  <Text color="secondary" variant="caption-1">
                    Установлено
                  </Text>
                  <Text variant="subheader-2">{currentVersion}</Text>
                  <Text color="secondary" variant="caption-2">
                    канал {currentChannel}
                  </Text>
                </div>
              </Col>
              <Col sizes={{all: 6, md: 3}}>
                <div className="bt-update-stat">
                  <Text color="secondary" variant="caption-1">
                    Доступно
                  </Text>
                  <Text variant="subheader-2">{updateCheck.latest_version || '—'}</Text>
                  <Text color="secondary" variant="caption-2">
                    канал {updateCheck.latest_channel || currentChannel}
                  </Text>
                </div>
              </Col>
              <Col sizes={{all: 6, md: 3}}>
                <div className="bt-update-stat">
                  <Text color="secondary" variant="caption-1">
                    Размер загрузки
                  </Text>
                  <Text variant="subheader-2">{fmtBytes(updateCheck.asset?.size || 0)}</Text>
                  <Text color="secondary" variant="caption-2">
                    {updateCheck.asset?.sha256
                      ? 'SHA-256 ' + updateCheck.asset.sha256.slice(0, 12) + '…'
                      : 'контрольная сумма не указана'}
                  </Text>
                </div>
              </Col>
              <Col sizes={{all: 6, md: 3}}>
                <div className="bt-update-stat">
                  <Text color="secondary" variant="caption-1">
                    Проверено
                  </Text>
                  <Text variant="subheader-2">
                    {updateCheck.checked_at ? fmtReleaseDate(updateCheck.checked_at) : 'только что'}
                  </Text>
                  <Text color="secondary" variant="caption-2">
                    GitHub Releases
                  </Text>
                </div>
              </Col>
            </Row>
          </Grid>

          {updateCheck.notes ? (
            <div className="bt-update-notes">
              <Text variant="subheader-1">Что нового</Text>
              <Text as="p" color="secondary" className="bt-update-notes-text">
                {updateCheck.notes}
              </Text>
            </div>
          ) : null}
          {updateDownload?.error ? (
            <Alert
              theme="danger"
              view="outlined"
              title="Ошибка обновления"
              message={updateDownload.error}
            />
          ) : null}
          {updateDownloading ? (
            <div className="bt-update-progress">
              <Progress value={updatePercent} theme="info" size="s" loading />
              <Text color="secondary">
                {updatePercent}% · {fmtBytes(updateDownload?.done_bytes || 0)} /{' '}
                {fmtBytes(updateDownload?.total_bytes || 0)}
              </Text>
            </div>
          ) : null}
          {updateReady ? (
            <Alert
              theme="success"
              view="outlined"
              title="Обновление скачано и проверено"
              message="Установка заменит только приложение. База, торренты, кэш и скачанные книги на полке сохранятся."
            />
          ) : null}
          <div className="bt-update-actions">
            {!updateReady ? (
              <Button
                view="action"
                size={isMobile ? 'l' : 'm'}
                loading={updateBusy || updateDownloading}
                disabled={updateChecking || updateDownloading}
                onClick={() => void downloadUpdate()}
              >
                <Button.Icon>
                  <FileArrowDown />
                </Button.Icon>
                Скачать обновление
              </Button>
            ) : (
              <Button
                view="action"
                size={isMobile ? 'l' : 'm'}
                loading={updateBusy}
                onClick={() => void applyUpdate()}
              >
                {selfHostAndroid
                  ? 'Установить APK'
                  : remote && isAndroid
                    ? 'Установить на сервере'
                    : 'Установить и перезапустить'}
              </Button>
            )}
            {updateDownload?.path && !selfHostAndroid ? (
              <Text color="secondary" className="bt-update-path">
                {updateDownload.path}
              </Text>
            ) : null}
          </div>
        </Card>
      ) : updateCheck?.error ? (
        <div className="bt-update-status-wrap">
          <Alert
            theme="warning"
            view="outlined"
            title="Не удалось проверить обновления"
            message={updateCheck.error}
          />
        </div>
      ) : updateCheck ? (
        <div className="bt-update-status-wrap">
          <Alert
            theme="success"
            view="outlined"
            title="Установлена последняя версия"
            message={
              'BookTorr ' +
              currentVersion +
              ' · канал ' +
              currentChannel +
              (updateCheck.checked_at ? ' · проверено ' + fmtReleaseDate(updateCheck.checked_at) : '')
            }
          />
        </div>
      ) : null}
    </SettingsSection>
    <AboutSection />
    </>
  );
}

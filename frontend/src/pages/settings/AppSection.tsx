import React, {useEffect, useState} from 'react';
import {Select, Switch} from '@gravity-ui/uikit';
import {
  BookOpen,
  Display,
  LayoutList,
  MusicNote,
  Signal,
} from '@gravity-ui/icons';
import {callBridge} from '../../bridge';
import {useApp} from '../../app-context';
import {useIsMobile} from '../../hooks';
import {SettingRow, SettingsSection} from '../../components/ui';
import {packageOptions, safeAppLabel} from './utils';

export function AppSection() {
  const {prefs, updatePrefs, isAndroid} = useApp();
  const isMobile = useIsMobile();
  const [audioPlayers, setAudioPlayers] = useState<
    Array<{packageName: string; label: string; recommended?: boolean}>
  >([]);
  const [bookReaders, setBookReaders] = useState<Array<{packageName: string; label: string}>>([]);

  useEffect(() => {
    if (!isAndroid) return;
    let cancelled = false;
    const load = async () => {
      let players: Array<{packageName: string; label: string; recommended?: boolean}> = [];
      let readers: Array<{packageName: string; label: string}> = [];
      try {
        const playersRaw = await callBridge('getInstalledAudioPlayers');
        const readersRaw = await callBridge('getInstalledBookReaders');
        if (cancelled) return;
        try {
          const parsed = JSON.parse(playersRaw || '[]');
          if (Array.isArray(parsed)) {
            players = parsed.filter(
              (item) =>
                item &&
                typeof item === 'object' &&
                typeof item.packageName === 'string' &&
                item.packageName !== '',
            );
          }
        } catch (err) {
          console.error(err);
        }
        try {
          const parsed = JSON.parse(readersRaw || '[]');
          if (Array.isArray(parsed)) {
            readers = parsed.filter(
              (item) =>
                item &&
                typeof item === 'object' &&
                typeof item.packageName === 'string' &&
                item.packageName !== '',
            );
          }
        } catch (err) {
          console.error(err);
        }
      } catch (err) {
        console.error(err);
      }
      if (cancelled) return;
      setAudioPlayers(players);
      setBookReaders(readers);
    };
    void load();
    return () => {
      cancelled = true;
    };
  }, [isAndroid]);

  const readerValue =
    prefs.book_reader_app && prefs.book_reader_app !== '__ask__'
      ? prefs.book_reader_app
      : '__ask__';
  const audioValue =
    prefs.audio_player_app && prefs.audio_player_app !== '__ask__'
      ? prefs.audio_player_app
      : '__ask__';

  return (
    <SettingsSection title="Приложение">
      <SettingRow
        title="Показывать обложки"
        subtitle={prefs.covers !== false ? 'Обложки в каталоге и на полке' : 'Обложки скрыты'}
        icon={<Display width={18} height={18} />}
        control={
          <Switch
            size={isMobile ? 'l' : 'm'}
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
            size={isMobile ? 'l' : 'm'}
            checked={!!prefs.torrentsAlpha}
            onUpdate={(checked) => updatePrefs({torrentsAlpha: checked})}
          />
        }
      />
      <SettingRow
        title="Внутренние уведомления"
        subtitle="Тосты и подсказки внутри приложения"
        icon={<Signal width={18} height={18} />}
        control={
          <Switch
            size={isMobile ? 'l' : 'm'}
            checked={prefs.internal_notifications !== false}
            onUpdate={(checked) => updatePrefs({internal_notifications: checked})}
          />
        }
      />
      {isAndroid ? (
        <>
          <SettingRow
            stack
            title="Читалка по умолчанию"
            subtitle={
              readerValue !== '__ask__'
                ? safeAppLabel(bookReaders, readerValue)
                : 'Спрашивать каждый раз'
            }
            icon={<BookOpen width={18} height={18} />}
            control={
              <Select
                size={isMobile ? 'l' : 'm'}
                value={[readerValue]}
                onUpdate={(value) => {
                  const next = String(value[0] || '__ask__');
                  updatePrefs({book_reader_app: next === '__ask__' ? '' : next});
                }}
                options={packageOptions(bookReaders)}
                width={isMobile ? 'max' : 220}
                filterable
                aria-label="Читалка по умолчанию"
              />
            }
          />
          <SettingRow
            stack
            title="Аудиоплеер по умолчанию"
            subtitle={
              audioValue !== '__ask__'
                ? safeAppLabel(audioPlayers, audioValue)
                : 'Спрашивать каждый раз'
            }
            hint="Для аудиокниг рекомендуем VLC"
            icon={<MusicNote width={18} height={18} />}
            control={
              <Select
                size={isMobile ? 'l' : 'm'}
                value={[audioValue]}
                onUpdate={(value) => {
                  const next = String(value[0] || '__ask__');
                  updatePrefs({audio_player_app: next === '__ask__' ? '' : next});
                }}
                options={packageOptions(audioPlayers)}
                width={isMobile ? 'max' : 260}
                filterable
                aria-label="Аудиоплеер по умолчанию"
              />
            }
          />
        </>
      ) : null}
    </SettingsSection>
  );
}

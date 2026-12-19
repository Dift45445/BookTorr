import React, {useEffect, useState} from 'react';
import {Button, Label, Select, Slider, Switch, Text} from '@gravity-ui/uikit';
import {
  BookOpen,
  Display,
  Droplet,
  LayoutList,
  MusicNote,
  Signal,
} from '@gravity-ui/icons';
import {callBridge} from '../../bridge';
import {useApp} from '../../app-context';
import {useIsMobile} from '../../hooks';
import {SettingRow, SettingsSection} from '../../components/ui';
import {
  AUDIO_PLAYER_BUILTIN,
  SHELF_COVER_MAX,
  SHELF_COVER_MIN,
  SHELF_COVER_PRESETS,
  audioPlayerPreference,
  clampShelfCoverScale,
} from '../../prefs';
import {packageOptions, safeAppLabel} from './utils';

export function InterfaceSection() {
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
  const audioValue = audioPlayerPreference(prefs);
  const audioOptions = [
    {value: AUDIO_PLAYER_BUILTIN, content: 'BookTorr Player'},
    ...packageOptions(audioPlayers),
  ];

  const scale = clampShelfCoverScale(prefs.shelfCoverScale);
  const activePreset = SHELF_COVER_PRESETS.find(
    (preset) => Math.abs(preset.value - scale) < 0.005,
  )?.value;
  const updateScale = (value: number | [number, number]) => {
    const next = typeof value === 'number' ? value : value[0];
    updatePrefs({shelfCoverScale: clampShelfCoverScale(next)});
  };

  return (
    <SettingsSection title="Интерфейс">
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
        title="Заливка карточки прогрессом"
        subtitle={
          prefs.audioProgressFill !== false
            ? 'Полупрозрачная волна на карточке аудиокниги на полке'
            : 'Заливка отключена'
        }
        icon={<Droplet width={18} height={18} />}
        control={
          <Switch
            size={isMobile ? 'l' : 'm'}
            checked={prefs.audioProgressFill !== false}
            onUpdate={(checked) => updatePrefs({audioProgressFill: checked})}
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
      ) : null}
      <SettingRow
        stack
        title="Аудиоплеер"
        subtitle={
          audioValue === AUDIO_PLAYER_BUILTIN
            ? 'BookTorr Player'
            : audioValue === '__ask__'
              ? 'Спрашивать каждый раз'
              : safeAppLabel(audioPlayers, audioValue)
        }
        hint="BookTorr Player — встроенный плеер; для внешних рекомендуем VLC"
        icon={<MusicNote width={18} height={18} />}
        control={
          <Select
            size={isMobile ? 'l' : 'm'}
            value={[audioValue]}
            onUpdate={(value) => {
              const next = String(value[0] || AUDIO_PLAYER_BUILTIN);
              updatePrefs({audio_player_app: next});
            }}
            options={audioOptions}
            width={isMobile ? 'max' : 260}
            filterable
            aria-label="Аудиоплеер"
          />
        }
      />
      <div className="bt-shelf-scale-setting">
        <div className="bt-shelf-scale-head">
          <div>
            <Text variant="subheader-2">Размер обложек на полке</Text>
            <Text color="secondary" variant="caption-2" className="bt-shelf-scale-sub">
              Полка и карточки каталога · масштаб {Math.round(scale * 100)}%
            </Text>
          </div>
          <Label size="s" theme="info">
            {Math.round(scale * 100)}%
          </Label>
        </div>
        <Slider
          size={isMobile ? 'l' : 'm'}
          min={SHELF_COVER_MIN}
          max={SHELF_COVER_MAX}
          step={0.01}
          value={scale}
          onUpdate={updateScale}
          marks={0}
          tooltipDisplay="off"
          aria-label="Размер обложек на полке"
        />
        <div className="bt-shelf-scale-labels">
          {SHELF_COVER_PRESETS.map((preset) => (
            <Button
              key={preset.label}
              view="flat"
              size="s"
              className={
                activePreset === preset.value
                  ? 'bt-shelf-scale-label bt-shelf-scale-label--active'
                  : 'bt-shelf-scale-label'
              }
              onClick={() => updatePrefs({shelfCoverScale: preset.value})}
            >
              {preset.label}
            </Button>
          ))}
        </div>
      </div>
    </SettingsSection>
  );
}

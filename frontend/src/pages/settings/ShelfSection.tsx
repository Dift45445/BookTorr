import React from 'react';
import {Button, Slider, Text} from '@gravity-ui/uikit';
import {useApp} from '../../app-context';
import {useIsMobile} from '../../hooks';
import {SettingsSection} from '../../components/ui';
import {
  SHELF_COVER_MAX,
  SHELF_COVER_MIN,
  SHELF_COVER_PRESETS,
  clampShelfCoverScale,
} from '../../prefs';

export function ShelfSection() {
  const {prefs, updatePrefs} = useApp();
  const isMobile = useIsMobile();
  const scale = clampShelfCoverScale(prefs.shelfCoverScale);

  const updateScale = (value: number | [number, number]) => {
    const next = typeof value === 'number' ? value : value[0];
    updatePrefs({shelfCoverScale: clampShelfCoverScale(next)});
  };

  const activePreset = SHELF_COVER_PRESETS.reduce((best, preset) =>
    Math.abs(preset.value - scale) < Math.abs(best.value - scale) ? preset : best,
  ).value;

  return (
    <SettingsSection title="Моя полка">
      <div className="bt-shelf-scale-setting">
        <div className="bt-shelf-scale-head">
          <Text variant="subheader-2">Размер обложек</Text>
        </div>
        <Slider
          size={isMobile ? 'l' : 'm'}
          min={SHELF_COVER_MIN}
          max={SHELF_COVER_MAX}
          step={0.05}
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

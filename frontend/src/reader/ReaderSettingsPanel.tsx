import React from 'react';
import {Button, SegmentedRadioGroup, Slider, Switch, Text} from '@gravity-ui/uikit';
import {Minus, Plus, Xmark} from '@gravity-ui/icons';
import {READER_FONT_FAMILIES, READER_THEMES} from './settings';
import type {
  ReaderBookInfo,
  ReaderFlow,
  ReaderFontFamily,
  ReaderSettings,
  ReaderTextAlign,
  ReaderTheme,
  ReaderThemePalette,
} from './types';

export interface ReaderSettingsPanelProps {
  settings: ReaderSettings;
  onChange: (patch: Partial<ReaderSettings>) => void;
  onReset: () => void;
  bookInfo: ReaderBookInfo | null;
  isMobile: boolean;
  onClose?: () => void;
}

const THEME_ORDER: ReaderTheme[] = ['light', 'sepia', 'dark', 'eink'];

const FONT_OPTIONS = [
  {value: 'serif', content: 'С засечками'},
  {value: 'sans', content: 'Без засечек'},
  {value: 'mono', content: 'Моно'},
];

const ALIGN_OPTIONS = [
  {value: 'start', content: 'По левому краю'},
  {value: 'justify', content: 'По ширине'},
];

const FLOW_OPTIONS = [
  {value: 'paginated', content: 'Страницы'},
  {value: 'scrolled', content: 'Прокрутка'},
];

const COLUMN_OPTIONS = [
  {value: '1', content: 'Одна колонка'},
  {value: '2', content: 'Две колонки'},
];

const FIXED_FIT_OPTIONS = [
  {value: 'width', content: 'По ширине'},
  {value: 'page', content: 'Вся страница'},
];

function numberValue(value: number | [number, number]): number {
  return typeof value === 'number' ? value : value[0];
}

function swatchStyle(palette: ReaderThemePalette): React.CSSProperties {
  return {
    '--bt-swatch-bg': palette.background,
    '--bt-swatch-paper': palette.paper,
    '--bt-swatch-ink': palette.ink,
    '--bt-swatch-accent': palette.accent,
    '--bt-swatch-shadow': palette.shadow,
  } as React.CSSProperties;
}

function SliderSetting({
  label,
  display,
  min,
  max,
  step,
  value,
  onChange,
  isMobile,
  hint,
}: {
  label: string;
  display: string;
  min: number;
  max: number;
  step: number;
  value: number;
  onChange: (value: number) => void;
  isMobile: boolean;
  hint?: string;
}) {
  return (
    <div className="bt-reader-setting">
      <div className="bt-reader-setting-head">
        <Text variant="body-2" className="bt-reader-setting-label">
          {label}
        </Text>
        <Text variant="caption-2" color="secondary" className="bt-reader-setting-value">
          {display}
        </Text>
      </div>
      <Slider
        size={isMobile ? 'l' : 'm'}
        min={min}
        max={max}
        step={step}
        value={value}
        onUpdate={(next) => onChange(numberValue(next))}
        marks={0}
        tooltipDisplay="off"
        aria-label={label}
      />
      {hint ? (
        <Text variant="caption-2" color="secondary" className="bt-reader-setting-hint">
          {hint}
        </Text>
      ) : null}
    </div>
  );
}

export function ReaderSettingsPanel({
  settings,
  onChange,
  onReset,
  bookInfo,
  isMobile,
  onClose,
}: ReaderSettingsPanelProps) {
  const showFixed = bookInfo?.reflowable === false;
  const showReflow = !showFixed;
  const controlSize = isMobile ? 'l' : 'm';

  return (
    <div className="bt-reader-panel bt-reader-settings">
      <div className="bt-reader-panel-head">
        {!isMobile ? (
          <Text as="h2" variant="header-1" className="bt-reader-panel-title">
            Настройки чтения
          </Text>
        ) : (
          <span className="bt-reader-panel-head-spacer" aria-hidden="true" />
        )}
        {onClose ? (
          <Button
            view="flat"
            size="m"
            className="bt-reader-panel-close"
            onClick={onClose}
            title="Закрыть"
            aria-label="Закрыть"
          >
            <Button.Icon>
              <Xmark />
            </Button.Icon>
          </Button>
        ) : null}
      </div>

      <div className="bt-reader-panel-scroll">
        <section className="bt-reader-settings-section" aria-label="Оформление">
          <div className="bt-reader-settings-section-head">
            <Text variant="subheader-1" className="bt-reader-settings-section-title">
              Оформление
            </Text>
            <Text variant="caption-2" color="secondary">
              Тема применяется сразу
            </Text>
          </div>
          <div className="bt-reader-theme-grid" role="group" aria-label="Тема чтения">
            {THEME_ORDER.map((theme) => {
              const palette = READER_THEMES[theme];
              if (!palette) return null;
              const active = settings.theme === theme;
              return (
                <Button
                  key={theme}
                  view="outlined"
                  size="m"
                  className={
                    'bt-reader-theme-option' + (active ? ' bt-reader-theme-option--active' : '')
                  }
                  style={swatchStyle(palette)}
                  onClick={() => onChange({theme})}
                  selected={active}
                  title={'Тема «' + palette.label + '»'}
                >
                  <span className="bt-reader-theme-preview" aria-hidden="true">
                    <span className="bt-reader-theme-preview-page">
                      <span className="bt-reader-theme-preview-line" />
                      <span className="bt-reader-theme-preview-line" />
                      <span className="bt-reader-theme-preview-line bt-reader-theme-preview-line--short" />
                      <span className="bt-reader-theme-preview-accent" />
                    </span>
                  </span>
                  <span className="bt-reader-theme-label">{palette.label}</span>
                </Button>
              );
            })}
          </div>
        </section>

        {showReflow ? (
          <>
            <section className="bt-reader-settings-section" aria-label="Текст">
              <div className="bt-reader-settings-section-head">
                <Text variant="subheader-1" className="bt-reader-settings-section-title">
                  Текст
                </Text>
                <Text variant="caption-2" color="secondary">
                  Шрифт и набор
                </Text>
              </div>

              <div className="bt-reader-settings-section-body">
                <div className="bt-reader-setting">
                  <Text variant="body-2" className="bt-reader-setting-label">
                    Шрифт
                  </Text>
                  <SegmentedRadioGroup
                    size={controlSize}
                    width="max"
                    value={settings.fontFamily}
                    onUpdate={(value) => onChange({fontFamily: value as ReaderFontFamily})}
                    options={FONT_OPTIONS}
                    aria-label="Шрифт"
                  />
                  <Text variant="caption-2" color="secondary" className="bt-reader-setting-hint">
                    {READER_FONT_FAMILIES[settings.fontFamily]?.label || ''}
                  </Text>
                </div>

                <div className="bt-reader-setting">
                  <div className="bt-reader-setting-head">
                    <Text variant="body-2" className="bt-reader-setting-label">
                      Размер шрифта
                    </Text>
                    <Text variant="caption-2" color="secondary" className="bt-reader-setting-value">
                      {settings.fontSize} px
                    </Text>
                  </div>
                  <div className="bt-reader-stepper">
                    <Button
                      view="flat"
                      size="s"
                      className="bt-reader-step-btn"
                      onClick={() => onChange({fontSize: settings.fontSize - 1})}
                      disabled={settings.fontSize <= 14}
                      title="Уменьшить шрифт"
                      aria-label="Уменьшить шрифт"
                    >
                      <Button.Icon>
                        <Minus />
                      </Button.Icon>
                    </Button>
                    <Slider
                      size={controlSize}
                      min={14}
                      max={40}
                      step={1}
                      value={settings.fontSize}
                      onUpdate={(next) => onChange({fontSize: numberValue(next)})}
                      marks={0}
                      tooltipDisplay="off"
                      aria-label="Размер шрифта"
                    />
                    <Button
                      view="flat"
                      size="s"
                      className="bt-reader-step-btn"
                      onClick={() => onChange({fontSize: settings.fontSize + 1})}
                      disabled={settings.fontSize >= 40}
                      title="Увеличить шрифт"
                      aria-label="Увеличить шрифт"
                    >
                      <Button.Icon>
                        <Plus />
                      </Button.Icon>
                    </Button>
                  </div>
                </div>

                <SliderSetting
                  label="Межстрочный интервал"
                  display={settings.lineHeight.toFixed(2)}
                  min={1.15}
                  max={2.2}
                  step={0.05}
                  value={settings.lineHeight}
                  onChange={(value) => onChange({lineHeight: value})}
                  isMobile={isMobile}
                />

                <SliderSetting
                  label="Межбуквенный интервал"
                  display={
                    (settings.letterSpacing > 0 ? '+' : '') +
                    settings.letterSpacing.toFixed(2) +
                    ' em'
                  }
                  min={-0.02}
                  max={0.12}
                  step={0.01}
                  value={settings.letterSpacing}
                  onChange={(value) => onChange({letterSpacing: value})}
                  isMobile={isMobile}
                />

                <SliderSetting
                  label="Абзацный отступ"
                  display={settings.paragraphIndent.toFixed(2) + ' em'}
                  min={0}
                  max={3}
                  step={0.25}
                  value={settings.paragraphIndent}
                  onChange={(value) => onChange({paragraphIndent: value})}
                  isMobile={isMobile}
                />

                <div className="bt-reader-setting">
                  <Text variant="body-2" className="bt-reader-setting-label">
                    Выравнивание текста
                  </Text>
                  <SegmentedRadioGroup
                    size={controlSize}
                    width="max"
                    value={settings.textAlign}
                    onUpdate={(value) => onChange({textAlign: value as ReaderTextAlign})}
                    options={ALIGN_OPTIONS}
                    aria-label="Выравнивание текста"
                  />
                </div>

                <div className="bt-reader-setting bt-reader-setting--inline">
                  <div className="bt-reader-setting-text">
                    <Text variant="body-2" className="bt-reader-setting-label">
                      Переносы слов
                    </Text>
                    <Text variant="caption-2" color="secondary">
                      Автоматические переносы в тексте
                    </Text>
                  </div>
                  <Switch
                    size={controlSize}
                    checked={settings.hyphens}
                    onUpdate={(checked) => onChange({hyphens: checked})}
                    controlProps={{'aria-label': 'Переносы слов'}}
                  />
                </div>
              </div>
            </section>

            <section className="bt-reader-settings-section" aria-label="Вёрстка">
              <div className="bt-reader-settings-section-head">
                <Text variant="subheader-1" className="bt-reader-settings-section-title">
                  Вёрстка
                </Text>
                <Text variant="caption-2" color="secondary">
                  Применяется сразу
                </Text>
              </div>

              <div className="bt-reader-settings-section-body">
                <div className="bt-reader-setting">
                  <Text variant="body-2" className="bt-reader-setting-label">
                    Режим чтения
                  </Text>
                  <SegmentedRadioGroup
                    size={controlSize}
                    width="max"
                    value={settings.flow}
                    onUpdate={(value) => onChange({flow: value as ReaderFlow})}
                    options={FLOW_OPTIONS}
                    aria-label="Режим чтения"
                  />
                </div>

                <div className="bt-reader-setting">
                  <Text variant="body-2" className="bt-reader-setting-label">
                    Колонки
                  </Text>
                  <SegmentedRadioGroup
                    size={controlSize}
                    width="max"
                    value={String(settings.columns)}
                    onUpdate={(value) => onChange({columns: value === '2' ? 2 : 1})}
                    options={COLUMN_OPTIONS}
                    aria-label="Количество колонок"
                  />
                </div>

                <SliderSetting
                  label="Ширина страницы"
                  display={settings.pageWidth + ' px'}
                  min={420}
                  max={1200}
                  step={20}
                  value={settings.pageWidth}
                  onChange={(value) => onChange({pageWidth: value})}
                  isMobile={isMobile}
                />

                <SliderSetting
                  label="Поля страницы"
                  display={settings.margin + ' px'}
                  min={16}
                  max={140}
                  step={4}
                  value={settings.margin}
                  onChange={(value) => onChange({margin: value})}
                  isMobile={isMobile}
                />

                <SliderSetting
                  label="Промежуток между колонками"
                  display={settings.gap + '%'}
                  min={2}
                  max={16}
                  step={1}
                  value={settings.gap}
                  onChange={(value) => onChange({gap: value})}
                  isMobile={isMobile}
                />
              </div>
            </section>
          </>
        ) : null}

        {showFixed ? (
          <section className="bt-reader-settings-section" aria-label="Страница">
            <div className="bt-reader-settings-section-head">
              <Text variant="subheader-1" className="bt-reader-settings-section-title">
                Страница
              </Text>
              <Text variant="caption-2" color="secondary">
                Масштаб и подгонка применяются сразу
              </Text>
            </div>

            <div className="bt-reader-settings-section-body">
              <div className="bt-reader-setting">
                <Text variant="body-2" className="bt-reader-setting-label">
                  Подгонка страницы
                </Text>
                <SegmentedRadioGroup
                  size={controlSize}
                  width="max"
                  value={settings.fixedFit}
                  onUpdate={(value) => onChange({fixedFit: value as ReaderSettings['fixedFit']})}
                  options={FIXED_FIT_OPTIONS}
                  aria-label="Подгонка страницы"
                />
              </div>

              <SliderSetting
                label="Масштаб"
                display={'×' + settings.fixedZoom.toFixed(2)}
                min={0.5}
                max={3}
                step={0.05}
                value={settings.fixedZoom}
                onChange={(value) => onChange({fixedZoom: value})}
                isMobile={isMobile}
                hint="Увеличьте масштаб, чтобы приблизить мелкий текст или чертежи."
              />
            </div>
          </section>
        ) : null}
      </div>

      <div className="bt-reader-panel-foot">
        <Button view="outlined" size={controlSize} onClick={onReset}>
          Сбросить настройки
        </Button>
        {onClose ? (
          <Button view="action" size={controlSize} onClick={onClose}>
            Готово
          </Button>
        ) : null}
      </div>
    </div>
  );
}

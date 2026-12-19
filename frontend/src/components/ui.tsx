import React from 'react';
import {Button, Card, Label, Text} from '@gravity-ui/uikit';
import {ChevronRight, CircleCheck, CircleInfo, CircleXmark, Copy} from '@gravity-ui/icons';
import {useApp} from '../app-context';

export function PageHead({
  title,
  subtitle,
  actions,
}: {
  title: string;
  subtitle?: string;
  actions?: React.ReactNode;
}) {
  return (
    <div className="bt-page-head">
      <div className="bt-page-head-main">
        <Text as="h1" variant="header-2" className="bt-title">
          {title}
        </Text>
        {subtitle ? (
          <Text as="p" color="secondary" className="bt-subtitle">
            {subtitle}
          </Text>
        ) : null}
      </div>
      {actions ? <div className="bt-head-actions">{actions}</div> : null}
    </div>
  );
}

export function EmptyState({
  title,
  children,
  actions,
}: {
  title: string;
  children?: React.ReactNode;
  actions?: React.ReactNode;
}) {
  return (
    <Card view="outlined" className="bt-empty">
      <Text variant="subheader-2">{title}</Text>
      {children ? (
        <Text as="p" color="secondary">
          {children}
        </Text>
      ) : null}
      {actions ? <div className="bt-empty-actions">{actions}</div> : null}
    </Card>
  );
}

export function ConnectionBadge() {
  const {connection, connectionError} = useApp();
  if (connectionError) {
    return (
      <Label theme="danger" size="s" icon={<CircleXmark />}>
        Нет связи
      </Label>
    );
  }
  if (connection === 'online') {
    return (
      <Label theme="success" size="s" icon={<CircleCheck />}>
        Онлайн
      </Label>
    );
  }
  if (connection === 'remote') {
    return (
      <Label theme="info" size="s" icon={<CircleInfo />}>
        Внешний сервер
      </Label>
    );
  }
  if (connection === 'offline') {
    return (
      <Label theme="danger" size="s" icon={<CircleXmark />}>
        Нет связи
      </Label>
    );
  }
  return (
    <Label theme="warning" size="s" icon={<CircleInfo />}>
      Подключение…
    </Label>
  );
}

export function SettingRow({
  title,
  subtitle,
  hint,
  icon,
  onClick,
  control,
  stack,
}: {
  title: React.ReactNode;
  subtitle?: React.ReactNode;
  hint?: React.ReactNode;
  icon?: React.ReactNode;
  onClick?: () => void;
  control?: React.ReactNode;
  /** On phones, move the control below the text instead of squeezing it. */
  stack?: boolean;
}) {
  const body = (
    <div className="settings-row-inner">
      {icon ? (
        <span className="settings-row-icon" aria-hidden="true">
          {icon}
        </span>
      ) : null}
      <span className="settings-row-main">
        <span className="settings-row-text">
          <span className="settings-row-title">{title}</span>
          {subtitle ? (
            <span className="settings-row-sub">{subtitle}</span>
          ) : null}
          {hint ? (
            <span className="settings-row-hint">{hint}</span>
          ) : null}
        </span>
      </span>
      {control ? (
        <span className="settings-row-control">{control}</span>
      ) : onClick ? (
        <span className="settings-row-chevron">
          <ChevronRight width={16} height={16} />
        </span>
      ) : null}
    </div>
  );
  if (onClick) {
    return (
      <div
        className={
          'settings-row settings-row--clickable' + (stack ? ' settings-row--stack' : '')
        }
        role="button"
        tabIndex={0}
        onClick={onClick}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            onClick();
          }
        }}
      >
        {body}
      </div>
    );
  }
  return <div className={'settings-row' + (stack ? ' settings-row--stack' : '')}>{body}</div>;
}

export function SettingsSection({
  title,
  children,
}: {
  title: string;
  children: React.ReactNode;
}) {
  return (
    <section className="settings-section">
      <Text as="h2" variant="subheader-1" color="secondary" className="settings-section-title">
        {title}
      </Text>
      <Card view="outlined" className="settings-group">
        {children}
      </Card>
    </section>
  );
}

export function AddressRows({
  entries,
}: {
  entries: Array<[string, string]>;
}) {
  const {toast} = useApp();
  if (!entries.length) {
    return (
      <Text as="p" color="secondary" className="bt-dialog-note">
        Сетевые адреса не найдены. Проверьте подключение к сети.
      </Text>
    );
  }
  return (
    <div className="bt-network-list">
      {entries.map(([label, url]) => (
        <div className="bt-network-row" key={label + url}>
          <span className="bt-network-label">{label}</span>
          <Text as="code" variant="code-1" className="bt-network-code" title={url}>
            {url}
          </Text>
          <Button
            view="outlined"
            size="s"
            className="bt-network-copy"
            aria-label={'Копировать адрес ' + url}
            onClick={() => {
              void navigator.clipboard
                .writeText(url)
                .then(() => toast('Адрес скопирован', 'success'))
                .catch(() => toast('Не удалось скопировать адрес', 'danger'));
            }}
          >
            <Button.Icon>
              <Copy />
            </Button.Icon>
            <span className="bt-network-copy-label">Копировать</span>
          </Button>
        </div>
      ))}
    </div>
  );
}

export function ErrorNote({text}: {text: string}) {
  if (!text) return null;
  return (
    <Card view="outlined" theme="danger" className="bt-error-note">
      <Text color="danger">{text}</Text>
    </Card>
  );
}

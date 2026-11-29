import React from 'react';
import {Button, Flex, Icon, Text} from '@gravity-ui/uikit';
import {ArrowUpRight, LogoGithub, LogoMcp, LogoTelegram} from '@gravity-ui/icons';

export interface FooterShowcaseProps {
  /** URL файла logo.png (BASE_URL + 'logo.png') */
  logo: string;
  /** Дополнительный CSS-класс для контейнера (например, `bt-footer`) */
  className?: string;
  /** Открыть страницу MCP (раздел «MCP» убран из шапки — только футер) */
  onMcpClick: () => void;
  /** GitHub: window.open при непустой GITHUB_REPO_URL, иначе toast */
  onGithubClick: () => void;
  /** Telegram: bridge.openExternal на Android, иначе window.open */
  onTelegramClick: () => void;
}

export function FooterShowcase({logo, className, onMcpClick, onGithubClick, onTelegramClick}: FooterShowcaseProps) {
  return (
    <footer className={className}>
      <Flex alignItems="center" justifyContent="space-between" gap="spacing-4" wrap>
        <Flex alignItems="center" gap="spacing-4" wrap>
          <Button view="flat" size="m" onClick={onMcpClick} style={{flexShrink: 0}}>
            <Button.Icon side="start">
              <Icon data={LogoMcp} size={16} />
            </Button.Icon>
            MCP
          </Button>
          <Button view="flat" size="m" onClick={onGithubClick} style={{flexShrink: 0}}>
            <Button.Icon side="start">
              <Icon data={LogoGithub} size={16} />
            </Button.Icon>
            GitHub
            <Button.Icon side="end">
              <Icon data={ArrowUpRight} size={14} />
            </Button.Icon>
          </Button>
          <Button view="flat" size="m" onClick={onTelegramClick} style={{flexShrink: 0}}>
            <Button.Icon side="start">
              <Icon data={LogoTelegram} size={16} />
            </Button.Icon>
            Telegram
            <Button.Icon side="end">
              <Icon data={ArrowUpRight} size={14} />
            </Button.Icon>
          </Button>
        </Flex>
        <Flex alignItems="center" gap="spacing-2" style={{flexShrink: 0}}>
          <img
            src={logo}
            width={18}
            height={18}
            alt="BookTorr"
            style={{flexShrink: 0, borderRadius: 'var(--g-border-radius-m)'}}
          />
          <Text variant="body-1" color="secondary" style={{flexShrink: 0}}>
            © 2026 BookTorr
          </Text>
        </Flex>
      </Flex>
    </footer>
  );
}
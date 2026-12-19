import React, {useEffect, useMemo, useRef, useState} from 'react';
import {AsideHeader, MobileHeader, type AsideHeaderItem} from '@gravity-ui/navigation';
import {Button, Dialog, Text, useToaster} from '@gravity-ui/uikit';
import {Bookmark, BookOpen, Gear, LogoTelegram, Magnet} from '@gravity-ui/icons';
import {FooterShowcase} from './components/FooterShowcase';
import {useApp} from './app-context';
import {bridge, isAndroidApp} from './bridge';
import type {Section} from './types';
import {CatalogPage} from './pages/CatalogPage';
import {McpPage} from './pages/McpPage';
import {ShelfPage} from './pages/ShelfPage';
import {TorrentsPage} from './pages/TorrentsPage';
import {SettingsPage} from './pages/SettingsPage';
import {ConnectionBadge} from './components/ui';
import {AudioPlayerBar} from './audio/AudioPlayerBar';
import {ReaderOverlay} from './reader/ReaderOverlay';

const LOGO_URL = import.meta.env.BASE_URL + 'logo.png';

export const GITHUB_REPO_URL = 'https://github.com/Dift45445/BookTorr';
export const TELEGRAM_CHANNEL_URL = 'https://t.me/booktorrent';

class ErrorBoundary extends React.Component<
  {children: React.ReactNode},
  {hasError: boolean; error: Error | null}
> {
  constructor(props: {children: React.ReactNode}) {
    super(props);
    this.state = {hasError: false, error: null};
  }

  static getDerivedStateFromError(error: Error) {
    return {hasError: true, error};
  }

  componentDidCatch(error: Error, info: React.ErrorInfo) {
    console.error('App ErrorBoundary caught:', error, info);
  }

  render() {
    if (this.state.hasError && this.state.error) {
      return (
        <div className="bt-page" style={{display: 'flex', flexDirection: 'column', gap: 12, padding: 16}}>
          <Text variant="subheader-1">Что-то пошло не так</Text>
          <Text color="secondary" style={{whiteSpace: 'pre-wrap'}}>
            {this.state.error.message}
          </Text>
          <Button view="action" onClick={() => window.location.reload()}>
            Перезагрузить
          </Button>
        </div>
      );
    }
    return this.props.children;
  }
}

const SECTIONS: Array<{id: Section; title: string; icon: typeof BookOpen}> = [
  {id: 'catalog', title: 'Каталог', icon: BookOpen},
  {id: 'shelf', title: 'Моя полка', icon: Bookmark},
  {id: 'torrents', title: 'Торренты', icon: Magnet},
  {id: 'settings', title: 'Настройки', icon: Gear},
];

function useWideLayout(): boolean {
  const [wide, setWide] = useState(() =>
    typeof window === 'undefined' ? true : window.matchMedia('(min-width: 768px)').matches,
  );
  useEffect(() => {
    const query = window.matchMedia('(min-width: 768px)');
    const onChange = (event: MediaQueryListEvent) => setWide(event.matches);
    setWide(query.matches);
    query.addEventListener('change', onChange);
    return () => query.removeEventListener('change', onChange);
  }, []);
  return wide;
}

function useLayout(): {isWide: boolean; isMobile: boolean} {
  const wide = useWideLayout();
  return {isWide: wide, isMobile: !wide};
}

function useEInkMode(): void {
  useEffect(() => {
    const forced = new URLSearchParams(window.location.search).get('eink');
    const ua = navigator.userAgent || '';
    const detected = forced === '1' || /(Onyx|Boox|EInk|PocketBook|Kobo|Kindle|Boyue|Meebook)/i.test(ua);
    document.body.classList.toggle('eink-mode', detected);
  }, []);
}

function Page({section}: {section: Section}) {
  if (section === 'shelf') return <ShelfPage />;
  if (section === 'torrents') return <TorrentsPage />;
  if (section === 'settings') return <SettingsPage />;
  if (section === 'mcp') return <McpPage />;
  return <CatalogPage />;
}

export function App() {
  const {section, setSection, confirmState, resolveConfirm} = useApp();
  const {isWide, isMobile} = useLayout();
  const toaster = useToaster();
  const [compact, setCompact] = useState(true);
  useEInkMode();

  useEffect(() => {
    window.scrollTo({top: 0, behavior: 'auto'});
  }, [section]);

  const handleGithubClick = () => {
    if (GITHUB_REPO_URL) {
      const api = bridge();
      if (isAndroidApp() && api && typeof api.openExternal === 'function') {
        try {
          api.openExternal(GITHUB_REPO_URL);
          return;
        } catch (err) {
          console.error(err);
        }
      }
      window.open(GITHUB_REPO_URL, '_blank', 'noopener,noreferrer');
    } else {
      toaster.add({
        name: 'github-repo-notice',
        title: 'Страница проекта на GitHub появится после публикации репозитория',
      });
    }
  };

  const handleTelegramClick = () => {
    if (TELEGRAM_CHANNEL_URL) {
      const api = bridge();
      if (isAndroidApp() && api && typeof api.openExternal === 'function') {
        try {
          api.openExternal(TELEGRAM_CHANNEL_URL);
          return;
        } catch (err) {
          console.error(err);
        }
      }
      window.open(TELEGRAM_CHANNEL_URL, '_blank', 'noopener,noreferrer');
    } else {
      toaster.add({
        name: 'telegram-channel-notice',
        title: 'Telegram-канал BookTorr появится после публикации',
      });
    }
  };

  const menuItems = useMemo<AsideHeaderItem[]>(
    () => [
      ...SECTIONS.slice(0, 3).map((entry) => ({
        id: entry.id,
        title: entry.title,
        icon: entry.icon,
        current: section === entry.id,
        onItemClick: () => setSection(entry.id),
      })),
      {id: 'divider', title: '', type: 'divider' as const},
      ...SECTIONS.slice(3).map((entry) => ({
        id: entry.id,
        title: entry.title,
        icon: entry.icon,
        current: section === entry.id,
        onItemClick: () => setSection(entry.id),
      })),
    ],
    [section, setSection],
  );

  const burgerMenuItems = useMemo(
    () =>
      SECTIONS.map((entry) => ({
        id: entry.id,
        title: entry.title,
        icon: entry.icon,
        current: section === entry.id,
        onItemClick: () => {
          setSection(entry.id);
          window.scrollTo({top: 0, behavior: 'auto'});
        },
      })),
    [section, setSection],
  );

  const contentRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const el = contentRef.current;
    if (el) {
      el.scrollTo({top: 0, behavior: 'auto'});
    } else {
      window.scrollTo({top: 0, behavior: 'auto'});
    }
  }, [section]);

  const header = isWide ? (
    <AsideHeader
      menuDensity="compact"
      logo={{
        text: 'BookTorr',
        iconSrc: LOGO_URL,
        iconSize: 32,
        href: '#',
        'aria-label': 'BookTorr',
      }}
      menuItems={menuItems}
      compact={compact}
      onChangeCompact={setCompact}
      headerDecoration
      renderContent={() => (
        <div ref={contentRef} className="bt-desktop-content">
          <main style={{flex: 1}}>
            <ErrorBoundary>
              <Page section={section} />
            </ErrorBoundary>
          </main>
          <FooterShowcase
            className="bt-footer"
            logo={LOGO_URL}
            onMcpClick={() => setSection('mcp')}
            onGithubClick={handleGithubClick}
            onTelegramClick={handleTelegramClick}
          />
        </div>
      )}
    />
  ) : isMobile ? (
    <MobileHeader
      logo={{
        text: 'BookTorr',
        iconSrc: LOGO_URL,
        iconSize: 28,
        href: '#',
        'aria-label': 'BookTorr',
      }}
      burgerMenu={{
        items: burgerMenuItems,
      }}
      renderContent={() => (
        <div ref={contentRef} className="bt-mobile-content">
          <main style={{flex: 1}}>
            <ErrorBoundary>
              <Page section={section} />
            </ErrorBoundary>
          </main>
          <FooterShowcase
            className="bt-footer"
            logo={LOGO_URL}
            onMcpClick={() => setSection('mcp')}
            onGithubClick={handleGithubClick}
            onTelegramClick={handleTelegramClick}
          />
        </div>
      )}
    />
  ) : null;

  return (
    <div className="bt-app">
      {header}
      <AudioPlayerBar />
      <ReaderOverlay />

      <Dialog
        open={confirmState.open}
        onOpenChange={(open) => {
          if (!open) resolveConfirm(false);
        }}
        maxWidth="s"
      >
        <Dialog.Header caption={confirmState.title} />
        {confirmState.message ? <Dialog.Body>{confirmState.message}</Dialog.Body> : null}
        <Dialog.Footer
          preset={confirmState.danger ? 'danger' : 'default'}
          onClickButtonCancel={() => resolveConfirm(false)}
          onClickButtonApply={() => resolveConfirm(true)}
          textButtonCancel={confirmState.cancelLabel || 'Отмена'}
          textButtonApply={confirmState.confirmLabel || 'Подтвердить'}
        />
      </Dialog>
    </div>
  );
}

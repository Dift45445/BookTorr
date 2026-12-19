import React, {useEffect, useState, useSyncExternalStore} from 'react';
import {assetURL} from '../api';
import {getCoverVersion, subscribeCoverVersions} from '../covers';
import placeholderSrc from '../assets/cover-placeholder.png';

export type BookCoverSize = 'card' | 'detail' | 'compact' | 'mini';

interface BookCoverProps {
  src?: string;
  alt?: string;
  size?: BookCoverSize;
  show?: boolean;
}

const sizeClass: Record<BookCoverSize, string> = {
  card: 'bt-cover bt-cover--card',
  detail: 'bt-cover bt-cover--detail',
  compact: 'bt-cover bt-cover--compact',
  mini: 'bt-cover bt-cover--mini',
};

function coverBookID(src?: string): number | null {
  if (!src) return null;
  const match = /\/api\/books\/(\d+)\/cover(?:\.jpg)?(?:[?#]|$)/.exec(src);
  if (!match) return null;
  const id = Number(match[1]);
  return Number.isFinite(id) && id > 0 ? id : null;
}

export function BookCover({src, alt = '', size = 'card', show = true}: BookCoverProps) {
  const bookID = coverBookID(src);
  const version = useSyncExternalStore(
    subscribeCoverVersions,
    () => (bookID ? getCoverVersion(bookID) : 0),
    () => 0,
  );
  const [loaded, setLoaded] = useState(false);
  const [failed, setFailed] = useState(false);
  const effectiveSrc =
    src && bookID && version > 0
      ? src + (src.includes('?') ? '&' : '?') + 'v=' + version
      : src;

  useEffect(() => {
    setLoaded(false);
    setFailed(false);
  }, [effectiveSrc]);

  if (!show) {
    return null;
  }

  const cls = sizeClass[size] || sizeClass.card;
  const usable = typeof effectiveSrc === 'string' && effectiveSrc !== '' && !failed;

  return (
    <div className={cls} role="img" aria-label={alt || 'Обложка'}>
      <img
        className="bt-cover-placeholder"
        src={placeholderSrc}
        alt=""
        aria-hidden="true"
      />
      {usable ? (
        <img
          className={'bt-cover-img' + (loaded ? ' bt-cover-img--loaded' : '')}
          src={effectiveSrc}
          alt={alt || ''}
          loading="lazy"
          onLoad={() => setLoaded(true)}
          onError={() => setFailed(true)}
        />
      ) : null}
    </div>
  );
}

export function bookCoverURL(bookID: number | string, token?: string): string {
  const base = assetURL('/api/books/' + encodeURIComponent(String(bookID)) + '/cover');
  return base;
}

import React, {useEffect, useState} from 'react';
import {Book as BookIcon} from '@gravity-ui/icons';
import {assetURL} from '../api';
import placeholderSrc from '../assets/cover-placeholder.png';

export type BookCoverSize = 'card' | 'detail' | 'compact';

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
};

export function BookCover({src, alt = '', size = 'card', show = true}: BookCoverProps) {
  const [loaded, setLoaded] = useState(false);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    setLoaded(false);
    setFailed(false);
  }, [src]);

  if (!show) {
    return null;
  }

  const cls = sizeClass[size] || sizeClass.card;
  const usable = typeof src === 'string' && src !== '' && !failed;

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
          src={src}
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

import {useEffect, useState} from 'react';

/** Returns true for phone-width viewports (matches the app's mobile breakpoint). */
export function useIsMobile(maxWidth = 767): boolean {
  const [isMobile, setIsMobile] = useState(() =>
    typeof window === 'undefined' ? false : window.matchMedia('(max-width: ' + maxWidth + 'px)').matches,
  );
  useEffect(() => {
    const media = window.matchMedia('(max-width: ' + maxWidth + 'px)');
    const onChange = (event: MediaQueryListEvent) => setIsMobile(event.matches);
    setIsMobile(media.matches);
    media.addEventListener('change', onChange);
    return () => media.removeEventListener('change', onChange);
  }, [maxWidth]);
  return isMobile;
}

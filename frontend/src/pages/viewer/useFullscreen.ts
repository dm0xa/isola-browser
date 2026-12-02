import { useCallback, useEffect, useState } from 'react';

/** Tracks document fullscreen and exposes a toggle. */
export function useFullscreen() {
  const [isFullscreen, setIsFullscreen] = useState(false);

  useEffect(() => {
    const onChange = () => setIsFullscreen(!!document.fullscreenElement);
    document.addEventListener('fullscreenchange', onChange);
    onChange();
    return () => document.removeEventListener('fullscreenchange', onChange);
  }, []);

  const toggleFullscreen = useCallback(() => {
    if (document.fullscreenElement) {
      void document.exitFullscreen();
    } else {
      // Refused in iframes without allow="fullscreen" and on browsers with no
      // element fullscreen (iOS Safari); the button then simply does nothing
      // instead of leaving an unhandled rejection in the console.
      void document.documentElement.requestFullscreen().catch(() => {});
    }
  }, []);

  return { isFullscreen, toggleFullscreen };
}

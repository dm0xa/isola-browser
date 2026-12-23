import { useEffect, useLayoutEffect, useState } from 'react';

export type DockInsets = { right: number; bottom: number };

/** Reserves the room of a docked panel beside the picture, and gives it back
 *  when the panel closes or floats. A null layout reserves nothing. While
 *  `dragging` the room stays as it was, so the page re-renders once, on release. */
export function useDock(
  layout: 'bottom' | 'side' | null,
  size: number,
  onDock: ((insets: DockInsets) => void) | undefined,
  dragging = false,
) {
  useLayoutEffect(() => {
    if (dragging) return;
    onDock?.({ right: layout === 'side' ? size : 0, bottom: layout === 'bottom' ? size : 0 });
  }, [layout, size, onDock, dragging]);
  useEffect(() => () => onDock?.({ right: 0, bottom: 0 }), [onDock]);
}

const LS_PANEL_PINNED = 'isola-panel-pinned';

/** Whether panels sit beside the picture (pinned, the default) or over it. */
export function usePinned(): [boolean, () => void] {
  const [pinned, setPinned] = useState(() => {
    try { return localStorage.getItem(LS_PANEL_PINNED) !== 'false'; } catch { return true; }
  });
  useEffect(() => {
    try { localStorage.setItem(LS_PANEL_PINNED, String(pinned)); } catch {}
  }, [pinned]);
  return [pinned, () => setPinned((p) => !p)];
}

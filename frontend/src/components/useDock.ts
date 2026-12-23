import { useEffect, useLayoutEffect } from 'react';

export type DockInsets = { right: number; bottom: number };

/** Reserves the room of a docked panel beside the picture, and gives it back on
 *  close. A null layout reserves nothing. */
export function useDock(
  layout: 'bottom' | 'side' | null,
  size: number,
  onDock: ((insets: DockInsets) => void) | undefined,
) {
  useLayoutEffect(() => {
    if (!layout) return;
    onDock?.(layout === 'bottom' ? { right: 0, bottom: size } : { right: size, bottom: 0 });
  }, [layout, size, onDock]);
  useEffect(() => () => onDock?.({ right: 0, bottom: 0 }), [onDock]);
}

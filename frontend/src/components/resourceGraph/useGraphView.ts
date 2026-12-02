import { useCallback, useEffect, useRef, useState } from 'react';

export interface View {
  z: number;
  x: number;
  y: number;
}

/**
 * Pan/zoom state. `viewRef` is always current (hit testing reads it);
 * `queueV` commits at most one render per frame, `setV` commits immediately.
 */
export function useGraphView() {
  const [view, setView] = useState<View>({ z: 1, x: 0, y: 0 });
  const viewRef = useRef<View>(view);

  // Pan/pinch emit one state update per pointer event (~120/s on a trackpad)
  // and each one re-renders every node and edge in the graph.
  const pendingVRef = useRef<View | null>(null);
  const vRafRef = useRef<number | null>(null);
  const queueV = useCallback((v: View) => {
    viewRef.current = v;
    pendingVRef.current = v;
    if (vRafRef.current !== null) return;
    vRafRef.current = requestAnimationFrame(() => {
      vRafRef.current = null;
      const pending = pendingVRef.current;
      pendingVRef.current = null;
      if (pending) setView(pending);
    });
  }, []);

  // An immediate commit (fit, zoom button, minimap jump, keyboard pan) must win
  // over a pan frame still waiting for its animation callback, otherwise the
  // queued value lands afterwards and reverts the user's action.
  const setV = useCallback((v: View) => {
    viewRef.current = v;
    pendingVRef.current = null;
    if (vRafRef.current !== null) {
      cancelAnimationFrame(vRafRef.current);
      vRafRef.current = null;
    }
    setView(v);
  }, []);

  useEffect(
    () => () => {
      if (vRafRef.current !== null) cancelAnimationFrame(vRafRef.current);
      vRafRef.current = null;
    },
    [],
  );

  return { view, viewRef, queueV, setV };
}

import { useEffect, useRef, useState, type RefObject } from 'react';
import { useIsolaStream } from './useIsolaStream';

const GAVE_UP = 'Connection lost after max reconnect attempts';

/**
 * Streams a session to someone who came by link: `query` carries the link's
 * token, and `sessionId` stays null until the link has been looked up.
 */
export function useLinkStream(
  canvasRef: RefObject<HTMLDivElement | null>,
  sessionId: string | null,
  query: string,
  viewOnly: boolean,
) {
  const isola = useIsolaStream();
  const isolaRef = useRef(isola);
  isolaRef.current = isola;
  const [connectGen, setConnectGen] = useState(0);

  useEffect(() => {
    const el = canvasRef.current;
    if (!sessionId || !el) return;
    const protocol = window.location.protocol === 'https:' ? 'wss' : 'ws';
    const base = `${protocol}://${window.location.host}/ws/${sessionId}?${query}`;
    isolaRef.current.connect(`${base}&channel=isola`, `${base}&channel=input`, el, viewOnly, undefined, sessionId);
    return () => isolaRef.current.disconnect();
  }, [canvasRef, sessionId, query, viewOnly, connectGen]);

  // The stream hook gives up after a few quick retries; someone with only a
  // link has no other recovery, so start over. The page's own polling ends this
  // once the link dies.
  const { error } = isola;
  useEffect(() => {
    if (!sessionId || error !== GAVE_UP) return;
    const t = setTimeout(() => setConnectGen((g) => g + 1), 3000);
    return () => clearTimeout(t);
  }, [sessionId, error]);

  return {
    ...isola,
    ended: error === 'Session is no longer available',
    /** What to tell the person while there is no picture; empty when all is well. */
    trouble: error && error !== GAVE_UP ? error : (isola.reconnecting || error) ? 'Reconnecting...' : '',
  };
}

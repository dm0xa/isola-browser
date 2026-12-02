import { useEffect, useState } from 'react';
import { elapsedSeconds } from '../../lib/captureFormat';

/**
 * Seconds since the recording started, ticking once a second while recording
 * (the capture hook only polls every 5 s). Null when not recording.
 */
export function useRecordingElapsed(recording: boolean, startedAt: string | number | null | undefined): number | null {
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    if (!recording) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [recording]);

  return recording ? elapsedSeconds(startedAt, now) : null;
}

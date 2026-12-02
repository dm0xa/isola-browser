import { useCallback, useEffect, useRef, useState } from 'react';

/**
 * A value that reverts to `idle` after `ms`. Setting a new value restarts the
 * timer, so only the latest one is ever cleared.
 */
export function useTransientValue<T>(idle: T, ms: number): [T, (value: T) => void] {
  const [value, setValue] = useState<T>(idle);
  const timerRef = useRef<number | null>(null);

  const clearTimer = useCallback(() => {
    if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    timerRef.current = null;
  }, []);

  const set = useCallback((next: T) => {
    setValue(next);
    clearTimer();
    timerRef.current = window.setTimeout(() => {
      timerRef.current = null;
      setValue(idle);
    }, ms);
  }, [clearTimer, idle, ms]);

  useEffect(() => clearTimer, [clearTimer]);

  return [value, set];
}

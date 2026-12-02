import { useCallback, useEffect, useRef, useState } from 'react';

const DISARM_AFTER_MS = 1800;

/**
 * Two-click confirmation. The first click arms the button; a second click while
 * it stays armed runs `action`. It disarms after a short delay or on a mouse
 * press anywhere outside the button.
 */
export function useArmedClick(action: () => void) {
  const [armed, setArmed] = useState(false);
  // Ref, not state: the second click of a double-click can arrive before the
  // re-render that would show the armed state.
  const armedRef = useRef(false);
  const buttonRef = useRef<HTMLButtonElement>(null);

  const disarm = useCallback(() => {
    armedRef.current = false;
    setArmed(false);
  }, []);

  useEffect(() => {
    if (!armed) return;
    const timer = setTimeout(disarm, DISARM_AFTER_MS);
    const onPointer = (e: MouseEvent) => {
      if (buttonRef.current && buttonRef.current.contains(e.target as Node)) return;
      disarm();
    };
    window.addEventListener('mousedown', onPointer, true);
    return () => {
      clearTimeout(timer);
      window.removeEventListener('mousedown', onPointer, true);
    };
  }, [armed, disarm]);

  const onClick = () => {
    if (!armedRef.current) {
      armedRef.current = true;
      setArmed(true);
      return;
    }
    disarm();
    action();
  };

  return { armed, buttonRef, onClick };
}

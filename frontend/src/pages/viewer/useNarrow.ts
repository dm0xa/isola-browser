import { useSyncExternalStore } from 'react';

// Tailwind's `sm` starts at 640px; below it the viewer uses the phone layout.
const QUERY = '(max-width: 639px)';

function subscribe(onChange: () => void) {
  const mql = window.matchMedia?.(QUERY);
  mql?.addEventListener('change', onChange);
  return () => mql?.removeEventListener('change', onChange);
}

/** True on a phone-width window. */
export function useNarrow(): boolean {
  return useSyncExternalStore(subscribe, () => window.matchMedia?.(QUERY).matches ?? false);
}

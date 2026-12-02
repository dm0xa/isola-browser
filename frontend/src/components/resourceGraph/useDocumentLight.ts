import { useEffect, useState } from 'react';

/**
 * Whether <html> carries Tailwind's `dark` class — the same signal as the
 * surrounding panel, so the canvas can never disagree with it.
 */
export function useDocumentLight(): boolean {
  const read = () => typeof document === 'undefined' || !document.documentElement.classList.contains('dark');
  const [docLight, setDocLight] = useState(read);
  useEffect(() => {
    const el = document.documentElement;
    const sync = () => setDocLight(!el.classList.contains('dark'));
    sync();
    const obs = new MutationObserver(sync);
    obs.observe(el, { attributes: true, attributeFilter: ['class'] });
    return () => obs.disconnect();
  }, []);
  return docLight;
}

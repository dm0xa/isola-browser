import { useEffect, useRef, useState, type RefObject } from 'react';

/**
 * Content size of `ref`'s element plus its viewport rect. The rect is stable
 * for the duration of a drag, so it is measured here instead of forcing a
 * synchronous layout on every pointer/wheel event.
 */
export function useElementSize(ref: RefObject<HTMLElement | null>, initial: { w: number; h: number }) {
  const [size, setSize] = useState(initial);
  const rectRef = useRef<DOMRect | null>(null);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => {
      rectRef.current = el.getBoundingClientRect();
    };
    measure();
    const ro = new ResizeObserver((entries) => {
      for (const e of entries) {
        const cr = e.contentRect;
        setSize({ w: cr.width, h: cr.height });
      }
      measure();
    });
    ro.observe(el);
    window.addEventListener('scroll', measure, { passive: true });
    window.addEventListener('resize', measure);
    return () => {
      ro.disconnect();
      window.removeEventListener('scroll', measure);
      window.removeEventListener('resize', measure);
    };
  }, [ref]);

  return { size, rectRef };
}

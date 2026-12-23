import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { useDock, usePinned } from './useDock';

afterEach(cleanup);

it('takes room on the side the panel is on and gives it back on close', () => {
  const onDock = vi.fn();
  const { rerender, unmount } = renderHook(
    ({ layout, size }: { layout: 'bottom' | 'side'; size: number }) => useDock(layout, size, onDock),
    { initialProps: { layout: 'bottom', size: 300 } as { layout: 'bottom' | 'side'; size: number } },
  );
  expect(onDock).toHaveBeenLastCalledWith({ right: 0, bottom: 300 });
  rerender({ layout: 'side', size: 420 });
  expect(onDock).toHaveBeenLastCalledWith({ right: 420, bottom: 0 });
  unmount();
  expect(onDock).toHaveBeenLastCalledWith({ right: 0, bottom: 0 });
});

it('gives the room back when the panel is unpinned', () => {
  const onDock = vi.fn();
  const { rerender } = renderHook(
    ({ layout }: { layout: 'bottom' | null }) => useDock(layout, 300, onDock),
    { initialProps: { layout: 'bottom' } as { layout: 'bottom' | null } },
  );
  rerender({ layout: null });
  expect(onDock).toHaveBeenLastCalledWith({ right: 0, bottom: 0 });
});

it('is pinned until told otherwise, and remembers it', () => {
  localStorage.clear();
  const first = renderHook(() => usePinned());
  expect(first.result.current[0]).toBe(true);
  act(() => first.result.current[1]());
  expect(renderHook(() => usePinned()).result.current[0]).toBe(false);
});

import { cleanup, renderHook } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { useDock } from './useDock';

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

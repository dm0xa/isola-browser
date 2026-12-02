import { act, cleanup, render } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const stream = {
  error: null as string | null,
  firstFrame: false,
  connected: false,
  reconnecting: false,
  audioMuted: true,
  connect: vi.fn(),
  disconnect: vi.fn(),
  setAudioMuted: vi.fn(),
};

vi.mock('../hooks/useIsolaStream', () => ({ useIsolaStream: () => stream }));

import SharePage from './SharePage';

function renderShare() {
  return render(
    <MemoryRouter initialEntries={['/share/tok']}>
      <Routes>
        <Route path="/share/:token" element={<SharePage />} />
      </Routes>
    </MemoryRouter>,
  );
}

beforeEach(() => {
  vi.useFakeTimers();
  stream.error = null;
  stream.connect.mockReset();
  stream.disconnect.mockReset();
  vi.stubGlobal('fetch', vi.fn(async () => new Response(
    JSON.stringify({ id: 'sid', status: 'running', expires_at: new Date(Date.now() + 600_000).toISOString() }),
    { status: 200 },
  )));
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('SharePage stream recovery', () => {
  it('reconnects after the stream hook gives up', async () => {
    const view = renderShare();
    await act(async () => { await vi.advanceTimersByTimeAsync(0); });
    expect(stream.connect).toHaveBeenCalledTimes(1);

    stream.error = 'Connection lost after max reconnect attempts';
    view.rerender(
      <MemoryRouter initialEntries={['/share/tok']}>
        <Routes>
          <Route path="/share/:token" element={<SharePage />} />
        </Routes>
      </MemoryRouter>,
    );
    await act(async () => { await vi.advanceTimersByTimeAsync(3000); });

    expect(stream.disconnect).toHaveBeenCalledTimes(1);
    expect(stream.connect).toHaveBeenCalledTimes(2);
  });

  it('does not retry an unsupported codec', async () => {
    const view = renderShare();
    await act(async () => { await vi.advanceTimersByTimeAsync(0); });
    stream.error = 'MSE not supported or codec unavailable';
    view.rerender(
      <MemoryRouter initialEntries={['/share/tok']}>
        <Routes>
          <Route path="/share/:token" element={<SharePage />} />
        </Routes>
      </MemoryRouter>,
    );
    await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
    expect(stream.connect).toHaveBeenCalledTimes(1);
    expect(view.getByText('MSE not supported or codec unavailable')).toBeTruthy();
  });
});

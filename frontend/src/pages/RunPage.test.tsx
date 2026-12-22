import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';

import RunPage from './RunPage';

// Node 26 exposes an undefined `localStorage` global unless started with
// --localstorage-file, which shadows jsdom's implementation. Both stores are
// stubbed with a minimal in-memory Storage so the page can read and write them.
function memoryStorage(): Storage {
  const map = new Map<string, string>();
  return {
    get length() {
      return map.size;
    },
    clear: () => map.clear(),
    getItem: (key: string) => (map.has(key) ? map.get(key)! : null),
    key: (index: number) => Array.from(map.keys())[index] ?? null,
    removeItem: (key: string) => {
      map.delete(key);
    },
    setItem: (key: string, value: string) => {
      map.set(key, String(value));
    },
  };
}

describe('RunPage launch request', () => {
  beforeEach(() => {
    vi.stubGlobal('sessionStorage', memoryStorage());
    vi.stubGlobal('localStorage', memoryStorage());
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('posts the picked resolution instead of one fitted to the window', async () => {
    // The warm pool only claims a container baked at exactly this resolution,
    // so the create request must carry the launcher's preset. Fitting it to the
    // window here (this one would come out 1824x1080) made every launch cold.
    Object.defineProperty(document.documentElement, 'clientWidth', { value: 1440, configurable: true });
    Object.defineProperty(window, 'innerHeight', { value: 900, configurable: true });
    sessionStorage.setItem(
      'isola_launch_config',
      JSON.stringify({ url: 'https://example.com', resolution: '1920x1080', browser_theme: 'dark' }),
    );

    const bodies: string[] = [];
    vi.stubGlobal(
      'fetch',
      vi.fn(async (_input: unknown, init?: { body?: string }) => {
        if (init?.body) bodies.push(init.body);
        return { ok: true, status: 200, json: async () => ({ id: 'sess-1', session_token: 'tok' }) };
      }),
    );

    render(
      <MemoryRouter initialEntries={['/run?url=https%3A%2F%2Fexample.com']}>
        <Routes>
          <Route path="/run" element={<RunPage />} />
          <Route path="/session/:id" element={<div />} />
        </Routes>
      </MemoryRouter>,
    );

    await waitFor(() => expect(bodies.length).toBeGreaterThan(0));
    const body = JSON.parse(bodies[0]) as { resolution?: string };
    expect(body.resolution).toBe('1920x1080');
  });

  const launchWith = async (config: Record<string, unknown>) => {
    sessionStorage.setItem(
      'isola_launch_config',
      JSON.stringify({ url: 'https://example.com', browser_theme: 'dark', ...config }),
    );
    const bodies: string[] = [];
    vi.stubGlobal(
      'fetch',
      vi.fn(async (_input: unknown, init?: { body?: string }) => {
        if (init?.body) bodies.push(init.body);
        return { ok: true, status: 200, json: async () => ({ id: 'sess-1', session_token: 'tok' }) };
      }),
    );

    render(
      <MemoryRouter initialEntries={['/run?url=https%3A%2F%2Fexample.com']}>
        <Routes>
          <Route path="/run" element={<RunPage />} />
          <Route path="/session/:id" element={<div />} />
        </Routes>
      </MemoryRouter>,
    );

    await waitFor(() => expect(bodies.length).toBeGreaterThan(0));
    return JSON.parse(bodies[0]) as { timezone?: string; locale?: string };
  };

  it('carries the declared timezone and locale in the create payload', async () => {
    const body = await launchWith({ timezone: 'Europe/Stockholm', locale: 'sv-SE' });

    expect(body.timezone).toBe('Europe/Stockholm');
    expect(body.locale).toBe('sv-SE');
  });

  it('omits timezone and locale when they are empty', async () => {
    const body = await launchWith({ timezone: '', locale: '' });

    expect(body).not.toHaveProperty('timezone');
    expect(body).not.toHaveProperty('locale');
  });

  function Home() {
    return <div data-testid="home">{useLocation().search}</div>;
  }

  const renderFailing = (fetchMock: ReturnType<typeof vi.fn>) => {
    sessionStorage.setItem('isola_launch_config', JSON.stringify({ url: 'https://example.com', resolution: '1280x720' }));
    vi.stubGlobal('fetch', fetchMock);
    render(
      <MemoryRouter initialEntries={['/run?url=https%3A%2F%2Fexample.com']}>
        <Routes>
          <Route path="/" element={<Home />} />
          <Route path="/run" element={<RunPage />} />
          <Route path="/session/:id" element={<div data-testid="viewer" />} />
        </Routes>
      </MemoryRouter>,
    );
  };
  const failure = { ok: false, status: 500, json: async () => ({ error: { code: 'x', message: 'Docker is down' } }) };

  it('retries a failed launch in place with the same settings', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(failure)
      .mockResolvedValue({ ok: true, status: 200, json: async () => ({ id: 'sess-1' }) });
    renderFailing(fetchMock);

    fireEvent.click(await screen.findByRole('button', { name: 'Try again' }));

    await screen.findByTestId('viewer');
    expect(JSON.parse(fetchMock.mock.calls[1][1].body).resolution).toBe('1280x720');
  });

  it('keeps the address when going back after a failure', async () => {
    renderFailing(vi.fn().mockResolvedValue(failure));
    fireEvent.click(await screen.findByRole('button', { name: 'Edit address' }));
    expect(new URLSearchParams(screen.getByTestId('home').textContent!).get('q')).toBe('https://example.com');
  });
});

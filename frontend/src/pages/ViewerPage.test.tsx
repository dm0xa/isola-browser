import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const stream = {
  error: null as string | null,
  firstFrame: true,
  connected: false,
  reconnecting: false,
  remoteClipboard: '',
  audioMuted: true,
  audioActive: false,
  browserTabs: [],
  metrics: { netQuality: 'good', rttMs: null, recentFps: 0, playoutLagMs: 0 },
  connect: vi.fn(() => { stream.connected = true; }),
  disconnect: vi.fn(),
  setAudioMuted: vi.fn(),
  setTabBarHost: vi.fn(),
  setScreenshotHandler: vi.fn(),
  recoverRenderer: vi.fn(),
};
vi.mock('../hooks/useIsolaStream', () => ({ useIsolaStream: () => stream, onIsolaInsetsChange: () => () => {} }));

import { ThemeProvider } from '../lib/ThemeContext';
import { api } from '../lib/api';
import ViewerPage from './ViewerPage';

let session: Record<string, unknown>;

function Home() {
  return <div data-testid="home">{useLocation().search}</div>;
}

function renderViewer() {
  return render(
    <MemoryRouter initialEntries={['/session/abc']}>
      <ThemeProvider>
        <Routes>
          <Route path="/" element={<Home />} />
          <Route path="/session/:id" element={<ViewerPage />} />
        </Routes>
      </ThemeProvider>
    </MemoryRouter>,
  );
}

async function chooseFromMenu(name: string) {
  fireEvent.click(screen.getByRole('button', { name: 'Session actions' }));
  const row = await screen.findByRole('menuitem', { name });
  await waitFor(() => expect(row).toBeEnabled());
  fireEvent.click(row);
}

beforeEach(() => {
  stream.connected = false;
  const store = new Map<string, string>([['isola_session_token:abc', 'tok']]);
  const storage = {
    getItem: (k: string) => store.get(k) ?? null,
    setItem: (k: string, v: string) => { store.set(k, v); },
    removeItem: (k: string) => { store.delete(k); },
  };
  vi.stubGlobal('sessionStorage', storage);
  vi.stubGlobal('localStorage', storage);
  session = {
    id: 'abc', status: 'running', session_token: 'tok', target_url: 'https://example.com',
    expires_at: new Date(Date.now() + 600_000).toISOString(),
  };
  vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 404 })));
  vi.spyOn(api, 'get').mockImplementation(async () => ({ data: session }));
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  Reflect.deleteProperty(navigator, 'clipboard');
});

const refuse = (message: string) => ({ response: { status: 429, data: { error: { code: 'x', message } } } });

describe('ViewerPage feedback', () => {
  it('confirms a copied share link in the toolbar', async () => {
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    vi.spyOn(api, 'post').mockResolvedValue({ data: { share_url: 'http://host/share/1' } });
    renderViewer();
    await chooseFromMenu('Copy share link');
    expect(await screen.findByText('Share link copied')).toBeTruthy();
    expect(writeText).toHaveBeenCalledWith('http://host/share/1');
  });

  it('shows the link when the browser refuses to copy it', async () => {
    vi.spyOn(api, 'post').mockResolvedValue({ data: { share_url: 'http://host/share/1' } });
    renderViewer();
    await chooseFromMenu('Copy share link');
    expect(await screen.findByRole('textbox', { name: 'Share link' })).toHaveValue('http://host/share/1');
  });

  it('reports a failed share', async () => {
    vi.spyOn(api, 'post').mockRejectedValue(refuse('Too many share links'));
    renderViewer();
    await chooseFromMenu('Copy share link');
    expect(await screen.findByRole('alert')).toHaveTextContent('Too many share links');
  });

  it('reports a failed restart and keeps the session', async () => {
    vi.spyOn(api, 'post').mockRejectedValue(refuse('All slots are in use'));
    const del = vi.spyOn(api, 'delete').mockResolvedValue({});
    renderViewer();
    await waitFor(() => expect(api.get).toHaveBeenCalled());
    await chooseFromMenu('Restart session');
    expect(await screen.findByRole('alert')).toHaveTextContent('All slots are in use');
    expect(del).not.toHaveBeenCalled();
  });

  it('explains an expired session on the landing page', async () => {
    session.expires_at = new Date(Date.now() - 1000).toISOString();
    renderViewer();
    const params = new URLSearchParams((await screen.findByTestId('home')).textContent!);
    expect(params.get('error')).toBe('session_expired');
    expect(params.get('q')).toBe('https://example.com');
  });

  it('carries the address from an ended session to a new one', async () => {
    session.status = 'terminated';
    renderViewer();
    const link = await screen.findByRole('link', { name: /New session/ });
    expect(link.getAttribute('href')).toBe('/?q=https%3A%2F%2Fexample.com');
  });
});

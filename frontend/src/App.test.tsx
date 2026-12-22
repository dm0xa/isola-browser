import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import App from './App';
import { api } from './lib/api';
import { beginLaunch, endLaunch } from './lib/launchProgress';

vi.mock('./pages/LandingPage', () => ({ default: () => <div data-testid="home" /> }));
vi.mock('./pages/ViewerPage', () => ({ default: () => <div data-testid="viewer" /> }));

const renderAt = (path: string) =>
  render(<MemoryRouter initialEntries={[path]}><App /></MemoryRouter>);

beforeEach(() => {
  const store = new Map<string, string>([['isola_session_token:abc', 'tok']]);
  const storage = {
    getItem: (k: string) => store.get(k) ?? null,
    setItem: (k: string, v: string) => { store.set(k, v); },
    removeItem: (k: string) => { store.delete(k); },
  };
  vi.stubGlobal('sessionStorage', storage);
  vi.stubGlobal('localStorage', storage);
});

afterEach(() => {
  act(() => endLaunch());
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('launch overlay', () => {
  it('cancels a launch and ends the session it created', async () => {
    const del = vi.spyOn(api, 'delete').mockResolvedValue({});
    act(() => beginLaunch());
    renderAt('/session/abc');
    await screen.findByTestId('viewer');

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));

    expect(await screen.findByTestId('home')).toBeTruthy();
    expect(del).toHaveBeenCalledWith('/api/sessions/abc', { headers: { 'X-Session-Token': 'tok' } });
    expect(sessionStorage.getItem('isola_session_token:abc')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull();
  });

  it('counts the seconds once a launch is no longer quick', () => {
    vi.useFakeTimers();
    act(() => beginLaunch());
    renderAt('/');
    expect(screen.queryByText('5s')).toBeNull();
    act(() => { vi.advanceTimersByTime(5000); });
    expect(screen.getByText('5s')).toBeTruthy();
  });
});

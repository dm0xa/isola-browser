import { StrictMode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom';

import LandingPage from './LandingPage';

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

// The landing page probes /api/config on mount (and on a 4s interval); it only
// reads ok/status, so a plain stub object keeps the test free of jsdom's
// Response support.
function stubBackend() {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({ ok: true, status: 200, json: async () => ({}) })),
  );
}

function LocationProbe() {
  const { search } = useLocation();
  return <div data-testid="location">{search}</div>;
}

function RunTarget() {
  const { search } = useLocation();
  return <div data-testid="run">{search}</div>;
}

function renderAt(entry: string, { strict = false }: { strict?: boolean } = {}) {
  const tree = (
    <MemoryRouter initialEntries={[entry]}>
      <Routes>
        <Route
          path="/"
          element={
            <>
              <LandingPage />
              <LocationProbe />
            </>
          }
        />
        <Route path="/run" element={<RunTarget />} />
      </Routes>
    </MemoryRouter>
  );
  return render(strict ? <StrictMode>{tree}</StrictMode> : tree);
}

const addressBox = () => screen.getByRole('textbox', { name: 'Search or enter address' });

const storedLaunchConfig = () => {
  const raw = sessionStorage.getItem('isola_launch_config');
  return raw ? (JSON.parse(raw) as { url?: string; timezone?: string; locale?: string; tor_enabled?: boolean }) : null;
};

beforeEach(() => {
  vi.stubGlobal('localStorage', memoryStorage());
  vi.stubGlobal('sessionStorage', memoryStorage());
  stubBackend();
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('?q= deep link', () => {
  it('prefills the address box instead of launching', () => {
    renderAt('/?q=example.com');

    expect(addressBox()).toHaveValue('example.com');
    expect(screen.queryByTestId('run')).toBeNull();
    expect(storedLaunchConfig()).toBeNull();
  });

  it('strips the consumed params so a reload does not re-prefill', () => {
    renderAt('/?q=example.com');

    expect(screen.getByTestId('location')).toHaveTextContent(/^$/);
    expect(addressBox()).toHaveValue('example.com');
  });

  it('launches immediately with autorun=1, normalising a bare hostname', async () => {
    renderAt('/?q=example.com&autorun=1');

    // Decode the way RunPage reads it: that is the URL the sandbox opens.
    const runSearch = (await screen.findByTestId('run')).textContent || '';
    expect(new URLSearchParams(runSearch).get('url')).toBe('https://example.com');
    expect(storedLaunchConfig()?.url).toBe('https://example.com');
  });

  it('turns plain text into a search when autorun=1', async () => {
    renderAt('/?q=isola+browser&autorun=1');

    const runSearch = (await screen.findByTestId('run')).textContent || '';
    expect(new URLSearchParams(runSearch).get('url')).toBe(
      'https://duckduckgo.com/?q=isola%20browser',
    );
    expect(storedLaunchConfig()?.url).toBe('https://duckduckgo.com/?q=isola%20browser');
  });

  it('does not launch twice under StrictMode', async () => {
    const setItem = vi.spyOn(sessionStorage, 'setItem');

    renderAt('/?q=example.com&autorun=1', { strict: true });
    await screen.findByTestId('run');

    const launches = setItem.mock.calls.filter(([key]) => key === 'isola_launch_config');
    expect(launches).toHaveLength(1);
  });

  it('ignores a blank q and still consumes the params', () => {
    renderAt('/?q=%20&autorun=1');

    expect(addressBox()).toHaveValue('');
    expect(screen.queryByTestId('run')).toBeNull();
    expect(screen.getByTestId('location')).toHaveTextContent(/^$/);
  });
});

describe('launch identity', () => {
  const languageSetting = () => screen.getByTitle('The language and time zone that pages see');

  const launch = async () => {
    fireEvent.change(addressBox(), { target: { value: 'example.com' } });
    fireEvent.click(screen.getByText('Open →'));
    await screen.findByTestId('run');
  };

  it('unfolds language and time zone under the settings line', () => {
    renderAt('/');
    expect(languageSetting()).toHaveAttribute('aria-expanded', 'false');
    expect(languageSetting()).toHaveTextContent('Random language');
    expect(screen.queryByLabelText('Language')).toBeNull();

    fireEvent.click(languageSetting());
    expect(languageSetting()).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByLabelText('Language')).toBeInTheDocument();
    expect(screen.getByLabelText('Time zone')).toBeInTheDocument();

    fireEvent.click(languageSetting());
    expect(screen.queryByLabelText('Language')).toBeNull();
  });

  it('puts Tor last on the line and remembers it', async () => {
    renderAt('/');
    const line = screen.getByRole('group', { name: 'Settings for the next session' });
    const tor = screen.getByRole('switch', { name: 'Tor' });
    expect(line.lastElementChild).toBe(tor);
    expect(tor).toHaveTextContent('Tor off');

    fireEvent.click(tor);
    expect(tor).toHaveAttribute('aria-checked', 'true');
    expect(tor).toHaveTextContent('Tor on');
    await launch();
    expect(storedLaunchConfig()?.tor_enabled).toBe(true);
  });

  it('rolls one coherent pair per launch by default', async () => {
    vi.spyOn(Math, 'random').mockReturnValue(0);
    renderAt('/');
    await launch();

    const config = storedLaunchConfig();
    expect(config?.locale).toBe('sv-SE');
    expect(config?.timezone).toBe('Europe/Stockholm');
  });

  it('carries a pinned timezone and locale', async () => {
    renderAt('/');
    fireEvent.click(languageSetting());
    fireEvent.change(screen.getByLabelText('Time zone'), { target: { value: 'Asia/Tokyo' } });
    fireEvent.change(screen.getByLabelText('Language'), { target: { value: 'ja-JP' } });
    await launch();

    const config = storedLaunchConfig();
    expect(config?.timezone).toBe('Asia/Tokyo');
    expect(config?.locale).toBe('ja-JP');
  });

  it('pairs a pinned locale with its canonical zone', async () => {
    renderAt('/');
    fireEvent.click(languageSetting());
    fireEvent.change(screen.getByLabelText('Language'), { target: { value: 'fr-FR' } });
    await launch();

    const config = storedLaunchConfig();
    expect(config?.locale).toBe('fr-FR');
    expect(config?.timezone).toBe('Europe/Paris');
  });

  it('keeps a value stored by an older build selectable', async () => {
    localStorage.setItem('isola_locale', 'xx-YY');
    renderAt('/');
    fireEvent.click(languageSetting());

    expect(screen.getByRole('option', { name: 'xx-YY (custom)' })).toBeInTheDocument();
    await launch();
    expect(storedLaunchConfig()?.locale).toBe('xx-YY');
  });

  it('names the choice on the settings line', () => {
    localStorage.setItem('isola_locale', 'fr-FR');
    renderAt('/');
    expect(languageSetting()).toHaveTextContent('French');
  });
});

describe('LandingPage after an expired session', () => {
  it('says why the user is back and keeps their address', async () => {
    renderAt('/?error=session_expired&q=https%3A%2F%2Fexample.com');
    expect(await screen.findByRole('alert')).toHaveTextContent('Session time ran out');
    expect(addressBox()).toHaveValue('https://example.com');
  });
});

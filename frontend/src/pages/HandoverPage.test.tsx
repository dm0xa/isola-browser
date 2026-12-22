import { act, cleanup, fireEvent, render } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const stream = {
  error: null as string | null,
  firstFrame: true,
  connected: true,
  reconnecting: false,
  browserTabs: [{ id: 1, url: 'https://shop.test/login', title: 'Login', active: true }],
  connect: vi.fn(),
  disconnect: vi.fn(),
};
const chime = vi.fn();
const copy = vi.fn(async () => true);

vi.mock('../hooks/useIsolaStream', () => ({ useIsolaStream: () => stream }));
vi.mock('../lib/chime', () => ({ playChime: () => chime() }));
vi.mock('../lib/clipboard', () => ({ copyToClipboard: (text: string) => (copy as (t: string) => Promise<boolean>)(text) }));

import HandoverPage from './HandoverPage';

type Call = { url: string; method: string; key: string; body?: string };

/** A server whose held request is answered by push(). */
const server = {
  calls: [] as Call[],
  claim: { status: 200, body: {} as object },
  finish: 200,
  held: null as ((r: Response) => void) | null,
  state(over: object = {}) {
    return { id: 'sid', instruction: 'Solve the captcha', check: true, status: 'waiting', rev: 1, version: '1-waiting', ...over };
  },
  async push(over: object, status = 200) {
    await act(async () => { this.held?.(new Response(JSON.stringify(this.state(over)), { status })); });
  },
};

async function renderPage() {
  const view = render(
    <MemoryRouter initialEntries={['/handover/tok']}>
      <Routes><Route path="/handover/:token" element={<HandoverPage />} /></Routes>
    </MemoryRouter>,
  );
  await act(async () => {});
  return view;
}

beforeEach(() => {
  const stored = new Map<string, string>();
  vi.stubGlobal('localStorage', { getItem: (k: string) => stored.get(k) ?? null, setItem: (k: string, v: string) => stored.set(k, v) });
  for (const f of [stream.connect, stream.disconnect, chime, copy]) f.mockClear();
  Object.assign(server, { calls: [], claim: { status: 200, body: server.state() }, finish: 200, held: null });
  vi.stubGlobal('fetch', vi.fn((url: string, init: RequestInit = {}) => {
    const headers = init.headers as Record<string, string>;
    server.calls.push({ url, method: init.method ?? 'GET', key: headers['X-Handover-Key'], body: init.body as string });
    if (url.endsWith('/claim')) return Promise.resolve(new Response(JSON.stringify(server.claim.body), { status: server.claim.status }));
    if (init.method === 'POST') return Promise.resolve(new Response('{}', { status: server.finish }));
    return new Promise<Response>((resolve) => { server.held = resolve; });
  }));
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe('HandoverPage', () => {
  it('claims the link, shows the request and connects with control', async () => {
    const view = await renderPage();
    expect(view.getByText('Solve the captcha')).toBeTruthy();
    expect(view.getByText('shop.test')).toBeTruthy();
    expect(view.getByText(/Don't enter passwords/)).toBeTruthy();
    const [claim, held] = server.calls;
    expect(claim.url).toBe('/api/handover/tok/claim');
    expect(claim.key).toMatch(/^[0-9a-f]{32}$/);
    expect(held).toMatchObject({ url: '/api/handover/tok?version=1-waiting', key: claim.key });
    expect(stream.connect).toHaveBeenCalledTimes(1);
    const [streamUrl, inputUrl, , viewOnly] = stream.connect.mock.calls[0];
    expect(streamUrl).toContain(`/ws/sid?handover_token=${claim.key}&request=1&channel=isola`);
    expect(inputUrl).toContain('&channel=input');
    expect(viewOnly).toBe(false);
  });

  it('keeps its key over a reload', async () => {
    (await renderPage()).unmount();
    await renderPage();
    const keys = server.calls.map((c) => c.key);
    expect(new Set(keys).size).toBe(1);
  });

  it('leaves out the password warning for a sign-in', async () => {
    server.claim.body = server.state({ check: false });
    const view = await renderPage();
    expect(view.queryByText(/Don't enter passwords/)).toBeNull();
  });

  it.each([['Done', 'done', /has the browser back/], ["Can't do it", 'failed', /has been told/]])(
    'gives the browser back with %s', async (button, status, message) => {
      const view = await renderPage();
      await act(async () => { fireEvent.click(view.getByText(button)); });
      const sent = server.calls.at(-1)!;
      expect(sent).toMatchObject({ url: '/api/handover/tok', method: 'POST', key: server.calls[0].key });
      expect(JSON.parse(sent.body!)).toEqual({ status });
      expect(view.getByText(message)).toBeTruthy();
      expect(stream.disconnect).toHaveBeenCalled();
    },
  );

  it('shows the next request with a sound and a new connection', async () => {
    const view = await renderPage();
    await act(async () => { fireEvent.click(view.getByText('Done')); });
    await server.push({ status: 'done', version: '1-done' });
    expect(chime).toHaveBeenCalledTimes(1);
    await server.push({ instruction: 'Another captcha', rev: 2, version: '2-waiting' });
    expect(view.getByText('Another captcha')).toBeTruthy();
    expect(chime).toHaveBeenCalledTimes(2);
    expect(stream.connect.mock.calls.at(-1)![0]).toContain('&request=2');
    expect(server.calls.at(-1)!.url).toContain('version=2-waiting');
  });

  it('offers the sentence that wakes a stopped agent', async () => {
    const view = await renderPage();
    await server.push({ status: 'done', agent_stalled: true, version: '1-done-true' });
    await act(async () => { fireEvent.click(view.getByText('Copy')); });
    expect(copy).toHaveBeenCalledWith('I solved the captcha. Carry on in the same isola session.');
    expect(view.getByText('Copied')).toBeTruthy();
  });

  it('says why typing does nothing in a password field', async () => {
    const view = await renderPage();
    await act(async () => { window.dispatchEvent(new CustomEvent('isola-input-refused')); });
    expect(view.getByRole('status').textContent).toMatch(/password/);
  });

  it('keeps the page when the answer does not go through', async () => {
    const view = await renderPage();
    server.finish = 500;
    await act(async () => { fireEvent.click(view.getByText('Done')); });
    expect(view.getByRole('alert').textContent).toMatch(/Try again/);
    expect(view.getByText('Done')).toBeTruthy();
  });

  it.each([[404, /no longer works/], [409, /open in another browser/], [410, /session has ended/]])(
    'explains a link that answers %d', async (status, message) => {
      server.claim = { status, body: {} };
      const view = await renderPage();
      expect(view.getByText(message)).toBeTruthy();
      expect(stream.connect).not.toHaveBeenCalled();
    },
  );
});

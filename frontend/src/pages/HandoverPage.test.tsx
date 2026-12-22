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

vi.mock('../hooks/useIsolaStream', () => ({ useIsolaStream: () => stream }));

import HandoverPage from './HandoverPage';

const open = () => new Response(JSON.stringify({ id: 'sid', instruction: 'Sign in to the shop' }), { status: 200 });
const fetchMock = vi.fn();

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
  stream.connect.mockReset();
  stream.disconnect.mockReset();
  fetchMock.mockReset().mockImplementation(async () => open());
  vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe('HandoverPage', () => {
  it('shows the request and the site, and connects with control', async () => {
    const view = await renderPage();
    expect(view.getByText('Sign in to the shop')).toBeTruthy();
    expect(view.getByText('shop.test')).toBeTruthy();
    expect(stream.connect).toHaveBeenCalledTimes(1);
    const [streamUrl, inputUrl, , viewOnly] = stream.connect.mock.calls[0];
    expect(streamUrl).toContain('/ws/sid?handover_token=tok&channel=isola');
    expect(inputUrl).toContain('/ws/sid?handover_token=tok&channel=input');
    expect(viewOnly).toBe(false);
  });

  it.each([['Done', 'done', /has the browser back/], ["Can't do it", 'failed', /has been told/]])(
    'gives the browser back with %s', async (button, status, message) => {
      const view = await renderPage();
      fetchMock.mockImplementation(async () => new Response('{}', { status: 200 }));
      await act(async () => { fireEvent.click(view.getByText(button)); });
      const [url, init] = fetchMock.mock.calls.at(-1)!;
      expect(url).toBe('/api/handover/tok');
      expect(JSON.parse(init.body)).toEqual({ status });
      expect(view.getByText(message)).toBeTruthy();
      expect(stream.disconnect).toHaveBeenCalled();
    },
  );

  it('keeps the page when the answer does not go through', async () => {
    const view = await renderPage();
    fetchMock.mockImplementation(async () => new Response('{}', { status: 500 }));
    await act(async () => { fireEvent.click(view.getByText('Done')); });
    expect(view.getByRole('alert').textContent).toMatch(/Try again/);
    expect(view.getByText('Done')).toBeTruthy();
  });

  it('says so when the link is finished', async () => {
    fetchMock.mockImplementation(async () => new Response('{}', { status: 404 }));
    const view = await renderPage();
    expect(view.getByText(/no longer valid/)).toBeTruthy();
    expect(stream.connect).not.toHaveBeenCalled();
  });
});

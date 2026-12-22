import { afterEach, describe, expect, it, vi } from 'vitest';
import { saveScreenshot } from './screenshot';

function answer(res: Response) {
  const fetchMock = vi.fn(async () => res);
  vi.stubGlobal('fetch', fetchMock);
  URL.createObjectURL = vi.fn(() => 'blob:x');
  URL.revokeObjectURL = vi.fn();
  const names: string[] = [];
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function click(this: HTMLAnchorElement) { names.push(this.download); });
  return { fetchMock, names };
}

afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });

describe('saveScreenshot', () => {
  it('downloads the visible part', async () => {
    const { fetchMock, names } = answer(new Response('PNG'));
    expect(await saveScreenshot('s1', 'tok', false)).toEqual({ text: 'Screenshot saved', partial: false });
    expect(fetchMock).toHaveBeenCalledWith('/api/sessions/s1/screenshot.png', { headers: { 'X-Session-Token': 'tok' } });
    expect(names).toHaveLength(1);
    expect(names[0]).toMatch(/^isola-screenshot-.*\.png$/);
  });

  it('says when the whole page is not all there', async () => {
    const { fetchMock } = answer(new Response('PNG', { headers: { 'X-Isola-Screenshot-Note': 'inner_scroll' } }));
    const got = await saveScreenshot('s1', 'tok', true);
    expect(got.partial).toBe(true);
    expect(got.text).toContain('scrolls inside a panel');
    expect(fetchMock).toHaveBeenCalledWith('/api/sessions/s1/screenshot.png?full_page=1', expect.anything());
  });

  it('downloads nothing on an error and passes the reason on', async () => {
    const { names } = answer(new Response(JSON.stringify({ error: { code: 'screenshot_failed', message: 'no picture' } }), { status: 502 }));
    await expect(saveScreenshot('s1', 'tok', false)).rejects.toThrow('no picture');
    expect(names).toEqual([]);
  });
});

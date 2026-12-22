import { apiErrorMessage } from './apiError';

const NOTES: Record<string, string> = {
  cut: 'Saved the first 20,000 pixels of a very long page',
  inner_scroll: 'This page scrolls inside a panel, so only the visible part was saved',
};

/**
 * Downloads a PNG of the session's active tab and says what was saved: the
 * visible part, or the whole page. `partial` marks a whole page that is not all
 * there.
 */
export async function saveScreenshot(
  id: string,
  token: string,
  wholePage: boolean,
): Promise<{ text: string; partial: boolean }> {
  const res = await fetch(`/api/sessions/${id}/screenshot.png${wholePage ? '?full_page=1' : ''}`, {
    headers: { 'X-Session-Token': token },
  });
  if (!res.ok) throw new Error(apiErrorMessage(await res.json().catch(() => null), res.status));
  const picture = await res.blob();
  const a = document.createElement('a');
  a.href = URL.createObjectURL(picture);
  const stamp = new Date().toISOString().slice(0, 19).replace(/[:T]/g, '-');
  a.download = `isola-${wholePage ? 'page' : 'screenshot'}-${stamp}.png`;
  document.body.appendChild(a);
  a.click();
  a.remove();
  window.setTimeout(() => URL.revokeObjectURL(a.href), 10_000);
  const note = NOTES[res.headers.get('X-Isola-Screenshot-Note') ?? ''];
  return { text: note ?? (wholePage ? 'Whole page saved' : 'Screenshot saved'), partial: note !== undefined };
}

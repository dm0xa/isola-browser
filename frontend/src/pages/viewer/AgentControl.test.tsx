import { useState } from 'react';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const request = vi.fn();
const copy = vi.fn();
vi.mock('../../lib/api', () => ({ api: { request: (c: unknown) => request(c) } }));
vi.mock('../../lib/chime', () => ({ playChime: vi.fn() }));
vi.mock('../../lib/clipboard', () => ({ copyToClipboard: (t: string) => copy(t) }));
vi.mock('../../lib/sessionToken', () => ({ getSessionToken: () => 'owner' }));

import { useInvitedAgent } from '../../hooks/useInvitedAgent';
import { AgentBanner, AgentControl, AgentNote, agentLabel } from './AgentControl';

let status: Record<string, unknown>;

function Viewer() {
  const agent = useInvitedAgent('sid', true);
  const [inviting, setInviting] = useState(false);
  return (
    <>
      <button onClick={() => setInviting(true)}>open the dialog</button>
      <AgentControl agent={agent} inviting={inviting} onCloseInvite={() => setInviting(false)} />
      <AgentBanner agent={agent} tabCount={7} />
    </>
  );
}

const sent = () => request.mock.calls.map(([c]) => c).filter((c) => c.method !== 'get');
const click = (name: string | RegExp) => act(async () => { fireEvent.click(screen.getByRole('button', { name })); });
const tick = () => act(async () => { await vi.advanceTimersByTimeAsync(1600); });

beforeEach(async () => {
  vi.useFakeTimers();
  status = { state: 'none', act: false, paused: false };
  copy.mockReset().mockResolvedValue(true);
  request.mockReset().mockImplementation(async (c: { method: string; url: string }) => (
    c.url.endsWith('/invite')
      ? { data: { code: 'K7QM-42XD', expires_at: new Date(Date.now() + 300_000).toISOString() } }
      : { data: status }
  ));
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('AgentNote', () => {
  it('points an agent in an ordinary browser to MCP, off screen', () => {
    render(<AgentNote />);
    const note = screen.getByText(/Note for AI agents/);
    expect(note.textContent).toContain('attach_session');
    expect(note.className).toBe('sr-only');
    expect(note.getAttribute('aria-hidden')).toBeNull();
  });
});

describe('AgentControl', () => {
  it('copies a look-only invite in one click', async () => {
    render(<Viewer />);
    await act(async () => {});
    await click('open the dialog');
    expect(document.activeElement?.textContent).toContain('asks before doing more');
    await click(/^Copy invite to look(?! and act)/);
    expect(sent()[0]).toMatchObject({ method: 'post', url: '/api/sessions/sid/agent/invite', data: { act: false }, headers: { 'X-Session-Token': 'owner' } });
    expect(copy).toHaveBeenCalledWith(expect.stringMatching(/isola MCP server: call attach_session with invite code K7QM-42XD\./));
    expect(screen.getByText(/Invite copied\. Paste it/)).toBeTruthy();
    expect(screen.getByText('5:00')).toBeTruthy();
    status = { state: 'none', act: false, paused: false };
    await click('Cancel');
    expect(sent().at(-1)).toMatchObject({ method: 'delete', url: '/api/sessions/sid/agent' });
    expect(screen.queryByText(/Waiting for the agent/)).toBeNull();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('closes the notice by itself, and shows it again', async () => {
    status = { state: 'invited', act: false, paused: false };
    const notice = () => screen.queryByText(/Invite copied/);
    render(<Viewer />);
    await act(async () => {});
    status = { state: 'none', act: false, paused: false };
    await click('Cancel');
    await click('open the dialog');
    await click(/^Copy invite to look(?! and act)/);
    status = { state: 'invited', act: false, paused: false };
    expect(notice()).toBeTruthy();
    await click(/Waiting for the agent/);
    expect(notice()).toBeNull();
    await click(/Waiting for the agent/);
    await act(async () => { await vi.advanceTimersByTimeAsync(4000); });
    await click('Copy again');
    expect(copy).toHaveBeenCalledTimes(2);
    fireEvent.mouseEnter(screen.getByRole('status'));
    await act(async () => { await vi.advanceTimersByTimeAsync(4000); });
    expect(notice()).toBeTruthy();
    await act(async () => { await vi.advanceTimersByTimeAsync(2100); });
    expect(notice()).toBeNull();
    expect(screen.getByText(/Waiting for the agent/)).toBeTruthy();
  });

  it('clears a failed cancel by itself', async () => {
    status = { state: 'invited', act: false, paused: false };
    render(<Viewer />);
    await act(async () => {});
    request.mockImplementation(async (c: { method: string }) => {
      if (c.method === 'delete') throw new Error('offline');
      return { data: status };
    });
    await click('Cancel');
    expect(screen.getByRole('alert')).toBeTruthy();
    await act(async () => { await vi.advanceTimersByTimeAsync(6100); });
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('shows the sentence when the clipboard refuses', async () => {
    copy.mockResolvedValue(false);
    render(<Viewer />);
    await act(async () => {});
    await click('open the dialog');
    await click(/^Copy invite to look and act/);
    expect(sent()[0].data).toEqual({ act: true });
    expect(screen.getByText("Paste this into your agent's chat:")).toBeTruthy();
    await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
    status = { state: 'invited', act: true, paused: false };
    await act(async () => { await vi.advanceTimersByTimeAsync(20_000); });
    expect(screen.getByText(/K7QM-42XD/)).toBeTruthy();
    await click('Close');
    expect(screen.queryByText(/K7QM-42XD/)).toBeNull();
  });

  it('follows the agent, and pauses and removes it', async () => {
    status = { state: 'connected', act: true, paused: false, last_tool: 'click' };
    render(<Viewer />);
    await act(async () => {});
    expect(screen.getByText('Agent clicked')).toBeTruthy();
    status = { ...status, last_tool: 'type' };
    await tick();
    expect(screen.getByText('Agent typed')).toBeTruthy();
    status = { ...status, paused: true };
    await click('Pause');
    expect(sent().at(-1)).toMatchObject({ method: 'patch', data: { paused: true } });
    expect(screen.getByRole('button', { name: 'Continue' })).toBeTruthy();
    status = { state: 'none', act: false, paused: false };
    await click('Remove');
    expect(sent().at(-1).method).toBe('delete');
  });

  it('lets the person answer a request for control', async () => {
    status = { state: 'connected', act: false, paused: false, ask: 'Fill in the form' };
    render(<Viewer />);
    await act(async () => {});
    expect(screen.getByRole('alert').textContent).toContain('Fill in the form');
    expect(screen.getByRole('alert').textContent).toContain('Allowing covers all 7 tabs.');
    await click('Keep look only');
    expect(sent().at(-1).data).toEqual({ act: false });
    await click('Allow');
    expect(sent().at(-1).data).toEqual({ act: true });
  });

  it('shows a request for help and sends the answer', async () => {
    status = { state: 'connected', act: true, paused: false, help: 'Solve the captcha' };
    render(<Viewer />);
    await act(async () => {});
    expect(screen.getByText('Agent needs your help')).toBeTruthy();
    status = { state: 'connected', act: true, paused: false };
    await click('Done');
    expect(sent().at(-1)).toMatchObject({ method: 'post', url: '/api/sessions/sid/agent/help', data: { status: 'done' } });
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('says when the agent steps aside', () => {
    expect(agentLabel({ state: 'connected', act: true, paused: false, last_tool: 'waiting' })).toMatch(/while you use the page/);
  });
});

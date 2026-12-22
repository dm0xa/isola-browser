import { useCallback, useEffect, useRef, useState } from 'react';

import { api } from '../lib/api';
import { apiErrorText } from '../lib/apiError';
import { playChime } from '../lib/chime';
import { getSessionToken } from '../lib/sessionToken';

/** GET /api/sessions/{id}/agent */
export type AgentStatus = {
  state: 'none' | 'invited' | 'connected';
  act: boolean;
  paused: boolean;
  /** Why the agent wants to click and type, while it waits for an answer. */
  ask?: string;
  /** What the agent asked the person to do, such as solving a captcha. */
  help?: string;
  last_tool?: string;
  last_tool_at?: string;
  invite_expires_at?: string;
};

const NONE: AgentStatus = { state: 'none', act: false, paused: false };
const POLL_MS = 1500;

/** Names the MCP tool: without it, agents looked for a page to type the code into. */
export function inviteSentence(code: string): string {
  return `Join my isola browser session through the isola MCP server: call attach_session with invite code ${code}. If you don't have that tool, tell me.`;
}

/** The AI agent the owner invited into this session, and what they can do about it. */
export function useInvitedAgent(sessionId: string | undefined, enabled: boolean) {
  const [status, setStatus] = useState<AgentStatus>(NONE);
  const [invite, setInvite] = useState('');
  const [error, setError] = useState('');
  const clearError = useCallback(() => setError(''), []);
  // An answer to an older request must not undo what the person just did.
  const latest = useRef(0);

  const call = useCallback(async (method: 'get' | 'post' | 'patch' | 'delete', path = '', data?: unknown) => {
    const turn = ++latest.current;
    const res = await api.request({
      method, url: `/api/sessions/${sessionId}/agent${path}`, data,
      headers: { 'X-Session-Token': getSessionToken(sessionId ?? '') },
    });
    if (path !== '/invite' && turn === latest.current) setStatus(res.data as AgentStatus);
    return res.data;
  }, [sessionId]);

  const poll = enabled && !!sessionId;
  useEffect(() => {
    setStatus(NONE);
    setInvite('');
    setError('');
    if (poll) call('get').catch(() => {});
  }, [poll, call]);

  const active = status.state !== 'none';
  useEffect(() => {
    if (!poll || !active) return;
    let busy = false; // a slow answer must not be outrun by the next question
    const t = setInterval(() => {
      if (busy) return;
      busy = true;
      call('get').catch(() => {}).finally(() => { busy = false; });
    }, POLL_MS);
    return () => clearInterval(t);
  }, [poll, active, call]);

  useEffect(() => {
    if (status.state !== 'invited') setInvite('');
  }, [status.state]);

  const request = status.help || status.ask || '';
  useEffect(() => {
    if (!request) return;
    playChime();
    const title = document.title;
    document.title = 'The agent asks you something';
    return () => { document.title = title; };
  }, [request]);

  const run = useCallback(async (work: () => Promise<unknown>) => {
    setError('');
    try {
      await work();
      return true;
    } catch (err) {
      setError(apiErrorText(err, 'That did not go through. Try again.'));
      return false;
    }
  }, []);

  return {
    status,
    /** The sentence for the agent's chat, while the code from this page is unused. */
    invite,
    error,
    clearError,
    createInvite: async (act: boolean) => {
      let sentence = '';
      await run(async () => {
        const data = await call('post', '/invite', { act }) as { code: string; expires_at: string };
        sentence = inviteSentence(data.code);
        setStatus({ ...NONE, state: 'invited', act, invite_expires_at: data.expires_at });
        setInvite(sentence);
      });
      return sentence;
    },
    setPaused: (paused: boolean) => run(() => call('patch', '', { paused })),
    setAct: (act: boolean) => run(() => call('patch', '', { act })),
    remove: () => run(() => call('delete')),
    finishHelp: (answer: 'done' | 'failed') => run(() => call('post', '/help', { status: answer })),
  };
}

export type InvitedAgent = ReturnType<typeof useInvitedAgent>;

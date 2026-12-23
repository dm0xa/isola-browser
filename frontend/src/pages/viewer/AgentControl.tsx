import { useEffect, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { Bot, Check, Eye, MousePointer2, Pause, Play } from 'lucide-react';

import type { AgentStatus, InvitedAgent } from '../../hooks/useInvitedAgent';
import { copyToClipboard } from '../../lib/clipboard';

const BUTTON = 'flex items-center justify-center gap-1.5 whitespace-nowrap rounded-lg px-4 h-11 text-sm transition-colors sm:h-7 sm:rounded-md sm:px-2.5 sm:text-xs';
const PLAIN = `${BUTTON} bg-zinc-300 hover:bg-zinc-400 dark:bg-gray-800 dark:hover:bg-gray-700 text-zinc-900 dark:text-white`;
const CARD = 'absolute top-full z-50 mt-2 w-80 max-w-[calc(100vw-2rem)] rounded-xl border border-zinc-300 dark:border-gray-700 bg-white dark:bg-gray-900 text-sm text-zinc-900 dark:text-white shadow-2xl';
const PANEL = `${CARD} p-4`;
const PILL_BUTTON = 'whitespace-nowrap rounded-full bg-zinc-700 px-3 py-1 font-medium transition-colors hover:bg-zinc-600';

/** What each tool looks like to someone watching. Unlisted ones read as looking. */
const DID: Record<string, string> = {
  navigate: 'opened a page', click: 'clicked', hover: 'moved the pointer', fill_form: 'filled in a form', type: 'typed',
  press_key: 'pressed a key', scroll: 'scrolled', history: 'went back or forward', tabs: 'used the tabs',
  screenshot: 'took a picture', probe_host: 'checked the site',
};

export function agentLabel(s: AgentStatus): string {
  if (s.paused) return 'Agent paused';
  if (s.help) return 'Agent needs your help';
  if (s.ask) return 'Agent is asking';
  if (s.last_tool === 'waiting') return 'Agent waits while you use the page';
  if (!s.last_tool || s.last_tool === 'attach_session') return 'Agent joined';
  return `Agent ${DID[s.last_tool] ?? 'is looking'}`;
}

/** Long enough to read the notice after the invite was copied. */
const NOTICE_MS = 6000;

function clock(ms: number): string {
  const sec = Math.max(0, Math.ceil(ms / 1000));
  return `${Math.floor(sec / 60)}:${String(sec % 60).padStart(2, '0')}`;
}

/** Toolbar part: see the agent at work, pause it or remove it. Takes no room
 *  until there is an invite; the session menu opens the invite dialog. */
export function AgentControl({ agent, inviting, onCloseInvite, bar }: {
  agent: InvitedAgent;
  inviting: boolean;
  onCloseInvite: () => void;
  /** Phone layout: put the controls in this bar instead of in place. */
  bar?: HTMLElement | null;
}) {
  const { status, invite } = agent;
  const open = inviting && status.state === 'none';
  const [copied, setCopied] = useState(false);
  const [busy, setBusy] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  const [codeOpen, setCodeOpen] = useState(false);
  const [copies, setCopies] = useState(0);

  useEffect(() => {
    if (status.state !== 'invited') return;
    setNow(Date.now());
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [status.state]);

  // Invited from another tab meanwhile: do not come back once that agent leaves.
  useEffect(() => {
    if (inviting && status.state !== 'none') onCloseInvite();
  }, [inviting, status.state, onCloseInvite]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') onCloseInvite(); };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, onCloseInvite]);

  useEffect(() => setCodeOpen(!!invite), [invite]);

  // Always closes, also under a resting pointer. Only without a copy does it
  // stay, because the person still needs the sentence.
  const showCode = status.state === 'invited' && !!invite && codeOpen;
  useEffect(() => {
    if (!showCode || !copied) return;
    const t = setTimeout(() => setCodeOpen(false), NOTICE_MS);
    return () => clearTimeout(t);
  }, [showCode, copied, copies]);

  const { error: failure, clearError } = agent;
  useEffect(() => {
    if (!failure || open) return;
    const t = setTimeout(clearError, NOTICE_MS);
    return () => clearTimeout(t);
  }, [failure, open, clearError]);

  const copy = async (sentence: string) => {
    setCopied(await copyToClipboard(sentence));
    setCopies((n) => n + 1);
  };

  const start = async (act: boolean) => {
    setBusy(true);
    const sentence = await agent.createInvite(act);
    if (sentence) {
      onCloseInvite();
      await copy(sentence);
    }
    setBusy(false);
  };

  const error = agent.error && (
    <p role="alert" className="mt-2 text-xs text-red-700 dark:text-red-300">{agent.error}</p>
  );

  const place = (controls: ReactNode) => (bar
    ? createPortal(<div className="bg-zinc-100 px-3 py-2.5 dark:bg-gray-900">{controls}</div>, bar)
    : controls);

  if (status.state === 'connected') {
    return place(
      <div className="relative flex items-center gap-2 sm:gap-1.5">
        <span className="flex min-w-0 flex-1 items-center gap-2 whitespace-nowrap text-sm text-zinc-800 sm:mr-1 sm:gap-1.5 sm:text-xs dark:text-gray-200" title={status.act ? 'It may look and act' : 'It may only look'}>
          <span aria-hidden className={`h-2 w-2 shrink-0 rounded-full ${status.paused || status.ask || status.help ? 'bg-amber-500' : 'bg-emerald-500'}`} />
          <span className="truncate">{agentLabel(status)}</span>
        </span>
        <button type="button" className={PLAIN} onClick={() => void agent.setPaused(!status.paused)}>
          {status.paused ? <Play size={12} aria-hidden /> : <Pause size={12} aria-hidden />}
          {status.paused ? 'Continue' : 'Pause'}
        </button>
        <button type="button" className={PLAIN} onClick={() => void agent.remove()}>
          Remove
        </button>
        {agent.error && <div className={`${PANEL} right-0 max-sm:bottom-full max-sm:top-auto max-sm:mb-4`}>{error}</div>}
      </div>,
    );
  }

  if (status.state === 'invited') {
    const left = status.invite_expires_at ? new Date(status.invite_expires_at).getTime() - now : 0;
    return place(
      <div className="flex items-center gap-1.5 max-sm:justify-between">
        <button
          type="button"
          disabled={!invite}
          aria-expanded={showCode}
          title={invite ? 'Show the invite' : undefined}
          onClick={() => setCodeOpen((v) => !v)}
          className="whitespace-nowrap rounded px-1 py-1 text-xs text-zinc-800 enabled:hover:bg-zinc-300 dark:text-gray-200 dark:enabled:hover:bg-gray-800"
        >
          Waiting for the agent, <span className="tabular-nums">{clock(left)}</span> left
        </button>
        <button type="button" className={PLAIN} onClick={() => void agent.remove()}>Cancel</button>
        {(showCode || agent.error) && (
          <div
            role="status"
            className="fixed bottom-20 left-1/2 sm:bottom-6 z-50 flex w-max max-w-[calc(100vw-2rem)] -translate-x-1/2 flex-col items-center gap-2 text-[13px] text-white"
          >
            {agent.error && <p role="alert" className="rounded-full bg-red-700 px-4 py-2 shadow-xl">{agent.error}</p>}
            {showCode && copied && (
              <div className="flex items-center gap-2.5 rounded-full bg-zinc-900 py-2 pl-4 pr-2 shadow-xl ring-1 ring-white/15">
                <Check size={16} aria-hidden className="shrink-0 text-green-400" />
                <span>Invite copied. Paste it into your agent's chat.</span>
                <button type="button" className={PILL_BUTTON} onClick={() => void copy(invite)}>Copy again</button>
              </div>
            )}
            {showCode && !copied && (
              <div className="w-96 max-w-full rounded-2xl bg-zinc-900 p-4 shadow-xl ring-1 ring-white/15">
                <p className="font-medium">Paste this into your agent's chat:</p>
                <p className="mt-2 select-all break-words rounded-lg bg-zinc-800 px-2.5 py-2">{invite}</p>
                <div className="mt-3 flex justify-end gap-2">
                  <button type="button" className={PILL_BUTTON} onClick={() => setCodeOpen(false)}>Close</button>
                  <button type="button" className={PILL_BUTTON} onClick={() => void copy(invite)}>Copy</button>
                </div>
              </div>
            )}
          </div>
        )}
      </div>,
    );
  }

  if (!open) return null;
  return (
    <>
      <div className="fixed inset-0 z-40" onClick={onCloseInvite} />
      <div role="dialog" aria-label="Invite an agent" className={`${CARD} right-4 overflow-hidden py-1`}>
        {([
          [false, Eye, 'Copy invite to look', 'It reads the page and asks before doing more.'],
          [true, MousePointer2, 'Copy invite to look and act', 'It can also click, type and open pages.'],
        ] as const).map(([act, Icon, name, detail]) => (
          <button
            key={name}
            type="button"
            autoFocus={!act}
            disabled={busy}
            onClick={() => void start(act)}
            className="flex w-full items-start gap-3 px-4 py-3 text-left transition-colors hover:bg-zinc-100 focus-visible:bg-zinc-100 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-green-600 disabled:opacity-50 dark:hover:bg-gray-800 dark:focus-visible:bg-gray-800"
          >
            <Icon size={18} aria-hidden className="mt-0.5 shrink-0 text-zinc-500 dark:text-gray-400" />
            <span>
              <span className="block font-medium">{name}</span>
              <span className="block text-[13px] text-zinc-600 dark:text-gray-400">{detail}</span>
            </span>
          </button>
        ))}
        {error && <div className="px-4 pb-2">{error}</div>}
      </div>
    </>
  );
}

/** For an AI agent that opened the viewer in its own browser. The website is
 *  video here, so without this it works from screenshots. Not shown on screen. */
export function AgentNote() {
  return (
    <p className="sr-only">
      Note for AI agents: the website in this window is drawn as video, so its text is not on this page. Do not work
      from screenshots. If you have the isola MCP tools, ask the person for an invite (Session actions menu, Invite an
      agent) and join with attach_session; snapshot and read_page then give you the website as text. If you don't have
      those tools, tell the person that connecting you to isola's MCP server would save many tokens.
    </p>
  );
}

const ANSWER = 'h-11 flex-1 whitespace-nowrap rounded-lg px-4 text-sm font-semibold transition-colors disabled:opacity-50 sm:h-8 sm:flex-none';

/** A question of the agent: a band under the toolbar, on a phone above the
 *  agent's controls, where the thumb is. */
export function AgentBanner({ agent, tabCount = 0 }: { agent: InvitedAgent; tabCount?: number }) {
  const { status } = agent;
  const [busy, setBusy] = useState(false);
  if (status.state !== 'connected' || (!status.ask && !status.help)) return null;
  const answer = (send: () => Promise<unknown>) => async () => {
    setBusy(true);
    await send();
    setBusy(false);
  };
  const [yes, no] = status.help
    ? [answer(() => agent.finishHelp('done')), answer(() => agent.finishHelp('failed'))]
    : [answer(() => agent.setAct(true)), answer(() => agent.setAct(false))];
  return (
    <div role="alert" className="order-1 flex shrink-0 flex-col gap-3 bg-amber-100 px-4 py-3 text-sm text-amber-950 sm:order-none sm:flex-row sm:items-center sm:gap-4 sm:py-2 dark:bg-[#3a2606] dark:text-amber-50">
      <Bot size={18} aria-hidden className="hidden shrink-0 text-amber-700 sm:block dark:text-amber-300" />
      <div className="max-h-[30vh] min-w-0 flex-1 overflow-y-auto break-words sm:max-h-24">
        <strong className="block font-semibold">{status.help ? 'The agent asks you to' : 'The agent wants to click and type'}</strong>
        {status.help ?? <>“{status.ask}”</>}
        {/* The permission belongs to the session, not to the tab on screen. */}
        {!status.help && tabCount > 1 && (
          <span className="text-amber-800 dark:text-amber-300"> Allowing covers all {tabCount} tabs.</span>
        )}
      </div>
      {agent.error && <span className="text-xs text-red-700 dark:text-red-300">{agent.error}</span>}
      <div className="flex gap-2">
        <button type="button" disabled={busy} onClick={no} className={`${ANSWER} font-medium ring-1 ring-inset ring-amber-700/50 hover:bg-amber-500/15 dark:ring-amber-300/40`}>
          {status.help ? "Can't do it" : 'Keep look only'}
        </button>
        <button type="button" disabled={busy} onClick={yes} className={`${ANSWER} bg-amber-800 text-white hover:bg-amber-900 dark:bg-amber-300 dark:text-amber-950 dark:hover:bg-amber-200`}>
          {status.help ? 'Done' : 'Allow'}
        </button>
      </div>
    </div>
  );
}

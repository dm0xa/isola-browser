import { useEffect, useState } from 'react';
import { Check, Eye, MousePointer2, Pause, Play, X } from 'lucide-react';

import type { AgentStatus, InvitedAgent } from '../../hooks/useInvitedAgent';
import { copyToClipboard } from '../../lib/clipboard';

const BUTTON = 'flex items-center gap-1 whitespace-nowrap rounded px-2 py-1 text-xs transition-colors';
const PLAIN = `${BUTTON} bg-zinc-300 hover:bg-zinc-400 dark:bg-gray-800 dark:hover:bg-gray-700 text-zinc-900 dark:text-white`;
const PRIMARY = `${BUTTON} bg-green-700 hover:bg-green-800 text-white font-medium`;
const CARD = 'absolute top-full z-50 mt-2 w-80 max-w-[calc(100vw-2rem)] rounded-xl border border-zinc-300 dark:border-gray-700 bg-white dark:bg-gray-900 text-sm text-zinc-900 dark:text-white shadow-2xl';
const PANEL = `${CARD} p-4`;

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
export function AgentControl({ agent, inviting, onCloseInvite }: {
  agent: InvitedAgent;
  inviting: boolean;
  onCloseInvite: () => void;
}) {
  const { status, invite } = agent;
  const open = inviting && status.state === 'none';
  const [copied, setCopied] = useState(false);
  const [busy, setBusy] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  const [codeOpen, setCodeOpen] = useState(false);
  const [held, setHeld] = useState(false);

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

  useEffect(() => {
    setCodeOpen(!!invite);
    setHeld(false);
  }, [invite]);

  // Without a copy the person still needs the sentence, so the notice stays.
  const showCode = status.state === 'invited' && !!invite && codeOpen;
  useEffect(() => {
    if (!showCode || !copied || held) return;
    const t = setTimeout(() => setCodeOpen(false), NOTICE_MS);
    return () => clearTimeout(t);
  }, [showCode, copied, held]);

  const copy = async (sentence: string) => setCopied(!!sentence && await copyToClipboard(sentence));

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

  if (status.state === 'connected') {
    return (
      <div className="relative flex items-center gap-1.5 mr-1">
        <span className="flex items-center gap-1.5 whitespace-nowrap text-xs text-zinc-800 dark:text-gray-200" title={status.act ? 'It may look and act' : 'It may only look'}>
          <span aria-hidden className={`h-2 w-2 rounded-full ${status.paused || status.ask || status.help ? 'bg-amber-500' : 'bg-emerald-500'}`} />
          <span className="hidden sm:inline">{agentLabel(status)}</span>
        </span>
        <button type="button" className={PLAIN} onClick={() => void agent.setPaused(!status.paused)}>
          {status.paused ? <Play size={12} aria-hidden /> : <Pause size={12} aria-hidden />}
          {status.paused ? 'Continue' : 'Pause'}
        </button>
        <button type="button" className={`${BUTTON} text-red-700 dark:text-red-300 ring-1 ring-inset ring-red-500/40 hover:bg-red-500/10`} onClick={() => void agent.remove()}>
          Remove
        </button>
        {agent.error && <div className={`${PANEL} right-0`}>{error}</div>}
      </div>
    );
  }

  if (status.state === 'invited') {
    const left = status.invite_expires_at ? new Date(status.invite_expires_at).getTime() - now : 0;
    return (
      <div className="relative flex items-center gap-1.5 mr-1">
        <button
          type="button"
          disabled={!invite}
          aria-expanded={showCode}
          title={invite ? 'Show the invite' : undefined}
          onClick={() => { setHeld(false); setCodeOpen((v) => !v); }}
          className="whitespace-nowrap rounded px-1 py-1 text-xs text-zinc-800 enabled:hover:bg-zinc-300 dark:text-gray-200 dark:enabled:hover:bg-gray-800"
        >
          Waiting for the agent, <span className="tabular-nums">{clock(left)}</span> left
        </button>
        <button type="button" className={PLAIN} onClick={() => void agent.remove()}>Cancel</button>
        {(showCode || agent.error) && (
          <div
            role="status"
            onMouseEnter={() => setHeld(true)}
            onMouseLeave={() => setHeld(false)}
            className="fixed bottom-4 right-4 z-50 w-80 max-w-[calc(100vw-2rem)] rounded-xl border border-zinc-300 dark:border-gray-700 bg-white dark:bg-gray-900 p-3 text-sm text-zinc-900 dark:text-white shadow-2xl"
          >
            {showCode && (
              <>
                <div className="flex items-start gap-2">
                  {copied && <Check size={16} aria-hidden className="mt-0.5 shrink-0 text-green-700 dark:text-green-400" />}
                  <p className="flex-1 font-medium">{copied ? 'Invite copied' : "Paste this into your agent's chat:"}</p>
                  <button type="button" aria-label="Close" onClick={() => setCodeOpen(false)} className="-m-1 rounded p-1 text-zinc-500 hover:text-zinc-900 dark:text-gray-400 dark:hover:text-white">
                    <X size={14} aria-hidden />
                  </button>
                </div>
                {copied
                  ? <p className="ml-6 text-[13px] text-zinc-600 dark:text-gray-400">Paste it into your agent's chat.</p>
                  : <p className="mt-2 select-all break-words rounded bg-zinc-100 dark:bg-gray-800 px-2 py-1.5">{invite}</p>}
                <div className={`mt-2 flex items-center justify-between gap-3 ${copied ? 'ml-6' : ''}`}>
                  <span className="font-semibold tracking-wide">{copied && invite.match(/\w{4}-\w{4}/)?.[0]}</span>
                  <button type="button" className={PLAIN} onClick={() => void copy(invite)}>{copied ? 'Copy again' : 'Copy'}</button>
                </div>
              </>
            )}
            {error}
          </div>
        )}
      </div>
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

/** Band under the toolbar for a question of the agent. */
export function AgentBanner({ agent }: { agent: InvitedAgent }) {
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
    <div role="alert" className="relative z-40 flex shrink-0 flex-wrap items-center gap-x-4 gap-y-2 bg-amber-100 px-4 py-2 text-sm text-amber-950 dark:bg-amber-950 dark:text-amber-50">
      <span className="min-w-[14rem] flex-1 break-words">
        <strong>{status.help ? 'The agent asks you to:' : 'The agent wants to click and type.'}</strong>{' '}
        {status.help ?? <>It says: "{status.ask}"</>}
      </span>
      {agent.error && <span className="text-xs text-red-700 dark:text-red-300">{agent.error}</span>}
      <button type="button" disabled={busy} onClick={yes} className={`${PRIMARY} disabled:opacity-50`}>
        <Check size={13} aria-hidden /> {status.help ? 'Done' : 'Allow'}
      </button>
      <button type="button" disabled={busy} onClick={no} className={`${PLAIN} disabled:opacity-50`}>
        <X size={13} aria-hidden /> {status.help ? "Can't do it" : 'Keep look only'}
      </button>
    </div>
  );
}

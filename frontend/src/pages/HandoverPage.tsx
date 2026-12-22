import { useEffect, useRef, useState } from 'react';
import { useParams } from 'react-router-dom';
import { Check, X } from 'lucide-react';
import { useLinkStream } from '../hooks/useLinkStream';
import { ISOLA_LOGO_KEYFRAMES } from '../components/IsolaLogo';
import { LoadingOverlay } from '../components/LoadingOverlay';

type Handover = { id: string; instruction: string; allowed_sites?: string[]; expires_at?: string | null };
type Answer = 'done' | 'failed';
type State = 'loading' | 'open' | 'closed' | Answer;

const MESSAGES: Record<Exclude<State, 'loading' | 'open'>, string> = {
  done: 'Thank you. The agent has the browser back, and you can close this page.',
  failed: 'The agent has been told, and you can close this page.',
  closed: 'This request is finished or the link is no longer valid.',
};

function hostOf(url: string | undefined): string {
  try {
    return url ? new URL(url).host : '';
  } catch {
    return '';
  }
}

/** Lends an agent's browser to a person for one step, such as signing in. */
export default function HandoverPage() {
  const { token = '' } = useParams<{ token: string }>();
  const canvasRef = useRef<HTMLDivElement>(null);
  const [state, setState] = useState<State>('loading');
  const [handover, setHandover] = useState<Handover | null>(null);
  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState('');
  const [now, setNow] = useState(() => Date.now());

  const url = `/api/handover/${encodeURIComponent(token)}`;
  const open = state === 'open';
  const stream = useLinkStream(
    canvasRef, open && handover ? handover.id : null, `handover_token=${encodeURIComponent(token)}`, false,
  );

  useEffect(() => {
    if (state !== 'loading' && state !== 'open') return;
    let cancelled = false;
    const sync = async () => {
      try {
        const res = await fetch(url);
        if (cancelled) return;
        if (res.status === 404 || res.status === 410) {
          setState('closed');
          return;
        }
        if (!res.ok) return;
        const data = await res.json() as Handover;
        if (cancelled) return;
        setHandover(data);
        setState('open');
      } catch {
        // retry next interval
      }
    };
    void sync();
    const interval = setInterval(sync, 10_000);
    return () => {
      cancelled = true;
      clearInterval(interval);
    };
  }, [url, state]);

  useEffect(() => {
    const interval = setInterval(() => setNow(Date.now()), 10_000);
    return () => clearInterval(interval);
  }, []);

  const finish = async (answer: Answer) => {
    setSending(true);
    setSendError('');
    try {
      const res = await fetch(url, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ status: answer }),
      });
      if (res.ok) setState(answer);
      else if (res.status === 404 || res.status === 410) setState('closed');
      else setSendError('That did not go through. Try again.');
    } catch {
      setSendError('That did not go through. Try again.');
    } finally {
      setSending(false);
    }
  };

  if (state !== 'loading' && state !== 'open') {
    return (
      <div className="flex items-center justify-center h-screen px-6 bg-zinc-200 dark:bg-gray-950">
        <p className="text-sm text-center text-zinc-800 dark:text-gray-200">{MESSAGES[state]}</p>
      </div>
    );
  }

  const site = hostOf(stream.browserTabs.find((t) => t.active)?.url);
  const minutes = handover?.expires_at
    ? Math.max(0, Math.floor((new Date(handover.expires_at).getTime() - now) / 60_000))
    : null;

  return (
    <div className="flex flex-col h-screen bg-zinc-200 dark:bg-gray-950 relative">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-2 bg-zinc-100 dark:bg-gray-900 shrink-0 relative z-50">
        <div className="flex-1 min-w-[16rem]">
          <p className="text-xs text-zinc-500 dark:text-gray-400">An agent asks you to:</p>
          <p className="text-sm font-medium text-zinc-900 dark:text-white break-words">{handover?.instruction}</p>
          <p className="text-xs text-zinc-500 dark:text-gray-400">
            {site && <>You are on <span className="font-mono text-zinc-900 dark:text-white">{site}</span>. </>}
            The agent cannot see the page until you finish.
            {minutes !== null && ` ${minutes} min left.`}
          </p>
        </div>
        {(sendError || stream.trouble) && (
          <span role="alert" className="text-xs text-red-600 dark:text-red-400">{sendError || stream.trouble}</span>
        )}
        <div className="flex items-center gap-2">
          <button
            onClick={() => finish('failed')}
            disabled={sending || !open}
            className="flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-sm bg-zinc-300 hover:bg-zinc-400 dark:bg-gray-800 dark:hover:bg-gray-700 text-zinc-900 dark:text-white transition-colors disabled:opacity-50"
          >
            <X className="w-4 h-4" /> Can't do it
          </button>
          <button
            onClick={() => finish('done')}
            disabled={sending || !open}
            className="flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-sm bg-green-700 hover:bg-green-800 text-white transition-colors disabled:opacity-50"
          >
            <Check className="w-4 h-4" /> Done
          </button>
        </div>
      </div>

      <div className="flex-1 relative min-h-0 overflow-hidden bg-zinc-100 dark:bg-gray-900 flex items-center justify-center">
        <div id="handover-stream" ref={canvasRef} className="relative overflow-hidden shrink-0 w-full h-full flex items-center justify-center" />
        {!stream.firstFrame && (
          <LoadingOverlay status="running" isReconnecting={!!stream.trouble} phases="connect" />
        )}
      </div>
      <style>{ISOLA_LOGO_KEYFRAMES + `
        #handover-stream > div:not(#isola-tabbar) {
          width: 100% !important;
          height: 100% !important;
          display: flex !important;
          align-items: center !important;
          justify-content: center !important;
          overflow: hidden !important;
        }
        #handover-stream > div > canvas {
          margin: 0 auto !important;
          max-width: 100% !important;
          max-height: 100% !important;
        }
      `}</style>
    </div>
  );
}

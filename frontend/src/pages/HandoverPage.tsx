import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useParams } from 'react-router-dom';
import { Check, X } from 'lucide-react';
import { useLinkStream } from '../hooks/useLinkStream';
import { ISOLA_LOGO_KEYFRAMES } from '../components/IsolaLogo';
import { playChime } from '../lib/chime';
import { copyToClipboard } from '../lib/clipboard';
import { LoadingOverlay } from '../components/LoadingOverlay';

type Answer = 'done' | 'failed';
/** GET /api/handover/{token} */
type Handover = {
  id: string;
  instruction: string;
  /** Only a captcha or similar: password and card fields are locked. */
  check?: boolean;
  status: 'waiting' | Answer;
  rev: number;
  /** The agent has not been back for the answer; the person has to wake it up. */
  agent_stalled?: boolean;
  allowed_sites?: string[];
  expires_at?: string | null;
  version: string;
};
type Dead = 'closed' | 'claimed' | 'ended';

const DEAD: Record<Dead, [string, string]> = {
  closed: ['This link no longer works', 'The request is finished, or the agent has sent you a newer link.'],
  claimed: ['This link is open in another browser', 'It works only where it was opened first. If that was not you, ask the agent for a new link.'],
  ended: ['The session has ended', 'You can close this page.'],
};

const RETRY_MS = 2000;

function deadFrom(status: number): Dead | null {
  return status === 404 ? 'closed' : status === 409 ? 'claimed' : status === 410 ? 'ended' : null;
}

/**
 * The key that ties a link to this browser. It is made up here and stored before
 * the first call, so a reload or a lost answer does not lock the person out.
 */
function browserKey(token: string): string {
  const name = `isola_handover_key:${token}`;
  const stored = localStorage.getItem(name);
  if (stored) return stored;
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  const key = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
  localStorage.setItem(name, key);
  return key;
}

/** The sentence a person pastes into the chat when the agent has stopped waiting. */
export function wakeSentence(handover: Pick<Handover, 'check' | 'status'>): string {
  if (handover.status === 'failed') return 'I could not do what you asked. The same isola session is still open.';
  return `${handover.check ? 'I solved the captcha' : 'I did what you asked'}. Carry on in the same isola session.`;
}

function Message({ title, text, children }: { title: string; text: string; children?: ReactNode }) {
  return (
    <div className="flex flex-col items-center justify-center gap-3 h-screen px-6 text-center bg-zinc-200 dark:bg-gray-950">
      <h1 className="text-xl font-semibold text-zinc-900 dark:text-white">{title}</h1>
      <p className="max-w-md text-sm text-zinc-700 dark:text-gray-300">{text}</p>
      {children}
    </div>
  );
}

function hostOf(url: string | undefined): string {
  try {
    return url ? new URL(url).host : '';
  } catch {
    return '';
  }
}

/**
 * Lends an agent's browser to a person for one step, such as a captcha. Left
 * open, the page shows the agent's next request too.
 */
export default function HandoverPage() {
  const { token = '' } = useParams<{ token: string }>();
  const canvasRef = useRef<HTMLDivElement>(null);
  const [key] = useState(() => browserKey(token));
  const [handover, setHandover] = useState<Handover | null>(null);
  const [dead, setDead] = useState<Dead | null>(null);
  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState('');
  const [refused, setRefused] = useState(false);
  const [copied, setCopied] = useState(false);
  const [now, setNow] = useState(() => Date.now());

  const url = `/api/handover/${encodeURIComponent(token)}`;
  const open = !dead && handover?.status === 'waiting';
  // The request number makes the stream reconnect for each request: the server
  // closed the old connection together with the old request.
  const stream = useLinkStream(
    canvasRef, open ? handover.id : null, `handover_token=${encodeURIComponent(key)}&request=${handover?.rev ?? 0}`, false,
  );

  // Claims the link for this browser, then keeps one request to the server open
  // that is answered when something changes. Timers would not do: browsers slow
  // them down in a background tab, which is where this page usually is.
  useEffect(() => {
    const stop = new AbortController();
    const headers = { 'X-Handover-Key': key };
    const run = async () => {
      let version = '';
      while (!stop.signal.aborted) {
        try {
          const res = version
            ? await fetch(`${url}?version=${encodeURIComponent(version)}`, { headers, signal: stop.signal })
            : await fetch(`${url}/claim`, { method: 'POST', headers, signal: stop.signal });
          const reason = deadFrom(res.status);
          if (reason) {
            setDead(reason);
            return;
          }
          if (!res.ok) throw new Error(String(res.status));
          const data = await res.json() as Handover;
          if (stop.signal.aborted) return;
          version = data.version;
          setHandover(data);
        } catch {
          await new Promise((resolve) => setTimeout(resolve, RETRY_MS));
        }
      }
    };
    void run();
    return () => stop.abort();
  }, [url, key]);

  const rev = open ? handover.rev : 0;
  useEffect(() => {
    setSendError('');
    setRefused(false);
    setCopied(false);
    if (!rev) return;
    playChime();
    const title = document.title;
    document.title = 'The agent needs you';
    return () => { document.title = title; };
  }, [rev]);

  useEffect(() => {
    const onRefused = () => setRefused(true);
    window.addEventListener('isola-input-refused', onRefused);
    return () => window.removeEventListener('isola-input-refused', onRefused);
  }, []);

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
        headers: { 'Content-Type': 'application/json', 'X-Handover-Key': key },
        body: JSON.stringify({ status: answer }),
      });
      // Only for the request that was on screen: a new one may already be here.
      if (res.ok) setHandover((h) => (h && h.rev === handover?.rev ? { ...h, status: answer } : h));
      else if (res.status === 410) setDead('ended');
      else setSendError('That did not go through. Try again.');
    } catch {
      setSendError('That did not go through. Try again.');
    } finally {
      setSending(false);
    }
  };

  if (dead) return <Message title={DEAD[dead][0]} text={DEAD[dead][1]} />;

  if (handover && !open) {
    if (handover.agent_stalled) {
      const sentence = wakeSentence(handover);
      return (
        <Message title="The agent has stopped waiting" text="Your answer is saved. Paste this into your chat to wake the agent up:">
          <p className="max-w-md select-all rounded-lg border border-zinc-400 dark:border-gray-700 bg-white dark:bg-gray-900 px-4 py-3 text-sm text-zinc-900 dark:text-white">{sentence}</p>
          <button
            onClick={() => { void copyToClipboard(sentence).then(setCopied); }}
            className="flex items-center gap-1.5 px-4 py-2 rounded-lg text-sm bg-green-700 hover:bg-green-800 text-white transition-colors"
          >
            {copied && <Check className="w-4 h-4" />} {copied ? 'Copied' : 'Copy'}
          </button>
        </Message>
      );
    }
    return (
      <Message
        title={handover.status === 'done' ? 'Thanks, the agent has the browser back' : 'The agent has been told'}
        text="You can close this tab. If you leave it open, the next request appears here with a sound, and you won't need a new link."
      />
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
            {handover?.check && <>Don't enter passwords or card details here. </>}
            The agent cannot see the page until you finish.
            {minutes !== null && ` ${minutes} min left.`}
          </p>
        </div>
        {/* Floats, so that it cannot move the page under the person's pointer. */}
        {refused && (
          <span role="status" className="absolute top-full right-4 mt-1 px-2 py-0.5 rounded pointer-events-none text-xs bg-amber-100 dark:bg-amber-950 text-amber-800 dark:text-amber-200">
            Typing is off in password and card fields for this request.
          </span>
        )}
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

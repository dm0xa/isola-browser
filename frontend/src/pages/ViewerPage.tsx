import React, { useEffect, useLayoutEffect, useRef, useState, useCallback } from 'react';
import { useParams, useNavigate, useSearchParams, Link } from 'react-router-dom';
import { onIsolaInsetsChange, useIsolaStream, type IsolaQuality } from '../hooks/useIsolaStream';
import type { NetEntry, ConsoleEntry, CookieEntry, PanelLayout, PanelTab } from '../components/IsolaNetworkPanel';
import { LoadingOverlay } from '../components/LoadingOverlay';
import { getToolbarButtons, getPluginProviders, usePlugins } from '../plugins/registry';
import { useTheme } from '../lib/ThemeContext';
import { api } from '../lib/api';
import { apiErrorStatus, apiErrorText } from '../lib/apiError';
import { getCommit, getVersion, isCaptureEnabled, isIntelEnabled, isMcpEnabled, isTimerEnabled } from '../lib/config';
import { fetchSessionIntel, type DocumentHeaders, type IntelFetch } from '../lib/intel';
import { clearSessionToken, consumeSessionTokenFromUrl, getSessionToken, storeSessionToken } from '../lib/sessionToken';
import { endLaunch, setLaunchStatus, useLaunchProgress } from '../lib/launchProgress';
import { useSessionTimer } from './viewer/useSessionTimer';
import { useFullscreen } from './viewer/useFullscreen';
import { useCaptureRecording } from '../hooks/useCaptureRecording';
import { saveScreenshot } from '../lib/screenshot';
import { getArchiveKey } from '../lib/captureApi';
import { useIsolaMonitorEvents } from './viewer/useIsolaMonitorEvents';
import { ViewerToolbar } from './viewer/ViewerToolbar';
import { ViewerStreamShell } from './viewer/ViewerStreamShell';
import { AgentBanner, AgentNote } from './viewer/AgentControl';
import { useInvitedAgent } from '../hooks/useInvitedAgent';
import { ViewerDebugOverlay } from './viewer/ViewerDebugOverlay';
import { buildDebugInfo, copyTextToClipboard, formatDebugInfo } from './viewer/debugInfo';
import { EMPTY_SESSION_PARAMS, mergeSessionParams, type SessionParams } from '../lib/sessionParams';
import { captureResolutionFor, parseResolution } from '../lib/resolution';
import { sessionErrorDetail } from './viewer/viewerUtils';

// Hoisted: a fresh object identity per render defeated the memoised shell (it
// is rebuilt on every 1 Hz metrics publish otherwise).
const CONTAINER_STYLE: React.CSSProperties = { width: '100%', height: '100%' };

export default function ViewerPage() {
  const CONNECTING_STALL_TIMEOUT_MS = 12000;
  const RECOVERABLE_ERROR_RETRY_MS = 1000;

  const { id } = useParams<{ id: string }>();
  const navigate = useNavigate();
  const { theme } = useTheme();
  const [searchParams, setSearchParams] = useSearchParams();
  const viewOnly = searchParams.get('viewonly') === 'true';
  // Admin shadow mode: ?shadow=true attaches as a server-enforced view-only
  // subscriber authenticated by the admin bearer token in the WS query (the
  // proxy drops input/clipboard/ABR; ping and request_keyframe still reach
  // the encoder so a late joiner can resync). No session control token is
  // needed or used.
  const shadow = searchParams.get('shadow') === 'true';
  // Capture the admin token once, then drop it from the URL (below) so it does
  // not linger in the address bar, history, or a copied debug report. Shadow
  // mode keeps working from the ref.
  const shadowTokenRef = useRef(searchParams.get('admin_token') || '');
  const shadowToken = searchParams.get('admin_token') || shadowTokenRef.current;
  const hideToolbar = searchParams.get('hide_toolbar') === '1';
  const debugEnabled = searchParams.get('debug') === '1';
  const [debugCopied, setDebugCopied] = useState(false);
  const [debugCopyFailed, setDebugCopyFailed] = useState(false);
  const toggleDebug = () => {
    const next = new URLSearchParams(searchParams);
    if (debugEnabled) next.delete('debug');
    else next.set('debug', '1');
    setSearchParams(next, { replace: true });
  };
  const [notice, setNotice] = useState<{ text: string; error?: boolean; pending?: boolean; link?: string } | null>(null);
  useEffect(() => {
    if (!notice || notice.error || notice.pending) return;
    const t = setTimeout(() => setNotice(null), 2500);
    return () => clearTimeout(t);
  }, [notice]);
  const [menuOpen, setMenuOpen] = useState(false);
  // Lets the toolbar add an exit control and fold its two rows into one.
  const { isFullscreen, toggleFullscreen } = useFullscreen();
  // The toolbar's slots for the browser chrome: the tabs, and the address row.
  const tabBarSlotRef = useRef<HTMLDivElement>(null);
  const navSlotRef = useRef<HTMLDivElement>(null);
  // Phone layout: the agent's controls move into this bar under the page.
  const [agentBar, setAgentBar] = useState<HTMLDivElement | null>(null);

  const canvasRef = useRef<HTMLDivElement>(null);
  const shellRef = useRef<HTMLDivElement>(null);
  const [status, setStatus] = useState<string>('provisioning');
  // Mirrors the session's tor_enabled/tor_country so the toolbar can show the
  // routing the session was launched with (the ref above survives restarts,
  // but a ref cannot re-render the badge).
  const [torEnabled, setTorEnabled] = useState(false);
  const [torCountry, setTorCountry] = useState('');
  // The exit relay the circuit actually uses, read when the session became
  // ready. Empty until known; the badge then falls back to the requested country.
  const [torExitIp, setTorExitIp] = useState('');
  const [torExitCountry, setTorExitCountry] = useState('');
  // Launch parameters as the server stored them: the id chip's hover text and
  // the debug report read this one object, so they cannot disagree.
  const [sessionParams, setSessionParams] = useState<SessionParams>(EMPTY_SESSION_PARAMS);
  // The launch overlay lives above the router (see lib/launchProgress), so a
  // session started from RunPage keeps the same overlay and only advances its
  // phases from here. For direct deep links the flow is inactive and the
  // page-local overlay below handles connecting.
  const launch = useLaunchProgress();
  // Network entries stream in as 'isola-net' DOM events; listeners stay attached
  // regardless of panel visibility (env was set at creation) so a late-opened
  // panel still shows the full history. Capped for long sessions.
  const [netEntries, setNetEntries] = useState<NetEntry[]>([]);
  const [netPanel, setNetPanel] = useState<PanelLayout | 'off'>('off');
  // Live custom-data panel (cookies/headers/storage for the running page).
  const [sessionDataOpen, setSessionDataOpen] = useState(false);
  const closeSessionData = useCallback(() => setSessionDataOpen(false), []);
  // Return focus to the menu trigger after the Custom data panel closes; the
  // dialog lives inside the menu, so without this focus falls to <body> and the
  // next Tab restarts at the top of the page.
  const sessionDataWasOpen = useRef(false);
  useEffect(() => {
    if (sessionDataWasOpen.current && !sessionDataOpen) {
      document.querySelector<HTMLButtonElement>('button[aria-label="Session actions"]')?.focus();
    }
    sessionDataWasOpen.current = sessionDataOpen;
  }, [sessionDataOpen]);
  // Saved-resources overlay. Docks in the same corner as the network panel, so
  // the two are mutually exclusive (opening one closes the other).
  const [capturePanel, setCapturePanel] = useState<PanelLayout | 'off'>('off');
  // Resource capture (record downloaded files). Owned here beside the network
  // panel state: the toolbar renders it, the panel marks saved rows, and the
  // review page is a route away.
  const capture = useCaptureRecording(id);
  const captureEnabled = isCaptureEnabled();
  const netEntriesRef = useRef<NetEntry[]>([]);
  const [netTab, setNetTab] = useState<PanelTab>('network');
  const [consoleEntries, setConsoleEntries] = useState<ConsoleEntry[]>([]);
  const [cookieEntries, setCookieEntries] = useState<CookieEntry[]>([]);
  const [docHeaders, setDocHeaders] = useState<Record<string, DocumentHeaders>>({});
  const consoleRef = useRef<ConsoleEntry[]>([]);
  const cookieRef = useRef<CookieEntry[]>([]);
  // True when the session was provisioned with CDP network capture enabled
  // (currently always for isola sessions; reflects the new network_monitor
  // field from /api/sessions/{id}). The menu toggle is only shown when this
  // is true.
  const [networkCaptureEnabled, setNetworkCaptureEnabled] = useState(false);
  const [sessionError, setSessionError] = useState<string>('');
  // Backend's stable launch-failure reason (`error_code`), shown only on the
  // error screen; empty means the failure happened after the sandbox started.
  const [sessionErrorCode, setSessionErrorCode] = useState<string>('');
  const connectedRef = useRef(false);
  const connectingRef = useRef(false);
  const connectStartedAtRef = useRef(0);
  const recoveryTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const sessionTokenRef = useRef('');
  // Captured session config (from /api/sessions/{id}) so the toolbar's
  // "restart" action can launch a fresh session with the same URL, transport,
  // resolution, browser, and theme.
  const sessionConfigRef = useRef<{
    targetUrl: string;
    transport: string;
    resolution: string;
    browserType: string;
    torEnabled: boolean;
    /** Page-visible identity the session launched with; a restart keeps it. */
    timezone: string;
    locale: string;
  }>({
    targetUrl: '',
    transport: 'isola',
    resolution: '',
    browserType: '',
    torEnabled: false,
    timezone: '',
    locale: '',
  });
  // The landing-page URL shown in the isola tab strip before the runner has
  // emitted any tabs (or while the active tab is still on about:blank).
  const [seedTargetUrl, setSeedTargetUrl] = useState('');
  const [restarting, setRestarting] = useState(false);
  const isola = useIsolaStream(seedTargetUrl);
  const { metrics: isolaMetrics } = isola;
  const transport = 'isola' as const;
  const [connectionGeneration, setConnectionGeneration] = useState(0);

  const isolaRef = useRef(isola);
  isolaRef.current = isola;
  const [clipboardSynced, setClipboardSynced] = useState(false);
  // Mirror of `restarting` for read access inside the polling callback,
  // which closes over an older render and would otherwise see stale state.
  const restartingRef = useRef(false);
  restartingRef.current = restarting;
  const { remainingSec, extendAvailable, extend, sessionStatus, viewerCount, handlePollData, isUnlimited, expiresAt } = useSessionTimer(id);
  // Dynamic plugins (usePlugins re-renders when module chunks register)
  const pluginVersion = usePlugins();
  const toolbarButtons = React.useMemo(() => {
    void pluginVersion;
    return getToolbarButtons();
  }, [pluginVersion]);
  const providers = React.useMemo(() => {
    void pluginVersion;
    return getPluginProviders();
  }, [pluginVersion]);

  const resetTransport = useCallback(() => {
    if (recoveryTimerRef.current) {
      clearTimeout(recoveryTimerRef.current);
      recoveryTimerRef.current = null;
    }
    connectStartedAtRef.current = 0;
    connectedRef.current = false;
    connectingRef.current = false;
    isolaRef.current.disconnect();
    setConnectionGeneration((prev) => prev + 1);
  }, []);

  // Pop the network monitor into its own browser tab. The control token rides
  // in the URL fragment — which browsers never send to the server — so the new
  // tab can open the owner-only input channel without depending on
  // sessionStorage being inherited (and without a token in the query string,
  // where it would leak via the request line and Referer headers).
  const openNetworkPopOut = useCallback(() => {
    if (!id) return;
    const token = sessionTokenRef.current;
    const url = `/session/${id}/network${token ? `#token=${encodeURIComponent(token)}` : ''}`;
    window.open(url, '_blank', 'noopener,noreferrer');
  }, [id]);

  // Pop the saved-resources review page into its own browser tab (the in-viewer
  // panel is the default surface; this is the ↗ new tab action). Same handoff
  // as the network pop-out: the control token rides in the URL fragment (never
  // sent to the server, never in a query string), and the archive key stays in
  // localStorage.
  const openCaptures = useCallback(() => {
    if (!id) return;
    const token = sessionTokenRef.current || getSessionToken(id) || '';
    const url = `/session/${id}/captures${token ? `#token=${encodeURIComponent(token)}` : ''}`;
    window.open(url, '_blank', 'noopener,noreferrer');
  }, [id]);

  // One dock per corner: whichever panel opens last hides the other.
  const changeNetPanel = useCallback((next: PanelLayout | 'off') => {
    setNetPanel(next);
    if (next !== 'off') setCapturePanel('off');
  }, []);

  const changeCapturePanel = useCallback((next: PanelLayout | 'off') => {
    setCapturePanel(next);
    if (next !== 'off') setNetPanel('off');
  }, []);

  const toggleCapturePanel = useCallback(() => {
    changeCapturePanel(capturePanel === 'off' ? 'bottom' : 'off');
  }, [capturePanel, changeCapturePanel]);

  // The panel needs the archive key; it only exists in this browser after a
  // recording was started here. Recomputed per render, and a start re-renders.
  const captureHasKey = !!(id && getArchiveKey(capture.archiveId || id));

  const toggleCapture = useCallback(() => {
    if (capture.state === 'recording') void capture.stop();
    else if (capture.state === 'idle' || capture.state === 'error') void capture.start();
    // 'stopped' is final for this session: the archive id is the session id.
  }, [capture]);

  // Recon goes through the API proxy, which validates the query and forwards it
  // to the streamer. Nothing runs until the user presses a recon button.
  const onIntel = useCallback<IntelFetch>((query) => {
    if (!id) return Promise.reject(new Error('No session'));
    const token = sessionTokenRef.current || getSessionToken(id) || '';
    return fetchSessionIntel(id, token, query);
  }, [id]);

  // Layout effect: the capture hook's mount status read must see a token from a
  // #token=/?token= deep link, and passive effects from hooks called earlier in
  // this component run before this one would.
  useLayoutEffect(() => {
    // Priority: URL #token= (fragment, never sent to the server) or ?token= >
    // sessionStorage > empty. consumeSessionTokenFromUrl stores it and scrubs
    // it from the address bar so it cannot leak through history or Referer;
    // the captures page uses the same helper, so both deep links agree.
    if (id) consumeSessionTokenFromUrl(id);
    sessionTokenRef.current = id ? getSessionToken(id) : '';
  }, [id]);

  useEffect(() => {
    // The admin bearer token was captured into shadowTokenRef above; remove it
    // from the URL so it is not left in the address bar, history, screenshots,
    // or a copied debug report.
    if (!searchParams.has('admin_token')) return;
    const cleaned = new URLSearchParams(searchParams);
    cleaned.delete('admin_token');
    setSearchParams(cleaned, { replace: true });
  }, [searchParams, setSearchParams]);

  const isConnected = isola.connected;
  const isFirstFrame = isola.firstFrame;
  const streamError = isola.error;
  const isReconnecting = isola.reconnecting;
  const effectiveRemoteClipboard = isola.remoteClipboard;
  const audioMuted = isola.audioMuted;
  const setAudioMuted = isola.setAudioMuted;
  const audioActive = isola.audioActive;

  // Stream quality (isola ABR): manual override Auto/High/Medium/Low,
  // persisted in localStorage by the hook. Seed from the same key so the
  // menu checkmark matches what a reconnect will apply.
  const [quality] = useState<IsolaQuality>(() => {
    try {
      const v = localStorage.getItem('isola_quality');
      if (v === 'high' || v === 'medium' || v === 'low' || v === 'auto') return v;
    } catch { /* ignore */ }
    return 'auto';
  });
  // Mark poll loop complete only after the transport WS is actually open.
  useEffect(() => {
    if (isConnected) {
      connectedRef.current = true;
      connectingRef.current = false;
    }
  }, [isConnected]);

  // Reset and re-poll when stream auth/connect fails (e.g. expired session token).
  useEffect(() => {
    if (!streamError || !id) return;
    if (connectStartedAtRef.current && !isConnected && !isFirstFrame) {
      connectingRef.current = false;
      connectedRef.current = false;
      clearSessionToken(id);
      sessionTokenRef.current = '';
      setConnectionGeneration((g) => g + 1);
    }
  }, [streamError, isConnected, isFirstFrame, id]);

  // The toolbar hosts the tabs and the address row. Without a toolbar the
  // stream keeps them in a strip over the picture.
  useLayoutEffect(() => {
    const tabs = tabBarSlotRef.current;
    const nav = navSlotRef.current;
    isolaRef.current.setTabBarHost(tabs && nav ? { tabs, nav } : null);
  }, [hideToolbar]);

  // The right-click menu's screenshot icons; a watcher has no session token.
  useEffect(() => {
    if (!id || viewOnly || shadow) return;
    const stream = isolaRef.current;
    let busy = false;
    stream.setScreenshotHandler((wholePage) => {
      if (busy) return;
      busy = true;
      setNotice({ text: wholePage ? 'Saving the whole page…' : 'Saving a screenshot…', pending: true });
      saveScreenshot(id, sessionTokenRef.current || getSessionToken(id) || '', wholePage)
        .then(({ text, partial }) => setNotice({ text, error: partial }))
        .catch((err) => setNotice({ text: `No screenshot: ${apiErrorText(err, 'try again')}`, error: true }))
        .finally(() => { busy = false; });
    });
    return () => stream.setScreenshotHandler(null);
  }, [id, viewOnly, shadow]);

  // Match the sandbox viewport to the contain-fitted box: ask the backend to
  // reshape the sandbox (encoder-replacing, so debounced). A docked panel takes
  // its room from that box, so opening, moving or dragging it counts too.
  const resizeBudgetRef = useRef('');
  // The geometry the sandbox is believed to have, so a measurement that would
  // not change it (a few pixels of drag, or the launch size itself) costs
  // nothing.
  const sandboxGeometryRef = useRef<{ width: number; height: number } | null>(null);
  const resizeSessionRef = useRef('');
  useEffect(() => {
    if (!id || viewOnly || shadow) return;
    if (resizeSessionRef.current !== id) {
      // A restart navigates to a new session id with a possibly different
      // launch resolution: the budget and the baseline belong to that session.
      resizeSessionRef.current = id;
      resizeBudgetRef.current = '';
      sandboxGeometryRef.current = null;
    }
    let timer: ReturnType<typeof setTimeout> | null = null;

    const request = () => {
      const launch = sessionConfigRef.current.resolution;
      const box = document.querySelector<HTMLVideoElement | HTMLCanvasElement>(
        '#vnc-container video, #vnc-container canvas',
      );
      if (!launch || !box) return;
      if (!resizeBudgetRef.current) {
        // The launch resolution is the pixel budget; it must never shrink from
        // our own resizes, or toggling fullscreen back and forth would degrade
        // the picture a step at a time.
        resizeBudgetRef.current = launch;
        sandboxGeometryRef.current = parseResolution(launch);
      }
      const current = sandboxGeometryRef.current;
      if (!current) return;
      const target = captureResolutionFor(
        resizeBudgetRef.current,
        current,
        box.clientWidth,
        box.clientHeight,
      );
      if (!target) return;
      sandboxGeometryRef.current = target;
      const token = sessionTokenRef.current;
      void api
        .post(
          `/api/sessions/${id}/resize`,
          target,
          token ? { headers: { 'X-Session-Token': token } } : undefined,
        )
        .catch(() => {
          // A refused resize keeps the geometry the sandbox already has; forget
          // the request so the next measurement can retry it.
          if (sandboxGeometryRef.current === target) sandboxGeometryRef.current = current;
        });
    };

    const schedule = () => {
      if (timer) clearTimeout(timer);
      timer = setTimeout(request, 600);
    };

    schedule();
    window.addEventListener('resize', schedule);
    const offInsets = onIsolaInsetsChange(schedule);
    return () => {
      if (timer) clearTimeout(timer);
      window.removeEventListener('resize', schedule);
      offInsets();
    };
  }, [id, viewOnly, shadow, isFullscreen, isConnected]);

  const toggleAudio = useCallback(async () => {
    if (!id) return;
    try {
      const sessionToken = getSessionToken(id);
      if (!audioActive) {
        // Enable capture (owner) and unmute local playback. View-only and
        // shadow tabs only unmute — they cannot POST /audio.
        setAudioMuted(false);
        if (!viewOnly && !shadow) {
          await api.post(
            `/api/sessions/${id}/audio`,
            { enabled: true },
            sessionToken ? { headers: { 'X-Session-Token': sessionToken } } : undefined,
          );
        }
      } else {
        setAudioMuted(!audioMuted);
      }
    } catch (err) {
      setAudioMuted(true);
      setNotice({ text: `Could not turn audio on: ${apiErrorText(err, 'try again')}`, error: true });
    }
  }, [id, audioActive, audioMuted, setAudioMuted, viewOnly, shadow]);

  // Unified poll: polls the session endpoint until status=running, then
  // connects the selected transport. Keep this interval tight because it sits
  // directly on the first-frame path.
  // Poll until the session is running, then connect the Isola stream.
  useEffect(() => {
    if (!id) return;

    let cancelled = false;
    let timerId: ReturnType<typeof setTimeout>;

    const poll = async () => {
      if (cancelled || connectedRef.current || connectingRef.current) return;

      try {
        const sessionToken = sessionTokenRef.current;
        const res = await api.get(
          `/api/sessions/${id}`,
          sessionToken ? { headers: { 'X-Session-Token': sessionToken } } : undefined,
        );
        const data = res.data;
        setStatus(data.status);
        setLaunchStatus(data.status);
        handlePollData(data);

        if (data.session_token) {
          sessionTokenRef.current = data.session_token;
          storeSessionToken(id, data.session_token);
        } else if (data.status === 'running' && sessionTokenRef.current) {
          // Stale token in sessionStorage — clear so next poll can fetch a fresh one.
          clearSessionToken(id);
          sessionTokenRef.current = '';
          connectingRef.current = false;
        }

        if (data.target_url) {
          sessionConfigRef.current.targetUrl = data.target_url;
          setSeedTargetUrl(data.target_url);
        }
        if (typeof data.network_monitor === 'boolean') {
          setNetworkCaptureEnabled(data.network_monitor);
        }
        sessionConfigRef.current.transport = 'isola';
        // Capture the launch config so a restart re-creates the *same*
        // session. Reading these from localStorage instead changed the
        // resolution/browser on restart (localStorage can be empty on a
        // share-link viewer, or hold a different preference than the
        // session was launched with).
        if (data.resolution) {
          sessionConfigRef.current.resolution = data.resolution;
        }
        if (data.browser_type) {
          sessionConfigRef.current.browserType = data.browser_type;
        }
        if (typeof data.tor_enabled === 'boolean') {
          sessionConfigRef.current.torEnabled = data.tor_enabled;
          setTorEnabled(data.tor_enabled);
        }
        if (typeof data.tor_country === 'string') {
          setTorCountry(data.tor_country);
        }
        setTorExitIp(typeof data.tor_exit_ip === 'string' ? data.tor_exit_ip : '');
        setTorExitCountry(typeof data.tor_exit_country === 'string' ? data.tor_exit_country : '');
        // Latest stored launch parameters (toolbar hover + debug report). The
        // helper returns the previous object when nothing changed, so the 1 Hz
        // poll does not re-render the toolbar on every tick.
        setSessionParams((prev) => mergeSessionParams(prev, data));
        // The identity is baked into the browser's Intl/Date/languages; a
        // restart that omitted it would silently change the profile.
        if (typeof data.timezone === 'string') {
          sessionConfigRef.current.timezone = data.timezone;
        }
        if (typeof data.locale === 'string') {
          sessionConfigRef.current.locale = data.locale;
        }

        if (data.status === 'running') {
          const protocol = window.location.protocol === 'https:' ? 'wss' : 'ws';
          const baseUrl = `${protocol}://${window.location.host}/ws/${id}`;
          if (!sessionTokenRef.current && !shadow) {
            // Wait for ensureControlToken on next poll.
            if (!cancelled) timerId = setTimeout(poll, 200);
            return;
          }
          const tokenQuery = shadow
            ? `admin_token=${encodeURIComponent(shadowToken)}&`
            : `session_token=${encodeURIComponent(sessionTokenRef.current)}&`;

          const streamWsUrl = `${baseUrl}?${tokenQuery}host=1&channel=isola`;
          const inputWsUrl = `${baseUrl}?${tokenQuery}host=1&channel=input`;
          const el = canvasRef.current;
          if (el && !connectedRef.current && !connectingRef.current) {
            connectingRef.current = true;
            connectStartedAtRef.current = Date.now();
            isolaRef.current.connect(streamWsUrl, inputWsUrl, el, viewOnly, data.bandwidth_kbps, id);
          }
          if (connectedRef.current) {
            return; // stop polling — stream is up
          }
          if (!cancelled) {
            timerId = setTimeout(poll, connectingRef.current ? 500 : 200);
          }
          return;
        }

        if (data.status === 'error' || data.status === 'terminated') {
          endLaunch();
          setStatus(data.status);
          // Don't flash the error page if we're in the middle of a restart —
          // the old session is being torn down on purpose; navigation to the
          // new session will replace this view momentarily.
          if (!restartingRef.current) {
            setSessionError(data.status === 'terminated' ? 'Session has ended' : 'Session encountered an error');
            // The backend records why creation failed; it is the only place a
            // launch failure can be told apart from a sandbox that ran and died.
            setSessionErrorCode(typeof data.error_code === 'string' ? data.error_code : '');
          }
          return; // stop polling — terminal
        }
      } catch (err) {
        const httpStatus = apiErrorStatus(err);
        if (httpStatus === 400 || httpStatus === 404) {
          // 400 is `invalid_session_id` from a malformed deep link; 404 is an
          // unknown one. Both are terminal — polling a 400 at 5/s forever left
          // the viewer on "Starting remote browser…" indefinitely.
          endLaunch();
          setStatus('error');
          if (!restartingRef.current) {
            setSessionError('Session not found');
          }
          return;
        }
        if (httpStatus === 401 || httpStatus === 403) {
          // The session row is owner-only (no anonymous downgrade to a share
          // link): a deep link without the control token cannot attach.
          endLaunch();
          setStatus('error');
          if (!restartingRef.current) {
            setSessionError('Session token required — reopen this session from the page that created it');
          }
          return;
        }
        console.warn('[viewer] poll error', err);
      }

      // Tight poll while provisioning/running transition is pending. The backend
      // has already done the expensive work, so long intervals just add visible delay.
      if (!cancelled && !connectedRef.current) {
        timerId = setTimeout(poll, 200);
      }
    };

    // Start first poll immediately
    poll();

    return () => {
      cancelled = true;
      clearTimeout(timerId);
      // Unmount can happen mid-connect (back button, "new session" link) while
      // connectedRef is still false. Gating on it left the stream/input
      // sockets, the reconnect timer and the 1 Hz metrics interval running
      // against a detached video element. disconnect() is idempotent.
      isolaRef.current.disconnect();
      connectedRef.current = false;
      connectingRef.current = false;
    };
  }, [id, navigate, viewOnly, handlePollData, connectionGeneration, shadow, shadowToken]);

  useEffect(() => {
    if (recoveryTimerRef.current) {
      clearTimeout(recoveryTimerRef.current);
      recoveryTimerRef.current = null;
    }

    if (status !== 'running') {
      connectedRef.current = false;
      connectStartedAtRef.current = 0;
      return;
    }

    // Session time ran out — don't try to reconnect, the redirect effect
    // will navigate away and the container will be killed on the backend.
    // Use wall-clock `Date.now()` rather than the state `remainingSec` to
    // avoid races during React state batching.
    if (
      expiresAt !== null &&
      !isUnlimited &&
      Math.floor((expiresAt - Date.now()) / 1000) <= 0 &&
      sessionStatus !== 'terminated'
    ) {
      connectedRef.current = false;
      connectStartedAtRef.current = 0;
      return;
    }

    if (isConnected) {
      connectedRef.current = true;
      connectStartedAtRef.current = 0;
      return;
    }

    if (!connectedRef.current || isReconnecting || connectingRef.current) {
      return;
    }

    const unrecoverableError =
      streamError === 'Authentication failed' ||
      streamError === 'Session is no longer available';

    if (unrecoverableError) {
      return;
    }

    const retryDelay = streamError
      ? RECOVERABLE_ERROR_RETRY_MS
      : Math.max(CONNECTING_STALL_TIMEOUT_MS - (Date.now() - connectStartedAtRef.current), 0);

    recoveryTimerRef.current = setTimeout(() => {
      resetTransport();
    }, retryDelay);

    return () => {
      if (recoveryTimerRef.current) {
        clearTimeout(recoveryTimerRef.current);
        recoveryTimerRef.current = null;
      }
    };
  }, [status, isConnected, isReconnecting, streamError, resetTransport, isUnlimited, remainingSec, sessionStatus, expiresAt]);

  // timer: false — the sandbox ends when the owner leaves the page; keepalive
  // fetch survives the unload. Share viewers never send this; the End button
  // clears the token first (SPA navigation does not fire pagehide).
  useEffect(() => {
    if (!id || viewOnly || isTimerEnabled()) return;
    const sendClose = () => {
      const sessionToken = getSessionToken(id);
      if (!sessionToken) return;
      try {
        void fetch(`/api/sessions/${id}`, {
          method: 'DELETE',
          keepalive: true,
          headers: { 'X-Session-Token': sessionToken },
        });
      } catch {
        // ignore — nothing can be done while the page is unloading
      }
    };
    window.addEventListener('pagehide', sendClose);
    return () => window.removeEventListener('pagehide', sendClose);
  }, [id, viewOnly]);

  // Flash "Synced" when remote clipboard updates
  useEffect(() => {
    if (effectiveRemoteClipboard) {
      setClipboardSynced(true);
      const t = setTimeout(() => setClipboardSynced(false), 1500);
      return () => clearTimeout(t);
    }
  }, [effectiveRemoteClipboard]);

  // Show error page when session is terminated or in error state.
  // Skip during a restart — the old session's status poll will return
  // 'terminated' as the backend tears it down, and we don't want to flash
  // the "Session ended" UI before navigation lands on the new session.
  useEffect(() => {
    if (restarting) return;
    if (sessionStatus === 'terminated') {
      setSessionError('Session has ended');
    } else if (sessionStatus === 'error') {
      setSessionError('Session encountered an error');
    }
  }, [sessionStatus, restarting]);

  // Session expired — redirect to home instead of attempting reconnects.
  // The container will eventually be killed on the backend anyway, so the
  // stream sockets will die; proactively leaving here avoids a pointless
  // reconnection loop that would just bounce against an unavailable target.
  useEffect(() => {
    if (isUnlimited) return;
    if (restarting) return;
    if (expiresAt === null) return;
    if (sessionStatus === 'terminated') return;
    // Wall-clock check — never trust state timing alone. React batches
    // handlePollData → setExpiresAt → setRemainingSec across separate
    // effects; depending on scheduling order we can briefly observe
    // stale `remainingSec=0` with a fresh `expiresAt`. Computing inline
    // here is authoritative.
    const sec = Math.max(0, Math.floor((expiresAt - Date.now()) / 1000));
    if (sec > 0) return;
    // Final sanity gate — only redirect once the session has actually
    // progressed past provisioning/starting (these states legitimately
    // happen on every fresh session before the stream goes live, even
    // if the backend somehow delivered an expired session row to us).
    if (status === 'provisioning' || status === 'starting') return;

    // Tear down active transports so close handlers don't re-trigger the
    // recovery timer during navigation.
    if (recoveryTimerRef.current) {
      clearTimeout(recoveryTimerRef.current);
      recoveryTimerRef.current = null;
    }
    isolaRef.current.disconnect();
    connectedRef.current = false;
    connectingRef.current = false;
    connectStartedAtRef.current = 0;

    navigate(`/?error=session_expired&q=${encodeURIComponent(sessionConfigRef.current.targetUrl)}`, { replace: true });
  }, [remainingSec, isUnlimited, restarting, expiresAt, sessionStatus, status, navigate]);

  // Reset the restart-in-progress flag when the route param changes.
  // React Router reuses the same component instance across navigation,
  // so `restarting` would otherwise stay `true` and keep the toolbar's
  // restart icon spinning even after we land on the new session.
  useEffect(() => {
    setRestarting(false);
    // A restart while the custom-data dialog is open must not leave it bound
    // to the new session with the old textarea contents.
    setSessionDataOpen(false);
  }, [id]);

  const handleEndSession = () => {
    if (recoveryTimerRef.current) {
      clearTimeout(recoveryTimerRef.current);
      recoveryTimerRef.current = null;
    }
    isolaRef.current.disconnect();
    connectStartedAtRef.current = 0;
    connectedRef.current = false;
    if (id) {
      const sessionToken = getSessionToken(id);
      api.delete(
        `/api/sessions/${id}`,
        sessionToken ? { headers: { 'X-Session-Token': sessionToken } } : undefined,
      ).catch(() => {});
      clearSessionToken(id);
    }
    navigate('/');
  };

  // End the current session and open a fresh one with the same URL,
  // transport, resolution, browser, and Tor setting. Values are captured from
  // the running session (poll); localStorage is only a fallback for the
  // legacy case where the server did not report them.
  const handleRestart = async () => {
    if (restarting) return;
    if (!sessionConfigRef.current.targetUrl) return;

    setRestarting(true);
    setNotice(null);
    try {
      const resolution =
        sessionConfigRef.current.resolution ||
        localStorage.getItem('isola_resolution') ||
        '1920x1080';
      const browserType =
        sessionConfigRef.current.browserType ||
        localStorage.getItem('isola_browser') ||
        'chromium';
      const res = await api.post('/api/sessions', {
        url: sessionConfigRef.current.targetUrl,
        resolution,
        browser_type: browserType,
        browser_theme: theme,
        tor_enabled: sessionConfigRef.current.torEnabled,
        transport: 'isola',
        ...(sessionConfigRef.current.timezone ? { timezone: sessionConfigRef.current.timezone } : {}),
        ...(sessionConfigRef.current.locale ? { locale: sessionConfigRef.current.locale } : {}),
      });

      const newId: string | undefined = res.data?.id;
      if (!newId) {
        throw new Error('No session id returned');
      }
      if (res.data.session_token) {
        storeSessionToken(newId, res.data.session_token);
      }

      // Capture old id/token BEFORE navigation so we can clean it up.
      const oldId = id;
      const oldToken = oldId ? getSessionToken(oldId) : null;

      // Navigate FIRST. React Router will change the URL, useParams returns
      // the new id on the next render, and the polling/streaming effects
      // will clean themselves up via their cleanup functions. Doing the
      // navigate before the delete avoids the old session's 'terminated'
      // poll racing with the new session's poll and flashing the error page.
      navigate(`/session/${newId}`, { replace: true });

      // Tear down the current stream — cleanup also runs in the polling
      // effect, but doing it explicitly here releases sockets immediately
      // instead of waiting for React's next render.
      if (recoveryTimerRef.current) {
        clearTimeout(recoveryTimerRef.current);
        recoveryTimerRef.current = null;
      }
      isolaRef.current.disconnect();
      connectedRef.current = false;

      // Fire-and-forget cleanup of the old session.
      if (oldId) {
        api.delete(
          `/api/sessions/${oldId}`,
          oldToken ? { headers: { 'X-Session-Token': oldToken } } : undefined,
        ).catch(() => {});
        clearSessionToken(oldId);
      }
    } catch (err) {
      setNotice({ text: `Could not restart: ${apiErrorText(err, 'try again')}`, error: true });
      setRestarting(false);
    }
  };

  const canInvite = isMcpEnabled() && !viewOnly && !shadow;
  const agent = useInvitedAgent(id, canInvite && status === 'running');

  const handleShare = async () => {
    try {
      const sessionToken = id ? getSessionToken(id) : '';
      const res = await api.post(
        `/api/sessions/${id}/share`,
        undefined,
        sessionToken ? { headers: { 'X-Session-Token': sessionToken } } : undefined,
      );
      const data = res.data;
      if (await copyTextToClipboard(data.share_url)) setNotice({ text: 'Share link copied' });
      else setNotice({ text: 'Copy this link:', error: true, link: data.share_url });
    } catch (err) {
      setNotice({ text: `Could not share: ${apiErrorText(err, 'try again')}`, error: true });
    }
  };

  const statusText =
    status === 'provisioning' ? 'Starting remote browser...' :
    isReconnecting ? 'Reconnecting...' :
    status === 'running' && !isConnected && !streamError ? 'Connecting...' :
    '';
  const errorText = sessionError || streamError || (status === 'error' ? 'Failed to start session' : '');

  // Hold the loading overlay up for a short window after the first frame
  // arrives so the video element has time to paint real pixels (instead of
  // the often-white initial H.264 keyframe) before the canvas is exposed.
  // Without this brief hold, the transition from loader to canvas flashes
  // for ~1s on dark themes.
  const [loaderHeld, setLoaderHeld] = useState(false);
  useEffect(() => {
    if (isFirstFrame && isConnected && !streamError) {
      const t = setTimeout(() => setLoaderHeld(true), 350);
      return () => clearTimeout(t);
    }
    setLoaderHeld(false);
    return undefined;
  }, [isFirstFrame, isConnected, streamError]);

  // Hand the launch overlay over to the live canvas at the same moment the
  // page-local loading overlay would have disappeared (after the paint hold).
  useEffect(() => {
    if (launch.active && loaderHeld) endLaunch();
  }, [launch.active, loaderHeld]);

  // Terminal stream errors must uncover the error screen instead of leaving
  // the launch overlay up forever.
  useEffect(() => {
    if (streamError) endLaunch();
  }, [streamError]);

  // Keep the loading overlay visible until the first frame is actually on
  // screen — not just until ICE connects.
  const showOverlay =
    (!isConnected || !isFirstFrame || !loaderHeld) &&
    !streamError &&
    status !== 'error' &&
    !isReconnecting;
  const blankCover = isConnected && !isFirstFrame && !streamError;
  const showError = !!errorText && !isReconnecting;
  // Two stall signals: the runner's post-replacement verdict (~8s) and this
  // viewer's CDP probe failures (~3s, the cursor probes stop answering).
  const rendererStalledSec = Math.round((isola.metrics.rendererStalledMs || 0) / 1000);
  const rendererStallVisible = isola.metrics.rendererStalled
    || (isola.metrics.cdpProbeFailStreak >= 3 && isola.metrics.cdpProbeFailAgoMs >= 0 && isola.metrics.cdpProbeFailAgoMs < 15000);
  // Second freeze shape: empty paint images with a healthy renderer. A total
  // that stops growing = recovered, so the badge clears rather than lingers.
  const captureEmptyTotal = isola.metrics.captureEmptyFrames;
  const [captureEmptiesFresh, setCaptureEmptiesFresh] = useState(false);
  const captureEmptyTotalRef = useRef(0);
  useEffect(() => {
    if (captureEmptyTotal === captureEmptyTotalRef.current) return;
    captureEmptyTotalRef.current = captureEmptyTotal;
    if (captureEmptyTotal <= 0) {
      setCaptureEmptiesFresh(false);
      return;
    }
    setCaptureEmptiesFresh(true);
    const t = setTimeout(() => setCaptureEmptiesFresh(false), 10_000);
    return () => clearTimeout(t);
  }, [captureEmptyTotal]);
  const captureStallVisible = isola.metrics.captureFallback
    || (isola.metrics.captureHealthOk && isola.metrics.captureEmptyWindow >= 5 && captureEmptiesFresh);
  const containerStyle = CONTAINER_STYLE;

  // Total load time — from page mount to first decoded frame. Captured
  // exactly once per session (the first time isFirstFrame becomes true)
  // so subsequent reconnect/recovery frames don't overwrite it.
  const mountTimeRef = useRef(performance.now());
  const [loadMs, setLoadMs] = useState<number | null>(null);
  useEffect(() => {
    if (isFirstFrame && loadMs === null && !streamError) {
      setLoadMs(Math.round(performance.now() - mountTimeRef.current));
    }
  }, [isFirstFrame, loadMs, streamError]);
  const loadSec = loadMs !== null ? (loadMs / 1000).toFixed(2) : null;

  const gapMs = isolaMetrics.playoutLagMs;
  const fps = isolaMetrics.recentFps > 0 ? isolaMetrics.recentFps : 0;
  const fpsDisplay = fps > 0 && fps <= 120 ? fps : (fps > 120 ? 0 : fps);
  const latencyText = gapMs > 0 ? `${Math.round(gapMs)}ms` : fpsDisplay > 0 ? '…' : '—';
  const fpsText = fpsDisplay > 0 ? fpsDisplay.toFixed(1) : (isConnected ? '…' : '—');
  const latencyColor =
    gapMs <= 0 ? 'text-zinc-400 dark:text-gray-600' :
    gapMs <= 50 ? 'text-emerald-600 dark:text-emerald-400' :
    gapMs <= 150 ? 'text-yellow-600 dark:text-yellow-400' :
    'text-red-600 dark:text-red-400';
  const fpsColor =
    fpsDisplay <= 0 ? 'text-zinc-400 dark:text-gray-600' :
    fpsDisplay >= 25 ? 'text-emerald-600 dark:text-emerald-400' :
    fpsDisplay >= 15 ? 'text-yellow-600 dark:text-yellow-400' :
    'text-red-600 dark:text-red-400';

  // Collected in one place (./viewer/debugInfo) so the copied text and the
  // window.__isolaViewerDebug hook always report the same thing. Build identity
  // is read once here (it is fixed for the page life) to keep the memo deps
  // simple and exhaustive.
  const appVersion = getVersion();
  const appCommit = getCommit();
  const debugInfo = React.useMemo(() => buildDebugInfo({
    transport,
    sessionId: id,
    targetUrl: sessionConfigRef.current.targetUrl || seedTargetUrl,
    resolution: sessionConfigRef.current.resolution || sessionParams.resolution,
    frameRate: sessionParams.frameRate,
    browserType: sessionParams.browserType || sessionConfigRef.current.browserType,
    timezone: sessionParams.timezone,
    locale: sessionParams.locale,
    torEnabled: sessionParams.torEnabled || sessionConfigRef.current.torEnabled,
    torCountry: sessionParams.torCountry,
    status,
    viewOnly,
    shadow,
    viewerCount,
    remainingSec,
    isUnlimited,
    quality,
    loadMs,
    networkCaptureEnabled,
    browserTabCount: isola.browserTabs.length,
    isConnected,
    isFirstFrame,
    streamError,
    isReconnecting,
    clipboardSynced,
    showOverlay,
    blankCover,
    showError,
    errorText,
    sessionError,
    audioActive,
    audioMuted,
    restarting,
    reconnects: connectionGeneration,
    version: appVersion,
    commit: appCommit,
    latencyText,
    fpsText,
    metrics: isolaMetrics,
  }), [
    transport, id, seedTargetUrl, status, viewOnly, shadow, viewerCount,
    remainingSec, isUnlimited, quality, loadMs, networkCaptureEnabled,
    isola.browserTabs.length, isConnected, isFirstFrame, streamError,
    isReconnecting, clipboardSynced, showOverlay, blankCover, showError,
    errorText, sessionError, audioActive, audioMuted, restarting,
    connectionGeneration, appVersion, appCommit,
    latencyText, fpsText, isolaMetrics,
    sessionParams,
  ]);

  useEffect(() => {
    const target = window as Window & { __isolaViewerDebug?: unknown };
    target.__isolaViewerDebug = debugInfo;
  }, [debugInfo]);

  const copyDebugOverlay = useCallback(async () => {
    const ok = await copyTextToClipboard(formatDebugInfo(debugInfo));
    if (ok) {
      setDebugCopied(true);
      window.setTimeout(() => setDebugCopied(false), 2000);
    } else {
      setDebugCopyFailed(true);
      window.setTimeout(() => setDebugCopyFailed(false), 2000);
    }
  }, [debugInfo]);

  useIsolaMonitorEvents(netEntriesRef, setNetEntries, consoleRef, setConsoleEntries, cookieRef, setCookieEntries, setDocHeaders, netPanel !== 'off');

    // Wrap toolbar + canvas in plugin providers
  // Toolbar is hidden when ?hide_toolbar=1 is present
  const toolbarAndCanvas = (
    <>
      <ViewerToolbar
        hideToolbar={hideToolbar}
        id={id}
        showOverlay={showOverlay}
        statusText={statusText}
        isReconnecting={isReconnecting}
        isConnected={isConnected}
        isola={isola}
        viewerCount={viewerCount}
        remainingSec={remainingSec}
        isUnlimited={isUnlimited}
        status={status}
        torEnabled={torEnabled}
        torCountry={torCountry}
        torExitIp={torExitIp}
        torExitCountry={torExitCountry}
        sessionParams={sessionParams}
        extendAvailable={extendAvailable}
        viewOnly={viewOnly}
        onExtend={extend}
        isFullscreen={isFullscreen}
        tabBarSlotRef={tabBarSlotRef}
        navSlotRef={navSlotRef}
        agentBar={agentBar}
        rendererStallVisible={rendererStallVisible}
        rendererStalledSec={rendererStalledSec}
        captureStallVisible={captureStallVisible}
        clipboardSynced={clipboardSynced}
        menuOpen={menuOpen}
        setMenuOpen={setMenuOpen}
        audioMuted={audioMuted}
        toggleAudio={toggleAudio}
        toggleFullscreen={toggleFullscreen}
        debugEnabled={debugEnabled}
        toggleDebug={toggleDebug}
        networkCaptureEnabled={networkCaptureEnabled}
        captureEnabled={captureEnabled}
        captureState={capture.state}
        captureStatus={capture.status}
        captureSummary={capture.summary}
        captureError={capture.error}
        onToggleCapture={toggleCapture}
        onToggleCapturePanel={toggleCapturePanel}
        onOpenCaptures={openCaptures}
        captureHasKey={captureHasKey}
        netPanel={netPanel}
        setNetPanel={changeNetPanel}
        capturePanel={capturePanel}
        openNetworkPopOut={openNetworkPopOut}
        onOpenSessionData={() => setSessionDataOpen(true)}
        notice={notice}
        onDismissNotice={() => setNotice(null)}
        handleShare={handleShare}
        agent={canInvite ? agent : null}
        toolbarButtons={toolbarButtons}
        restarting={restarting}
        sessionTargetUrl={seedTargetUrl}
        handleRestart={handleRestart}
        handleEndSession={handleEndSession}
        onRecoverRenderer={() => isola.recoverRenderer()}
      />
      {canInvite && <AgentNote />}
      {canInvite && <AgentBanner agent={agent} tabCount={isola.browserTabs.length} />}
      {canInvite && <div ref={setAgentBar} className="order-2 shrink-0" />}
      <ViewerStreamShell
        shellRef={shellRef}
        canvasRef={canvasRef}
        containerStyle={containerStyle}
        networkCaptureEnabled={networkCaptureEnabled}
        netPanel={netPanel}
        netEntries={netEntries}
        consoleEntries={consoleEntries}
        cookieEntries={cookieEntries}
        docHeaders={docHeaders}
        onIntel={onIntel}
        intelDisabled={!isIntelEnabled()}
        netTab={netTab}
        setNetTab={setNetTab}
        setNetPanel={changeNetPanel}
        openNetworkPopOut={openNetworkPopOut}
        capturePanel={capturePanel}
        setCapturePanel={changeCapturePanel}
        captureArchiveId={capture.archiveId || id || ''}
        captureStatus={capture.status}
        openCaptures={openCaptures}
        savedHashes={capture.savedHashes}
        browserTabs={isola.browserTabs}
        theme={theme}
        // The dock lives inside the stream shell so it clears the toolbar and
        // the tab strip like the other overlays. '' = not shown (view-only
        // shares have no session token, so seeding is not offered at all).
        sessionDataSessionId={sessionDataOpen && id && !viewOnly ? id : ''}
        sessionDataToken={sessionTokenRef.current}
        onCloseSessionData={closeSessionData}
      />
      <ViewerDebugOverlay
        enabled={debugEnabled}
        transport={transport}
        id={id}
        debugCopied={debugCopied}
        debugCopyFailed={debugCopyFailed}
        copyDebugOverlay={copyDebugOverlay}
        toggleDebug={toggleDebug}
        latencyColor={latencyColor}
        latencyText={latencyText}
        fpsColor={fpsColor}
        fpsText={fpsText}
        isolaMetrics={isolaMetrics}
        loadMs={loadMs}
        loadSec={loadSec}
        quality={quality}
        rendererStallVisible={rendererStallVisible}
        rendererStalledSec={rendererStalledSec}
        sessionParams={sessionParams}
      />

      {/* Status overlay — restart wins over the regular overlay so any
          error flash from the previous session is hidden behind the
          "Restarting session…" UI. */}
      {restarting && (
        <LoadingOverlay status="restarting" isReconnecting={false} isRestarting={true} />
      )}

      {!launch.active && !restarting && showOverlay && (
        <LoadingOverlay status={status} isReconnecting={false} />
      )}

      {!launch.active && !restarting && isReconnecting && (
        <LoadingOverlay status="reconnecting" isReconnecting={true} />
      )}

      {blankCover && (
        <div className="absolute inset-0 bg-zinc-200 dark:bg-gray-950" />
      )}

      {showError && (
        <div className="absolute inset-0 z-50 flex flex-col items-center justify-center bg-zinc-100 dark:bg-[#030712]">
          <div className="mb-8 opacity-60">
            <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512" className="w-20 h-20" style={{ overflow: 'visible' }}>
              <g transform="translate(256, 270)">
                <path d="M 0 50 L 110 0 L 0 -50 L -110 0 Z" className="fill-zinc-300 dark:fill-[#1a2024]" />
                <path d="M -110 0 L 0 50 L 0 85 L -110 35 Z" className="fill-zinc-200 dark:fill-[#0f1418]" />
                <path d="M 110 0 L 0 50 L 0 85 L 110 35 Z" className="fill-zinc-100 dark:fill-[#0a0e10]" />
                <path d="M 0 -20 L 100 -65 L 0 -110 L -100 -65 Z" fill="none" className="stroke-cyan-600 dark:stroke-[#00e5ff]" strokeWidth="10" strokeLinejoin="miter" opacity="0.6" />
                <path d="M -100 -65 L 0 -20 L 0 5 L -100 -40 Z" fill="none" className="stroke-cyan-600 dark:stroke-[#00e5ff]" strokeWidth="10" strokeLinejoin="miter" opacity="0.6" />
                <path d="M 100 -65 L 0 -20 L 0 5 L 100 -40 Z" fill="none" className="stroke-cyan-600 dark:stroke-[#00e5ff]" strokeWidth="10" strokeLinejoin="miter" opacity="0.6" />
                <path d="M 0 -85 L 85 -125 L 0 -165 L -85 -125 Z" className="fill-zinc-700 dark:fill-white" opacity="0.7" />
                <path d="M -85 -125 L 0 -85 L 0 -65 L -85 -105 Z" className="fill-zinc-600 dark:fill-[#e0e0e0]" opacity="0.6" />
                <path d="M 85 -125 L 0 -85 L 0 -65 L 85 -105 Z" className="fill-zinc-500 dark:fill-[#cccccc]" opacity="0.6" />
              </g>
            </svg>
          </div>
          <p className="text-xs font-mono text-zinc-500 dark:text-[#4b5563] mb-4 tracking-wider uppercase">
            Session {id?.slice(0, 8)}
          </p>
          <p className="text-sm font-mono text-red-600 dark:text-[#f87171] mb-2">{errorText}</p>
          <p className="text-xs font-mono text-zinc-500 dark:text-[#6b7280] mb-10 max-w-sm text-center">
            {sessionErrorDetail(sessionError || '', sessionErrorCode)}
          </p>
          <div className="flex items-center">
            <Link
              to={seedTargetUrl ? `/?q=${encodeURIComponent(seedTargetUrl)}` : '/'}
              className="text-xs font-mono text-cyan-700 dark:text-[#00e5ff] hover:text-cyan-500 dark:hover:text-cyan-300 hover:underline underline-offset-4 decoration-cyan-700/40 dark:decoration-[#00e5ff]/40 transition-colors duration-150"
            >
              New session →
            </Link>
          </div>
        </div>
      )}
    </>
  );

  // Nest plugin providers
  const wrapped = providers.reduceRight(
    (children, Provider) => (
      <Provider sessionId={id!} viewOnly={viewOnly}>{children}</Provider>
    ),
    toolbarAndCanvas
  );

  // h-full, not h-screen: in fullscreen the app must fill the top-layer
  // element's height, and 100vh can keep the windowed height (leaving black
  // bands above and below the stream). The 100% chain is set in index.css.
  return <div className="flex flex-col h-full bg-zinc-200 dark:bg-gray-950 relative">{wrapped}</div>;
}

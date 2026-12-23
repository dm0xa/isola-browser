import React from 'react';
import { Link } from 'react-router-dom';
import {
  Bot, Share2, X, Check, RotateCw, Bug, Maximize2, Minimize2, MoreVertical,
  Activity, SignalLow, SignalMedium, ExternalLink, AlertTriangle, Circle, Download, Cookie, Eye, Volume2, VolumeX,
} from 'lucide-react';
import { AudioToggleButton } from '../../components/AudioToggleButton';
import { IsolaLogo } from '../../components/IsolaLogo';
import SessionTimeControl from '../../components/SessionTimeControl';
import type { useIsolaStream } from '../../hooks/useIsolaStream';
import type { ToolbarButton } from '../../plugins/types';
import type { CaptureStatus, CaptureStopResult } from '../../lib/captureApi';
import { getIsolaTabs } from '../../lib/config';
import { formatBytes, formatDuration } from '../../lib/captureFormat';
import type { CaptureState } from '../../hooks/useCaptureRecording';
import type { InvitedAgent } from '../../hooks/useInvitedAgent';
import { AgentControl } from './AgentControl';
import { MenuDivider, MenuHeading, ViewerMenuItem } from './ViewerMenuItem';
import { useArmedClick } from './useArmedClick';
import { useNarrow } from './useNarrow';
import { useRecordingElapsed } from './useRecordingElapsed';
import { sessionParamsTooltip, type SessionParams } from '../../lib/sessionParams';

export type ViewerToolbarProps = {
  hideToolbar: boolean;
  id: string | undefined;
  showOverlay: boolean;
  statusText: string;
  isReconnecting: boolean;
  isConnected: boolean;
  isola: ReturnType<typeof useIsolaStream>;
  viewerCount: number;
  remainingSec: number;
  isUnlimited: boolean;
  status: string;
  torEnabled?: boolean;
  torCountry?: string;
  /** Exit relay the Tor circuit uses (empty when unknown). */
  torExitIp?: string;
  torExitCountry?: string;
  /** Stored launch parameters, shown on hover over the session id. */
  sessionParams: SessionParams;
  extendAvailable: boolean;
  viewOnly: boolean;
  onExtend: () => Promise<boolean>;
  isFullscreen: boolean;
  /** Filled by the stream hook: the tabs, and the address row. */
  tabBarSlotRef: React.RefObject<HTMLDivElement | null>;
  navSlotRef: React.RefObject<HTMLDivElement | null>;
  /** Phone layout: the bar under the page that takes the agent's controls. */
  agentBar?: HTMLElement | null;
  rendererStallVisible: boolean;
  rendererStalledSec: number;
  captureStallVisible: boolean;
  clipboardSynced: boolean;
  menuOpen: boolean;
  setMenuOpen: React.Dispatch<React.SetStateAction<boolean>>;
  audioMuted: boolean;
  toggleAudio: () => void;
  toggleFullscreen: () => void;
  debugEnabled: boolean;
  toggleDebug: () => void;
  networkCaptureEnabled: boolean;
  /** The deployment offers resource capture (GET /api/config capture_enabled). */
  captureEnabled: boolean;
  captureState: CaptureState;
  captureStatus: CaptureStatus | null;
  captureSummary: CaptureStopResult | null;
  captureError: string;
  onToggleCapture: () => void;
  /** Open/close the saved-resources overlay (the route stays for ↗ new tab). */
  onToggleCapturePanel: () => void;
  /** Open the saved-resources review page in a new browser tab. */
  onOpenCaptures: () => void;
  /** True when this browser holds the archive key for the session. */
  captureHasKey: boolean;
  netPanel: import('../../components/IsolaNetworkPanel').PanelLayout | 'off';
  setNetPanel: (next: import('../../components/IsolaNetworkPanel').PanelLayout | 'off') => void;
  capturePanel: import('../../components/IsolaNetworkPanel').PanelLayout | 'off';
  openNetworkPopOut: () => void;
  /** Open the live custom-data dialog (cookies/headers/storage). */
  onOpenSessionData: () => void;
  /** Result of the last session action; failures stay until dismissed. */
  notice: { text: string; error?: boolean; pending?: boolean; link?: string } | null;
  onDismissNotice: () => void;
  handleShare: () => void;
  /** The invited AI agent; null when this viewer cannot invite one. */
  agent?: InvitedAgent | null;
  toolbarButtons: ToolbarButton[];
  restarting: boolean;
  sessionTargetUrl: string;
  handleRestart: () => void;
  handleEndSession: () => void;
  onRecoverRenderer: () => void;
};

export function ViewerToolbar(props: ViewerToolbarProps) {
  const {
    hideToolbar, id, showOverlay, statusText, isReconnecting, isConnected, isola, viewerCount,
    remainingSec, isUnlimited, status, torEnabled, torCountry, torExitIp, torExitCountry, sessionParams, extendAvailable, viewOnly, onExtend, isFullscreen,
    tabBarSlotRef, navSlotRef, agentBar, rendererStallVisible, rendererStalledSec, captureStallVisible, clipboardSynced,
    menuOpen, setMenuOpen, audioMuted, toggleAudio, toggleFullscreen, debugEnabled,
    toggleDebug, networkCaptureEnabled, captureEnabled, captureState, captureStatus,
    captureSummary, captureError, onToggleCapture, onToggleCapturePanel, onOpenCaptures, captureHasKey,
    netPanel, setNetPanel, capturePanel, openNetworkPopOut, onOpenSessionData,
    notice, onDismissNotice, handleShare, agent, toolbarButtons, restarting, sessionTargetUrl, handleRestart, handleEndSession,
    onRecoverRenderer,
  } = props;
  const narrow = useNarrow();
  // The Tor badge mounts one frame before it becomes visible, so the
  // opacity-0 → 100 transition actually runs instead of snapping in.
  const [torMounted, setTorMounted] = React.useState(false);
  const [torVisible, setTorVisible] = React.useState(false);
  React.useEffect(() => {
    if (!torEnabled) {
      setTorVisible(false);
      return;
    }
    setTorMounted(true);
    let inner = 0;
    const outer = requestAnimationFrame(() => {
      inner = requestAnimationFrame(() => setTorVisible(true));
    });
    return () => {
      cancelAnimationFrame(outer);
      cancelAnimationFrame(inner);
    };
  }, [torEnabled]);
  // The REC chip counts up locally between status polls (the hook only polls
  // every 5 s); `now` re-renders it once a second while recording.
  const recElapsed = useRecordingElapsed(captureState === 'recording', captureStatus?.started_at);
  // A recording is one-shot per session. After Stop (or after reloading a
  // viewer for a recording started elsewhere) the archive is final, so the row
  // reports it as saved instead of offering a start the backend refuses.
  const savedItems = captureSummary?.items ?? captureStatus?.items ?? 0;
  const savedBytes = captureSummary?.bytes ?? captureStatus?.bytes ?? 0;
  // End session takes two clicks. The first arms the button; the second, while
  // it stays armed, actually ends. A stray single click no longer kills the
  // session. A quick double-click still counts, because the first click arms
  // and the second lands inside the window.
  const { armed: endArmed, buttonRef: endBtnRef, onClick: onEndClick } = useArmedClick(handleEndSession);
  // Keyboard use of the session menu: focus moves into it on open, Escape
  // closes it and returns focus to the ⋮ trigger, arrow keys walk its rows.
  const menuTriggerRef = React.useRef<HTMLButtonElement>(null);
  const menuPanelRef = React.useRef<HTMLDivElement>(null);
  const [inviting, setInviting] = React.useState(false);
  const closeInvite = React.useCallback(() => {
    setInviting(false);
    menuTriggerRef.current?.focus();
  }, []);
  React.useEffect(() => {
    if (!menuOpen) return;
    const rows = () => Array.from(menuPanelRef.current?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') ?? []);
    rows()[0]?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setMenuOpen(false);
        menuTriggerRef.current?.focus();
        return;
      }
      if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
      const items = rows();
      if (items.length === 0) return;
      e.preventDefault();
      const i = items.indexOf(document.activeElement as HTMLButtonElement);
      const next = e.key === 'ArrowDown'
        ? (i + 1) % items.length
        : i <= 0 ? items.length - 1 : i - 1;
      items[next].focus();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [menuOpen, setMenuOpen]);
  if (hideToolbar) return null;

  // Fullscreen folds both rows into one line, address first. `contents` drops
  // the row boxes, and the order classes below place their children.
  const oneLine = isFullscreen && !narrow;
  // Without the address row (a watcher, or tabs switched off) the status chips
  // move up beside the clock.
  const hasAddressRow = !viewOnly && getIsolaTabs();
  const chips = (
    <>
      {/* Mounted on the first Tor session so it can fade in instead of
          popping; stays mounted afterwards so toggling off fades out. */}
      {torMounted && (
        <span
          aria-hidden={!torVisible}
          className={`flex items-center gap-1 rounded px-1.5 py-0.5 text-[10px] font-mono uppercase tracking-wider text-purple-700 ring-1 ring-inset ring-purple-500/40 bg-purple-500/10 dark:text-purple-300 shrink-0 transition-opacity duration-700 ease-out motion-reduce:transition-none ${
            torVisible ? 'opacity-100' : 'opacity-0'
          }`}
          title={torExitIp
            ? `This session's traffic exits Tor at ${torExitIp}${torExitCountry ? ` (${torExitCountry.toUpperCase()})` : ''}, as of session start`
            : `This session's traffic is routed through Tor${torCountry ? ` (exit: ${torCountry})` : ''}`}
        >
          <svg
            xmlns="http://www.w3.org/2000/svg"
            viewBox="0 0 24 24"
            className="w-2.5 h-2.5"
            fill="none"
            stroke="currentColor"
            strokeWidth="2"
            aria-hidden
          >
            <circle cx="12" cy="12" r="10" />
            <circle cx="12" cy="12" r="6" />
            <circle cx="12" cy="12" r="2" />
          </svg>
          Tor{torExitCountry || torCountry ? ` · ${torExitCountry || torCountry}` : ''}
        </span>
      )}
      {showOverlay && (
        <span className="text-xs text-zinc-600 dark:text-gray-500">{statusText}</span>
      )}
      {isReconnecting && (
        <span className="text-xs text-yellow-600 dark:text-yellow-400 font-mono animate-pulse">Reconnecting...</span>
      )}
      {/* A good connection needs no icon; the menu's last line always tells. */}
      {isConnected && isola.metrics.netQuality !== 'good' && (
        <span
          className={`flex items-center ${
            isola.metrics.netQuality === 'bad'
              ? 'text-red-500'
              : 'text-yellow-500'
          }`}
          title={`Stream quality: ${isola.metrics.netQuality}${isola.metrics.rttMs !== null ? ` · RTT ${isola.metrics.rttMs} ms` : ''}`}
        >
          {isola.metrics.netQuality === 'bad'
            ? <SignalLow size={13} />
            : <SignalMedium size={13} />}
        </span>
      )}
      {viewerCount > 0 && (
        <span className="hidden sm:flex items-center gap-1 text-xs text-zinc-500 dark:text-gray-400 font-mono ml-1" title={`${viewerCount} watcher${viewerCount !== 1 ? 's' : ''}`}>
          <Eye size={12} aria-hidden />
          {viewerCount}
        </span>
      )}
      {captureState === 'recording' && (
        <button
          type="button"
          onClick={onToggleCapturePanel}
          title="Recording downloaded resources — click to open the saved files"
          className="flex items-center gap-1 whitespace-nowrap rounded px-1.5 py-0.5 text-[10px] font-mono text-red-700 ring-1 ring-inset ring-red-500/40 bg-red-500/10 hover:bg-red-500/20 dark:text-red-300"
        >
          <span className="h-1.5 w-1.5 rounded-full bg-red-500 animate-pulse" aria-hidden />
          REC {formatDuration(recElapsed ?? 0)} · {formatBytes(captureStatus?.bytes ?? 0)}
        </button>
      )}
      {captureState !== 'recording' && savedItems > 0 && (
        <button
          type="button"
          onClick={onToggleCapturePanel}
          title="Open the saved resources recorded in this session"
          className="flex items-center gap-1 whitespace-nowrap rounded px-1.5 py-0.5 text-[10px] font-mono text-emerald-700 ring-1 ring-inset ring-emerald-500/40 bg-emerald-500/10 hover:bg-emerald-500/20 dark:text-emerald-300"
        >
          Saved {savedItems} {savedItems === 1 ? 'file' : 'files'} · {formatBytes(savedBytes)}
        </button>
      )}
      {captureError && (
        <span
          title={captureError}
          className="flex items-center gap-1 whitespace-nowrap rounded px-1.5 py-0.5 text-[10px] font-mono text-red-700 ring-1 ring-inset ring-red-500/40 bg-red-500/10 dark:text-red-300"
        >
          <AlertTriangle size={11} aria-hidden />
          capture failed
        </span>
      )}
      {rendererStallVisible && (
        <button
          onClick={() => onRecoverRenderer()}
          title={
            rendererStalledSec > 0
              ? `The sandbox's page renderer stopped producing frames ${rendererStalledSec}s ago, which freezes the picture. Click to replace the renderer and reload the tab.`
              : 'The sandbox is not answering its own probes for the page renderer. Click to replace the renderer and reload the tab.'
          }
          className="flex items-center gap-1 whitespace-nowrap rounded px-1.5 py-0.5 text-xs font-mono text-amber-700 ring-1 ring-inset ring-amber-500/40 bg-amber-500/10 hover:bg-amber-500/20 dark:text-amber-300 mr-1"
        >
          <AlertTriangle size={12} aria-hidden />
          {rendererStalledSec > 0 ? `renderer stuck ${rendererStalledSec}s` : 'renderer not responding'}
          <span className="font-sans font-medium">recover</span>
        </button>
      )}
      {captureStallVisible && !rendererStallVisible && (
        <span
          title={`The sandbox's compositor is returning empty frames (${isola.metrics.captureEmptyWindow} in the last 10s)${
            isola.metrics.captureFallback ? ', so frames are being driven from screenshots' : ''
          }. The page itself is running; the picture recovers on its own.`}
          className="flex items-center gap-1 whitespace-nowrap rounded px-1.5 py-0.5 text-xs font-mono text-amber-700 ring-1 ring-inset ring-amber-500/40 bg-amber-500/10 dark:text-amber-300 mr-1"
        >
          <AlertTriangle size={12} aria-hidden />
          capture stalled{isola.metrics.captureFallback ? ' — recovering' : ''}
        </span>
      )}
      {clipboardSynced && (
        <span className="hidden sm:inline text-xs text-emerald-600 dark:text-emerald-400 font-mono transition-opacity mr-1">Synced</span>
      )}
    </>
  );

  return (
    <div className={`relative z-50 shrink-0 ${oneLine ? 'flex h-11 items-center gap-2 bg-[#dcdce1] px-3 dark:bg-[#080d17]' : ''}`}>
      <div className={oneLine ? 'contents' : 'flex h-12 items-center gap-1 bg-[#dcdce1] pl-3 pr-1 sm:h-10 sm:gap-2 sm:pr-3 dark:bg-[#080d17]'}>
        <Link to="/" className="order-1 shrink-0" title="Home">
          <IsolaLogo className="w-8 h-8 mt-1" glow={false} />
        </Link>
        <div ref={tabBarSlotRef} className={`order-3 h-full min-w-0 flex-1 ${oneLine ? 'self-end' : ''}`} />
        <div className="order-5 flex shrink-0 items-center gap-1">
          {!hasAddressRow && chips}
          <SessionTimeControl
            remainingSec={remainingSec}
            isUnlimited={isUnlimited}
            status={status}
            extendAvailable={extendAvailable}
            viewOnly={viewOnly}
            onExtend={onExtend}
          />
          {viewOnly && (
            <span className="text-xs text-zinc-600 dark:text-gray-500 font-mono bg-zinc-300 dark:bg-gray-800 px-2 py-0.5 rounded">
              watch only
            </span>
          )}
          {!narrow && (
            <AudioToggleButton
              muted={audioMuted}
              onToggle={() => { void toggleAudio(); }}
              disabled={!isConnected}
            />
          )}

          {/* Secondary session actions behind a 3-dots menu. The time-critical
              ones are pinned out: End is its own button, and Extend lives in
              the session clock. */}
          <div className="relative">
            <button
              ref={menuTriggerRef}
              onClick={() => setMenuOpen((v) => !v)}
              title="Session actions"
              aria-label="Session actions"
              aria-haspopup="menu"
              aria-expanded={menuOpen}
              className={`p-1.5 max-sm:p-3 rounded transition-colors ${
                menuOpen
                  ? 'bg-zinc-400/40 dark:bg-gray-800 text-zinc-900 dark:text-white'
                  : 'text-zinc-600 dark:text-gray-400 hover:text-zinc-900 dark:hover:text-white hover:bg-zinc-400/40 dark:hover:bg-gray-800'
              }`}
            >
              <MoreVertical size={16} />
            </button>
            {menuOpen && (
              <>
                <div
                  className="fixed inset-0 z-40"
                  onClick={() => setMenuOpen(false)}
                  onContextMenu={(e) => { e.preventDefault(); setMenuOpen(false); }}
                />
                <div
                  ref={menuPanelRef}
                  role="menu"
                  className="absolute right-0 top-full z-50 mt-1 max-h-[calc(100dvh-4rem)] w-64 overflow-y-auto rounded-xl border border-zinc-200 dark:border-gray-700 bg-white dark:bg-gray-900 py-1 shadow-2xl text-[13px]"
                >
                  {isConnected && (
                    <ViewerMenuItem
                      icon={document.fullscreenElement ? <Minimize2 size={15} /> : <Maximize2 size={15} />}
                      label={document.fullscreenElement ? 'Exit fullscreen' : 'Enter fullscreen'}
                      onClick={() => { setMenuOpen(false); toggleFullscreen(); }}
                    />
                  )}
                  {narrow && isConnected && (
                    <ViewerMenuItem
                      icon={audioMuted ? <VolumeX size={15} /> : <Volume2 size={15} />}
                      label={audioMuted ? 'Unmute audio' : 'Mute audio'}
                      onClick={() => { setMenuOpen(false); toggleAudio(); }}
                    />
                  )}
                  {!viewOnly && (
                    <ViewerMenuItem
                      icon={<RotateCw size={15} className={restarting ? 'animate-spin' : ''} />}
                      label={restarting ? 'Restarting session…' : 'Restart session'}
                      disabled={restarting || !sessionTargetUrl}
                      onClick={() => { setMenuOpen(false); void handleRestart(); }}
                    />
                  )}
                  {!viewOnly && <MenuHeading>Work with others</MenuHeading>}
                  {agent && (
                    <ViewerMenuItem
                      icon={<Bot size={15} />}
                      label="Invite an agent…"
                      disabled={!isConnected || agent.status.state !== 'none'}
                      title={!isConnected
                        ? 'Available once the stream connects'
                        : agent.status.state !== 'none' ? 'One agent at a time' : undefined}
                      onClick={() => { setMenuOpen(false); agent.clearError(); setInviting(true); }}
                    />
                  )}
                  {!viewOnly && (
                    <ViewerMenuItem
                      icon={<Share2 size={15} />}
                      label="Copy share link"
                      onClick={() => { setMenuOpen(false); void handleShare(); }}
                    />
                  )}
                  <MenuHeading>Inspect the page</MenuHeading>
                  {/* Network panel toggle — only shown when the sandbox was
                      launched with CDP network/console capture enabled (every
                      isola session). Default is OFF; user must explicitly
                      opt in from this menu row to see the panel split, even
                      though the capture itself has been streaming all along
                      so their history is already populated when they opt in. */}
                  {networkCaptureEnabled && (
                    <div className={`flex items-center ${netPanel !== 'off' ? 'bg-cyan-500/10' : ''}`}>
                      <div className="min-w-0 flex-1">
                        <ViewerMenuItem
                          icon={<Activity size={15} />}
                          label="Network panel"
                              toggled={netPanel !== 'off'}
                          onClick={() => {
                            setMenuOpen(false);
                            setNetPanel(netPanel === 'off' ? 'bottom' : 'off');
                          }}
                        />
                      </div>
                      {/* Trailing action: open the same monitor in a standalone
                          browser tab. Kept as a sibling button (not nested)
                          so the row stays semantically valid. */}
                      <button
                        type="button"
                        title="Open network monitor in a new tab"
                        aria-label="Open network monitor in a new tab"
                        onClick={() => { setMenuOpen(false); openNetworkPopOut(); }}
                        className="mr-1.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-zinc-400 transition-colors hover:bg-zinc-300/70 hover:text-cyan-500 dark:text-gray-500 dark:hover:bg-gray-700 dark:hover:text-cyan-400"
                      >
                        <ExternalLink size={15} />
                      </button>
                    </div>
                  )}
                  {/* Resource capture: downloads every response body the
                      sandbox fetches into a host-side archive, reviewable
                      after the session is gone. Disabled (not hidden) when the
                      operator turned capture off, so the row is discoverable
                      and explains itself. */}
                  {!viewOnly && (
                    <ViewerMenuItem
                      icon={<Circle size={15} className={captureState === 'recording' ? 'fill-red-500 text-red-500' : captureState === 'stopped' ? 'fill-emerald-500 text-emerald-500' : ''} />}
                      label={captureState === 'recording' ? 'Stop recording' : captureState === 'stopped' ? 'Recording saved' : 'Record files'}
                      toggled={captureState === 'recording'}
                      title={!captureEnabled ? 'Resource capture is off on this deployment' : !isConnected ? 'Available once the stream connects' : undefined}
                      disabled={
                        !captureEnabled ||
                        !isConnected ||
                        captureState === 'starting' ||
                        captureState === 'stopping' ||
                        captureState === 'stopped'
                      }
                      onClick={() => { setMenuOpen(false); onToggleCapture(); }}
                    />
                  )}
                  {/* Saved resources overlay: the same archive the review page
                      shows, docked beside the stream. Disabled until this
                      browser holds an archive key (i.e. a recording was
                      started here), so it never opens onto a dead panel. */}
                  {!viewOnly && (
                    <div className={`flex items-center ${capturePanel !== 'off' ? 'bg-cyan-500/10' : ''}`}>
                      <div className="min-w-0 flex-1">
                        <ViewerMenuItem
                          icon={<Download size={15} />}
                          label="Saved files"
                              toggled={capturePanel !== 'off'}
                          title={!captureHasKey ? 'Record files first to save them here' : 'Show the saved files beside the stream'}
                          disabled={!captureEnabled || !captureHasKey}
                          onClick={() => { setMenuOpen(false); onToggleCapturePanel(); }}
                        />
                      </div>
                      <button
                        type="button"
                        title="Open saved resources in a new tab"
                        aria-label="Open saved resources in a new tab"
                        disabled={!captureHasKey}
                        onClick={() => { setMenuOpen(false); onOpenCaptures(); }}
                        className="mr-1.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-zinc-400 transition-colors hover:bg-zinc-300/70 hover:text-cyan-500 disabled:opacity-40 dark:text-gray-500 dark:hover:bg-gray-700 dark:hover:text-cyan-400"
                      >
                        <ExternalLink size={15} />
                      </button>
                    </div>
                  )}
                  {/* Live custom data: cookies, request headers and web
                      storage pushed into the running page. Owner-only —
                      a view-only share link has no session token. */}
                  {!viewOnly && (
                    <ViewerMenuItem
                      icon={<Cookie size={15} />}
                      label="Cookies and headers…"
                      disabled={!isConnected}
                      title={isConnected ? undefined : 'Available once the stream connects'}
                      onClick={() => { setMenuOpen(false); onOpenSessionData(); }}
                    />
                  )}
                  <ViewerMenuItem
                    icon={<Bug size={15} />}
                    label="Debug overlay"
                    toggled={debugEnabled}
                    onClick={() => { setMenuOpen(false); toggleDebug(); }}
                  />
                  {/* Dynamic plugin toolbar buttons (kept in the menu, same order as before) */}
                  {toolbarButtons.length > 0 && <MenuDivider />}
                  {toolbarButtons.map((btn) => (
                    <div key={btn.id} className="px-1 py-0.5">
                      <btn.component sessionId={id!} viewOnly={viewOnly} />
                    </div>
                  ))}
                  {/* Session and stream read-out; hover shows how it was launched. */}
                  <div
                    className="mt-1 cursor-help border-t border-zinc-200 px-3 py-2 text-[11px] tabular-nums text-zinc-600 dark:border-gray-700 dark:text-gray-400"
                    title={sessionParamsTooltip(id, sessionParams)}
                  >
                    Session <span className="font-mono">{id?.slice(0, 8)}</span>
                    {isConnected && <>, connection {isola.metrics.netQuality}</>}
                    {isConnected && isola.metrics.rttMs !== null && <>, {isola.metrics.rttMs} ms</>}
                  </div>
                </div>
              </>
            )}
          </div>

          {/* Exit fullscreen — shown only while fullscreen, next to the close
              button, so the toolbar can still collapse back on one click. */}
          {isFullscreen && (
            <button
              onClick={toggleFullscreen}
              title="Exit fullscreen"
              aria-label="Exit fullscreen"
              className="p-1.5 rounded text-zinc-600 dark:text-gray-400 hover:text-zinc-900 dark:hover:text-white hover:bg-zinc-400/40 dark:hover:bg-gray-800 transition-colors"
            >
              <Minimize2 size={16} />
            </button>
          )}

          {/* End session — pinned to the RIGHT of the 3-dots menu. Most
              destructive action, so it arms on the first click and ends on the
              second. */}
          {!viewOnly && (
            <button
              ref={endBtnRef}
              onClick={onEndClick}
              title={endArmed ? 'Click again to end session' : 'End session'}
              aria-label={endArmed ? 'Click again to end session' : 'End session'}
              className={`relative p-1.5 max-sm:p-3 transition-colors ${
                endArmed
                  ? 'rounded-r bg-red-600 text-white'
                  : 'rounded text-red-600 dark:text-red-400 hover:bg-red-500/10'
              }`}
            >
              <X size={16} aria-hidden />
              {/* Overlaid, so arming moves nothing under the pointer. */}
              {endArmed && (
                <span className="absolute right-full inset-y-0 flex items-center whitespace-nowrap rounded-l bg-red-600 pl-2.5 pr-1 text-xs font-medium">
                  End session?
                </span>
              )}
            </button>
          )}
        </div>
      </div>

      {/* The slots stay mounted: the stream hook fills them imperatively. */}
      <div
        className={oneLine
          ? 'contents'
          : hasAddressRow
          ? 'flex min-h-11 flex-wrap items-center gap-x-2 gap-y-1 bg-zinc-100 px-1 pb-1.5 pt-1 sm:flex-nowrap sm:px-3 sm:py-1 dark:bg-gray-900'
          : 'hidden'}
      >
        <div ref={navSlotRef} className={oneLine ? 'order-2 min-w-0 shrink basis-[28rem]' : 'min-w-[60%] flex-1 sm:min-w-0'} />
        <div className="order-4 flex shrink-0 flex-wrap items-center gap-2 empty:hidden">
          {hasAddressRow && chips}
          {agent && isConnected && <AgentControl agent={agent} inviting={inviting} onCloseInvite={closeInvite} bar={narrow ? agentBar : null} />}
        </div>
      </div>
      {notice && (
        <span
          role={notice.error ? 'alert' : 'status'}
          className={`absolute right-4 top-full z-50 mt-2 flex max-w-[calc(100vw-2rem)] items-center gap-2 rounded-md px-3 py-1.5 text-xs shadow-lg ring-1 ring-inset bg-white dark:bg-gray-900 ${
            notice.error
              ? 'text-red-700 ring-red-500/40 dark:text-red-300'
              : 'text-emerald-700 ring-emerald-500/40 dark:text-emerald-300'
          }`}
        >
          {notice.error
            ? <AlertTriangle size={13} aria-hidden className="shrink-0" />
            : !notice.pending && <Check size={13} aria-hidden className="shrink-0" />}
          <span className={notice.link ? 'whitespace-nowrap' : ''}>{notice.text}</span>
          {notice.link && (
            <input
              readOnly
              aria-label="Share link"
              value={notice.link}
              onFocus={(e) => e.currentTarget.select()}
              className="w-56 min-w-0 rounded border border-zinc-300 bg-transparent px-1.5 py-0.5 font-mono text-zinc-800 dark:border-gray-700 dark:text-gray-200"
            />
          )}
          {notice.error && (
            <button
              type="button"
              onClick={onDismissNotice}
              aria-label="Dismiss message"
              className="-mr-1 shrink-0 rounded p-0.5 transition-colors hover:bg-red-500/15"
            >
              <X size={13} aria-hidden />
            </button>
          )}
        </span>
      )}
    </div>
  );
}

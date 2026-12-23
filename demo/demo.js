/*
 * isola interface demo.
 *
 * This is a faithful, self-contained simulation of the isola client:
 * the landing page, the launch overlay and the viewer chrome are the same
 * shapes as the real React app, but nothing is provisioned and nothing is
 * streamed. The "remote browser" is a static drawing of example.com, so the
 * demo can be hosted as plain static files and never requests that page.
 *
 * Real app equivalents:
 *   landing page        frontend/src/pages/LandingPage.tsx
 *   launch phases       frontend/src/components/LoadingOverlay.tsx
 *   tab strip           frontend/src/hooks/useIsolaStream.ts (rebuildTabBar)
 *   tab list            frontend/src/hooks/isola/tabList.ts
 *   session clock       frontend/src/components/SessionTimeControl.tsx
 *   session actions     frontend/src/pages/viewer/ViewerToolbar.tsx
 *   network panel       network.js, from frontend/src/components/IsolaNetworkPanel.tsx
 *   invited agent       agent.js, from frontend/src/pages/viewer/AgentControl.tsx
 */
(() => {
  'use strict';

  const GITHUB_URL = 'https://github.com/dm0xa/isola-browser';
  const DEMO_URL = 'https://example.com';
  const DEMO_HOST = 'example.com';
  const TOUR_STEPS = [
    {
      target: '#isola-tabs',
      tight: true,
      title: 'Tabs',
      body: 'Tabs sit on the top row, like in any browser. This demo has one example.com tab and new tabs are disabled.',
    },
    {
      target: '#isola-tabbar',
      title: 'Address row',
      body: 'Back, forward, reload and the address bar. Session status, such as Tor, shows at the right end. The URL is fixed in this demo.',
    },
    {
      target: '#session-clock',
      title: 'Session clock',
      body: 'Ten minutes by default. +5 min extends up to 30 minutes; at the cap the extend control disappears.',
    },
    {
      target: '#example-page',
      title: 'The page area',
      body: 'This example.com page is drawn locally — no request is made. In isola this area would be a live, interactive view of a disposable Chromium container’s screen — clicks, typing and scrolling go straight to the remote browser.',
    },
    {
      target: '#toolbar-actions',
      tight: true,
      extraTargets: ['#session-menu'],
      menu: true,
      title: 'Session actions',
      body: 'Audio, the session menu and End. Here you can try the network panel, the share link and an AI agent invite, all with sample data. The real menu also records files and sets cookies and headers. Its last line shows the session id and connection. End asks once more, then destroys the container.',
    },
  ];
  const SESSION_SECONDS = 10 * 60; // session.default_min
  const EXTEND_SECONDS = 5 * 60; // session.extend_min
  const MAX_SECONDS = 30 * 60; // session.max_min
  // Picture sizes and language/zone choices offered on the start page.
  const SIZES = [
    { value: '1920x1080', label: '1080p' },
    { value: '1280x720', label: '720p' },
  ];
  // Copied from frontend/src/lib/identityProfiles.ts: locale, name, time zone.
  const IDENTITIES = [
    ['sv-SE', 'Swedish', 'Europe/Stockholm'],
    ['nb-NO', 'Norwegian', 'Europe/Oslo'],
    ['da-DK', 'Danish', 'Europe/Copenhagen'],
    ['fi-FI', 'Finnish', 'Europe/Helsinki'],
    ['en-GB', 'English (UK)', 'Europe/London'],
    ['de-DE', 'German', 'Europe/Berlin'],
    ['fr-FR', 'French', 'Europe/Paris'],
    ['nl-NL', 'Dutch', 'Europe/Amsterdam'],
    ['es-ES', 'Spanish', 'Europe/Madrid'],
    ['it-IT', 'Italian', 'Europe/Rome'],
    ['pl-PL', 'Polish', 'Europe/Warsaw'],
    ['pt-BR', 'Portuguese (Brazil)', 'America/Sao_Paulo'],
    ['en-US', 'English (US)', 'America/New_York'],
    ['ru-RU', 'Russian', 'Europe/Moscow'],
    ['tr-TR', 'Turkish', 'Europe/Istanbul'],
    ['ja-JP', 'Japanese', 'Asia/Tokyo'],
    ['ko-KR', 'Korean', 'Asia/Seoul'],
    ['zh-CN', 'Chinese (Simplified)', 'Asia/Shanghai'],
    ['hi-IN', 'Hindi', 'Asia/Kolkata'],
    ['en-AU', 'English (Australia)', 'Australia/Sydney'],
  ];
  const PHASE_DELAYS_MS = [650, 700, 850, 350];

  const $ = (id) => document.getElementById(id);

  const el = {
    landing: $('landing'),
    viewer: $('viewer'),
    overlay: $('launch-overlay'),
    launchPhases: $('launch-phases'),
    launchRestart: $('launch-restart'),
    launchCaption: $('launch-caption'),
    form: $('launch-form'),
    urlInput: $('url-input'),
    openBtn: $('open-btn'),
    toast: $('demo-toast'),
    themeToggle: $('theme-toggle'),
    typed: $('typed'),
    cursor: $('cursor'),
    landingMessage: $('landing-message'),
    sizeBtn: $('size-btn'),
    sizeLabel: $('size-label'),
    sizeRow: $('size-row'),
    languageBtn: $('language-btn'),
    languageLabel: $('language-label'),
    languageRow: $('language-row'),
    localeSelect: $('locale-select'),
    zoneSelect: $('zone-select'),
    torToggle: $('tor-toggle'),
    torGlow: $('tor-glow'),
    torFooter: $('tor-footer'),
    torChip: $('tor-chip'),
    sessionId: $('session-id'),
    viewerHeader: $('viewer-header'),
    tabs: $('isola-tabs'),
    tabbar: $('isola-tabbar'),
    timeLeft: $('time-left'),
    clockIcon: $('clock-icon'),
    extendBtn: $('extend-btn'),
    extendDivider: $('extend-divider'),
    audioBtn: $('audio-btn'),
    audioItem: $('audio-item'),
    audioIcon: $('audio-icon'),
    audioLabel: $('audio-label'),
    menuBtn: $('menu-btn'),
    sessionMenu: $('session-menu'),
    fullscreenItem: $('fullscreen-item'),
    fullscreenLabel: $('fullscreen-label'),
    fullscreenIcon: $('fullscreen-icon'),
    restartItem: $('restart-item'),
    inviteItem: $('invite-item'),
    shareItem: $('share-item'),
    networkItem: $('network-item'),
    sessionNotice: $('session-notice'),
    agentSlot: $('agent-slot'),
    agentBar: $('agent-bar'),
    agentControls: $('agent-controls'),
    exitFullscreenBtn: $('exit-fullscreen-btn'),
    endBtn: $('end-btn'),
    endLabel: $('end-label'),
    viewerHome: $('viewer-home'),
    examplePage: $('example-page'),
    tourHelp: $('tour-help'),
    tourIntro: $('tour-intro'),
    tourIntroStart: $('tour-intro-start'),
    tourIntroSkip: $('tour-intro-skip'),
    tourLayer: $('tour-layer'),
    tourHighlight: $('tour-highlight'),
    tourTip: $('tour-tip'),
    tourStep: $('tour-step'),
    tourTitle: $('tour-title'),
    tourBody: $('tour-body'),
    tourBack: $('tour-back'),
    tourNext: $('tour-next'),
    tourSkip: $('tour-skip'),
    tourClose: $('tour-close'),
  };

  const state = {
    theme: 'dark',
    torEnabled: false,
    resolution: '1920x1080',
    sessionId: '',
    remaining: SESSION_SECONDS,
    clock: null,
    extendTimer: null,
    extendMaxed: false,
    endArmed: false,
    endDisarmTimer: null,
    launchToken: 0,
    restarting: false,
    toastTimer: null,
    noticeTimer: null,
    tourActive: false,
    tourStep: 0,
    tourIntroTimer: null,
  };

  // ── Icons ────────────────────────────────────────────────────────────────

  const SUN_SVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" class="w-5 h-5"><circle cx="12" cy="12" r="5"/><path d="M12 1v2M12 21v2M4.22 4.22l1.42 1.42M18.36 18.36l1.42 1.42M1 12h2M21 12h2M4.22 19.78l1.42-1.42M18.36 5.64l1.42-1.42"/></svg>`;
  const MOON_SVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" class="w-5 h-5"><path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"/></svg>`;

  const icon = (paths, size) =>
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="${size}" height="${size}" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${paths}</svg>`;
  const PLUS_PATHS = '<path d="M12 5v14M5 12h14"/>';
  const BACK_PATHS = '<path d="M19 12H5"/><path d="m12 19-7-7 7-7"/>';
  const FORWARD_PATHS = '<path d="M5 12h14"/><path d="m12 5 7 7-7 7"/>';
  const RELOAD_PATHS = '<path d="M21 12a9 9 0 1 1-3-6.7"/><path d="M21 3v6h-6"/>';
  const CHEVRON_PATHS = '<path d="m6 9 6 6 6-6"/>';
  const MUTED_PATHS = '<path d="M11 4.702a.7.7 0 0 0-1.203-.498L6.413 7.587A1.4 1.4 0 0 1 5.416 8H3a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h2.416a1.4 1.4 0 0 1 .997.413l3.383 3.384A.7.7 0 0 0 11 19.298z"/> <path d="m16.5 14.5 5-5"/> <path d="m16.5 9.5 5 5"/>';
  const SOUND_PATHS = '<path d="M11 4.702a.705.705 0 0 0-1.203-.498L6.413 7.587A1.4 1.4 0 0 1 5.416 8H3a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h2.416a1.4 1.4 0 0 1 .997.413l3.383 3.384A.705.705 0 0 0 11 19.298z"/> <path d="M16 9a5 5 0 0 1 0 6"/> <path d="M19.364 18.364a9 9 0 0 0 0-12.728"/>';
  const MAXIMIZE_PATHS = '<path d="M15 3h6v6"/> <path d="m21 3-7 7"/> <path d="m3 21 7-7"/> <path d="M9 21H3v-6"/>';
  const MINIMIZE_PATHS = '<path d="m14 10 7-7"/> <path d="M20 10h-6V4"/> <path d="m3 21 7-7"/> <path d="M4 14h6v6"/>';
  const CHECK_SVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="12" height="12" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="20 6 9 17 4 12"/></svg>`;

  function randomHex(len) {
    const bytes = new Uint8Array(Math.ceil(len / 2));
    crypto.getRandomValues(bytes);
    return Array.from(bytes, (b) => b.toString(16).padStart(2, '0'))
      .join('')
      .slice(0, len);
  }

  const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

  // ── Theme ────────────────────────────────────────────────────────────────

  function applyTheme(theme) {
    state.theme = theme;
    document.documentElement.classList.toggle('dark', theme === 'dark');
    el.themeToggle.innerHTML = theme === 'dark' ? SUN_SVG : MOON_SVG;
    el.themeToggle.title = theme === 'dark' ? 'Switch to light' : 'Switch to dark';
    try {
      localStorage.setItem('isola_theme', theme);
    } catch (e) {
      /* storage unavailable — the choice just won't persist */
    }
  }

  function initTheme() {
    let stored = null;
    try {
      stored = localStorage.getItem('isola_theme');
    } catch (e) {
      /* storage unavailable */
    }
    applyTheme(stored === 'light' ? 'light' : 'dark');
    el.themeToggle.addEventListener('click', () => {
      applyTheme(state.theme === 'dark' ? 'light' : 'dark');
    });
  }

  // ── Landing page ─────────────────────────────────────────────────────────

  function initTyping() {
    const text = 'isola';
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      el.typed.textContent = text;
      return;
    }
    let i = 0;
    const interval = setInterval(() => {
      if (i > text.length) {
        clearInterval(interval);
        return;
      }
      el.typed.textContent = text.slice(0, i);
      i += 1;
    }, 180);
  }

  function initCursor() {
    let on = true;
    setInterval(() => {
      on = !on;
      el.cursor.classList.toggle('cursor-off', !on);
    }, 530);
  }

  function initSettings() {
    // One setting unfolds at a time, below the line.
    const rows = [
      [el.sizeBtn, el.sizeRow],
      [el.languageBtn, el.languageRow],
    ];
    const renderLanguage = () => {
      const profile = IDENTITIES.find(([locale]) => locale === el.localeSelect.value);
      const city = el.zoneSelect.value.split('/').pop().replace(/_/g, ' ');
      const language = profile ? profile[1] : 'Random language';
      el.languageLabel.textContent = city ? `${language}, ${city}` : language;
      const open = !el.languageRow.hasAttribute('data-hidden');
      el.languageBtn.classList.toggle('is-on', open || !!profile || !!city);
    };
    for (const [button, row] of rows) {
      button.addEventListener('click', () => {
        const opening = row.hasAttribute('data-hidden');
        for (const [otherButton, otherRow] of rows) {
          const open = opening && otherRow === row;
          otherRow.toggleAttribute('data-hidden', !open);
          otherButton.setAttribute('aria-expanded', open ? 'true' : 'false');
          otherButton.classList.toggle('is-on', open);
        }
        renderLanguage();
      });
    }

    const screenSize = `${Math.round(window.screen.width * window.devicePixelRatio)}x${Math.round(
      window.screen.height * window.devicePixelRatio,
    )}`;
    const sizes = SIZES.some((s) => s.value === screenSize)
      ? SIZES
      : [...SIZES, { value: screenSize, label: 'This screen' }];
    const renderSize = () => {
      el.sizeLabel.textContent = sizes.find((s) => s.value === state.resolution).label;
      for (const option of el.sizeRow.children) {
        const checked = option.dataset.resolution === state.resolution;
        option.setAttribute('aria-checked', checked ? 'true' : 'false');
        option.classList.toggle('is-on', checked);
      }
    };
    for (const size of sizes) {
      const option = document.createElement('button');
      option.type = 'button';
      option.className = 'setting';
      option.dataset.resolution = size.value;
      option.setAttribute('role', 'radio');
      option.title = size.value.replace('x', ' × ');
      const label = document.createElement('span');
      label.textContent = size.label;
      option.appendChild(label);
      option.addEventListener('click', () => {
        state.resolution = size.value;
        renderSize();
      });
      el.sizeRow.appendChild(option);
    }
    renderSize();

    for (const [locale, name, zone] of IDENTITIES) {
      el.localeSelect.add(new Option(`${locale} — ${name}`, locale));
      el.zoneSelect.add(new Option(zone, zone));
    }
    el.localeSelect.addEventListener('change', renderLanguage);
    el.zoneSelect.addEventListener('change', renderLanguage);
    renderLanguage();

    el.torToggle.addEventListener('click', () => {
      state.torEnabled = !state.torEnabled;
      const on = state.torEnabled;
      el.torToggle.textContent = on ? 'Tor on' : 'Tor off';
      el.torToggle.title = on ? 'New sessions route through Tor' : 'Route new sessions through Tor';
      el.torToggle.setAttribute('aria-checked', on ? 'true' : 'false');
      el.torToggle.classList.toggle('tor-on', on);
      el.torGlow.classList.toggle('is-on', on);
      el.torFooter.classList.toggle('is-on', on);
      el.torFooter.setAttribute('aria-hidden', on ? 'false' : 'true');
    });
  }

  function showLandingMessage(message) {
    el.landingMessage.textContent = message;
    el.landingMessage.toggleAttribute('data-hidden', !message);
  }

  function isEditKey(event) {
    return event.key.length === 1 || event.key === 'Backspace' || event.key === 'Delete';
  }

  function showToast(message) {
    el.toast.textContent = message;
    el.toast.removeAttribute('data-hidden');
    clearTimeout(state.toastTimer);
    state.toastTimer = setTimeout(() => el.toast.setAttribute('data-hidden', ''), 2400);
  }

  function initLanding() {
    el.urlInput.addEventListener('focus', () => el.urlInput.select());
    el.urlInput.addEventListener('keydown', (e) => {
      if (isEditKey(e)) showToast('The URL is fixed in the demo.');
    });

    el.form.addEventListener('submit', (e) => {
      e.preventDefault();
      void launch();
    });
  }

  // ── Launch overlay ───────────────────────────────────────────────────────

  const phaseRows = () => Array.from(el.launchPhases.children);

  function setPhaseState(row, phase) {
    const icon = row.querySelector('[data-phase-icon]');
    const label = row.querySelector('[data-phase-label]');
    const progress = row.querySelector('[data-phase-progress]');

    icon.textContent = '';
    const marker = document.createElement('span');
    if (phase === 'done') {
      marker.className = 'loader-phase-done';
      marker.textContent = '✓';
      marker.setAttribute('aria-hidden', 'true');
    } else if (phase === 'active') {
      marker.className = 'loader-phase-dot inline-block w-1.5 h-1.5 rounded-full';
      marker.style.animation = 'loader-dot 1.2s ease-in-out infinite';
      marker.setAttribute('aria-hidden', 'true');
    } else {
      marker.className = 'loader-phase-pending';
      marker.textContent = '○';
      marker.setAttribute('aria-hidden', 'true');
    }
    icon.appendChild(marker);

    label.className =
      phase === 'done' ? 'loader-phase-done-text' : phase === 'active' ? 'loader-phase-active' : 'loader-phase-pending';
    progress.toggleAttribute('data-hidden', phase !== 'active');
  }

  function resetPhases() {
    for (const row of phaseRows()) setPhaseState(row, 'pending');
  }

  async function runPhases() {
    const rows = phaseRows();
    for (let i = 0; i < rows.length; i += 1) {
      rows.forEach((row, index) => {
        setPhaseState(row, index < i ? 'done' : index === i ? 'active' : 'pending');
      });
      await wait(PHASE_DELAYS_MS[i]);
    }
    rows.forEach((row) => setPhaseState(row, 'done'));
  }

  async function launch() {
    state.launchToken += 1;
    const token = state.launchToken;

    showLandingMessage('');
    el.landing.setAttribute('data-hidden', '');
    el.viewer.setAttribute('data-hidden', '');
    el.sessionMenu.setAttribute('data-hidden', '');

    el.launchCaption.textContent = 'STARTING REMOTE BROWSER';
    el.launchPhases.removeAttribute('data-hidden');
    el.launchRestart.setAttribute('data-hidden', '');
    resetPhases();
    el.overlay.removeAttribute('data-hidden');

    await runPhases();
    if (token !== state.launchToken) return;
    openViewer();
  }

  // ── Viewer: tabs, clock, actions ─────────────────────────────────────────

  // The demo has one fixed page, so "reload" re-paints it instead of fetching.
  function reloadPage() {
    network.load();
    el.examplePage.classList.add('is-reloading');
    el.examplePage.scrollTop = 0;
    setTimeout(() => el.examplePage.classList.remove('is-reloading'), 160);
  }

  function iconButton(label, paths, extraClass, onActivate) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = `isola-tabbar-btn ${extraClass}`;
    button.title = label;
    button.setAttribute('aria-label', label);
    button.innerHTML = icon(paths, 16);
    button.addEventListener('click', onActivate);
    return button;
  }

  const refuseNewTab = () => showToast('New tabs are disabled in the demo.');

  function closeTabList(restoreFocus = false) {
    const list = $('tab-list');
    if (!list) return;
    list.remove();
    const count = el.tabs.querySelector('.isola-tab-count');
    if (!count) return;
    count.setAttribute('aria-expanded', 'false');
    if (restoreFocus) count.focus();
  }

  // Phone layout: the tabs live behind a count button (tabList.ts).
  function toggleTabList(anchor) {
    if ($('tab-list')) {
      closeTabList();
      return;
    }
    const list = document.createElement('div');
    list.id = 'tab-list';
    list.setAttribute('role', 'menu');
    list.setAttribute('aria-label', 'Open tabs');

    const tab = document.createElement('button');
    tab.type = 'button';
    tab.setAttribute('role', 'menuitemradio');
    tab.setAttribute('aria-checked', 'true');
    tab.textContent = DEMO_HOST;
    tab.addEventListener('click', () => closeTabList(true));

    const add = document.createElement('button');
    add.type = 'button';
    add.dataset.newTab = '';
    add.setAttribute('role', 'menuitem');
    add.textContent = 'New tab';
    add.addEventListener('click', () => {
      closeTabList(true);
      refuseNewTab();
    });

    list.append(tab, add);
    el.viewer.appendChild(list);
    const box = anchor.getBoundingClientRect();
    list.style.left = `${Math.max(8, Math.min(box.left, window.innerWidth - list.offsetWidth - 8))}px`;
    list.style.top = `${box.bottom + 4}px`;
    anchor.setAttribute('aria-expanded', 'true');
    tab.focus();
  }

  function initTabList() {
    document.addEventListener('mousedown', (e) => {
      const list = $('tab-list');
      if (!list || list.contains(e.target) || e.target.closest('.isola-tab-count')) return;
      closeTabList();
    });
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') closeTabList(true);
    });
    window.addEventListener('resize', () => closeTabList());
  }

  function renderTabbar() {
    closeTabList();
    el.tabs.textContent = '';
    el.tabbar.textContent = '';

    const count = iconButton('1 tab open, show all', CHEVRON_PATHS, 'isola-tab-count', () => toggleTabList(count));
    count.prepend('1');
    count.setAttribute('aria-haspopup', 'menu');
    count.setAttribute('aria-expanded', 'false');

    const chip = document.createElement('div');
    chip.className = 'isola-tab';
    chip.title = DEMO_URL;

    const label = document.createElement('span');
    label.className = 'isola-tab-label';
    label.textContent = DEMO_HOST;

    // Chrome keeps the last tab open and the demo has exactly one, so the
    // close mark is only drawn.
    const close = document.createElement('span');
    close.className = 'isola-tab-close';
    close.textContent = '✕';
    close.setAttribute('aria-hidden', 'true');

    chip.append(label, close);
    el.tabs.append(count, chip, iconButton('New tab', PLUS_PATHS, 'isola-tabbar-plus', refuseNewTab));

    el.tabbar.append(
      iconButton('Back', BACK_PATHS, 'isola-tabbar-back', () => {}),
      iconButton('Forward', FORWARD_PATHS, 'isola-tabbar-forward', () => {}),
      iconButton('Reload page', RELOAD_PATHS, 'isola-tabbar-reload', reloadPage),
    );

    const input = document.createElement('input');
    input.type = 'text';
    input.className = 'isola-url';
    input.placeholder = 'Search or enter address';
    input.autocomplete = 'off';
    input.spellcheck = false;
    input.setAttribute('aria-label', 'Search or enter address');
    input.readOnly = true;
    input.title = 'The URL is fixed in the demo';
    input.setAttribute('aria-readonly', 'true');
    input.value = DEMO_URL;
    input.addEventListener('focus', () => input.select());
    input.addEventListener('keydown', (e) => {
      e.stopPropagation();
      if (isEditKey(e)) showToast('The URL is fixed in the demo.');
    });
    el.tabbar.appendChild(input);
  }

  function formatTime(totalSec) {
    if (totalSec <= 0) return '0:00';
    const minutes = Math.floor(totalSec / 60);
    const seconds = totalSec % 60;
    return `${minutes}:${seconds.toString().padStart(2, '0')}`;
  }

  function updateClock() {
    el.timeLeft.textContent = formatTime(state.remaining);
    // The real viewer hides the extend control once the session cannot be
    // extended further (the 30-minute cap) or the clock has run out.
    const extendable = !state.extendMaxed && state.remaining > 0;
    el.extendBtn.toggleAttribute('data-hidden', !extendable);
    el.extendDivider.toggleAttribute('data-hidden', !extendable);
    const urgency = state.remaining <= 60 ? 'critical' : state.remaining <= 180 ? 'warning' : '';
    el.timeLeft.classList.toggle('is-warning', urgency === 'warning');
    el.timeLeft.classList.toggle('is-critical', urgency === 'critical');
    el.clockIcon.classList.toggle('is-warning', urgency === 'warning');
    el.clockIcon.classList.toggle('is-critical', urgency === 'critical');
    el.clockIcon.classList.toggle('is-pulsing', urgency === 'critical');
  }

  function stopClock() {
    if (state.clock !== null) {
      clearInterval(state.clock);
      state.clock = null;
    }
  }

  function startClock() {
    stopClock();
    updateClock();
    state.clock = setInterval(() => {
      state.remaining = Math.max(0, state.remaining - 1);
      updateClock();
      if (state.remaining === 0) {
        stopClock();
        // Like the real viewer: back to the start page, which says why.
        endSession();
        showLandingMessage('Session time ran out');
      }
    }, 1000);
  }

  function resetExtendButton() {
    clearTimeout(state.extendTimer);
    el.extendBtn.innerHTML = '<span class="whitespace-nowrap">+5 min</span>';
    el.extendBtn.classList.remove('is-added');
  }

  function initExtend() {
    el.extendBtn.addEventListener('click', () => {
      if (state.remaining <= 0 || state.extendMaxed) return;
      state.remaining = Math.min(MAX_SECONDS, state.remaining + EXTEND_SECONDS);
      if (state.remaining >= MAX_SECONDS) state.extendMaxed = true;
      updateClock();
      if (state.extendMaxed) return;
      el.extendBtn.innerHTML = `${CHECK_SVG}<span>ok</span>`;
      el.extendBtn.classList.add('is-added');
      clearTimeout(state.extendTimer);
      state.extendTimer = setTimeout(resetExtendButton, 1800);
    });
  }

  function initAudio() {
    let muted = true;
    const render = () => {
      const label = muted ? 'Unmute audio' : 'Mute audio';
      const paths = muted ? MUTED_PATHS : SOUND_PATHS;
      el.audioBtn.innerHTML = icon(paths, 16);
      el.audioBtn.classList.toggle('is-on', !muted);
      el.audioBtn.title = label;
      el.audioBtn.setAttribute('aria-label', label);
      el.audioBtn.setAttribute('aria-pressed', muted ? 'false' : 'true');
      el.audioIcon.innerHTML = icon(paths, 15);
      el.audioLabel.textContent = label;
    };
    const toggle = () => {
      muted = !muted;
      render();
    };
    el.audioBtn.addEventListener('click', toggle);
    // On a phone the button moves into the session menu.
    el.audioItem.addEventListener('click', () => {
      setSessionMenuOpen(false);
      toggle();
    });
  }

  function setSessionMenuOpen(open) {
    el.sessionMenu.toggleAttribute('data-hidden', !open);
    el.menuBtn.classList.toggle('is-open', open);
    el.menuBtn.setAttribute('aria-expanded', open ? 'true' : 'false');
  }

  async function toggleFullscreen() {
    setSessionMenuOpen(false);
    try {
      if (!document.fullscreenElement) {
        await document.documentElement.requestFullscreen();
      } else {
        await document.exitFullscreen();
      }
    } catch (e) {
      /* fullscreen can be refused — the demo keeps working windowed */
    }
  }

  function renderFullscreenState() {
    const fullscreen = !!document.fullscreenElement;
    el.fullscreenLabel.textContent = fullscreen ? 'Exit fullscreen' : 'Enter fullscreen';
    el.fullscreenIcon.innerHTML = icon(fullscreen ? MINIMIZE_PATHS : MAXIMIZE_PATHS, 15);
    el.exitFullscreenBtn.toggleAttribute('data-hidden', !fullscreen);
    el.viewerHeader.classList.toggle('is-fullscreen', fullscreen);
  }

  function menuRows() {
    return Array.from(el.sessionMenu.querySelectorAll('button:not(:disabled)')).filter(
      (row) => row.getClientRects().length > 0,
    );
  }

  // Escape closes the menu and returns focus to ⋮; the arrows walk its rows.
  function onMenuKeydown(event) {
    if (state.tourActive || el.sessionMenu.hasAttribute('data-hidden')) return;
    if (event.key === 'Escape') {
      setSessionMenuOpen(false);
      el.menuBtn.focus();
      return;
    }
    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
    event.preventDefault();
    const rows = menuRows();
    const step = event.key === 'ArrowDown' ? 1 : -1;
    const index = rows.indexOf(document.activeElement);
    rows[index < 0 ? 0 : (index + step + rows.length) % rows.length].focus();
  }

  function initSessionMenu() {
    document.addEventListener('keydown', onMenuKeydown);
    el.menuBtn.addEventListener('click', (e) => {
      e.stopPropagation();
      const opening = el.sessionMenu.hasAttribute('data-hidden');
      setSessionMenuOpen(opening);
      if (opening) menuRows()[0].focus();
    });
    document.addEventListener('mousedown', (e) => {
      if (state.tourActive) return;
      if (!el.sessionMenu.contains(e.target) && !el.menuBtn.contains(e.target)) setSessionMenuOpen(false);
    });

    el.fullscreenItem.addEventListener('click', () => void toggleFullscreen());

    el.exitFullscreenBtn.addEventListener('click', () => void toggleFullscreen());

    el.restartItem.addEventListener('click', () => {
      void restartSession();
    });

    document.addEventListener('fullscreenchange', renderFullscreenState);
  }

  async function restartSession() {
    if (state.restarting) return;
    state.restarting = true;
    agent.remove();
    network.clear();
    setSessionMenuOpen(false);

    el.launchCaption.textContent = 'RESTARTING SESSION';
    el.launchPhases.setAttribute('data-hidden', '');
    el.launchRestart.removeAttribute('data-hidden');
    el.overlay.removeAttribute('data-hidden');

    await wait(1500);

    el.overlay.setAttribute('data-hidden', '');
    el.launchRestart.setAttribute('data-hidden', '');
    el.launchPhases.removeAttribute('data-hidden');

    state.remaining = SESSION_SECONDS;
    state.extendMaxed = false;
    resetExtendButton();
    startClock();

    reloadPage();
    renderTabbar();
    state.restarting = false;
  }

  function disarmEnd() {
    state.endArmed = false;
    clearTimeout(state.endDisarmTimer);
    el.endBtn.classList.remove('is-armed');
    el.endLabel.setAttribute('data-hidden', '');
    el.endBtn.title = 'End session';
    el.endBtn.setAttribute('aria-label', 'End session');
  }

  function endSession() {
    disarmEnd();
    stopClock();
    agent.remove();
    network.close();
    network.clear();
    hideNotice();
    resetExtendButton();
    setSessionMenuOpen(false);
    closeTabList();
    el.tabs.textContent = '';
    el.tabbar.textContent = '';
    endTour(false);
    hideTourIntro();

    if (document.fullscreenElement) {
      document.exitFullscreen().catch(() => {});
    }

    el.viewer.setAttribute('data-hidden', '');
    el.overlay.setAttribute('data-hidden', '');
    el.landing.removeAttribute('data-hidden');
  }

  function initEndButton() {
    el.endBtn.addEventListener('click', () => {
      if (!state.endArmed) {
        state.endArmed = true;
        el.endBtn.classList.add('is-armed');
        el.endLabel.removeAttribute('data-hidden');
        el.endBtn.title = 'Click again to end session';
        el.endBtn.setAttribute('aria-label', 'Click again to end session');
        clearTimeout(state.endDisarmTimer);
        state.endDisarmTimer = setTimeout(disarmEnd, 1800);
        return;
      }
      endSession();
    });

    // Any click outside the button disarms it, like the real toolbar.
    window.addEventListener(
      'mousedown',
      (e) => {
        if (!state.endArmed) return;
        if (el.endBtn.contains(e.target)) return;
        disarmEnd();
      },
      true,
    );
  }

  function initViewerHome() {
    el.viewerHome.addEventListener('click', endSession);
  }

  // ── Network panel, share link, invited agent ─────────────────────────────

  let network;
  let agent;

  async function copyText(text) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch (e) {
      return false; // refused, or no clipboard on this origin: the caller shows the text
    }
  }

  function hideNotice() {
    clearTimeout(state.noticeTimer);
    el.sessionNotice.setAttribute('data-hidden', '');
  }

  // A real share link opens a watch-only view; the demo's opens the demo.
  async function shareSession() {
    const link = window.location.href.split('#')[0];
    const copied = await copyText(link);
    hideNotice();
    el.sessionNotice.textContent = copied ? 'Share link copied. In this demo it opens the start page.' : 'Copy this link:';
    if (!copied) {
      const field = document.createElement('input');
      field.readOnly = true;
      field.value = link;
      field.setAttribute('aria-label', 'Share link');
      field.className =
        'w-56 min-w-0 rounded border border-zinc-300 bg-transparent px-1.5 py-0.5 font-mono text-zinc-800 dark:border-gray-700 dark:text-gray-200';
      field.addEventListener('focus', () => field.select());
      el.sessionNotice.appendChild(field);
    }
    el.sessionNotice.removeAttribute('data-hidden');
    state.noticeTimer = setTimeout(hideNotice, copied ? 3500 : 15000);
  }

  function initSimulations() {
    network = window.isolaDemoNetwork.createNetworkPanel({
      host: $('stream-host'),
      stream: $('stream'),
      copy: copyText,
      onToggle: (open) => el.networkItem.setAttribute('aria-checked', open ? 'true' : 'false'),
    });
    agent = window.isolaDemoAgent.createAgentDemo({
      dialog: $('invite-dialog'),
      controls: el.agentControls,
      notice: $('agent-notice'),
      banner: $('agent-banner'),
      page: el.examplePage,
      copy: copyText,
      onChange: (agentState) => {
        el.inviteItem.disabled = agentState !== 'none';
        el.inviteItem.title = agentState !== 'none' ? 'One agent at a time' : '';
      },
      onDialogClose: () => el.menuBtn.focus(),
    });

    // On a phone the agent's controls sit in a bar under the page.
    const phone = window.matchMedia('(max-width: 639px)');
    const placeControls = () => (phone.matches ? el.agentBar : el.agentSlot).appendChild(el.agentControls);
    phone.addEventListener('change', placeControls);
    placeControls();

    const choose = (item, run) =>
      item.addEventListener('click', () => {
        setSessionMenuOpen(false);
        run();
      });
    choose(el.networkItem, () => network.toggle());
    choose(el.shareItem, () => void shareSession());
    choose(el.inviteItem, () => agent.openDialog());
  }

  // ── Interface tour ───────────────────────────────────────────────────────

  function hideTourIntro() {
    clearTimeout(state.tourIntroTimer);
    el.tourIntro.setAttribute('data-hidden', '');
  }

  function showTourIntro() {
    hideTourIntro();
    state.tourIntroTimer = setTimeout(() => {
      if (state.tourActive) return;
      if (el.viewer.hasAttribute('data-hidden')) return;
      el.tourIntro.removeAttribute('data-hidden');
    }, 700);
  }

  // The tab strip is wider than its tabs; the tour highlights the union of its
  // children instead of the empty space.
  function targetRect(target, tight) {
    if (!tight) return target.getBoundingClientRect();
    const children = Array.from(target.children).filter((child) => child.getClientRects().length > 0);
    if (children.length === 0) return target.getBoundingClientRect();
    const rects = children.map((child) => child.getBoundingClientRect());
    const left = Math.min(...rects.map((r) => r.left));
    const top = Math.min(...rects.map((r) => r.top));
    const right = Math.max(...rects.map((r) => r.right));
    const bottom = Math.max(...rects.map((r) => r.bottom));
    return { top, left, right, bottom, width: right - left, height: bottom - top };
  }

  function unionRect(a, b) {
    const left = Math.min(a.left, b.left);
    const top = Math.min(a.top, b.top);
    const right = Math.max(a.right, b.right);
    const bottom = Math.max(a.bottom, b.bottom);
    return { top, left, right, bottom, width: right - left, height: bottom - top };
  }

  function positionTourStep() {
    if (!state.tourActive) return;
    const step = TOUR_STEPS[state.tourStep];
    const target = document.querySelector(step.target);
    if (!target) return;

    const rect = (() => {
      let value = targetRect(target, step.tight);
      for (const selector of step.extraTargets || []) {
        const extra = document.querySelector(selector);
        if (extra) value = unionRect(value, extra.getBoundingClientRect());
      }
      return value;
    })();
    const pad = 6;
    el.tourHighlight.style.top = `${Math.max(0, rect.top - pad)}px`;
    el.tourHighlight.style.left = `${Math.max(0, rect.left - pad)}px`;
    el.tourHighlight.style.width = `${Math.min(window.innerWidth, rect.width + pad * 2)}px`;
    el.tourHighlight.style.height = `${Math.min(window.innerHeight, rect.height + pad * 2)}px`;

    // A tall target (the page) or a narrow viewport gets a bottom sheet.
    const sheet = window.innerWidth < 640 || rect.height > window.innerHeight * 0.55;
    el.tourTip.classList.toggle('is-sheet', sheet);
    el.tourTip.style.left = '';
    el.tourTip.style.top = '';
    el.tourTip.style.right = '';
    el.tourTip.style.bottom = '';

    if (sheet) {
      el.tourTip.style.bottom = '12px';
      return;
    }

    const tipWidth = el.tourTip.offsetWidth;
    const tipHeight = el.tourTip.offsetHeight;
    let left = rect.left + rect.width / 2 - tipWidth / 2;
    left = Math.max(8, Math.min(left, window.innerWidth - tipWidth - 8));
    let top = rect.bottom + 12;
    if (top + tipHeight > window.innerHeight - 8) top = rect.top - tipHeight - 12;
    if (top < 8) top = Math.max(8, window.innerHeight - tipHeight - 8);
    el.tourTip.style.left = `${Math.round(left)}px`;
    el.tourTip.style.top = `${Math.round(top)}px`;
  }

  function showTourStep(index) {
    const step = TOUR_STEPS[index];
    if (!step) return;
    state.tourStep = index;
    el.tourStep.textContent = `${index + 1} / ${TOUR_STEPS.length}`;
    el.tourTitle.textContent = step.title;
    el.tourBody.textContent = step.body;
    el.tourBack.disabled = index === 0;
    el.tourNext.textContent = index === TOUR_STEPS.length - 1 ? 'Done' : 'Next';
    if (step.menu) {
      el.sessionMenu.classList.add('is-tour-enabled');
      setSessionMenuOpen(true);
    } else {
      el.sessionMenu.classList.remove('is-tour-enabled');
      setSessionMenuOpen(false);
    }
    positionTourStep();
  }

  function tourNext() {
    if (!state.tourActive) return;
    if (state.tourStep >= TOUR_STEPS.length - 1) {
      endTour();
      return;
    }
    showTourStep(state.tourStep + 1);
    el.tourNext.focus();
  }

  function tourBack() {
    if (!state.tourActive || state.tourStep <= 0) return;
    showTourStep(state.tourStep - 1);
    el.tourNext.focus();
  }

  function trapTourFocus(event) {
    const focusables = Array.from(el.tourTip.querySelectorAll('button:not([disabled])'));
    if (focusables.length === 0) return;
    const first = focusables[0];
    const last = focusables[focusables.length - 1];
    if (event.shiftKey && document.activeElement === first) {
      event.preventDefault();
      last.focus();
    } else if (!event.shiftKey && document.activeElement === last) {
      event.preventDefault();
      first.focus();
    }
  }

  function onTourKeydown(event) {
    if (event.key === 'Escape') {
      event.preventDefault();
      endTour();
      return;
    }
    if (event.key === 'ArrowRight') {
      event.preventDefault();
      tourNext();
      return;
    }
    if (event.key === 'ArrowLeft') {
      event.preventDefault();
      tourBack();
      return;
    }
    if (event.key === 'Tab') trapTourFocus(event);
  }

  function repositionTour() {
    requestAnimationFrame(positionTourStep);
  }

  function startTour() {
    hideTourIntro();
    if (el.viewer.hasAttribute('data-hidden')) return;
    agent.closeDialog();

    setSessionMenuOpen(false);
    el.sessionMenu.classList.remove('is-tour-enabled');
    state.tourActive = true;
    state.tourStep = 0;
    el.tourLayer.removeAttribute('data-hidden');
    document.addEventListener('keydown', onTourKeydown);
    window.addEventListener('resize', repositionTour);
    document.addEventListener('fullscreenchange', repositionTour);
    showTourStep(0);
    el.tourNext.focus();
  }

  function endTour(restoreFocus = true) {
    if (!state.tourActive) return;
    state.tourActive = false;
    el.tourLayer.setAttribute('data-hidden', '');
    el.sessionMenu.classList.remove('is-tour-enabled');
    setSessionMenuOpen(false);
    document.removeEventListener('keydown', onTourKeydown);
    window.removeEventListener('resize', repositionTour);
    document.removeEventListener('fullscreenchange', repositionTour);
    if (restoreFocus && !el.viewer.hasAttribute('data-hidden')) el.tourHelp.focus();
  }

  function initTour() {
    el.tourHelp.addEventListener('click', startTour);
    el.tourIntroStart.addEventListener('click', startTour);
    el.tourIntroSkip.addEventListener('click', () => {
      hideTourIntro();
    });
    el.tourNext.addEventListener('click', tourNext);
    el.tourBack.addEventListener('click', tourBack);
    el.tourSkip.addEventListener('click', () => endTour());
    el.tourClose.addEventListener('click', () => endTour());

    // Using the demo dismisses the card for this session, or keeps it from
    // coming up.
    el.viewer.addEventListener(
      'mousedown',
      (event) => {
        if (el.tourIntro.contains(event.target)) return;
        hideTourIntro();
      },
      true,
    );
  }

  function openViewer() {
    state.sessionId = randomHex(8);
    el.sessionId.textContent = state.sessionId;
    el.torChip.toggleAttribute('data-hidden', !state.torEnabled);

    state.remaining = SESSION_SECONDS;
    state.extendMaxed = false;
    resetExtendButton();
    startClock();

    el.overlay.setAttribute('data-hidden', '');
    el.landing.setAttribute('data-hidden', '');
    el.viewer.removeAttribute('data-hidden');
    setSessionMenuOpen(false);
    disarmEnd();

    renderTabbar();
    network.load();
    showTourIntro();
  }

  // ── Boot ─────────────────────────────────────────────────────────────────

  function init() {
    initTheme();
    initTyping();
    initCursor();
    initSettings();
    initLanding();
    initExtend();
    initAudio();
    initSessionMenu();
    initTabList();
    initEndButton();
    initViewerHome();
    initSimulations();
    initTour();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }

  // Expose the demo state for the browser console / link-out tooling.
  window.isolaDemo = { state, GITHUB_URL };
})();

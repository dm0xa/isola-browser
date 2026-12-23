/*
 * Simulated network panel for the isola interface demo.
 *
 * Layout and wording follow frontend/src/components/IsolaNetworkPanel.tsx.
 * Every row is invented: reserved example domains and TEST-NET addresses. The
 * demo itself sends none of these requests.
 */
(() => {
  'use strict';

  const svg = (paths) =>
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${paths}</svg>`;
  const ICONS = {
    copy: svg('<rect width="14" height="14" x="8" y="8" rx="2" ry="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/>'),
    check: svg('<path d="M20 6 9 17l-5-5"/>'),
    pin: svg('<path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"/>'),
    side: svg('<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M15 3v18"/>'),
    bottom: svg('<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M3 15h18"/>'),
    close: svg('<path d="M18 6 6 18"/><path d="m6 6 12 12"/>'),
  };

  // [delay ms, method, status, type, bytes, ip, ttfb ms, url, extra]
  const PAGE_LOAD = [
    [0, 'GET', 200, 'Document', 6240, '192.0.2.10', 41, 'https://example.com/'],
    [120, 'GET', 200, 'Stylesheet', 3120, '192.0.2.11', 18, 'https://static.example.com/page.css'],
    [150, 'GET', 200, 'Script', 18450, '192.0.2.11', 22, 'https://static.example.com/page.js'],
    [210, 'GET', 200, 'Font', 31800, '198.51.100.7', 35, 'https://cdn.example.net/fonts/text.woff2', { thirdParty: true }],
    [260, 'GET', 200, 'Image', 1890, '192.0.2.11', 16, 'https://static.example.com/book.svg'],
    [420, 'GET', 200, 'Script', 24100, '198.51.100.23', 48, 'https://stats.example.org/collect.js', { thirdParty: true, tracker: 'Sample analytics' }],
    [560, 'POST', 204, 'XHR', 0, '198.51.100.23', 52, 'https://stats.example.org/visit', { thirdParty: true, tracker: 'Sample analytics', beacon: true }],
    [700, 'GET', 200, 'Image', 43, '203.0.113.45', 96, 'http://203.0.113.45:8080/pixel.gif', { thirdParty: true, flags: ['IP host', 'insecure', 'odd port'] }],
    [780, 'GET', 404, 'Image', 512, '192.0.2.10', 20, 'https://example.com/favicon.ico'],
  ];

  const CONSOLE = [
    [300, 'log', 'page.js ready'],
    [710, 'warning', "Mixed Content: the page at 'https://example.com/' requested the insecure image 'http://203.0.113.45:8080/pixel.gif'."],
    [790, 'error', 'Failed to load resource: the server responded with a status of 404 ()'],
  ];

  const COOKIES = [
    { name: 'visit', value: 'sample-7f3a', domain: 'example.com', path: '/', expires: 'Session', sameSite: 'Lax', httpOnly: true, secure: true },
    { name: '_stats_id', value: 'sample-1024', domain: 'stats.example.org', path: '/', expires: '31536000s', sameSite: 'None', secure: true, family: 'Sample analytics' },
  ];

  const HEADERS = {
    'cache-control': 'max-age=3600',
    'content-type': 'text/html; charset=utf-8',
    'referrer-policy': 'strict-origin-when-cross-origin',
    'strict-transport-security': 'max-age=31536000; includeSubDomains',
    'x-content-type-options': 'nosniff',
  };
  // The seven families of browsers/isola-streamer/posture.go; 3 of 7 is a C.
  const POSTURE = [
    ['hsts', true],
    ['csp', false],
    ['frame', false],
    ['nosniff', true],
    ['referrer', true],
    ['permissions', false],
    ['cross_origin', false],
  ];

  const TABS = ['network', 'graph', 'domains', 'headers', 'trackers', 'recon', 'console', 'cookies'];
  const NOT_SIMULATED = ['graph', 'recon'];

  const FACETS = {
    method: { of: (e) => e.method, colors: { GET: '#34d399', POST: '#60a5fa' } },
    status: {
      of: (e) => `${String(e.status)[0]}xx`,
      colors: { '2xx': '#34d399', '4xx': '#fb923c' },
    },
    type: {
      of: (e) => ({ Document: 'DOC', Script: 'JS', Stylesheet: 'CSS', Image: 'IMG', Font: 'FNT', XHR: 'XHR' })[e.type],
      colors: { DOC: '#22d3ee', JS: '#a78bfa', CSS: '#f472b6', IMG: '#34d399', FNT: '#fbbf24', XHR: '#60a5fa' },
    },
  };

  const DEFAULT_SIDE_WIDTH = 480;
  const clampBottom = (v) => Math.min(Math.max(v, 120), Math.max(160, window.innerHeight - 140));
  const clampSide = (v) => Math.min(Math.max(v, 260), Math.max(300, window.innerWidth - 220));
  // On a phone the header alone takes most of the usual 30%.
  const defaultBottom = () => clampBottom(Math.round(window.innerHeight * (window.innerWidth < 640 ? 0.5 : 0.3)));

  const pad = (n, width = 2) => String(n).padStart(width, '0');
  function formatTime(ts, millis) {
    const d = new Date(ts);
    const time = `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
    return millis ? `${time}.${pad(d.getMilliseconds(), 3)}` : time;
  }
  function formatSize(bytes) {
    if (!bytes) return '—';
    return bytes < 1024 ? `${bytes} B` : `${(bytes / 1024).toFixed(1)} KB`;
  }
  const statusClass = (status) =>
    status >= 400 ? 'text-red-600 dark:text-red-400' : 'text-emerald-600 dark:text-emerald-400';
  const tsv = (rows) => rows.map((cells) => cells.map((v) => v ?? '').join('\t')).join('\n');

  const MUTED = 'text-zinc-500 dark:text-gray-500';
  const FLAG = 'text-amber-700 dark:text-amber-300';
  const ROW_HOVER = 'hover:bg-zinc-200/70 dark:hover:bg-gray-800/70';
  const COLUMNS = 'flex items-center gap-2 border-b border-zinc-200 px-2 py-1 text-[11px] font-medium text-zinc-600 dark:border-gray-800 dark:text-gray-400';
  const SMALL_BUTTON = 'rounded border border-zinc-300 px-1.5 py-0.5 text-[10px] text-cyan-600 hover:bg-zinc-200 dark:border-gray-700 dark:text-cyan-400 dark:hover:bg-gray-800';

  /**
   * host: the element the panel docks in. stream: the picture that makes way.
   * copy(text): resolves true once the text is on the clipboard.
   * onToggle(open): told when the panel opens or closes.
   */
  function createNetworkPanel({ host, stream, copy, onToggle }) {
    let panel = null;
    let entries = [];
    let consoleLines = [];
    let cookies = [];
    let hasDocument = false;
    let timers = [];
    let nextId = 1;
    let tab = 'network';
    let layout = 'bottom';
    let pinned = true;
    let bottomHeight = 0;
    let sideWidth = DEFAULT_SIDE_WIDTH;
    let query = '';
    let flaggedOnly = false;
    let showFilters = false;
    let openRow = null;
    let openDomain = null;
    let drag = null;
    const facets = { method: new Set(), status: new Set(), type: new Set() };

    // ── Sample traffic ─────────────────────────────────────────────────────

    /** Plays one page load into the log, as opening or reloading a page does. */
    function load() {
      const start = Date.now();
      const later = (delay, add) =>
        timers.push(
          setTimeout(() => {
            add(start + delay);
            render();
          }, delay),
        );
      for (const [delay, method, status, type, bytes, ip, ttfb, url, extra] of PAGE_LOAD) {
        later(delay, (ts) => {
          const parsed = new URL(url);
          entries.push({ id: nextId++, ts, method, status, type, bytes, ip, ttfb, url, host: parsed.hostname, path: parsed.pathname, flags: [], ...extra });
          if (type === 'Document') {
            hasDocument = true;
            cookies = COOKIES.slice(0, 1);
          }
          if (extra && extra.beacon) cookies = COOKIES;
        });
      }
      for (const [delay, level, text] of CONSOLE) later(delay, (ts) => consoleLines.push({ ts, level, text }));
    }

    function clear() {
      timers.forEach(clearTimeout);
      timers = [];
      entries = [];
      consoleLines = [];
      cookies = [];
      hasDocument = false;
      openRow = null;
      openDomain = null;
      render();
    }

    // ── Derived rows ───────────────────────────────────────────────────────

    const matchesText = (e) => (!flaggedOnly || e.flags.length > 0) && (!query || e.url.toLowerCase().includes(query));
    const visibleEntries = () =>
      entries.filter(
        (e) => matchesText(e) && Object.entries(facets).every(([name, set]) => set.size === 0 || set.has(FACETS[name].of(e))),
      );

    function byHost(list) {
      const hosts = new Map();
      for (const e of list) {
        const row = hosts.get(e.host) || { host: e.host, ips: new Set(), count: 0, bytes: 0, entries: [], flags: e.flags, tracker: e.tracker, thirdParty: e.thirdParty };
        row.ips.add(e.ip);
        row.count += 1;
        row.bytes += e.bytes;
        row.entries.push(e);
        hosts.set(e.host, row);
      }
      return Array.from(hosts.values()).sort((a, b) => (b.flags.length > 0) - (a.flags.length > 0) || b.count - a.count);
    }

    function tabCount(name) {
      if (name === 'domains') return byHost(entries.filter(matchesText)).length;
      if (name === 'headers') return hasDocument ? 1 : 0;
      if (name === 'trackers') return byHost(entries).filter((h) => h.tracker).length;
      if (name === 'console') return consoleLines.length;
      if (name === 'cookies') return cookies.length;
      return 0;
    }

    function copyRows() {
      if (tab === 'domains') {
        const rows = byHost(entries.filter(matchesText));
        return tsv([['domain', 'ips', 'requests', 'bytes'], ...rows.map((d) => [d.host, [...d.ips].join('|'), d.count, d.bytes])]);
      }
      if (tab === 'console') return tsv([['time', 'level', 'text'], ...consoleLines.map((c) => [new Date(c.ts).toISOString(), c.level, c.text])]);
      if (tab === 'cookies') return tsv([['name', 'value', 'domain', 'path', 'expires', 'samesite'], ...cookies.map((c) => [c.name, c.value, c.domain, c.path, c.expires, c.sameSite])]);
      return tsv([
        ['time', 'method', 'status', 'bytes', 'type', 'ip', 'url'],
        ...visibleEntries().map((e) => [new Date(e.ts).toISOString(), e.method, e.status, e.bytes, e.type, e.ip, e.url]),
      ]);
    }

    // ── Tab bodies. All values come from the constants above. ──────────────

    function facetChips() {
      const groups = Object.entries(FACETS).map(([name, facet]) => {
        const counts = new Map();
        for (const e of entries) counts.set(facet.of(e), (counts.get(facet.of(e)) || 0) + 1);
        const set = facets[name];
        const chips = Array.from(counts, ([value, count]) => {
          const color = facet.colors[value];
          const on = set.has(value);
          return `<button type="button" data-facet="${name}" data-value="${value}" aria-pressed="${on}" class="inline-flex items-center gap-1 rounded-full px-1.5 py-0.5" style="${on ? `background:${color}22;box-shadow:inset 0 0 0 1px ${color}88;` : ''}opacity:${set.size > 0 && !on ? 0.4 : 1}"><span class="inline-flex h-4 items-center rounded px-1 text-[8.5px] font-bold tracking-wide" style="background:${color}18;color:${color};box-shadow:inset 0 0 0 1px ${color}44">${value}</span><span class="${MUTED}">${count}</span></button>`;
        });
        return `<div class="flex flex-wrap items-center gap-1">${chips.join('')}</div>`;
      });
      return `<div class="flex flex-wrap items-center gap-x-2 gap-y-1 border-b border-zinc-200 px-2 py-1 text-[10px] dark:border-gray-800">${groups.join('')}</div>`;
    }

    function requestDetail(e) {
      const facts = [
        `time ${formatTime(e.ts, true)}`,
        `type ${e.type}`,
        `size ${formatSize(e.bytes)}`,
        `ip ${e.ip}`,
        `ttfb ${e.ttfb} ms`,
      ].map((text) => `<span>${text}</span>`);
      if (e.thirdParty) facts.push(`<span class="${FLAG}">third party</span>`);
      if (e.tracker) facts.push(`<span class="${FLAG}">tracker: ${e.tracker}</span>`);
      if (e.beacon) facts.push(`<span class="${FLAG}">beacon</span>`);
      return `<div class="border-b border-zinc-200 bg-zinc-100/90 px-3 py-2 dark:border-gray-800 dark:bg-gray-900/90">
        <div class="select-text break-all text-zinc-900 dark:text-gray-200">${e.url}</div>
        <div class="mt-1 flex flex-wrap gap-x-3 gap-y-0.5 text-[10px] ${MUTED}">${facts.join('')}</div>
        <div class="mt-1.5"><button type="button" data-copy-url="${e.id}" class="${SMALL_BUTTON}">Copy URL</button></div>
      </div>`;
    }

    function networkBody() {
      const narrow = layout === 'side' || window.innerWidth < 640;
      const rows = visibleEntries().map((e) => {
        const open = openRow === e.id;
        const tint = open ? 'bg-zinc-200/90 dark:bg-gray-800/90' : e.flags.length ? 'bg-amber-500/5' : '';
        return `<button type="button" data-row="${e.id}" aria-expanded="${open}" title="${e.url}" class="flex w-full items-center gap-2 px-2 py-0.5 text-left ${ROW_HOVER} ${tint}">
          ${narrow ? '' : `<span class="w-16 shrink-0 ${MUTED}">${formatTime(e.ts)}</span>`}
          <span class="w-12 shrink-0 text-blue-600 dark:text-blue-400">${e.method}</span>
          <span class="w-10 shrink-0 ${statusClass(e.status)}">${e.status}</span>
          <span class="min-w-0 flex-1 truncate"><span class="text-zinc-800 dark:text-gray-300">${e.host}</span><span class="${MUTED}">${e.path}</span>${e.flags.length ? `<span class="ml-2 ${FLAG}">⚠ ${e.flags.join(' · ')}</span>` : ''}</span>
          ${narrow ? '' : `<span class="w-20 shrink-0 truncate ${MUTED}">${e.type}</span>`}
          <span class="w-14 shrink-0 text-right text-zinc-600 dark:text-gray-400">${formatSize(e.bytes)}</span>
        </button>${open ? requestDetail(e) : ''}`;
      });
      const empty = entries.length ? 'No rows match the filter.' : 'No requests captured yet — browse the site.';
      return `${showFilters ? facetChips() : ''}
        <div class="${COLUMNS}">${narrow ? '' : '<span class="w-16 shrink-0">Time</span>'}<span class="w-12 shrink-0">Method</span><span class="w-10 shrink-0">Status</span><span class="min-w-0 flex-1">Address</span>${narrow ? '' : '<span class="w-20 shrink-0">Type</span>'}<span class="w-14 shrink-0 text-right">Size</span></div>
        <div data-scroll class="flex-1 overflow-y-auto">${rows.join('') || `<div class="px-2 py-3 ${MUTED}">${empty}</div>`}</div>`;
    }

    function domainsBody() {
      const rows = byHost(entries.filter(matchesText)).map((d) => {
        const open = openDomain === d.host;
        const requests = d.entries
          .slice(-30)
          .reverse()
          .map(
            (e) => `<div class="flex items-center gap-2 py-0.5 text-[11px]"><span class="w-[92px] shrink-0 ${MUTED}">${formatTime(e.ts, true)}</span><span class="w-10 shrink-0 text-blue-600 dark:text-blue-400">${e.method}</span><span class="w-10 shrink-0 ${statusClass(e.status)}">${e.status}</span><span class="min-w-0 flex-1 truncate text-zinc-600 dark:text-gray-400">${e.path}</span><span class="w-14 shrink-0 text-right ${MUTED}">${formatSize(e.bytes)}</span></div>`,
          );
        return `<button type="button" data-domain="${d.host}" aria-expanded="${open}" class="flex w-full items-center gap-2 px-2 py-0.5 text-left ${ROW_HOVER} ${d.flags.length ? 'bg-amber-500/5' : ''}">
          <span class="min-w-0 flex-1 truncate text-zinc-800 dark:text-gray-300">${d.host}${d.flags.length ? `<span class="ml-2 ${FLAG}">⚠ ${d.flags.join(' · ')}</span>` : ''}</span>
          <span class="w-10 shrink-0 text-right text-zinc-600 dark:text-gray-400">${d.count}</span>
          <span class="w-16 shrink-0 text-right text-zinc-600 dark:text-gray-400">${formatSize(d.bytes)}</span>
          <span class="w-28 shrink-0 truncate ${MUTED}">${[...d.ips].join(', ')}</span>
        </button>${open ? `<div class="border-b border-zinc-200 bg-zinc-100/90 px-2 py-1 dark:border-gray-800 dark:bg-gray-900/90">${requests.join('')}</div>` : ''}`;
      });
      return `<div class="${COLUMNS}"><span class="flex-1">Domain</span><span class="w-10 text-right">Reqs</span><span class="w-16 text-right">Total</span><span class="w-28">IP addresses</span></div>
        <div data-scroll class="flex-1 overflow-y-auto">${rows.join('') || `<div class="px-2 py-3 ${MUTED}">No domains captured yet.</div>`}</div>`;
    }

    function headersBody() {
      if (!hasDocument) return `<div class="px-2 py-3 ${MUTED}">No document headers captured yet — open a page.</div>`;
      const checks = POSTURE.map(([name, present]) =>
        present
          ? `<span class="rounded bg-emerald-500/10 px-1 text-emerald-700 dark:text-emerald-300">✓ ${name}</span>`
          : `<span class="rounded bg-red-500/10 px-1 text-red-600 dark:text-red-400">✗ ${name}</span>`,
      );
      const rows = Object.entries(HEADERS).map(
        ([name, value]) => `<tr class="border-t border-zinc-200/60 dark:border-gray-800/40"><td class="w-48 truncate px-2 py-0.5 align-top font-mono text-cyan-700 dark:text-cyan-200/90">${name}</td><td class="break-all px-2 py-0.5 align-top font-mono text-zinc-700 dark:text-gray-300">${value}</td></tr>`,
      );
      return `<div data-scroll class="flex-1 overflow-y-auto">
        <div class="flex flex-wrap items-center gap-2 bg-zinc-50 px-2 py-1 dark:bg-gray-900/60"><span class="min-w-0 flex-1 truncate text-zinc-800 dark:text-gray-200">example.com</span><span class="rounded bg-amber-500/15 px-1.5 py-0.5 text-[10px] font-bold text-amber-700 dark:text-amber-300" title="3/7 security headers">C · 3/7</span><span class="text-[10px] ${MUTED}">${rows.length} headers</span></div>
        <div class="flex flex-wrap gap-1 px-2 py-1 text-[10px]">${checks.join('')}</div>
        <table class="w-full table-fixed border-collapse text-left text-[11px]"><tbody>${rows.join('')}</tbody></table>
      </div>`;
    }

    function trackersBody() {
      const hosts = byHost(entries);
      const trackers = hosts.filter((h) => h.tracker);
      const thirdParty = hosts.filter((h) => h.thirdParty);
      const families = cookies.filter((c) => c.family);
      const line = 'flex items-center gap-2 border-b border-zinc-200/60 px-2 py-0.5 text-[11px] dark:border-gray-800/40';
      const heading = (text) => `<div class="px-2 pt-2 text-[10px] uppercase tracking-wide ${MUTED}">${text}</div>`;
      const none = (text) => `<div class="px-2 py-1 text-[11px] ${MUTED}">${text}</div>`;
      const totals = (h) => `<span class="w-10 shrink-0 text-right text-zinc-600 dark:text-gray-400">${h.count}</span><span class="w-16 shrink-0 text-right ${MUTED}">${formatSize(h.bytes)}</span>`;
      const name = (text) => `<span class="min-w-0 flex-1 truncate text-zinc-800 dark:text-gray-300">${text}</span>`;
      const family = (text) => `<span class="w-28 shrink-0 truncate sm:w-40 ${FLAG}">${text}</span>`;
      return `<div data-scroll class="flex-1 overflow-y-auto">
        <div class="flex flex-wrap gap-x-4 gap-y-1 border-b border-zinc-200 px-2 py-1 text-[10px] ${MUTED} dark:border-gray-800"><span>${thirdParty.length} third-party hosts</span><span>${trackers.length} known tracker families</span><span>${entries.filter((e) => e.beacon).length} beacons</span><span>${families.length} fingerprinted cookies</span></div>
        ${heading('trackers')}${trackers.map((h) => `<div class="${line}">${family(h.tracker)}${name(h.host)}${totals(h)}</div>`).join('') || none('No known tracker hosts captured.')}
        ${heading('third-party hosts')}${thirdParty.map((h) => `<div class="${line}">${name(h.host)}${totals(h)}</div>`).join('') || none('No third-party requests captured.')}
        ${heading('cookie families')}${families.map((c) => `<div class="${line}">${family(c.family)}${name(c.name)}<span class="${MUTED}">${c.domain}</span></div>`).join('') || none('No fingerprinted cookies captured.')}
      </div>`;
    }

    function consoleBody() {
      const tone = { error: 'bg-red-500/5 text-red-600 dark:text-red-400', warning: 'text-amber-600 dark:text-yellow-300' };
      const rows = consoleLines.map(
        (c) => `<div class="border-b border-zinc-200/60 px-2 py-0.5 dark:border-gray-800/50 ${tone[c.level] || 'text-zinc-700 dark:text-gray-300'}"><span class="mr-1.5 text-[10px] ${MUTED}">${formatTime(c.ts, true)}</span><span class="mr-1.5 text-[10px] ${MUTED}">${c.level}</span><span class="break-words">${c.text}</span></div>`,
      );
      return `<div data-scroll class="flex-1 overflow-y-auto p-1">${rows.join('') || `<div class="px-2 py-3 ${MUTED}">No console output yet.</div>`}</div>`;
    }

    function cookiesBody() {
      const head = ['Name', 'Value', 'Domain', 'Path', 'Expires', 'SameSite', 'Flags'].map((h) => `<th class="px-2 py-1 font-medium">${h}</th>`);
      const flag = (text, tone) => `<span class="rounded px-1 text-[10px] ${tone}">${text}</span>`;
      const rows = cookies.map((c) => {
        const cells = [c.value, c.domain, c.path, c.expires, c.sameSite].map((v) => `<td class="px-2 py-1">${v}</td>`);
        return `<tr class="border-b border-zinc-200/60 text-zinc-700 dark:border-gray-800/40 dark:text-gray-300"><td class="px-2 py-1 font-mono text-cyan-700 dark:text-cyan-200/90">${c.name}</td>${cells.join('')}<td class="px-2 py-1"><span class="flex gap-1">${c.httpOnly ? flag('HttpOnly', 'bg-blue-500/15 text-blue-700 dark:text-blue-300') : ''}${c.secure ? flag('Secure', 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300') : ''}</span></td></tr>`;
      });
      if (rows.length === 0) return `<div class="px-2 py-3 ${MUTED}">No cookies captured yet.</div>`;
      return `<div data-scroll class="flex-1 overflow-auto"><table class="w-full min-w-[720px] border-collapse text-left text-[11px]"><thead class="text-[10px] uppercase tracking-wide ${MUTED}"><tr class="border-b border-zinc-200 dark:border-gray-800">${head.join('')}</tr></thead><tbody>${rows.join('')}</tbody></table></div>`;
    }

    const BODIES = { network: networkBody, domains: domainsBody, headers: headersBody, trackers: trackersBody, console: consoleBody, cookies: cookiesBody };

    // ── Panel frame ────────────────────────────────────────────────────────

    const button = (action, label, icon) =>
      `<button type="button" data-action="${action}" title="${label}" aria-label="${label}" class="net-button">${icon}</button>`;

    function build() {
      panel = document.createElement('section');
      panel.id = 'network-panel';
      panel.setAttribute('aria-label', 'Network panel');
      panel.innerHTML = `
        <div data-grip title="Drag to resize · double-click to reset"><span></span></div>
        <div class="flex shrink-0 flex-wrap items-center gap-x-3 border-b border-zinc-300 bg-zinc-100 px-2 dark:border-gray-700 dark:bg-gray-900">
          <div class="flex flex-wrap items-center">${TABS.map((name) => `<button type="button" data-tab="${name}" class="net-tab"${NOT_SIMULATED.includes(name) ? ' disabled title="Not part of the demo"' : ''}>${name}</button>`).join('')}</div>
          <div class="ml-auto flex flex-wrap items-center gap-2 py-1">
            <span class="whitespace-nowrap rounded bg-cyan-500/10 px-1.5 py-0.5 text-cyan-700 dark:text-cyan-300" title="These requests are invented. The demo sends none of them.">Sample data</span>
            <span data-count class="whitespace-nowrap"></span>
            <input type="text" data-filter placeholder="Filter" aria-label="Filter requests" class="w-24 rounded border border-zinc-300 bg-white px-2 py-0.5 text-zinc-800 outline-none focus:border-cyan-500 sm:w-32 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-200" />
            <label class="flex cursor-pointer select-none items-center gap-1"><input type="checkbox" data-flagged class="accent-amber-400" /> Flagged only</label>
            <button type="button" data-action="filters" title="Filter by method, status and type" class="whitespace-nowrap rounded px-1.5 py-0.5 hover:bg-zinc-200 dark:hover:bg-gray-700"></button>
            ${button('copy', 'Copy visible rows to clipboard', ICONS.copy)}
            ${button('pin', 'Pin panel beside the page', ICONS.pin)}
            ${button('move', '', '')}
            ${button('close', 'Close panel', ICONS.close)}
          </div>
        </div>
        <div data-body class="flex min-h-0 flex-1 flex-col"></div>`;
      host.appendChild(panel);

      const filter = panel.querySelector('[data-filter]');
      filter.value = query;
      filter.addEventListener('input', () => {
        query = filter.value.trim().toLowerCase();
        render();
      });
      const flagged = panel.querySelector('[data-flagged]');
      flagged.checked = flaggedOnly;
      flagged.addEventListener('change', () => {
        flaggedOnly = flagged.checked;
        render();
      });
      panel.addEventListener('click', onClick);

      const grip = panel.querySelector('[data-grip]');
      grip.addEventListener('pointerdown', (e) => {
        e.preventDefault();
        grip.setPointerCapture(e.pointerId);
        drag = { x: e.clientX, y: e.clientY, bottomHeight, sideWidth };
      });
      grip.addEventListener('pointermove', (e) => {
        if (!drag) return;
        if (layout === 'bottom') bottomHeight = clampBottom(drag.bottomHeight + drag.y - e.clientY);
        else sideWidth = clampSide(drag.sideWidth + drag.x - e.clientX);
        place();
      });
      const drop = () => {
        drag = null;
        place();
      };
      grip.addEventListener('pointerup', drop);
      grip.addEventListener('pointercancel', drop);
      grip.addEventListener('dblclick', () => {
        if (layout === 'bottom') bottomHeight = defaultBottom();
        else sideWidth = clampSide(DEFAULT_SIDE_WIDTH);
        place();
      });
    }

    /** Pinned, the picture makes way, once per drag. Unpinned, the panel lies over it. */
    function place() {
      if (panel) {
        panel.dataset.layout = layout;
        panel.toggleAttribute('data-floating', !pinned);
        panel.style.height = layout === 'bottom' ? `${bottomHeight}px` : '';
        panel.style.width = layout === 'side' ? `${sideWidth}px` : '';
      }
      if (drag) return;
      const docked = panel && pinned;
      stream.style.bottom = docked && layout === 'bottom' ? `${bottomHeight}px` : '';
      stream.style.right = docked && layout === 'side' ? `${sideWidth}px` : '';
    }

    function render() {
      if (!panel) return;
      for (const node of panel.querySelectorAll('[data-tab]')) {
        const name = node.dataset.tab;
        const count = tabCount(name);
        node.textContent = count ? `${name} (${count})` : name;
        node.setAttribute('aria-pressed', name === tab ? 'true' : 'false');
      }
      const flagged = entries.filter((e) => e.flags.length > 0).length;
      const count = panel.querySelector('[data-count]');
      count.textContent = `${entries.length} requests, ${flagged} flagged`;
      count.className = `whitespace-nowrap ${flagged ? 'rounded bg-amber-500/20 px-1.5 py-0.5 text-amber-800 dark:text-amber-300' : 'text-zinc-600 dark:text-gray-400'}`;

      const active = facets.method.size + facets.status.size + facets.type.size;
      const filters = panel.querySelector('[data-action="filters"]');
      filters.textContent = active ? `Filters (${active})` : 'Filters';
      filters.setAttribute('aria-expanded', showFilters ? 'true' : 'false');
      filters.classList.toggle('is-on', showFilters || active > 0);
      filters.toggleAttribute('data-hidden', tab !== 'network');

      panel.querySelector('[data-action="pin"]').setAttribute('aria-pressed', pinned ? 'true' : 'false');
      const move = panel.querySelector('[data-action="move"]');
      const moveLabel = layout === 'bottom' ? 'Move panel to the side' : 'Move panel to the bottom';
      move.title = moveLabel;
      move.setAttribute('aria-label', moveLabel);
      move.innerHTML = layout === 'bottom' ? ICONS.side : ICONS.bottom;

      // The log follows new rows while it is scrolled to the end.
      const body = panel.querySelector('[data-body]');
      const old = body.querySelector('[data-scroll]');
      const scrollTop = old ? old.scrollTop : 0;
      const atEnd = !old || old.scrollHeight - old.scrollTop - old.clientHeight < 24;
      const focused = body.contains(document.activeElement) ? { ...document.activeElement.dataset } : null;
      body.innerHTML = BODIES[tab]();
      const scroller = body.querySelector('[data-scroll]');
      if (scroller) scroller.scrollTop = tab === 'network' && atEnd && openRow === null ? scroller.scrollHeight : scrollTop;
      if (focused) {
        const same = Array.from(body.querySelectorAll('button')).find((b) => Object.keys(focused).every((k) => b.dataset[k] === focused[k]));
        if (same) same.focus({ preventScroll: true });
      }
    }

    async function onClick(event) {
      const target = event.target.closest('button');
      if (!target) return;
      const { tab: nextTab, action, row, domain, facet, value, copyUrl } = target.dataset;
      if (nextTab) tab = nextTab;
      else if (row) openRow = openRow === Number(row) ? null : Number(row);
      else if (domain) openDomain = openDomain === domain ? null : domain;
      else if (facet) {
        if (!facets[facet].delete(value)) facets[facet].add(value);
      } else if (copyUrl) {
        const entry = entries.find((e) => e.id === Number(copyUrl));
        if (entry && (await copy(entry.url))) target.textContent = '✓ copied';
        return;
      } else if (action === 'copy') {
        if (!(await copy(copyRows()))) return;
        target.innerHTML = ICONS.check;
        setTimeout(() => {
          target.innerHTML = ICONS.copy;
        }, 1500);
        return;
      } else if (action === 'close') {
        close();
        return;
      } else if (action === 'filters') showFilters = !showFilters;
      else if (action === 'pin') pinned = !pinned;
      else if (action === 'move') layout = layout === 'bottom' ? 'side' : 'bottom';
      if (action === 'pin' || action === 'move') place();
      render();
    }

    function open() {
      if (panel) return;
      layout = 'bottom';
      bottomHeight = bottomHeight ? clampBottom(bottomHeight) : defaultBottom();
      sideWidth = clampSide(sideWidth);
      build();
      place();
      render();
      onToggle(true);
    }

    function close() {
      if (!panel) return;
      panel.remove();
      panel = null;
      drag = null;
      place();
      onToggle(false);
    }

    window.addEventListener('resize', () => {
      if (!panel) return;
      bottomHeight = clampBottom(bottomHeight);
      sideWidth = clampSide(sideWidth);
      place();
      render();
    });

    return { load, clear, close, toggle: () => (panel ? close() : open()) };
  }

  window.isolaDemoNetwork = { createNetworkPanel };
})();

'use strict';

// Site limits of a restricted session: the only sites its tabs may open.
//
// The limit applies to pages (top-level documents), however the load started:
// a link, a redirect, a script, a form, a popup, the address bar or CDP. The
// in-page events in main.js cancel most of them early, which keeps the current
// page in place; the network hook below is the one that sees every load,
// including those no in-page event reports. Images, scripts, requests and
// frames that an allowed page uses may still come from anywhere.

// parseSites reads ISOLA_ALLOWED_SITES. null means the session has no limits.
// A value that names no site gives an empty list, which allows nothing.
function parseSites(raw) {
  if (raw === undefined || raw === null || raw === '') return null;
  return String(raw)
    .split(',')
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean);
}

// siteAllows reports whether a page URL is on one of the sites or a subdomain
// of one. about:blank is always allowed: it is what an empty tab holds.
function siteAllows(sites, raw) {
  if (sites === null) return true;
  let parsed;
  try {
    parsed = new URL(raw);
  } catch {
    return false;
  }
  if (parsed.protocol === 'about:' && parsed.pathname === 'blank') return true;
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return false;
  const host = parsed.hostname.replace(/\.+$/, '').toLowerCase();
  return sites.some((site) => host === site || host.endsWith('.' + site));
}

// enforceSites cancels every top-level document request outside the sites,
// before it leaves the sandbox. Installs nothing when there are no limits.
function enforceSites(session, sites, onBlocked) {
  if (sites === null) return;
  session.webRequest.onBeforeRequest(
    { urls: ['<all_urls>'], types: ['mainFrame'] },
    (details, callback) => {
      const cancel = !siteAllows(sites, details.url);
      if (cancel) onBlocked(details.url);
      callback({ cancel });
    },
  );
}

module.exports = { parseSites, siteAllows, enforceSites };

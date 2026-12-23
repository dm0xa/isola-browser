/*
 * Simulated "Invite an agent" for the isola interface demo.
 *
 * Layout and wording follow frontend/src/pages/viewer/AgentControl.tsx. No
 * agent exists: a short script plays the part of one that joins, looks at the
 * page, asks to act and scrolls. The copied invite says that it is a sample.
 */
(() => {
  'use strict';

  const icon = (paths, size, className = '') =>
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="${size}" height="${size}" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" class="${className}">${paths}</svg>`;
  const EYE = '<path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0"/><circle cx="12" cy="12" r="3"/>';
  const POINTER = '<path d="M4.037 4.688a.495.495 0 0 1 .651-.651l16 6.5a.5.5 0 0 1-.063.947l-6.124 1.58a2 2 0 0 0-1.438 1.435l-1.579 6.126a.5.5 0 0 1-.947.063z"/>';
  const PAUSE = '<rect x="14" y="3" width="5" height="18" rx="1"/><rect x="5" y="3" width="5" height="18" rx="1"/>';
  const PLAY = '<path d="M5 5a2 2 0 0 1 3.008-1.728l11.997 6.998a2 2 0 0 1 .003 3.458l-12 7A2 2 0 0 1 5 19z"/>';
  const CHECK = '<path d="M20 6 9 17l-5-5"/>';
  const BOT = '<path d="M12 8V4H8"/><rect width="16" height="12" x="4" y="8" rx="2"/><path d="M2 14h2"/><path d="M20 14h2"/><path d="M15 13v2"/><path d="M9 13v2"/>';

  const INVITE_SECONDS = 5 * 60;
  const NOTICE_MS = 6000;
  const ASK = 'I need to scroll down to read the text in the other languages.';

  const CODE_CHARS = 'ABCDEFGHJKMNPQRSTUVWXYZ23456789';
  function sampleCode() {
    const picks = crypto.getRandomValues(new Uint8Array(8));
    const chars = Array.from(picks, (n) => CODE_CHARS[n % CODE_CHARS.length]).join('');
    return `${chars.slice(0, 4)}-${chars.slice(4)}`;
  }
  const inviteSentence = (code) =>
    `Sample invite from the isola interface demo; there is no session to join. A real one reads: "Join my isola browser session through the isola MCP server: call attach_session with invite code ${code}. If you don't have that tool, tell me."`;

  /**
   * dialog, controls, notice, banner: the elements the parts render into.
   * page: the drawn page, which the agent scrolls. copy(text): resolves true
   * once copied. onChange(state): 'none' | 'invited' | 'connected'.
   */
  function createAgentDemo({ dialog, controls, notice, banner, page, copy, onChange, onDialogClose }) {
    let status = { state: 'none' };
    let invite = '';
    let copied = false;
    let countdown = null;
    let noticeTimer = null;
    let stepTimer = null;
    let steps = [];

    // ── The script ─────────────────────────────────────────────────────────

    /** Runs the queued steps one after another; a pause keeps the rest. */
    function next() {
      clearTimeout(stepTimer);
      if (steps.length === 0 || status.paused || status.ask) return;
      const [delay, run] = steps[0];
      stepTimer = setTimeout(() => {
        steps.shift();
        run();
        render();
        next();
      }, delay);
    }

    const say = (label) => () => {
      status.label = label;
    };
    const actSteps = () => [
      [
        1200,
        () => {
          status.label = 'Agent scrolled';
          page.scrollTo({ top: page.scrollHeight, behavior: 'smooth' });
        },
      ],
      [2500, say('Agent is looking')],
    ];

    function join() {
      clearInterval(countdown);
      hideNotice();
      status = { state: 'connected', act: status.act, paused: false, ask: '', label: 'Agent joined' };
      onChange('connected');
    }

    function start(act) {
      invite = inviteSentence(sampleCode());
      status = { state: 'invited', act, left: INVITE_SECONDS };
      closeDialog();
      onChange('invited');
      countdown = setInterval(() => {
        status.left -= 1;
        const left = controls.querySelector('[data-left]');
        if (left) left.textContent = clock();
      }, 1000);
      steps = [
        [5000, join],
        [1800, say('Agent is looking')],
        ...(act
          ? actSteps()
          : [
              [
                2500,
                () => {
                  status.ask = ASK;
                },
              ],
            ]),
      ];
      render();
      next();
      void copyInvite();
    }

    function answer(allow) {
      status.ask = '';
      status.act = allow;
      status.label = 'Agent is looking';
      if (allow) steps = actSteps();
      render();
      next();
    }

    function remove() {
      clearTimeout(stepTimer);
      clearInterval(countdown);
      steps = [];
      status = { state: 'none' };
      invite = '';
      hideNotice();
      closeDialog();
      onChange('none');
      render();
    }

    // ── Invite notice, bottom centre ───────────────────────────────────────

    const PILL = 'whitespace-nowrap rounded-full bg-zinc-700 px-3 py-1 font-medium transition-colors hover:bg-zinc-600';

    function hideNotice() {
      clearTimeout(noticeTimer);
      notice.textContent = '';
      notice.setAttribute('data-hidden', '');
    }

    async function copyInvite() {
      const text = invite;
      copied = await copy(text);
      if (status.state === 'invited' && invite === text) showNotice();
    }

    function showNotice() {
      clearTimeout(noticeTimer);
      notice.removeAttribute('data-hidden');
      if (copied) {
        notice.innerHTML = `<div class="flex items-center gap-2.5 rounded-3xl bg-zinc-900 py-2 pl-4 pr-2 shadow-xl ring-1 ring-white/15">${icon(CHECK, 16, 'shrink-0 text-green-400')}<span>Sample invite copied. In this demo an agent joins by itself.</span><button type="button" data-copy class="${PILL}">Copy again</button></div>`;
        noticeTimer = setTimeout(hideNotice, NOTICE_MS);
        return;
      }
      // Without a copy it stays, because the sentence is still needed.
      notice.innerHTML = `<div class="w-96 max-w-full rounded-2xl bg-zinc-900 p-4 shadow-xl ring-1 ring-white/15"><p class="font-medium">In isola you paste this into your agent's chat:</p><p data-invite class="mt-2 select-all break-words rounded-lg bg-zinc-800 px-2.5 py-2"></p><div class="mt-3 flex justify-end gap-2"><button type="button" data-close class="${PILL}">Close</button><button type="button" data-copy class="${PILL}">Copy</button></div></div>`;
      notice.querySelector('[data-invite]').textContent = invite;
    }

    notice.addEventListener('click', (e) => {
      if (e.target.closest('[data-copy]')) void copyInvite();
      else if (e.target.closest('[data-close]')) hideNotice();
    });

    // ── Dialog ─────────────────────────────────────────────────────────────

    function openDialog() {
      if (status.state !== 'none') return;
      const choice = (act, glyph, name, detail) =>
        `<button type="button" data-act="${act}" class="flex w-full items-start gap-3 px-4 py-3 text-left transition-colors hover:bg-zinc-100 focus:outline-none focus-visible:bg-zinc-100 dark:hover:bg-gray-800 dark:focus-visible:bg-gray-800">${icon(glyph, 18, 'mt-0.5 shrink-0 text-zinc-500 dark:text-gray-400')}<span><span class="block font-medium">${name}</span><span class="block text-[13px] text-zinc-600 dark:text-gray-400">${detail}</span></span></button>`;
      dialog.innerHTML =
        choice(false, EYE, 'Copy invite to look', 'It reads the page and asks before doing more.') +
        choice(true, POINTER, 'Copy invite to look and act', 'It can also click, type and open pages.');
      dialog.removeAttribute('data-hidden');
      dialog.querySelector('button').focus();
    }

    function closeDialog(restoreFocus = false) {
      if (dialog.hasAttribute('data-hidden')) return;
      dialog.setAttribute('data-hidden', '');
      if (restoreFocus) onDialogClose();
    }

    dialog.addEventListener('click', (e) => {
      const choice = e.target.closest('[data-act]');
      if (choice) start(choice.dataset.act === 'true');
    });
    document.addEventListener('mousedown', (e) => {
      if (!dialog.contains(e.target)) closeDialog();
    });
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') closeDialog(true);
    });

    // ── Controls and question ──────────────────────────────────────────────

    const clock = () => `${Math.floor(status.left / 60)}:${String(status.left % 60).padStart(2, '0')}`;

    function render() {
      const focused = controls.contains(document.activeElement) ? document.activeElement.dataset.action : '';
      controls.toggleAttribute('data-hidden', status.state === 'none');
      const action = (name, content) => `<button type="button" data-action="${name}" class="agent-button">${content}</button>`;
      if (status.state === 'invited') {
        controls.innerHTML = `<button type="button" data-action="invite" title="Show the invite" class="flex-1 whitespace-nowrap rounded px-1 py-1 text-left text-xs text-zinc-800 hover:bg-zinc-300 dark:text-gray-200 dark:hover:bg-gray-800">Waiting for the agent, <span data-left class="tabular-nums">${clock()}</span> left</button>${action('remove', 'Cancel')}`;
      } else if (status.state === 'connected') {
        const label = status.paused ? 'Agent paused' : status.ask ? 'Agent is asking' : status.label;
        const dot = status.paused || status.ask ? 'bg-amber-500' : 'bg-emerald-500';
        controls.innerHTML = `<span role="status" title="${status.act ? 'It may look and act' : 'It may only look'}" class="flex min-w-0 flex-1 items-center gap-2 whitespace-nowrap text-sm text-zinc-800 sm:mr-1 sm:gap-1.5 sm:text-xs dark:text-gray-200"><span aria-hidden="true" class="h-2 w-2 shrink-0 rounded-full ${dot}"></span><span class="truncate">${label}</span></span>${action('pause', status.paused ? `${icon(PLAY, 12)}Continue` : `${icon(PAUSE, 12)}Pause`)}${action('remove', 'Remove')}`;
      } else {
        controls.textContent = '';
      }
      if (focused) controls.querySelector(`[data-action="${focused}"]`)?.focus();

      const asking = status.state === 'connected' && !!status.ask;
      if (asking === !banner.hasAttribute('data-hidden')) return;
      banner.toggleAttribute('data-hidden', !asking);
      banner.innerHTML = asking
        ? `${icon(BOT, 18, 'hidden shrink-0 text-amber-700 sm:block dark:text-amber-300')}
          <div class="min-w-0 flex-1 break-words"><strong class="block font-semibold">The agent wants to click and type</strong>“${ASK}”</div>
          <div class="flex gap-2"><button type="button" data-answer="no" class="agent-answer">Keep look only</button><button type="button" data-answer="yes" class="agent-answer is-yes">Allow</button></div>`
        : '';
    }

    controls.addEventListener('click', (e) => {
      const button = e.target.closest('[data-action]');
      if (!button) return;
      if (button.dataset.action === 'remove') remove();
      else if (button.dataset.action === 'invite') {
        if (notice.hasAttribute('data-hidden')) showNotice();
        else hideNotice();
      } else {
        status.paused = !status.paused;
        render();
        next();
      }
    });
    banner.addEventListener('click', (e) => {
      const button = e.target.closest('[data-answer]');
      if (button) answer(button.dataset.answer === 'yes');
    });

    return { openDialog, closeDialog, remove };
  }

  window.isolaDemoAgent = { createAgentDemo };
})();

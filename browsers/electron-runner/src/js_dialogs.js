'use strict';

// alert(), confirm() and prompt() would block a page nobody can answer, so they
// are replaced with functions that answer at once: confirm says no, prompt
// gives nothing. What the page asked is reported, or an agent that clicked
// "Delete" would only learn that nothing happened.
//
// The report travels in the result of the injected script: the page gets no
// global, console line or event that would tell it about the sandbox.
const DIALOG_SCRIPT = `new Promise(function (done) {
  var seen = [];
  function answer(kind, value) {
    return function (text) {
      if (seen.length < 10) {
        seen.push({ kind: kind, text: text === undefined ? '' : String(text).slice(0, 200) });
        if (seen.length === 1) setTimeout(function () { done(seen); }, 0);
      }
      return value;
    };
  }
  try {
    window.alert = answer('alert', undefined);
    window.confirm = answer('confirm', false);
    window.prompt = answer('prompt', null);
  } catch (e) {}
})`;

// A page that calls alert() in a loop is reported at most this often.
const REARM_MS = 100;

function armDialogs(win, onDialog, userGesture = true) {
  if (!win || win.isDestroyed()) return;
  win.webContents.executeJavaScript(DIALOG_SCRIPT, userGesture).then((seen) => {
    // The page can tamper with the result; take only what has the right shape.
    for (const d of Array.isArray(seen) ? seen.slice(0, 10) : []) {
      if (d && ['alert', 'confirm', 'prompt'].includes(d.kind)) {
        onDialog({ kind: d.kind, text: String(d.text).slice(0, 200) });
      }
    }
    setTimeout(() => armDialogs(win, onDialog, false), REARM_MS);
  }).catch(() => {});
}

module.exports = { DIALOG_SCRIPT, REARM_MS, armDialogs };

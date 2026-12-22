'use strict';

const { test } = require('node:test');
const assert = require('node:assert');
const vm = require('node:vm');

const { DIALOG_SCRIPT, armDialogs } = require('../src/js_dialogs');

function fakeWindow() {
  const page = vm.createContext({ setTimeout });
  vm.runInContext('var window = globalThis;', page);
  const before = Object.getOwnPropertyNames(page).sort();
  const win = {
    isDestroyed: () => false,
    webContents: { executeJavaScript: (code) => vm.runInContext(code, page).then((r) => structuredClone(r)) },
  };
  return { page, win, before };
}

const until = async (cond) => {
  for (let i = 0; i < 100 && !cond(); i++) await new Promise((r) => setTimeout(r, 10));
  assert.ok(cond());
};

test('dialogs are answered at once and reported, again and again', async (t) => {
  const { page, win } = fakeWindow();
  t.after(() => { win.isDestroyed = () => true; });
  const seen = [];
  armDialogs(win, (d) => seen.push(d));

  assert.strictEqual(vm.runInContext("alert('hi')", page), undefined);
  assert.strictEqual(vm.runInContext("confirm('Delete?')", page), false);
  await until(() => seen.length === 2);
  assert.deepStrictEqual(seen, [{ kind: 'alert', text: 'hi' }, { kind: 'confirm', text: 'Delete?' }]);

  await new Promise((r) => setTimeout(r, 150));
  assert.strictEqual(vm.runInContext("prompt('Name?')", page), null);
  await until(() => seen.length === 3);
  assert.deepStrictEqual(seen[2], { kind: 'prompt', text: 'Name?' });
});

test('the page gets nothing but the three functions', () => {
  const { page, win, before } = fakeWindow();
  win.webContents.executeJavaScript(DIALOG_SCRIPT);
  const added = Object.getOwnPropertyNames(page).filter((n) => !before.includes(n));
  assert.deepStrictEqual(added.sort(), ['alert', 'confirm', 'prompt']);
});

test('a tampered result reports nothing', async (t) => {
  const seen = [];
  const win = { isDestroyed: () => false, webContents: { executeJavaScript: async () => [{ kind: 'blocked', text: 'x' }, null, 5] } };
  t.after(() => { win.isDestroyed = () => true; });
  armDialogs(win, (d) => seen.push(d));
  await new Promise((r) => setTimeout(r, 20));
  assert.deepStrictEqual(seen, []);
});

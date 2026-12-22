const test = require('node:test');
const assert = require('node:assert');
const { EventEmitter } = require('node:events');
const { trackFirstPaint } = require('../src/first_paint');

// A page whose first-paint answer the test gives by hand.
function setup() {
  const wc = new EventEmitter();
  const answers = [];
  wc.mainFrame = {
    executeJavaScript: () => new Promise((resolve, reject) => answers.push({ resolve, reject })),
  };
  const tab = { contentPainted: false };
  let painted = 0;
  trackFirstPaint(tab, wc, () => { painted++; });
  const navigate = () => {
    wc.emit('did-start-navigation', { isMainFrame: true, isSameDocument: false });
    wc.emit('did-navigate');
  };
  return { wc, tab, answers, navigate, count: () => painted };
}
const settle = () => new Promise((resolve) => setImmediate(resolve));

test('a document counts as painted once its first content is drawn', async () => {
  const s = setup();
  s.navigate();
  assert.strictEqual(s.tab.contentPainted, false);
  s.answers[0].resolve(true);
  await settle();
  assert.strictEqual(s.tab.contentPainted, true);
  assert.strictEqual(s.count(), 1);
});

test('starting a new document hides blanks again before it commits', async () => {
  const s = setup();
  s.navigate();
  s.answers[0].resolve(true);
  await settle();
  s.wc.emit('did-start-navigation', { isMainFrame: true, isSameDocument: false });
  assert.strictEqual(s.tab.contentPainted, false);
});

test('a late answer from the previous document is ignored', async () => {
  const s = setup();
  s.navigate();
  s.navigate();
  s.answers[0].resolve(true);
  await settle();
  assert.strictEqual(s.tab.contentPainted, false);
  assert.strictEqual(s.count(), 0);
});

test('frames, in-page navigation, tampering and errors change nothing', async () => {
  const s = setup();
  s.navigate();
  s.answers[0].resolve('yes');
  await settle();
  assert.strictEqual(s.tab.contentPainted, false);
  s.navigate();
  s.answers[1].reject(new Error('gone'));
  await settle();
  assert.strictEqual(s.tab.contentPainted, false);
  s.navigate();
  s.answers[2].resolve(true);
  await settle();
  s.wc.emit('did-start-navigation', { isMainFrame: false, isSameDocument: false });
  s.wc.emit('did-start-navigation', { isMainFrame: true, isSameDocument: true });
  assert.strictEqual(s.tab.contentPainted, true);
});

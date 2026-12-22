const { test } = require('node:test');
const assert = require('node:assert');

const { parseSites, siteAllows, enforceSites } = require('../src/site_limits');

test('no value means no limits', () => {
  assert.strictEqual(parseSites(undefined), null);
  assert.strictEqual(parseSites(''), null);
  assert.ok(siteAllows(null, 'https://anything.example'));
});

test('a value that names no site allows nothing', () => {
  assert.deepStrictEqual(parseSites(' , '), []);
  assert.ok(!siteAllows([], 'https://example.com'));
});

test('a site covers itself and its subdomains, on any port and scheme', () => {
  const sites = parseSites('Example.com, shop.test');
  for (const url of [
    'https://example.com/',
    'http://EXAMPLE.com:8080/a?b#c',
    'https://www.example.com/',
    'https://example.com./',
    'https://a.b.shop.test/',
    'about:blank',
  ]) assert.ok(siteAllows(sites, url), url);
});

test('lookalikes, tricks and other schemes are refused', () => {
  const sites = ['example.com'];
  for (const url of [
    'https://notexample.com/',
    'https://example.com.evil.test/',
    'https://example.com@evil.test/',
    'https://evil.test/example.com',
    'https://evil.test/?u=https://example.com',
    'https://evil.test\\@example.com/',
    'https://com/',
    'data:text/html,example.com',
    'blob:https://example.com/1',
    'javascript:1',
    'file:///example.com',
    'about:srcdoc',
    'not a url',
  ]) assert.ok(!siteAllows(sites, url), url);
});

test('the network hook watches top-level documents and cancels the rest', () => {
  let filter;
  let hook;
  const blocked = [];
  const session = { webRequest: { onBeforeRequest: (f, h) => { filter = f; hook = h; } } };
  enforceSites(session, ['example.com'], (url) => blocked.push(url));
  assert.deepStrictEqual(filter, { urls: ['<all_urls>'], types: ['mainFrame'] });
  const run = (url) => { let res; hook({ url }, (r) => { res = r; }); return res; };
  assert.deepStrictEqual(run('https://example.com/'), { cancel: false });
  assert.deepStrictEqual(run('https://evil.test/'), { cancel: true });
  assert.deepStrictEqual(blocked, ['https://evil.test/']);
});

test('without limits no hook is installed', () => {
  enforceSites({ webRequest: { onBeforeRequest: () => assert.fail('installed') } }, null, () => {});
});

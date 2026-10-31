const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const root = path.resolve(__dirname, '../..');
const assets = path.join(root, 'web/assets');
const source = readSource(path.join(assets, 'features/audiobook/progress.js'), 'utf8');
const prefix = 'flowpan.audiobook.progress.v1:';
const key = (user, book) => prefix + encodeURIComponent(user) + ':' + encodeURIComponent(book);
function storage() {
  const values = new Map();
  return {get length() { return values.size; }, key: i => [...values.keys()][i],
    getItem: k => values.get(k) ?? null, setItem: (k, v) => values.set(k, v), removeItem: k => values.delete(k)};
}
function deferred() { let resolve, reject; const promise = new Promise((a, b) => {resolve = a; reject = b;}); return {promise, resolve, reject}; }
const settle = async () => { for (let i = 0; i < 6; i++) await Promise.resolve(); };
function fixture(store = storage()) {
  const env = {account: 'alice', online: true, sent: [], store, timers: new Map(), now: Date.now()};
  let id = 0;
  const window = {localStorage: store, setTimeout: (fn, ms) => { env.timers.set(++id, {fn, ms}); return id; }, clearTimeout: id => env.timers.delete(id)};
  class Clock extends Date { static now() { return env.now; } }
  vm.runInNewContext(source, {window, navigator: {get onLine() { return env.online; }}, Date: Clock});
  env.queue = window.FlowpanAudiobookProgress.create({account: () => env.account, send: payload => {
    const result = deferred(); env.sent.push({payload, ...result}); return result.promise;
  }});
  env.enqueue = (position, book = 'book', delay = 0) => env.queue.enqueue({book_id: book, track_id: 'track', position_ms: position, duration_ms: 100000}, delay);
  env.runTimer = () => {const [id, timer] = env.timers.entries().next().value; env.timers.delete(id); timer.fn(); return timer.ms;};
  return env;
}

test('serial saves coalesce updates, preserve backwards seeks and keep newer data after old acknowledgement', async () => {
  const f = fixture();
  f.enqueue(1000);
  f.enqueue(2000);
  f.enqueue(500);
  assert.equal(f.sent.length, 1);
  assert.equal(JSON.parse(f.store.getItem(key('alice', 'book'))).position_ms, 500);
  f.sent[0].resolve(); await settle();
  assert.equal(f.sent.length, 2);
  assert.equal(f.sent[1].payload.position_ms, 500);
  assert.ok(Date.parse(f.sent[1].payload.updated_at) > Date.parse(f.sent[0].payload.updated_at));
  assert.notEqual(f.store.getItem(key('alice', 'book')), null);
  f.sent[1].resolve(); await settle();
  assert.equal(f.store.length, 0);
  f.queue.dispose();
});

test('offline data is bounded to latest per book and survives page disposal/reload under same account', async () => {
  const first = fixture(); first.online = false;
  for (let i = 0; i < 200; i++) first.enqueue(i);
  first.enqueue(50, 'other');
  assert.equal(first.sent.length, 0);
  assert.equal(first.store.length, 2);
  first.queue.dispose();
  const next = fixture(first.store); next.queue.resume();
  assert.equal(next.sent[0].payload.position_ms, 199);
  const originalStamp = JSON.parse(first.store.getItem(key('alice', 'book'))).updated_at;
  assert.equal(next.sent[0].payload.updated_at, originalStamp);
  next.sent[0].resolve(); await settle();
  assert.equal(next.sent[1].payload.book_id, 'other');
  next.sent[1].resolve(); await settle();
  assert.equal(next.store.length, 0);
});

test('network errors retain latest value, use capped backoff and resume after connectivity returns', async () => {
  const f = fixture(); f.enqueue(10);
  for (let i = 0; i < 7; i++) {
    f.sent[i].reject(new Error('offline')); await settle();
    f.enqueue(11 + i);
    assert.equal(f.sent.length, i + 1);
    assert.equal(f.runTimer(), Math.min(30000, 2000 * 2 ** Math.min(i, 4)));
  }
  f.online = false; f.sent.at(-1).reject(new Error('offline')); await settle();
  assert.equal(f.timers.size, 0);
  f.enqueue(99);
  assert.equal(JSON.parse(f.store.getItem(key('alice', 'book'))).position_ms, 99);
  f.online = true; f.queue.resume();
  assert.equal(f.sent.at(-1).payload.position_ms, 99);
  f.sent.at(-1).resolve(); await settle();
  assert.equal(f.store.length, 0);
});

test('logout/account changes never send another account pending data and old in-flight results cannot erase it', async () => {
  const f = fixture(); f.enqueue(100);
  f.account = ''; f.queue.resume();
  f.account = 'bob'; f.enqueue(200);
  assert.equal(f.sent.length, 1);
  f.sent[0].resolve(); await settle();
  assert.equal(f.sent.length, 2);
  assert.equal(f.sent[1].payload.position_ms, 200);
  assert.equal(JSON.parse(f.store.getItem(key('alice', 'book'))).position_ms, 100);
  f.sent[1].resolve(); await settle();
  assert.equal(f.store.getItem(key('bob', 'book')), null);
  f.account = 'alice'; f.queue.resume();
  assert.equal(f.sent[2].payload.position_ms, 100);
  f.sent[2].resolve(); await settle();
  assert.equal(f.store.length, 0);
});

test('timestamp survives network replay; 401 waits for login and invalid/deleted book does not block the queue', async () => {
  const f = fixture(); f.enqueue(10);
  const stamp = f.sent[0].payload.updated_at;
  f.account = ''; f.sent[0].reject(Object.assign(new Error('login'), {status: 401})); await settle();
  assert.equal(f.timers.size, 0);
  f.queue.resume(); assert.equal(f.sent.length, 1);
  f.account = 'alice'; f.queue.resume();
  assert.equal(f.sent[1].payload.updated_at, stamp);
  f.enqueue(20, 'valid');
  f.sent[1].reject(Object.assign(new Error('deleted'), {status: 400})); await settle();
  assert.equal(f.sent[2].payload.book_id, 'valid');
  f.sent[2].resolve(); await settle();
  assert.equal(f.store.length, 0);
});

test('local pending persists immediately during 5s throttle and a forced pause flush cancels the throttle', async () => {
  const f = fixture();
  f.enqueue(10, 'book', 5000); f.enqueue(20, 'book', 4000);
  assert.equal(f.sent.length, 0);
  assert.equal(f.timers.size, 1);
  assert.equal(JSON.parse(f.store.getItem(key('alice', 'book'))).position_ms, 20);
  f.enqueue(25);
  assert.equal(f.timers.size, 0);
  assert.equal(f.sent[0].payload.position_ms, 25);
  f.sent[0].resolve(); await settle();
});

test('malformed storage and blocked localStorage do not interrupt current playback saves', async () => {
  const store = storage();
  store.setItem(key('alice', 'broken'), '{');
  store.setItem(key('alice', 'invalid'), JSON.stringify({book_id: 'invalid', position_ms: -1, updated_at: new Date().toISOString()}));
  const f = fixture(store); f.queue.resume();
  assert.equal(f.sent.length, 0);
  store.setItem = () => { throw new Error('quota'); };
  f.enqueue(10);
  assert.equal(f.sent.length, 1);
  f.sent[0].resolve(); await settle();
  const window = {setTimeout, clearTimeout};
  Object.defineProperty(window, 'localStorage', {get() {throw new Error('blocked');}});
  vm.runInNewContext(source, {window, navigator: {onLine: true}});
  let saves = 0;
  const q = window.FlowpanAudiobookProgress.create({account: () => 'alice', send: async () => {saves++;}});
  q.enqueue({book_id: 'book', position_ms: 1}); await settle();
  assert.equal(saves, 1);
});

test('another tab newer durable value is preserved by old acknowledgement', async () => {
  const f = fixture(); f.enqueue(10);
  const newer = {...f.sent[0].payload, position_ms: 300, updated_at: new Date(Date.now() + 1000).toISOString()};
  f.store.setItem(key('alice', 'book'), JSON.stringify(newer));
  f.sent[0].resolve(); await settle();
  assert.equal(JSON.parse(f.store.getItem(key('alice', 'book'))).position_ms, 300);
});

function appFixture(overrides = {}) {
  let options;
  const listeners = new Map();
  const store = storage();
  const window = {location: {hostname: '127.0.0.1', pathname: '/audiobooks'}, localStorage: store,
    setTimeout, clearTimeout, addEventListener: (name, fn) => listeners.set(name, fn), removeEventListener: name => listeners.delete(name)};
  const document = {hidden: false, cookie: '', body: {classList: {add() {}}}, addEventListener() {}, removeEventListener() {}};
  const context = vm.createContext({window, document, navigator: {onLine: true}, URLSearchParams, URL, Headers, console,
    localStorage: store, Vue: {createApp(o) {options = o; return {config: {}, mount: () => ({})};}}, ...overrides});
  const html = readSource(path.join(root, 'web/index.html'), 'utf8');
  for (const [, name] of html.matchAll(/<script src="\/assets\/([^"?]+)(?:\?[^"<]*)?"/g)) {
    if (name.startsWith('vendor/')) continue;
    vm.runInContext(readSource(path.join(assets, name), 'utf8'), context, {filename: name});
  }
  const app = Object.assign(options.data(), options.methods, {$refs: {audiobookAudio: {pause() {}}}});
  app.auth = {authenticated: true, username: 'alice'};
  return {app, options, window, document, listeners};
}

test('root lifecycle registers recovery/pagehide, preserves CSRF request path and rejects old player account after login change', async () => {
  const {app, options, document, listeners} = appFixture();
  let requests = [];
  app.requestJSON = async (url, opts) => {requests.push({url, ...opts}); return {code: 200, data: {}};};
  app.bootstrap = () => {};
  options.mounted.call(app);
  assert.equal(typeof listeners.get('online'), 'function');
  assert.equal(typeof listeners.get('pagehide'), 'function');
  Object.assign(app, {audiobookCurrentBook: {id: 'book'}, audiobookCurrentChapter: {id: 'track'},
    audiobookPlaybackAccount: 'alice', audiobookPlayerCurrentTime: 12, audiobookPlayerDuration: 100,
    audiobookCurrentChapterIndex: () => 0});
  listeners.get('pagehide').call(app); await settle();
  assert.equal(requests[0].url, '/api/audiobooks/progress');
  assert.equal(requests[0].keepalive, true);
  assert.equal(requests[0].strictCode, true);
  assert.equal(requests[0].timeoutMs, 15000);
  assert.equal(JSON.parse(requests[0].body).position_ms, 12000);
  assert.ok(JSON.parse(requests[0].body).updated_at);
  document.hidden = true; options.methods.handleVisibilityChange.call(app); await settle();
  app.auth = {authenticated: true, username: 'bob'};
  options.watch['auth.username'].call(app);
  assert.equal(app.audiobookProgressPayload(), null);
  const before = requests.length;
  listeners.get('pagehide').call(app); await settle();
  assert.equal(requests.length, before);
  app.audiobookProgressQueue.dispose();
});

test('progress timeout includes slow response body, so serial pending queue can recover', async () => {
  let aborted = false;
  const {app} = appFixture({AbortController, fetch: async (url, options) => ({
    ok: true, status: 200, text: () => new Promise((resolve, reject) => {
      options.signal.addEventListener('abort', () => {aborted = true; reject(Object.assign(new Error('aborted'), {name: 'AbortError'}));});
    }),
  })});
  await assert.rejects(app.requestJSON('/api/audiobooks/progress', {method: 'POST', timeoutMs: 10}), /请求超时/);
  assert.equal(aborted, true);
});

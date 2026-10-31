const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const root = path.resolve(__dirname, '../..');
const plain = value => JSON.parse(JSON.stringify(value));
function fixture() {
  const timers = { starts: 0, stops: 0 };
  const context = { window: { setInterval() { return 100 + ++timers.starts; }, clearInterval() { timers.stops++; } }, URLSearchParams, document: { hidden: false }, console };
  for (const file of ['panel-utils.js', 'features/accounts/sub115-pool.js']) vm.runInNewContext(readSource(path.join(root, 'web/assets', file), 'utf8'), context);
  const panel = context.window.FlowpanSub115Pool;
  const s = Object.assign(panel.data(), panel.methods, { notices: [], showNotice(...args) { this.notices.push(args); }, stops: 0, stopSub115PoolPolling() { this.stops++; } });
  for (const [key, getter] of Object.entries(panel.computed)) Object.defineProperty(s, key, { get: () => getter.call(s) });
  s.timers = timers; s.actualStopPolling = panel.methods.stopSub115PoolPolling;
  s.posts = [];
  s.requestJSON = async (url, options) => {
    assert.equal(url, '/api/sub115/pool');
    assert.equal(options.method, 'POST');
    const data = JSON.parse(options.body); s.posts.push(data);
    return { code: 200, data };
  };
  return s;
}
function add(s, count = 1) { for (let i = 0; i < count; i++) s.addSub115PoolAccount(); }
test('unlogged account removal persists once and preserves other accounts and bindings', async () => {
  const s = fixture(); add(s, 2); const [keep, remove] = s.sub115PoolAccounts;
  s.sub115PoolConfig.rules = [{ emby_user_id: 'keep-user', account_id: keep.id }, { emby_user_id: 'remove-user', account_id: remove.id }];
  s.requestDeleteSub115PoolAccount(remove);
  assert.equal(s.posts.length, 0); assert.equal(s.sub115PoolDeleteTarget.id, remove.id);
  await s.deleteSub115PoolAccount();
  assert.equal(s.posts.length, 1); assert.equal(s.posts[0].accounts[0].cookie_configured, false);
  assert.equal(s.posts[0].accounts.length, 1); assert.equal(s.posts[0].accounts[0].id, keep.id);
  assert.equal(s.posts[0].rules.length, 1); assert.equal(s.posts[0].rules[0].account_id, keep.id);
  assert.equal(s.sub115PoolLoginAccountId, keep.id); assert.equal(s.sub115PoolDeleteTarget, null);
});
test('deleting the last unlogged account saves an explicit empty pool without QR or login calls', async () => {
  const s = fixture(); add(s); s.requestDeleteSub115PoolAccount(s.sub115PoolSelectedAccount);
  await s.deleteSub115PoolAccount();
  assert.deepEqual(plain(s.posts), [{ accounts: [], rules: [] }]);
  assert.equal(s.sub115PoolSelectedAccount, null); assert.equal(s.sub115PoolLoginAccountId, '');
});
test('canceling account deletion makes no write and preserves the draft', () => {
  const s = fixture(); add(s); const before = plain(s.sub115PoolConfig);
  s.requestDeleteSub115PoolAccount(s.sub115PoolSelectedAccount); s.cancelDeleteSub115PoolAccount();
  assert.equal(s.sub115PoolDeleteTarget, null); assert.deepEqual(plain(s.sub115PoolConfig), before); assert.equal(s.posts.length, 0);
});
test('failed deletion restores accounts, bindings, selection and exposes a retryable inline error', async () => {
  const s = fixture(); add(s, 2); const before = plain(s.sub115PoolConfig), selected = s.sub115PoolLoginAccountId;
  s.stopSub115PoolPolling = s.actualStopPolling; s.sub115PoolPollTimer = 77; s.sub115PoolQrToken = { uid: 'fixture-only' };
  s.requestJSON = async () => { throw Error('fixture save failed'); };
  s.requestDeleteSub115PoolAccount(s.sub115PoolSelectedAccount); await s.deleteSub115PoolAccount();
  assert.deepEqual(plain(s.sub115PoolConfig), before); assert.equal(s.sub115PoolLoginAccountId, selected);
  assert.equal(s.sub115PoolDeleteTarget.id, selected); assert.equal(s.sub115PoolDeleteError, 'fixture save failed');
  assert.equal(s.sub115PoolSaving, false); assert.equal(s.sub115PoolDeleting, false);
  assert.equal(s.timers.stops, 1); assert.equal(s.timers.starts, 1); assert.equal(s.sub115PoolPollTimer, 101);
  assert.equal(s.sub115PoolQrToken.uid, 'fixture-only');
});
test('duplicate confirmation cannot issue a second config write', async () => {
  const s = fixture(); add(s); let resolve, writes = 0;
  s.requestJSON = async () => { writes++; return new Promise(done => { resolve = done; }); };
  s.requestDeleteSub115PoolAccount(s.sub115PoolSelectedAccount);
  const first = s.deleteSub115PoolAccount(); await s.deleteSub115PoolAccount();
  assert.equal(writes, 1); s.cancelDeleteSub115PoolAccount(); assert.ok(s.sub115PoolDeleteTarget);
  resolve({ code: 200, data: { accounts: [], rules: [] } }); await first; assert.equal(s.sub115PoolDeleteTarget, null);
});
test('deletion clears only the removed account cache and selected QR state', async () => {
  const s = fixture(); add(s, 2); const [keep, remove] = s.sub115PoolAccounts;
  s.sub115PoolLoginInfoByID = { [keep.id]: { verified: true }, [remove.id]: { verified: false } };
  s.sub115PoolQrToken = { uid: 'fixture-only' }; s.sub115PoolQrImage = 'fixture-image'; s.sub115PoolQrContent = 'fixture-content';
  s.requestDeleteSub115PoolAccount(remove); await s.deleteSub115PoolAccount();
  assert.deepEqual(plain(s.sub115PoolLoginInfoByID), { [keep.id]: { verified: true } });
  assert.equal(s.sub115PoolQrToken, null); assert.equal(s.sub115PoolQrImage, ''); assert.equal(s.sub115PoolQrContent, '');
  assert.equal(s.sub115PoolQrStatus, '等待生成二维码'); assert.equal(s.stops, 1);
});

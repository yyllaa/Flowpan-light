const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const root = path.resolve(__dirname, '../..');

function fixture() {
  let next = 0;
  const timers = new Map();
  const document = { hidden: false };
  const window = { setTimeout(fn) { timers.set(++next, fn); return next; }, clearTimeout(id) { timers.delete(id); } };
  const context = vm.createContext({ window, document, console });
  for (const file of ['panel-utils.js', 'features/fuse/panel.js']) vm.runInContext(readSource(path.join(root, 'web/assets', file), 'utf8'), context);
  const panel = window.FlowpanFusePanel;
  const state = Object.assign(panel.data(), panel.methods, {fuseCacheOpen: true, activeNav: 'fuse', auth: {authenticated: true}});
  return { state, timers, document, panel };
}

test('cache polling reads only local stats, preserves drafts and avoids overlapping requests', async () => {
  const {state:s,timers} = fixture();
  s.fuseForm.pan_path = '/draft'; const before=JSON.stringify(s.fuseForm);
  let calls=0,finish;
  s.requestJSON=(url,opts)=>{ assert.equal(url,'/api/fuse/cache'); assert.equal(opts.method,undefined); calls++;return new Promise(resolve=>{finish=()=>resolve({code:200,data:{running:true,reuse_rate:50,files:[]}});});};
  const pending=s.loadFuseCache();await s.loadFuseCache();assert.equal(calls,1);finish();await pending;
  assert.equal(s.fuseCache.reuse_rate,50);assert.equal(JSON.stringify(s.fuseForm),before);assert.equal(timers.size,1);
  s.activeNav='dashboard';s.stopFuseCachePolling();assert.equal(timers.size,0);
});

test('cache polling pauses while hidden, signed out and after navigation during an in-flight fetch', async () => {
  const {state:s,timers,document} = fixture();
  document.hidden=true;s.syncFuseCachePolling();assert.equal(timers.size,0);
  document.hidden=false;s.auth.authenticated=false;s.syncFuseCachePolling();assert.equal(timers.size,0);
  s.auth.authenticated=true;let finish;s.requestJSON=()=>new Promise(resolve=>{finish=resolve;});
  const pending=s.loadFuseCache();s.stopFuseCachePolling();s.activeNav='dashboard';finish({code:200,data:{reuse_rate:99}});await pending;
  assert.equal(s.fuseCache,null);assert.equal(timers.size,0);
});

test('cache stats refresh failure retains the last result and recovers without mutating settings', async () => {
  const {state:s} = fixture();s.fuseCache={reuse_rate:25};s.requestJSON=async()=>{throw Error('offline');};
  await s.loadFuseCache();assert.equal(s.fuseCache.reuse_rate,25);assert.equal(s.fuseCacheMessage,'offline');assert.equal(s.fuseCacheLoading,false);
  s.requestJSON=async()=>({code:200,data:{reuse_rate:0,files:[]}});await s.loadFuseCache();assert.equal(s.fuseCacheMessage,'');assert.equal(s.fuseCache.reuse_rate,0);
  assert.equal(s.fuseCacheRate(0),'0.0%');assert.equal(s.fuseCacheBytes(1048576),'1.0 MiB');
});

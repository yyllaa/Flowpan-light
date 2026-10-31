const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const root = path.resolve(__dirname, '../..');
function sources(dir) {
  return fs.readdirSync(dir, {withFileTypes:true}).flatMap(entry => {
    const file = path.join(dir, entry.name);
    return entry.isDirectory() ? sources(file) : /\.(js|html)$/.test(file) ? [file] : [];
  });
}
function violations(source) {
  const hits = [];
  if (/\b(?:alert|confirm|prompt)\s*(?:\?\.)?\s*\(|\[\s*['"](?:alert|confirm|prompt)['"]\s*\]/.test(source)) hits.push('native dialog');
  if (/\bonbeforeunload\s*=|addEventListener\s*\(\s*['"]beforeunload['"]|\breportValidity\s*\(/.test(source)) hits.push('native validation/leave prompt');
  for (const tag of source.matchAll(/<form\b[^>]*>/g)) if (!/\bnovalidate\b/.test(tag[0])) hits.push('form missing novalidate');
  return hits;
}
test('all shipped forms use application validation and no native business dialogs', () => {
  const hits = sources(path.join(root, 'web')).flatMap(file => violations(readSource(file,'utf8')).map(hit => `${path.relative(root,file)}: ${hit}`));
  assert.deepEqual(hits, []);
});
test('dialog policy catches direct, computed, leave and validation regressions', () => {
  for (const source of ['window.confirm("x")', 'alert("x")', 'window["prompt"]("x")', 'window.onbeforeunload = fn', 'addEventListener("beforeunload", fn)', 'input.reportValidity()', '<form @submit.prevent="save">']) assert.ok(violations(source).length, source);
  assert.deepEqual(violations('<form novalidate @submit.prevent="save"><div role="alert">error</div></form>'), []);
});
function state(feature, name) {
  const context = vm.createContext({window:{},console});
  for (const file of ['panel-utils.js', `features/${feature}/panel.js`]) vm.runInContext(readSource(path.join(root,'web/assets',file),'utf8'), context);
  const panel = context.window[name];
  return Object.assign(panel.data(), panel.methods, {showNotice(){}});
}
test('FUSE invalid required paths and cache ranges show inline errors without writes', async () => {
  const cases = [
    ['pan_path', '', 'FUSE 需要绝对网盘路径和绝对挂载路径'],
    ['mountpoint', '', 'FUSE 需要绝对网盘路径和绝对挂载路径'],
    ['cache_bytes', NaN, 'FUSE 缓存参数超出范围'],
    ['cache_bytes', 2**31, 'FUSE 缓存参数超出范围'],
    ['cache_bytes', 0, 'FUSE 缓存参数超出范围'],
    ['cache_bytes', 1048577, 'FUSE 缓存参数超出范围'],
    ['disk_cache_bytes', 0, 'FUSE 硬盘缓存参数超出范围'],
    ['disk_cache_bytes', 65*2**30, 'FUSE 硬盘缓存参数超出范围'],
  ];
  for (const [key,value,error] of cases) {
    const s = state('fuse','FlowpanFusePanel'); s.fuseLoaded=true;
    let writes=0; s.requestJSON=async()=>{writes++;throw Error('unexpected write');};
    s.fuseForm[key]=value; await s.saveFuseConfig();
    assert.equal(s.fuseMessage,error,key); assert.equal(writes,0,key); assert.equal(s.fuseBusy,false);
  }
});
test('valid FUSE config still submits exactly once using existing application flow', async () => {
  const s=state('fuse','FlowpanFusePanel');s.fuseLoaded=true;let posts=0;
  s.requestJSON=async(url,opts)=>{if(opts?.method==='POST'){posts++;assert.equal(JSON.parse(opts.body).cache_bytes,1073741824);return {code:200,msg:'ok',data:{config:{...s.fuseForm}}};}return {code:200,data:{uploads:[]}};};
  await s.saveFuseConfig();assert.equal(posts,1);assert.equal(s.fuseMessage,'');assert.equal(s.fuseBusy,false);
});
test('file names validate inline before cloud and local writes', async () => {
  for (const local of [true,false]) for (const action of ['mkdir','rename']) for (const name of ['', '   ', 'a/b', 'a\\b', 'x'.repeat(256)]) {
    const s=state('files','FlowpanFilesPanel');s.filesDialog={local,action,items:[]};s.filesName=name;let posts=0;
    s.requestJSON=async()=>{posts++;throw Error('unexpected write');};await s.filesConfirm();
    assert.ok(s.filesDialogError);assert.equal(posts,0);assert.equal(s.filesSaving,false);assert.equal(s.filesDialog.action,action);
  }
});

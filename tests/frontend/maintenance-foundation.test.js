const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const vm = require('node:vm');
const { discoverTests } = require('../../scripts/check-frontend.cjs');
const root = path.resolve(__dirname, '../..');

test('frontend test discovery fails on zero files and ignores non-test scripts', () => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'flowpan-tests-'));
  try {
    fs.writeFileSync(path.join(directory, 'helper.js'), '');
    assert.throws(() => discoverTests(directory), /No frontend tests found/);
    fs.writeFileSync(path.join(directory, 'sample.test.js'), '');
    assert.deepEqual(discoverTests(directory), [path.join(directory, 'sample.test.js')]);
  } finally {
    assert.equal(path.dirname(path.resolve(directory)),path.resolve(os.tmpdir()));
    assert.ok(path.basename(directory).startsWith('flowpan-tests-'));
    fs.rmSync(directory, {recursive:true,force:true});
  }
});

test('component bindings follow replacement state and forward only declared commands', () => {
  const context = {window:{}};
  vm.runInNewContext(fs.readFileSync(path.join(root,'web/assets/ui/view-bindings.js'),'utf8'),context);
  const state = {draft:{name:'before'},secret:'not a view dependency',save(value) {this.saved=value;}};
  const view = context.window.FlowpanViewBindings(state,['draft'],['save']);
  state.draft = {name:'after'};
  assert.equal(view.draft.name,'after');
  view.draft = {name:'edited'};
  assert.equal(state.draft.name,'edited');
  view.save('value');
  assert.equal(state.saved,'value');
  assert.equal(view.secret,undefined);
});

test('all extracted UI dependencies load before the root and have one source owner', () => {
  const html=fs.readFileSync(path.join(root,'web/index.html'),'utf8');
  const entry=fs.readFileSync(path.join(root,'web/assets/app.js'),'utf8');
  for(const file of ['ui/view-bindings.js','features/accounts/center.js','ui/directory-picker.js','ui/global-feedback.js']) {
    assert.ok(html.indexOf('/assets/'+file)>0);
    assert.ok(html.indexOf('/assets/'+file)<html.indexOf('/assets/app.js'));
  }
  for(const moved of ['async renderQRCode(', 'async openDirPicker(', 'showNotice(message, type) {', 'class="account-login-sheet"','class="dir-name-dialog"']) assert.ok(!entry.includes(moved), moved+' remains in root');
});

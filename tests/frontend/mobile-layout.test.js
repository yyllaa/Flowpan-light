const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const root = path.resolve(__dirname, '../..');
const read = file => readSource(path.join(root, file), 'utf8');

test('STRM and Emby reset controls and their private reset state are removed', () => {
  const app = read('web/assets/app.js');
  const emby = read('web/assets/features/emby/panel.js');
  for (const name of ['resetStrmConfig', 'resetEmbyConfig', 'originalStrmForm', 'originalEmbyForm']) {
    assert.equal(app.includes(name), false, name);
    assert.equal(emby.includes(name), false, name);
  }
  assert.match(emby, /transfer-action-bar emby-save-actions/);
  assert.match(emby, /@click="saveEmbyConfig\(\)"/);
  assert.doesNotMatch(emby, /重置配置/);
});

test('FUSE removes deployment help and retains operational controls', () => {
  const fuse = read('web/assets/features/fuse/panel.js');
  const css = read('web/assets/features/fuse/panel.css');
  assert.doesNotMatch(fuse, /部署与请求说明|fuse-help-card/);
  assert.doesNotMatch(css, /fuse-help-card/);
  for (const text of ['保存并应用', "syncFuse('full')", "syncFuse('incremental')", '删除本地暂存']) {
    assert.ok(fuse.includes(text), text);
  }
  assert.match(css, /\.fuse-card-head\s*\{[^}]*flex-wrap:\s*wrap/);
});

test('layout rules keep directory rows single-column and picker labels hidden on mobile', () => {
  const css = read('web/assets/app.css');
  assert.match(css, /\.organize-directory-grid\s*\{\s*grid-template-columns:\s*minmax\(0, 1fr\);/);
  assert.match(css, /\.modal-mask \.dir-picker-actions \.dir-action-label\s*\{\s*display:\s*none !important;/);
  assert.match(css, /\.core-update-card \.transfer-card-head\s*\{[^}]*display:\s*flex;[^}]*flex-direction:\s*row;/);
  assert.match(css, /\.core-settings-layout > \.core-update-card\s*\{\s*grid-column:\s*1 \/ -1;/);
});

test('changed assets have refreshed browser cache versions and valid Chinese UTF-8', () => {
  const index = read('web/index.html');
  for (const name of ['app.js', 'app.css', 'features/emby/panel.js', 'features/fuse/panel.js', 'features/fuse/panel.css', 'features/organize/panel.js']) {
    const version = ['features/fuse/panel.js', 'features/fuse/panel.css'].includes(name) ? 'fuse-copy-trim-20261030' : name === 'app.js' ? 'fntv-20261027' : name === 'app.css' ? 'auth-layout-20261029' : name === 'features/organize/panel.js' ? 'mobile-ui-round2-20261026' : 'mobile-ui-20261026';
    assert.ok(index.includes(`/assets/${name}?v=${version}`), name);
    assert.doesNotMatch(read(`web/assets/${name}`), /\uFFFD|\?\?\?/);
  }
});

test('modified feature Vue templates compile', () => {
  const context = vm.createContext({window:{},console});
  vm.runInContext(read('web/assets/vendor/vue.global.prod.js'), context);
  vm.runInContext(read('web/assets/panel-utils.js'), context);
  vm.runInContext(read('web/assets/features/organize/tidy-utils.js'), context);
  for (const name of ['emby','fuse','organize','fntv']) {
    vm.runInContext(read(`web/assets/features/${name}/panel.js`), context);
    const panel = context.window[{emby:'FlowpanEmby',fuse:'FlowpanFusePanel',organize:'FlowpanOrganizePanel',fntv:'FlowpanFNTV'}[name]];
    assert.equal(typeof context.Vue.compile((panel.coreTemplate || panel.sectionTemplate).replace('v-else-if=', 'v-if='), {decodeEntities:t=>t}), 'function');
  }
});

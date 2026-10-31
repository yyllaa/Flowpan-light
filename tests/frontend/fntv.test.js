const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const assets = path.resolve(__dirname, '../../web/assets');

function fixture() {
  const window = {};
  vm.runInNewContext(readSource(path.join(assets, 'panel-utils.js'), 'utf8'), {window});
  vm.runInNewContext(readSource(path.join(assets, 'features/fntv/panel.js'), 'utf8'), {window});
  const panel = window.FlowpanFNTV;
  const state = {...panel.data(), ...panel.methods, showNotice() {}};
  Object.defineProperty(state, 'fntvDirty', {get() { return panel.computed.fntvDirty.call(state); }});
  return state;
}

test('FNTV loads local config without replacing an unsaved draft', async () => {
  const state = fixture(); let requests = 0;
  state.requestJSON = async () => {requests++; return {code:200,data:{enabled:false,port:8082,running:false}};};
  await state.loadFNTVConfig(); assert.equal(requests,1);
  assert.deepEqual(Object.keys(state.fntvForm).sort(), ['enabled','port','target_url']);
  state.fntvForm.target_url='http://draft';
  await state.loadFNTVConfig({refresh:true});
  assert.equal(requests,1); assert.equal(state.fntvForm.target_url,'http://draft');
});

test('FNTV save sends only editable settings and adopts live server result', async () => {
  const state = fixture(); state.applyFNTVConfig({enabled:false,port:8082});
  state.fntvForm.enabled=true;
  state.requestJSON=async(url,options)=>{
    assert.equal(url,'/api/config/fntv'); assert.equal(options.method,'POST');
    assert.deepEqual(Object.keys(JSON.parse(options.body)).sort(),['enabled','port','target_url']);
    return {code:200,data:{enabled:true,port:8082,running:true,listen_port:8082}};
  };
  await state.saveFNTVConfig();
  assert.equal(state.fntvInfo.running,true); assert.equal(state.fntvDirty,false);assert.equal(state.fntvSaving,false);
});

test('FNTV failed apply retains draft and exposes server error', async()=>{
  const state=fixture();state.applyFNTVConfig({port:8082});state.fntvForm.port=8083;
  state.requestJSON=async()=>({code:400,msg:'端口占用，已恢复原配置'});
  await state.saveFNTVConfig();assert.equal(state.fntvForm.port,8083);assert.equal(state.fntvDirty,true);assert.equal(state.fntvSaving,false);assert.match(state.fntvMessage,/已恢复原配置/);
});

test('FNTV lives in core settings, not standalone navigation', () => {
  const window = {};
  vm.runInNewContext(readSource(path.join(assets, 'navigation.js'), 'utf8'), {window});
  assert.equal(window.FlowpanNavigation.navNames.includes('fntv'), false);
  assert.equal(window.FlowpanNavigation.navPathByName.fntv, undefined);
  vm.runInNewContext(readSource(path.join(assets, 'panel-utils.js'), 'utf8'), {window});
  vm.runInNewContext(readSource(path.join(assets, 'features/fntv/panel.js'), 'utf8'), {window});
  const panel = window.FlowpanFNTV;
  assert.equal(panel.navTemplate, undefined);
  assert.equal(panel.sectionTemplate, undefined);
  assert.match(panel.coreTemplate, /core-config-button fntv/);
  assert.match(panel.coreTemplate, /v-if="fntvConfigModal"/);
  assert.match(panel.coreTemplate, /role="dialog" aria-modal="true"/);
  const app = readSource(path.join(assets, 'app.js'), 'utf8');
  assert.match(app, /\$\{fntvCoreTemplate\}[\s\S]{0,160}core-proxy-card/);
  assert.match(app, /name === "interaction" \|\| name === "fntv"/);
  assert.match(app, /value === "interaction" \|\| value === "fntv"/);
  assert.doesNotMatch(app, /fntvNavTemplate|fntvSectionTemplate|activeNav === ["']fntv/);
});

test('FNTV modal preserves drafts and closes only on successful apply', async () => {
  const state = fixture();
  state.applyFNTVConfig({enabled:false,port:8082});
  state.fntvForm.target_url = 'http://draft';
  let requests = 0;
  state.requestJSON = async () => { requests++; return {code:400,msg:'端口占用'}; };
  state.openFNTVConfigModal();
  assert.equal(state.fntvConfigModal, true);
  assert.equal(requests, 0);
  state.closeFNTVConfigModal();
  assert.equal(state.fntvForm.target_url, 'http://draft');
  state.openFNTVConfigModal();
  await state.saveFNTVConfigFromModal();
  assert.equal(state.fntvConfigModal, true);
  assert.equal(state.fntvMessage, '端口占用');
  state.requestJSON = async () => ({code:200,data:{enabled:false,target_url:'http://draft',port:8082}});
  await state.saveFNTVConfigFromModal();
  assert.equal(state.fntvConfigModal, false);
  assert.equal(state.fntvDirty, false);
});

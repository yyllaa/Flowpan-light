const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const assets = path.resolve(__dirname, '../../web/assets');

test('audiobook source module, navigation and player are integrated', () => {
  const window = {};
  for (const name of ['panel-utils.js', 'navigation.js', 'features/audiobook/panel.js']) {
    vm.runInNewContext(readSource(path.join(assets, name), 'utf8'), {window, URLSearchParams, Set, Map});
  }
  assert.equal(window.FlowpanNavigation.navPathByName.audiobook, '/audiobooks');
  const panel = window.FlowpanAudiobookPanel;
  assert.equal(typeof panel.methods.loadAudiobookPage, 'function');
  assert.match(panel.playerTemplate, /ref="audiobookAudio"/);
  const app = readSource(path.join(assets, 'app.js'), 'utf8');
  for (const name of ['audiobookNavTemplate', 'audiobookSectionTemplate', 'audiobookPlayerTemplate']) assert.ok(app.includes('${'+name+'}'));
  assert.match(app, /scope === "audiobook"/);
  const html = readSource(path.join(assets, '../index.html'), 'utf8');
  assert.ok(html.indexOf('features/audiobook/panel.js') < html.indexOf('/assets/app.js'));
});

test('restored audiobook module compiles with the current root Vue options', () => {
  const window = {addEventListener:()=>{}, location:{hostname:'127.0.0.1',pathname:'/audiobooks'}, localStorage:{getItem:()=>null}};
  let options;
  const context = {window, URLSearchParams, URL, Headers, Map, Set, console,
    localStorage:window.localStorage, document:{cookie:''},
    Vue:{createApp: o => {options=o;return {config:{},mount:()=>({})}}}};
  for (const name of ['panel-utils.js','navigation.js','features/emby/panel.js','features/fntv/panel.js','features/emby/dashboard.js','features/accounts/sub115-pool.js','features/transfer/panel.js','features/files/panel.js','features/fuse/panel.js','features/audiobook/panel.js','features/organize/tidy-utils.js','features/organize/panel.js','features/interaction/panel.js','features/plugin/re0.js','features/plugin/panel.js','features/plugin/tools.js','app.js']) {
    vm.runInNewContext(readSource(path.join(assets,name),'utf8'), context, {filename:name});
  }
  const compiler = {document:{createElement:()=>({set innerHTML(value){if(value.startsWith('<div foo="')) value=value.slice(10,-2);this.textContent=value.replace(/&(?:gt|lt|amp|quot|apos|#39|#215|#160);/g, v=>({'&gt;':'>','&lt;':'<','&amp;':'&','&quot;':'"','&apos;':"'",'&#39;':"'",'&#215;':'×','&#160;':' '})[v]); this.children=[{getAttribute:()=>this.textContent}];},textContent:''})}}; vm.runInNewContext(readSource(path.join(assets,'vendor/vue.global.prod.js'),'utf8'),compiler);
  assert.equal(typeof compiler.Vue.compile(options.template), 'function');
  assert.equal(options.data().activeNav, 'audiobook');
  assert.equal(typeof options.methods.playAudiobookChapter, 'function');
});

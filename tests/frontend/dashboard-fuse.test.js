const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const root = path.resolve(__dirname, '../..');
const read = f=>readSource(path.join(root,f),'utf8');

function app() {
  let options;
  const context=vm.createContext({window:{location:{hostname:'127.0.0.1',pathname:'/dashboard',search:'',hash:''},localStorage:{getItem:()=>null},addEventListener(){},console},console,URLSearchParams,Set,navigator:{},document:{getElementById:()=>null},Vue:{createApp(v){options=v;return {config:{},mount:()=>({})};}}});
  for(const f of ['panel-utils.js','navigation.js','app.js'])vm.runInContext(read('web/assets/'+f),context);
  return options;
}

test('dashboard FUSE state distinguishes unknown, disabled, pending, failed and mounted',()=>{
  const o=app();assert.equal(typeof o.computed.dashboardFuseStatus,'function');
  const status=fuse=>o.computed.dashboardFuseStatus.call({dashboardFuse:fuse});
  assert.equal(status(null).label,'等待读取');
  assert.equal(status({enabled:false,supported:true}).label,'未启用');
  assert.equal(status({enabled:true,supported:true,apply_required:true}).label,'待应用');
  assert.equal(status({enabled:true,supported:false}).label,'当前平台未挂载');
  assert.equal(status({enabled:true,supported:true,error:'fixture error'}).tone,'error');
  assert.equal(status({enabled:true,mounted:true,apply_required:false}).label,'已挂载');
  assert.equal(status({enabled:true,mounted:true,apply_required:true}).label,'已挂载 · 待应用');
  assert.equal(status({enabled:true,supported:true}).label,'未挂载');
});

test('dashboard FUSE card uses dashboard data and provides keyboard-accessible card navigation',()=>{
  const o=app();assert.equal(typeof o.computed.dashboardFuse,'function');
  assert.equal(o.computed.dashboardFuse.call({dashboardStats:{}}),null);
  const fuse={mounted:true,pan_path:'/fixture',mountpoint:'/mnt/cloud'};
  assert.equal(o.computed.dashboardFuse.call({dashboardStats:{fuse}}),fuse);
  assert.match(o.template,/dashboard-fuse-card/);
  assert.match(o.template,/aria-label="打开 FUSE 挂载配置"/);
  assert.match(o.template,/dashboard-card dashboard-card-clickable dashboard-fuse-card/);
  assert.match(o.template,/@keydown\.space\.prevent="setActiveNav\('fuse'\)"/);
  assert.doesNotMatch(o.template,/dashboard-fuse-link/);
  assert.match(o.template,/dashboardFuse\.pan_path/);assert.match(o.template,/dashboardFuse\.mountpoint/);
  assert.match(o.template,/dashboardFuse\.error/);
  assert.doesNotMatch(o.methods.loadDashboard.toString(),/\/api\/(config\/fuse|fuse\/)/);
});

test('primary buttons share muted surface tokens and an explicit active state',()=>{
  const css=read('web/assets/app.css');
  for(const name of ['bg','hover','active','border','text'])assert.ok(css.includes('--ui-action-'+name),name);
  assert.match(css,/\.button\.primary:active:not\(:disabled\)/);
  for(const block of css.matchAll(/([^{}]*\.button\.primary[^{}]*)\{([^{}]*)\}/g)) {
    if(block[1].includes('button.success'))continue;
    assert.doesNotMatch(block[2],/background:\s*(?:#2563eb|#1d4ed8|linear-gradient)/,block[1]);
  }
});

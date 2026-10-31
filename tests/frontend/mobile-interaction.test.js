const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const root = path.resolve(__dirname, '../..');

function state() {
  let options;
  const window = {
    location:{hostname:'127.0.0.1',pathname:'/organize',search:'',hash:''},
    localStorage:{getItem:()=>null,setItem(){}},addEventListener(){},console,
  };
  const context = vm.createContext({
    window, console, URLSearchParams, Set, navigator:{},
    document:{getElementById:()=>null,querySelector:()=>null},
    Vue:{createApp(value){options=value;return {config:{},mount:()=>({})};}},
  });
  for(const file of ['panel-utils.js','navigation.js','features/emby/panel.js','features/fuse/panel.js','features/organize/tidy-utils.js','features/organize/panel.js','app.js']) {
    vm.runInContext(readSource(path.join(root,'web/assets',file),'utf8'),context,{filename:file});
  }
  return Object.assign(options.data(),options.methods,{showNotice(){}});
}

for(const [name,busy] of [['saveStrmConfig','strmSaving'],['saveEmbyConfig','embySaving']]) {
  test(`${name} suppresses duplicate pending POST and unlocks after completion`,async()=>{
    const s=state();const releases=[];let posts=0;
    s.requestJSON=(_url,opts)=>{posts++;return new Promise(resolve=>releases.push(()=>resolve({code:200,data:JSON.parse(opts.body)})));};
    const a=s[name](),b=s[name]();
    const during=s[busy];for(const release of releases) release();await Promise.all([a,b]);
    assert.equal(during,true);assert.equal(posts,1);assert.equal(s[busy],false);
  });
  test(`${name} failed POST unlocks and retains edited settings`,async()=>{
    const s=state();const key=name==='saveStrmConfig'?'strmForm':'embyForm';const before=JSON.stringify(s[key]);
    s.requestJSON=async()=>{throw Error('fixture network failure');};
    await assert.rejects(s[name](),/fixture network failure/);
    assert.equal(s[busy],false);assert.equal(JSON.stringify(s[key]),before);
  });
}

test('pending Emby save does not prematurely close its modal',async()=>{
  const s=state();s.embySaving=true;s.embyConfigModal=true;
  s.saveEmbyConfig=async()=>false;
  await s.saveEmbyConfigFromModal();assert.equal(s.embyConfigModal,true);
});

test('STRM synchronization does not start while config is saving',async()=>{
  const s=state();s.strmSaving=true;let posts=0;
  s.applyStrmStatus=()=>{};s.saveStrmConfig=async()=>{};s.loadDashboard=async()=>{};s.refreshStrmStatus=async()=>{};
  s.requestJSON=async()=>{posts++;return {code:200,data:{}};};
  await s.generateStrm();assert.equal(posts,0);assert.equal(s.strmGenerating,false);
});

test('tidy rule modal closes only after a confirmed successful save',async()=>{
  const s=state();s.organizeTidyEditIndex=0;s.saveOrganizeConfig=async()=>false;
  await s.saveOrganizeTidyRuleModal();assert.equal(s.organizeTidyEditIndex,0);
  s.saveOrganizeConfig=async()=>true;
  await s.saveOrganizeTidyRuleModal();assert.equal(s.organizeTidyEditIndex,-1);
});

test('closing picker clears unfinished rename state but retains an active action',()=>{
  const s=state();s.dirPicker.visible=true;s.dirPickerNameDialog.visible=true;s.dirPickerNameDialog.name='edited name';
  s.closeDirPicker();assert.equal(s.dirPicker.visible,false);assert.equal(s.dirPickerNameDialog.visible,false);assert.equal(s.dirPickerNameDialog.name,'');
  s.dirPicker.visible=true;s.dirPicker.actionLoading=true;s.closeDirPicker();assert.equal(s.dirPicker.visible,true);
});

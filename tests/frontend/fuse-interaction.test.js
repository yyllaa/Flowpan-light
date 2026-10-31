const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const root = path.resolve(__dirname, '../..');

function state() {
  const context = vm.createContext({window:{confirm:()=>true},console});
  for (const file of ['panel-utils.js','features/fuse/panel.js']) {
    vm.runInContext(readSource(path.join(root,'web/assets',file),'utf8'),context);
  }
  const panel=context.window.FlowpanFusePanel;
  const s=Object.assign(panel.data(),panel.methods,{notices:[],showNotice(msg,type){this.notices.push({msg,type});}});
  Object.defineProperty(s,'fuseDirty',{get:()=>panel.computed.fuseDirty.call(s)});
  s.applyFuseSettings({config:{...s.fuseForm,enabled:true,pan_path:'/saved'},supported:true,mounted:true});
  return s;
}

test('FUSE refresh updates runtime status without losing the unsaved draft',async()=>{
  const s=state();s.fuseForm.pan_path='/draft';s.fuseForm.writable=true;
  const before=JSON.stringify(s.fuseForm);const calls=[];
  s.requestJSON=async(url,opts)=>{
    calls.push({url,opts});
    return {code:200,data:url==='/api/config/fuse'?{config:{...JSON.parse(s.fuseOriginal),pan_path:'/remote'},mounted:false}:{uploads:[],health:{entries:2}}};
  };
  await s.loadFuseConfig();
  assert.equal(JSON.stringify(s.fuseForm),before);
  assert.equal(s.fuseInfo.mounted,false);assert.equal(s.fuseHealth.entries,2);assert.equal(s.fuseDirty,true);
  assert.equal(calls.length,2);assert.equal(calls.filter(c=>c.opts?.method==='POST').length,0);
  s.resetFuseConfig();assert.equal(s.fuseForm.pan_path,'/remote');assert.equal(s.fuseDirty,false);
});

test('FUSE clean refresh and successful save still adopt the server configuration',async()=>{
  const s=state();s.requestJSON=async(url)=>({code:200,msg:'fixture saved',data:url==='/api/config/fuse'?{config:{...JSON.parse(s.fuseOriginal),pan_path:'/normalized'}}:{uploads:[]}});
  await s.loadFuseConfig();assert.equal(s.fuseForm.pan_path,'/normalized');assert.equal(s.fuseDirty,false);
  s.fuseForm.pan_path='/draft';await s.saveFuseConfig();
  assert.equal(s.fuseForm.pan_path,'/normalized');assert.equal(s.fuseDirty,false);assert.equal(s.fuseMessage,'');
});

for (const [name,errorField] of [['saveFuseConfig','fuseMessage'],['recoverFuseUpload','fuseRecoveryMessage']]) {
  test(`${name} distinguishes a successful POST from a failed status refresh`,async()=>{
    const s=state();let posts=0;
    s.requestJSON=async(url,opts)=>{
      if(opts?.method==='POST') {
        posts++;return {code:200,msg:'fixture operation completed',data:url==='/api/config/fuse'?{config:{...s.fuseForm},mounted:true}:{}};
      }
      throw Error('fixture status unavailable');
    };
    await s[name]({id:'fixture-upload'},'resume');
    assert.equal(posts,1);assert.equal(s.notices.length,1);assert.equal(s.notices[0].type,'success');
    assert.equal(s.fuseRecoveryMessage,'fixture status unavailable');
    if(errorField==='fuseMessage')assert.equal(s.fuseMessage,'');
    assert.equal(s.fuseBusy,false);assert.equal(s.fuseRecoveryBusy,false);
  });
}

test('FUSE upload status failure retains the last known records and clears after retry',async()=>{
  const s=state();s.fuseUploads=[{id:'previous-upload'}];s.fuseHealth={entries:3};
  s.requestJSON=async()=>{throw Error('fixture status unavailable');};
  await s.loadFuseConfig();assert.equal(s.fuseMessage,'fixture status unavailable');
  assert.equal(s.fuseUploads[0].id,'previous-upload');assert.equal(s.fuseHealth.entries,3);
  s.requestJSON=async()=>{throw Error('fixture upload list unavailable');};
  assert.equal(await s.loadFuseUploads(),false);assert.equal(s.fuseRecoveryMessage,'fixture upload list unavailable');
  assert.equal(s.fuseUploads[0].id,'previous-upload');
  s.requestJSON=async()=>({code:200,data:{uploads:[],health:{entries:4}}});
  assert.equal(await s.loadFuseUploads(),true);assert.equal(s.fuseRecoveryMessage,'');assert.equal(s.fuseUploads.length,0);assert.equal(s.fuseHealth.entries,4);
});

test('FUSE config loads successfully even when upload status fails',async()=>{
  const s=state();s.fuseLoaded=false;
  s.requestJSON=async(url)=>{
    if(url==='/api/fuse/uploads')throw Error('fixture upload list unavailable');
    return {code:200,data:{config:{...s.fuseForm,pan_path:'/loaded'},mounted:true}};
  };
  await s.loadFuseConfig();assert.equal(s.fuseLoaded,true);assert.equal(s.fuseForm.pan_path,'/loaded');
  assert.equal(s.fuseMessage,'');assert.equal(s.fuseRecoveryMessage,'fixture upload list unavailable');assert.equal(s.fuseBusy,false);
});

for(const [method,flags] of [
  ['saveFuseConfig',['fuseBusy','fuseSyncBusy','fuseRecoveryBusy']],
  ['syncFuse',['fuseBusy','fuseSyncBusy','fuseRecoveryBusy']],
  ['recoverFuseUpload',['fuseBusy','fuseSyncBusy','fuseRecoveryBusy']],
]) {
  test(`${method} blocks all competing FUSE mutations`,async()=>{
    for(const flag of flags) {
      const s=state();s[flag]=true;let calls=0;s.requestJSON=async()=>{calls++;return {code:200,data:{uploads:[]}};};
      await s[method](method==='syncFuse'?'full':{id:'fixture-upload'},'resume');
      assert.equal(calls,0,flag);assert.equal(s[flag],true,flag);
    }
  });
}

test('FUSE repeated clicks issue just one pending mutation and release each busy flag',async()=>{
  for(const [method,flag,arg] of [['saveFuseConfig','fuseBusy',null],['syncFuse','fuseSyncBusy','full'],['recoverFuseUpload','fuseRecoveryBusy',{id:'fixture-upload'}]]) {
    const s=state();let posts=0,release;
    s.requestJSON=(url,opts)=>{
      if(opts?.method==='POST') {posts++;return new Promise(resolve=>{release=()=>resolve({code:200,msg:'done',data:{config:{...s.fuseForm}}});});}
      return Promise.resolve({code:200,data:url==='/api/config/fuse'?{config:{...s.fuseForm}}:{uploads:[]}});
    };
    const pending=s[method](arg,'resume');await s[method](arg,'resume');
    assert.equal(posts,1,method);release();await pending;assert.equal(s[flag],false,method);
  }
});

test('FUSE rejected save retains edits and the saved baseline without a success notice',async()=>{
  const s=state();const original=s.fuseOriginal;s.fuseForm.pan_path='/draft';
  s.requestJSON=async()=>({code:400,msg:'fixture apply failed'});
  await s.saveFuseConfig();assert.equal(s.fuseForm.pan_path,'/draft');assert.equal(s.fuseOriginal,original);
  assert.equal(s.fuseMessage,'fixture apply failed');assert.equal(s.notices.length,0);assert.equal(s.fuseBusy,false);
});

test('FUSE drafts cannot be reset or passed to a picker during an active mutation',()=>{
  for(const flag of ['fuseBusy','fuseSyncBusy','fuseRecoveryBusy']) {
    const s=state();s.fuseForm.pan_path='/draft';s[flag]=true;let opens=0;s.openDirPicker=()=>{opens++;};
    s.resetFuseConfig();s.openFuseCloudDir();assert.equal(s.fuseForm.pan_path,'/draft',flag);assert.equal(opens,0,flag);
  }
});

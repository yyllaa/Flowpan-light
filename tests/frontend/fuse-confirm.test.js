const { readSource } = require('../helpers/source');
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const vm=require('node:vm');
const root=path.resolve(__dirname,'../..');
function state(){
 const context=vm.createContext({window:{confirm(){throw Error('native confirm called');}},console});
 for(const f of ['panel-utils.js','features/fuse/panel.js'])vm.runInContext(readSource(path.join(root,'web/assets',f),'utf8'),context);
 const panel=context.window.FlowpanFusePanel;
 return Object.assign(panel.data(),panel.methods,{showNotice(){}});
}
const item=()=>({id:'upload-local-fixture',name:'音乐.flac',path:'/fuse/音乐.flac'});
test('FUSE discard opens themed confirmation; cancel and Escape send no mutation',async()=>{
 const s=state();let requests=0;s.requestJSON=async()=>{requests++;throw Error('unexpected request');};
 const original=item();await s.recoverFuseUpload(original,'discard');assert.equal(s.fuseDiscardTarget.id,original.id);assert.equal(requests,0);
 original.id='changed-after-opening';assert.equal(s.fuseDiscardTarget.id,'upload-local-fixture');
 s.closeFuseDetails('discard');assert.equal(s.fuseDiscardTarget,null);assert.equal(requests,0);
 await s.recoverFuseUpload(item(),'discard');let prevented=0,stopped=0;
 s.handleFuseDialogKey({key:'Escape',preventDefault(){prevented++;},stopPropagation(){stopped++;}},'discard');
 assert.equal(s.fuseDiscardTarget,null);assert.equal(requests,0);assert.equal(prevented,1);assert.equal(stopped,1);
});
test('FUSE explicit confirmation submits once and cannot be dismissed while pending',async()=>{
 const s=state();let posts=0,release;s.requestJSON=async(url,options)=>{
  if(options?.method==='POST'){posts++;assert.deepEqual(JSON.parse(options.body),{id:'upload-local-fixture',action:'discard'});await new Promise(resolve=>{release=resolve;});return {code:200,msg:'done',data:{}};}
  return {code:200,data:{uploads:[],health:{entries:3}}};
 };
 await s.recoverFuseUpload(item(),'discard');const pending=s.confirmFuseDiscard();await s.confirmFuseDiscard();
 s.closeFuseDetails('discard');assert.notEqual(s.fuseDiscardTarget,null);assert.equal(s.fuseRecoveryBusy,true);assert.equal(posts,1);
 release();await pending;assert.equal(posts,1);assert.equal(s.fuseDiscardTarget,null);assert.equal(s.fuseRecoveryBusy,false);
});
test('FUSE failed local discard retains confirmation and record; resume still runs directly',async()=>{
 const s=state();s.fuseUploads=[item()];s.requestJSON=async()=>{throw Error('fixture failure');};
 await s.recoverFuseUpload(item(),'discard');await s.confirmFuseDiscard();assert.equal(s.fuseDiscardTarget.id,item().id);assert.equal(s.fuseUploads.length,1);assert.equal(s.fuseRecoveryMessage,'fixture failure');
 s.closeFuseDetails('discard');let action;s.requestJSON=async(url,opts)=>{if(opts?.method==='POST')action=JSON.parse(opts.body).action;return {code:200,data:{uploads:[]}};};
 await s.recoverFuseUpload(item(),'resume');assert.equal(action,'resume');assert.equal(s.fuseDiscardTarget,null);
});
test('all shipped frontend files are free of native alert/confirm/prompt calls',()=>{
 const hits=[];function walk(dir){for(const d of fs.readdirSync(dir,{withFileTypes:true})){const file=path.join(dir,d.name);if(d.isDirectory())walk(file);else if(/\.(?:js|html)$/.test(file)&&/\b(?:alert|confirm|prompt)\s*\(/.test(readSource(file,'utf8')))hits.push(path.relative(root,file));}}
 walk(path.join(root,'web'));assert.deepEqual(hits,[]);
});

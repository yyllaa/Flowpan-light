const { readSource } = require('../helpers/source');
const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),vm=require('node:vm');
const root=process.env.FLOWPAN_FILES_PROJECT || path.resolve(__dirname,'../..');
const source=process.env.FLOWPAN_FILES_SOURCE || root;
function fixture(){
 const window={};vm.runInNewContext(readSource(path.join(root,'web/assets/panel-utils.js'),'utf8'),{window});vm.runInNewContext(readSource(path.join(source,'web/assets/features/files/panel.js'),'utf8'),{window,URLSearchParams,crypto:require('node:crypto').webcrypto,Uint8Array});
 const p=window.FlowpanFilesPanel,s={...p.data(),...p.methods,activeNav:'files',dirPicker:{visible:false,requestId:0},$nextTick:async()=>{}};
 for(const [key,get]of Object.entries(p.computed))Object.defineProperty(s,key,{get:()=>get.call(s)});
 s.filesSource='local';s.filesAccounts=[{id:'main',name:'主号网盘'},{id:'sub-a',name:'小号 A'}];s.filesAccount='main';s.filesScope='main-scope';s.filesCrumbs=[{id:'0',name:'主号网盘'},{id:'987654321012345678',name:'音频'}];s.filesLocalPath='/mapped/music';s.filesItems=[{file_id_text:'local1',name:'专辑',type:'dir',local:true,path:'/mapped/music/专辑'},{file_id_text:'local2',name:'歌曲.flac',local:true,path:'/mapped/music/歌曲.flac',type:'file'}];s.filesSelected=['local1','local2'];
 s.calls=[];s.requestJSON=async(url,opts)=>{s.calls.push({url,body:opts&&JSON.parse(opts.body)});return {code:200,data:url.startsWith('/api/local/dirs')?{current:'/destination',parent:'/',items:[]}:{scope:'main-scope',items:[{file_id_text:'1234567890123456789',name:'有声书',type:'dir'}],total:1}}};
 s.closeDirPicker=()=>{s.dirPicker.visible=false;s.dirPicker.requestId++};s.filesOpenQueue=async a=>{s.queueAccount=a};s.filesScroll=()=>0;s.filesRestoreScroll=async()=>{};
 return s;
}
test('local files reuse the common table and context menu, without dedicated browser or copy panel',()=>{
 const js=readSource(path.join(source,'web/assets/features/files/panel.js'),'utf8');assert.doesNotMatch(js,/files-local-inline|files-local-copybar|files-local-selectall/);assert.match(js,/@contextmenu.prevent.stop="filesOpenItemMenu\(item, \$event\)"/);assert.match(js,/class="files-row"/);assert.match(js,/filesProperties.local/);
});
test('local right-click opens the common menu without requests and copy snapshots source selection',async()=>{
 const s=fixture();await s.filesOpenItemMenu(s.filesItems[0]);assert.equal(s.calls.length,0);await s.filesItemAction('copy');assert.equal(s.dirPicker.filesLocalRoot,'/mapped/music');assert.deepEqual(Array.from(s.dirPicker.filesLocalPaths),['专辑']);assert.ok(s.calls.every(x=>!x.body));assert.equal(s.dirPicker.filesLocalAction,'copy');
});
test('confirm copies immediately to the chosen deep cloud directory, not root, through persistent queue',async()=>{
 const s=fixture();await s.filesPickLocalTarget();const id=s.dirPicker.filesLocalJobID;s.filesLocalPath='/changed-after-picker';await s.filesUseTarget('/音频/有声书',{id_text:'1234567890123456789'});const writes=s.calls.filter(x=>x.body);assert.equal(writes.length,1);assert.equal(writes[0].url,'/api/files/local-tasks');assert.deepEqual(JSON.parse(JSON.stringify(writes[0].body)),{id,direction:'to-cloud',move:false,root:'/mapped/music',paths:['专辑','歌曲.flac'],account:'main',scope:'main-scope',parent:'1234567890123456789'});assert.equal(s.filesSource,'local');assert.equal(s.filesSelected.length,0);assert.equal(s.dirPicker.visible,false);
});
test('small account target reads only its own root and preserves current source account',async()=>{
 const s=fixture();await s.filesPickLocalTarget();await s.filesChangeLocalTargetAccount('sub-a');assert.equal(s.dirPicker.filesCrumbs[0].name,'小号 A');const read=s.calls.at(-1);assert.match(read.url,/account=sub-a/);assert.match(read.url,/cid=0/);await s.filesUseTarget('/',{id_text:'0'});assert.equal(s.calls.at(-1).body.account,'sub-a');assert.equal(s.calls.at(-1).body.parent,'0');assert.equal(s.filesAccount,'main');assert.equal(s.queueAccount,'sub-a');
});
test('stale old-account target success and failure cannot overwrite the new account',async()=>{
 for(const fail of [true,false]){const s=fixture();await s.filesPickLocalTarget();let release;s.requestJSON=url=>new URLSearchParams(url.split('?')[1]).get('account')==='main'?new Promise((resolve,reject)=>release=()=>fail?reject(Error('old error')):resolve({code:200,data:{scope:'old',items:[]}})):Promise.resolve({code:200,data:{scope:'sub-scope',items:[],total:0}});const pending=s.filesLoadPicker('/音频',{cid:'987654321012345678'});await s.filesChangeLocalTargetAccount('sub-a');release();await pending;assert.equal(s.dirPicker.filesScope,'sub-scope');assert.equal(s.dirPicker.error,'');}
});
test('native copy chooses a local directory through the same target picker',async()=>{
 const s=fixture();await s.filesPickLocalTarget();await s.filesChangeLocalTargetAccount('local');assert.equal(s.calls.at(-1).url,'/api/local/dirs?path=%2Fmapped%2Fmusic');assert.equal(s.filesTargetBlocked(),false);await s.filesUseTarget('/destination');const w=s.calls.at(-1);assert.equal(w.url,'/api/files/local-action');assert.equal(w.body.action,'copy');assert.equal(w.body.target,'/destination');assert.equal(w.body.root,'/mapped/music');
});
test('local move can switch cloud accounts and still blocks native source descendants',async()=>{
 const s=fixture();await s.filesPickLocalTarget('move');assert.equal(s.dirPicker.filesAccount,'local');for(const path of ['/mapped/music','/mapped/music/专辑','/mapped/music/专辑/sub'])assert.equal(s.filesTargetBlocked({path}),true);await s.filesChangeLocalTargetAccount('sub-a');assert.equal(s.dirPicker.filesAccount,'sub-a');await s.filesUseTarget('/target',{id_text:'123'});assert.equal(s.calls.at(-1).body.move,true);assert.equal(s.calls.at(-1).body.direction,'to-cloud');assert.equal(s.calls.at(-1).body.parent,'123');
});
test('cancel and empty selection create no task; failed listing blocks confirmation',async()=>{
 const s=fixture();await s.filesPickLocalTarget();s.closeDirPicker();assert.ok(s.calls.every(x=>!x.body));assert.equal(s.filesSelected.length,2);s.filesSelected=[];s.calls=[];await s.filesPickLocalTarget();assert.equal(s.calls.length,0);s.filesSelected=['local1'];s.requestJSON=async()=>({code:400,msg:'目录读取失败'});await s.filesPickLocalTarget();assert.equal(s.filesTargetBlocked(),true);await s.filesUseTarget('/');assert.equal(s.dirPicker.visible,true);
});
test('duplicate confirm writes once; failure keeps selection and stable task ID for explicit retry',async()=>{
 const s=fixture();await s.filesPickLocalTarget();const id=s.dirPicker.filesLocalJobID;let release,writes=0;s.requestJSON=()=>{writes++;return new Promise(r=>release=r)};const first=s.filesUseTarget('/音频',{id_text:'123'});await s.filesUseTarget('/音频',{id_text:'123'});assert.equal(writes,1);release({code:400,msg:'提交失败'});await first;assert.equal(s.dirPicker.error,'提交失败');assert.equal(s.dirPicker.filesLocalJobID,id);assert.equal(s.filesSelected.length,2);assert.equal(s.dirPicker.visible,true);
});
test('local rename and recycle confirmation never call cloud action API',async()=>{
 for(const action of ['rename','delete','mkdir']){const s=fixture();s.filesSelected=['local2'];await s.filesOpenDialog(action);assert.equal(s.calls.length,0);s.filesName='新名称';s.loadFiles=async()=>{};await s.filesConfirm();assert.equal(s.calls.length,1);assert.equal(s.calls[0].url,'/api/files/local-action');assert.equal(s.calls[0].body.action,action);assert.equal(s.calls[0].body.root,'/mapped/music');assert.equal(s.filesDialog,null);}
});
test('local rows normalize metadata, filter, paginate and sort without any cloud requests',async()=>{
 const s=fixture();s.filesLocalItems=[{name:'b',path:'/b',size:20,modified_at:'2026-10-29T00:00:00Z'},{name:'a',path:'/a',size:1},{name:'dir',path:'/dir',is_dir:true}];s.filesLimit=2;s.filesApplyLocalListing();assert.equal(s.filesItems[0].type,'dir');assert.equal(s.filesTotal,3);await s.filesTurnPage(1);assert.equal(s.filesItems[0].name,'b');assert.equal(s.filesItems[0].modify_time,1793232000);assert.equal(s.calls.length,0);s.filesQuery='a';s.filesPage=1;s.filesApplyLocalListing();assert.equal(s.filesTotal,1);assert.equal(s.filesItems[0].local,true);
});

function cloudFixture(){const s=fixture();s.filesSource='cloud';s.filesItems=[{file_id_text:'1',name:'歌曲.flac',type:'file',size:7}];s.filesSelected=['1'];s.filesTotal=1;return s;}
test('cloud copy and move expose the same target account and native-directory selector',async()=>{
 for(const action of ['copy','move']){const s=cloudFixture();await s.filesChooseTarget(action);assert.equal(s.dirPicker.filesTargetAccounts,true);assert.equal(s.dirPicker.filesOrigin,'cloud');assert.equal(s.dirPicker.filesSourceAccount,'main');await s.filesChangeLocalTargetAccount('local');await s.filesUseTarget('/destination');const write=s.calls.at(-1);assert.equal(write.url,'/api/files/local-tasks');assert.equal(write.body.direction,'to-local');assert.equal(write.body.move,action==='move');assert.equal(write.body.root,'/destination');assert.equal(write.body.parent,'987654321012345678');assert.deepEqual(Array.from(write.body.ids),['1']);}
});
test('cross-cloud copy and move preserve selected destination ID instead of forcing root',async()=>{
 for(const action of ['copy','move']){const s=cloudFixture();await s.filesChooseTarget(action);await s.filesChangeLocalTargetAccount('sub-a');await s.filesUseTarget('/有声书',{id_text:'1234567890123456789'});const write=s.calls.at(-1);assert.equal(write.url,'/api/files/copies');assert.equal(write.body.action,action);assert.equal(write.body.parent,'1234567890123456789');assert.equal(write.body.source,'987654321012345678');assert.equal(write.body.account,'main');assert.equal(write.body.target,'sub-a');assert.equal(write.body.scope,'main-scope');assert.equal(s.filesAccount,'main');}
});
test('switching target back to source cloud still rejects self and selected descendants',async()=>{
 const s=cloudFixture();s.filesItems[0].type='dir';await s.filesChooseTarget('move');await s.filesChangeLocalTargetAccount('sub-a');await s.filesChangeLocalTargetAccount('main');assert.equal(s.filesTargetBlocked({id_text:'1'}),true);assert.equal(s.filesTargetBlocked({id_text:'987654321012345678'}),true);await s.filesUseTarget('/destination',{id_text:'123'});assert.equal(s.calls.at(-1).url,'/api/files/action');assert.equal(s.calls.at(-1).body.action,'move');assert.equal(s.filesItems.length,0);
});
test('file action menu has only copy/move entries rather than separate cross-cloud/local-copy controls',()=>{
 const js=readSource(path.join(source,'web/assets/features/files/panel.js'),'utf8'),app=readSource(path.join(source,'web/assets/app.js'),'utf8');assert.doesNotMatch(js,/@click="filesItemAction\('crosscopy'\)"|@click="filesItemAction\('localcopy'\)"|@click="filesStartCrossCopy"|@click="filesOpenLocal\(true\)"/);assert.match(app,/aria-label="目标位置"/);assert.match(app,/filesTargetAccounts/);
});

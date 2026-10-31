const { readSource } = require('../helpers/source');
const test=require('node:test'), assert=require('node:assert/strict'), fs=require('node:fs'), path=require('node:path'), vm=require('node:vm');
const project=process.env.FLOWPAN_FILES_PROJECT || path.resolve(__dirname,'../..');
const source=process.env.FLOWPAN_FILES_SOURCE || project;
const read=n=>readSource(path.join(source,n),'utf8');
function fixture(store=new Map(), username='admin') {
 const window={localStorage:{getItem:k=>store.get(k),setItem:(k,v)=>store.set(k,v)}};
 const context={window,URLSearchParams,crypto:require('node:crypto').webcrypto,Uint8Array,console};
 vm.runInNewContext(readSource(path.join(project,'web/assets/panel-utils.js'),'utf8'),context);
 vm.runInNewContext(read('web/assets/features/files/panel.js'),context);
 const p=window.FlowpanFilesPanel,s={...p.data(),...p.methods,auth:{username},activeNav:'files',filesAccountsLoaded:true,filesAccounts:[{id:'main',name:'主号网盘'},{id:'sub-a',name:'小号 A'}]};
 for(const [key,get] of Object.entries(p.computed))Object.defineProperty(s,key,{get:()=>get.call(s)});
 s.calls=[];s.requestJSON=async(url)=>{s.calls.push(url);if(url.startsWith('/api/local/dirs')) return {code:200,data:{current:'/mapped/music',parent:'/mapped',items:[{name:'歌曲.flac',path:'/mapped/music/歌曲.flac',size:50,is_dir:false}]}};return {code:200,data:{scope:'scope-'+s.filesAccount,total:1,items:[{file_id_text:'1',name:'文件',type:'file'}]}}};
 return s;
}
test('one source selector includes mapped directories and all cloud accounts; local view reuses the common table',()=>{
 const js=read('web/assets/features/files/panel.js');assert.match(js,/<option value="local">本机目录<\/option>/);assert.match(js,/@change="filesSwitchSource\(\$event.target.value\)"/);assert.doesNotMatch(js,/files-local-inline|files-local-copybar/);assert.match(js,/class="files-row"/);
 const c={console};vm.runInNewContext(readSource(path.join(project,'web/assets/vendor/vue.global.prod.js'),'utf8'),c);
 const w={FlowpanPanelUtils:{}};vm.runInNewContext(js,{window:w});assert.equal(typeof c.Vue.compile(w.FlowpanFilesPanel.sectionTemplate,{decodeEntities:x=>x}),'function');
});
test('small-account selection survives a fresh application instance and only lists that account',async()=>{
 const store=new Map(),a=fixture(store);await a.filesSwitchSource('sub-a');assert.equal(a.filesAccount,'sub-a');
 const b=fixture(store);await b.initFiles();assert.equal(b.filesAccount,'sub-a');assert.equal(b.filesCID,'0');assert.equal(b.filesCrumbs[0].name,'小号 A');assert.equal(b.calls.length,1);assert.match(b.calls[0],/account=sub-a/);
 assert.deepEqual(Object.keys(JSON.parse([...store.values()][0])).sort(),['account','path','source']);
});
test('local selection and canonical path survive restart without a cloud directory request',async()=>{
 const store=new Map(),a=fixture(store);await a.filesSwitchSource('local');assert.equal(a.filesLocalOpen,false);assert.equal(a.filesSource,'local');
 const b=fixture(store);await b.initFiles();assert.equal(b.filesSource,'local');assert.equal(b.filesLocalPath,'/mapped/music');assert.equal(b.calls.length,1);assert.match(b.calls[0],/^\/api\/local\/dirs\?path=%2Fmapped%2Fmusic$/);
});
test('deleted small account falls back to main and corrects the persisted selection',async()=>{
 const store=new Map(),a=fixture(store);await a.filesSwitchSource('sub-a');const b=fixture(store);b.filesAccounts=b.filesAccounts.slice(0,1);await b.initFiles();assert.equal(b.filesAccount,'main');assert.match(b.calls[0],/account=main/);assert.equal(JSON.parse([...store.values()][0]).account,'main');
});
test('preferences are isolated by website user and corrupt/disabled storage does not block browsing',async()=>{
 const store=new Map(),a=fixture(store);await a.filesSwitchSource('sub-a');const b=fixture(store,'another-user');await b.initFiles();assert.equal(b.filesAccount,'main');
 const c=fixture(new Map([['flowpan.files.source.v1:admin','{bad']]));await c.initFiles();assert.equal(c.filesAccount,'main');
 const d=fixture();d.filesSourceKey=()=>{throw Error('storage disabled')};await d.filesSwitchSource('sub-a');assert.equal(d.filesAccount,'sub-a');assert.equal(d.calls.length,1);
});
test('switching to local cancels stale cloud success and failure responses',async()=>{
 for(const fails of [false,true]) {
 const s=fixture();let release;s.requestJSON=url=>url.startsWith('/api/files/list')?new Promise((resolve,reject)=>{release=()=>fails?reject(Error('late error')):resolve({code:200,data:{scope:'old',items:[{name:'stale'}]}})}):Promise.resolve({code:200,data:{current:'/mapped',items:[]}});
 const pending=s.loadFiles();await s.filesSwitchSource('local');release();await pending;assert.equal(s.filesBusy,false);assert.equal(s.filesError,'');assert.equal(s.filesItems.length,0);assert.equal(s.filesSource,'local');
 }
});
test('switching back to cloud cancels stale local read and clears selection/dialog/clipboard',async()=>{
 const s=fixture();await s.filesSwitchSource('local');let release;s.requestJSON=url=>url.startsWith('/api/local')?new Promise(r=>release=r):Promise.resolve({code:200,data:{scope:'new',items:[]}});
 const pending=s.filesLoadLocal('/slow');s.filesLocalSelected=['old'];s.filesSelected=['old'];s.filesItemMenu={};s.filesProperties={};s.filesClipboard={};await s.filesSwitchSource('sub-a');release({code:200,data:{current:'/stale',items:[]}});await pending;
 assert.equal(s.filesSource,'cloud');assert.equal(s.filesScope,'new');assert.notEqual(s.filesLocalPath,'/stale');assert.equal(s.filesSelected.length,0);assert.equal(s.filesLocalSelected.length,0);assert.equal(s.filesItemMenu,null);assert.equal(s.filesClipboard,null);assert.equal(s.filesProperties,null);
});
test('local refresh/upload-completion polling never sends a cloud list request',async()=>{
 const s=fixture();await s.filesSwitchSource('local');s.calls=[];s.filesUploadDirty['main:0']=true;s.filesStaged=[{parent:'0',phase:'pending'}];await s.loadFiles(true);await s.filesRefreshUploads();assert.equal(s.calls.length,1);assert.match(s.calls[0],/^\/api\/local\/dirs/);assert.equal(s.filesWatchUpload(),false);
});
test('invalid selection and switching during a write are ignored',async()=>{
 const s=fixture();await s.filesSwitchSource('missing');assert.equal(s.calls.length,0);s.filesLocalSubmitting=true;await s.filesSwitchSource('local');assert.equal(s.filesSource,'cloud');assert.equal(s.calls.length,0);
});
test('local copy after restore reacquires only the selected target scope, and submits existing background API',async()=>{
 const s=fixture();await s.filesSwitchSource('local');s.filesAccount='sub-a';s.filesLocalSelected=['歌曲.flac'];s.filesScope='';const calls=[];s.filesOpenQueue=async()=>{};
 s.requestJSON=async(url,opts)=>{calls.push({url,body:opts&&JSON.parse(opts.body)});return {code:200,data:{scope:'sub-scope'}}};await s.filesSubmitLocal();assert.equal(calls.length,2);assert.match(calls[0].url,/account=sub-a&cid=0&limit=1/);assert.equal(calls[1].url,'/api/files/local-tasks');assert.equal(calls[1].body.scope,'sub-scope');assert.equal(calls[1].body.direction,'to-cloud');assert.equal(calls[1].body.paths[0],'歌曲.flac');assert.equal(s.filesSource,'local');
});

test('a superseded local switch cannot mark a pending cloud listing as loaded',async()=>{
 const s=fixture();let localRelease,cloudRelease;
 s.requestJSON=url=>new Promise(r=>{if(url.startsWith('/api/local'))localRelease=r;else cloudRelease=r});
 const local=s.filesSwitchSource('local');const cloud=s.filesSwitchSource('sub-a');
 localRelease({code:200,data:{current:'/stale',items:[]}});await local;assert.equal(s.filesLoaded,false);assert.equal(s.filesBusy,true);
 cloudRelease({code:400,msg:'listing failed'});await cloud;assert.equal(s.filesLoaded,false);assert.equal(s.filesError,'listing failed');
});

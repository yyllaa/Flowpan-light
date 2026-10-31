const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
function fixture() {
 const timers=new Map();let next=0;
 const window={setTimeout(fn){timers.set(++next,fn);return next;},clearTimeout(id){timers.delete(id);}};
 const context=vm.createContext({window,document:{hidden:false,querySelector(){return null;}},console});
 for(const file of ['panel-utils.js','features/fuse/panel.js'])vm.runInContext(readSource(path.resolve(__dirname,'../../web/assets',file),'utf8'),context);
 const panel=window.FlowpanFusePanel;
 return {s:Object.assign(panel.data(),panel.methods,{activeNav:'fuse',auth:{authenticated:true}}),timers,panel};
}
test('FUSE detail buttons replace inline cards and cache dialog polls only while open',async()=>{
 const {s,timers,panel}=fixture();const calls=[];
 s.requestJSON=async(url)=>{calls.push(url);return {code:200,data:url.endsWith('/cache')?{running:true,reuse_rate:99}:{uploads:[{id:'old',phase:'verify'}],health:{entries:3}}};};
 s.syncFuseCachePolling();assert.equal(timers.size,0);
 const before=JSON.stringify(s.fuseForm);
 await s.openFuseDetails('cache');await Promise.resolve();
 assert.equal(s.fuseCacheOpen,true);assert.equal(calls[0],'/api/fuse/cache');assert.equal(timers.size,1);
 s.closeFuseDetails('cache');assert.equal(timers.size,0);assert.equal(s.fuseCacheCanPoll(),false);
 await s.openFuseDetails('runtime');await Promise.resolve();assert.equal(calls[1],'/api/fuse/uploads');assert.equal(s.fuseRuntimeOpen,true);
 assert.equal(s.fuseUploads[0].phase,'verify');assert.equal(s.fuseUploadPhase('verify'),'待核验');assert.equal(JSON.stringify(s.fuseForm),before);
 assert.equal(timers.size,1);s.closeFuseDetails('runtime');assert.equal(s.fuseRuntimeOpen,false);assert.equal(timers.size,0);
 assert.match(panel.sectionTemplate,/v-if="fuseCacheOpen"[^>]*class="modal-mask/);
 assert.match(panel.sectionTemplate,/v-if="fuseRuntimeOpen"[^>]*class="modal-mask/);
 assert.equal((panel.sectionTemplate.match(/role="dialog"/g)||[]).length,3);
 assert.doesNotMatch(panel.sectionTemplate,/目录本地缓存，内容按需读取/);
 assert.doesNotMatch(panel.sectionTemplate,/fuse-side/);
});
test('Closing cache dialog ignores in-flight reply and does not restart polling',async()=>{
 const {s,timers}=fixture();let release;
 s.requestJSON=()=>new Promise(resolve=>{release=resolve;});s.fuseCacheOpen=true;
 const p=s.loadFuseCache();s.closeFuseDetails('cache');release({code:200,data:{reuse_rate:50}});await p;
 assert.equal(s.fuseCache,null);assert.equal(timers.size,0);
});
test('Upload list refreshes do not overlap and failed records survive a read failure',async()=>{
 const {s}=fixture();s.fuseUploads=[{id:'retained'}];let release,calls=0;
 s.requestJSON=()=>{calls++;return new Promise(resolve=>{release=resolve;});};
 const pending=s.loadFuseUploads();assert.equal(await s.loadFuseUploads(),false);assert.equal(calls,1);
 release({code:200,data:{uploads:[],health:{entries:4}}});await pending;assert.equal(s.fuseUploads.length,0);assert.equal(s.fuseUploadLoading,false);
 s.fuseUploads=[{id:'retained'}];s.requestJSON=async()=>{throw Error('fixture offline');};await s.loadFuseUploads();assert.equal(s.fuseUploads[0].id,'retained');
});


test('FUSE page removes redundant explanation and preserves controls',()=>{
 const {panel}=fixture();
 for(const text of ['本次挂载：','写入会修改网盘文件；仅支持新文件上传，不覆盖已有文件。失败暂存保留。','增量跟随事件，全量重建索引；失败保留快照。','运行平台','当前模式','事件同步','跟随项目事件增量','允许新文件写入']) assert.ok(!panel.sectionTemplate.includes(text),text);
 for(const text of ['媒体探测缓存','运行状态与上传暂存','保存并应用','增量同步','全量同步','fuseInfo.error','配置待应用']) assert.ok(panel.sectionTemplate.includes(text),text);
 assert.match(panel.sectionTemplate,/<span>事件增量<\/span>/);
});

test('FUSE compact mode reflects active config rather than unsaved form',()=>{
 const {panel}=fixture();
 const expression=panel.sectionTemplate.match(/{{ (fuseInfo.active_config \?[^}]+) }}/)[1];
 for(const [active_config,expected] of [[{writable:true},'可写'],[{writable:false},'只读'],[null,'未运行']]) {
  assert.equal(vm.runInNewContext(expression,{fuseInfo:{active_config},fuseForm:{writable:!active_config?.writable}}),expected);
 }
});

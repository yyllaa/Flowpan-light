const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const assets = path.resolve(__dirname, '../../web/assets');
function fixture() {
  const window = {};
  vm.runInNewContext(fs.readFileSync(path.join(assets, 'panel-utils.js'), 'utf8'), {window});
  vm.runInNewContext(fs.readFileSync(path.join(assets, 'features/files/panel.js'), 'utf8'), {window, URLSearchParams, crypto: require("node:crypto").webcrypto, Uint8Array});
  const panel = window.FlowpanFilesPanel;
  const s = {...panel.data(), ...panel.methods, activeNav: 'files', filesAccountsLoaded:true};
  for (const [name, fn] of Object.entries(panel.computed)) Object.defineProperty(s, name, {get: () => fn.call(s)});
  return s;
}
const item = (id, name = '文件.flac') => ({file_id_text:id, parent_id_text:'0', name, type:'file', size:12, pickcode:'abcdef1234'});
test('files navigation and assets integrate without external bridge keys', () => {
  const window = {}; vm.runInNewContext(fs.readFileSync(path.join(assets, 'navigation.js'), 'utf8'), {window});
  assert.equal(window.FlowpanNavigation.navPathByName.files, '/files');
  const app = fs.readFileSync(path.join(assets, 'app.js'), 'utf8');
  assert.match(app, /\$\{filesNavTemplate\}/); assert.match(app, /\$\{filesSectionTemplate\}/);
  const source = fs.readFileSync(path.join(assets, 'features/files/panel.js'), 'utf8');
  assert.doesNotMatch(source, /\/api\/mp\/|bridge_key|\b(?:confirm|alert|prompt)\s*\(/);
  assert.doesNotMatch(source, /setInterval|innerHTML|v-html/);
});
test('files lists one bounded page and does not prefetch links or children', async () => {
  const s=fixture(); let calls=0;
  s.requestJSON=async url=>{calls++;const q=new URL('http://fixture'+url).searchParams;assert.equal(q.get('cid'),'0');assert.equal(q.get('limit'),'50');assert.equal(q.get('offset'),'0');return {code:200,data:{items:[item('346948501234567890')],total:200,scope:'a'}}};
  await s.initFiles(); await s.initFiles();
  assert.equal(calls,1); assert.equal(s.filesItems[0].file_id_text,'346948501234567890');assert.equal(s.filesPages,4);
});
test('files concurrent UI load is suppressed', async()=>{
  const s=fixture();let resolve,calls=0;s.requestJSON=()=>{calls++;return new Promise(r=>resolve=r)};
  const pending=s.loadFiles();await s.loadFiles(true);assert.equal(calls,1);resolve({code:200,data:{items:[],scope:'a'}});await pending;assert.equal(s.filesBusy,false);
});
test('files search only submits explicitly and scopes to current directory', async()=>{
  const s=fixture();s.filesCrumbs.push({id:'346948501234567891',name:'音乐'});s.filesSearch='蔡依林';s.filesPage=3;s.filesScope='a';
  s.requestJSON=async url=>{const q=new URL('http://f'+url).searchParams;assert.equal(q.get('q'),'蔡依林');assert.equal(q.get('cid'),'346948501234567891');assert.equal(q.get('offset'),'0');return {code:200,data:{items:[],scope:'a'}}};
  await s.filesApplySearch();assert.equal(s.filesQuery,'蔡依林');
});
test('files navigation resets search and selection preserving string IDs', async()=>{
  const s=fixture();s.filesQuery='old';s.filesSelected=['1'];s.requestJSON=async()=>({code:200,data:{items:[],scope:'a'}});
  await s.filesNavigate({...item('346948501234567892','音乐'),type:'dir'});assert.equal(s.filesCID,'346948501234567892');assert.equal(s.filesQuery,'');assert.equal(s.filesSelected.length,0);
  await s.filesNavigate(null,0);assert.equal(s.filesCID,'0');
});
test('files account change clears stale clipboard and directory context', async()=>{
  const s=fixture();s.filesScope='old';s.filesClipboard={items:[item('1')]};s.filesCrumbs.push({id:'2',name:'old'});
  s.requestJSON=async()=>({code:400,msg:'账号已变化，请重新进入文件浏览'});
  await s.loadFiles();assert.equal(s.filesScope,'');assert.equal(s.filesCID,'0');assert.equal(s.filesClipboard,null);
});
test('opening and cancelling delete dialog never issues a write', async()=>{
  const s=fixture();s.filesItems=[item('346948501234567893')];s.filesSelected=['346948501234567893'];let calls=0;s.requestJSON=async()=>{calls++};
  await s.filesOpenDialog('delete');assert.equal(s.filesDialog.items[0].file_id_text,'346948501234567893');s.filesCloseDialog();assert.equal(calls,0);
});
test('delete sends a single explicit action with string IDs and scope', async()=>{
  const s=fixture();s.filesScope='a';s.filesItems=[item('346948501234567894')];s.filesSelected=['346948501234567894'];let writes=0,release;
  s.requestJSON=async(url,opts)=>{if(opts){writes++;assert.equal(JSON.parse(opts.body).ids[0],'346948501234567894');assert.equal(JSON.parse(opts.body).scope,'a');return new Promise(r=>release=r)}return {code:200,data:{items:[],scope:'a'}}};
  await s.filesOpenDialog('delete');const pending=s.filesConfirm();await s.filesConfirm();assert.equal(writes,1);s.filesCloseDialog();assert.notEqual(s.filesDialog,null);release({code:200,data:{}});await pending;assert.equal(s.filesDialog,null);
});
test('failed action retains dialog and selection without automatic retry', async()=>{
  const s=fixture();s.filesItems=[item('1')];s.filesSelected=['1'];let calls=0;s.requestJSON=async()=>{calls++;return {code:400,msg:'测试失败'}};
  await s.filesOpenDialog('rename');s.filesName='new.flac';await s.filesConfirm();assert.equal(calls,1);assert.equal(s.filesName,'new.flac');assert.equal(s.filesDialogError,'测试失败');assert.equal(s.filesSaving,false);
});
test('clipboard snapshots source selection and rejects a descendant destination locally', async()=>{
  const s=fixture();s.filesScope='a';s.filesItems=[{...item('2','音乐'),type:'dir'}];s.filesSelected=['2'];s.filesCopy('move');s.filesCrumbs.push({id:'2',name:'音乐'});
  await s.filesOpenDialog('move');assert.equal(s.filesDialog,null);assert.match(s.filesError,/目标目录/);assert.equal(s.filesClipboard.source,'0');
});
test('clipboard paste preserves source and destination, clears only after success', async()=>{
  const s=fixture();s.filesScope='a';s.filesItems=[item('3')];s.filesSelected=['3'];s.filesCopy('copy');s.filesCrumbs.push({id:'4',name:'目标'});
  s.requestJSON=async(url,opts)=>{if(opts){const body=JSON.parse(opts.body);assert.equal(body.source,'0');assert.equal(body.parent,'4');assert.equal(body.action,'copy')}return {code:200,data:{items:[],scope:'a'}}};
  await s.filesOpenDialog('copy');await s.filesConfirm();assert.equal(s.filesClipboard,null);
});
test('upload queue commits sequentially and releases browser file objects', async()=>{
  const s=fixture();s.filesScope='a';s.filesCrumbs.push({id:'5',name:'目标'});let active=0,max=0,seq=[];
  s.filesStageUpload=async job=>{active++;max=Math.max(max,active);seq.push(job.name);return {id:job.name}};s.filesCommitUpload=async()=>{active--};
  s.requestJSON=async()=>({code:200,data:[]});s.loadFiles=async()=>{};
  await s.filesQueueFiles({target:{files:[{name:'a',size:10},{name:'b',size:20}],value:'input'}});
  assert.equal(max,1);assert.deepEqual(seq,['a','b']);assert.ok(s.filesUploadQueue.every(j=>j.file===null&&j.phase==='后台执行'));
});
test('failed upload retains ID for explicit retry, does not auto retry', async()=>{
  const s=fixture();s.filesScope='a';s.filesCrumbs.push({id:'5',name:'目标'});let commits=0;
  s.filesStageUpload=async()=>({id:'job'});s.filesCommitUpload=async()=>{commits++;throw Error('暂存保留')};s.filesLoadStaged=async()=>{};s.loadFiles=async()=>{};
  await s.filesQueueFiles({target:{files:[{name:'a',size:10}],value:''}});assert.equal(commits,1);assert.equal(s.filesUploadQueue[0].id,'job');assert.equal(s.filesUploadQueue[0].phase,'未完成');
});
test('upload failure pauses remaining queue until explicit continuation', async()=>{
  const s=fixture();s.filesScope='a';s.filesCrumbs.push({id:'5',name:'目标'});let calls=0;
  s.filesStageUpload=async()=>({id:'job'});s.filesCommitUpload=async()=>{calls++;throw Error('offline')};s.filesLoadStaged=async()=>{};s.loadFiles=async()=>{};
  await s.filesQueueFiles({target:{files:[{name:'a',size:10},{name:'b',size:20}],value:''}});
  assert.equal(calls,1);assert.equal(s.filesUploadQueue[1].phase,'等待上传');assert.equal(s.filesWaiting,true);
  s.filesClearQueue();assert.equal(s.filesUploadQueue.length,1);assert.equal(s.filesUploadQueue[0].name,'b');
});
test('file controls use shared theme and hide native file input despite global important styles',()=>{
  const source=fs.readFileSync(path.join(assets,'features/files/panel.js'),'utf8');
  const css=fs.readFileSync(path.join(assets,'features/files/panel.css'),'utf8');
  assert.match(source,/class="button ghost/);assert.match(source,/class="button primary"/);
  assert.match(css,/input\[type="file"\]\s*\{\s*display: none !important/);
  assert.match(css,/\.files-panel \.files-controls \.files-upload-button/);
  assert.match(source,/class="input" id="files-name-input"/);
});
test('mobile file function menu opens without requests and details reuse list metadata',async()=>{
  const s=fixture();let requests=0;s.requestJSON=async()=>{requests++};const file=item('346948501234567897');
  await s.filesOpenItemMenu(file);assert.equal(s.filesItemMenu.file_id_text,file.file_id_text);
  await s.filesItemAction('details');assert.equal(s.filesItemMenu,null);assert.equal(s.filesProperties.name,file.name);assert.equal(requests,0);
  s.filesCloseProperties();assert.equal(s.filesProperties,null);assert.equal(requests,0);
});
test('mobile file actions reuse the shared confirmation and clipboard paths',async()=>{
  const s=fixture();const file=item('346948501234567898');s.filesItems=[file];let requests=0;s.requestJSON=async()=>{requests++};
  await s.filesOpenItemMenu(file);await s.filesItemAction('delete');assert.equal(s.filesDialog.action,'delete');assert.equal(s.filesItemMenu,null);assert.equal(requests,0);s.filesCloseDialog();
  await s.filesOpenItemMenu(file);await s.filesItemAction('rename');assert.equal(s.filesName,file.name);s.filesCloseDialog();
  await s.filesOpenItemMenu(file);await s.filesItemAction('copy');assert.equal(s.filesClipboard.items[0].file_id_text,file.file_id_text);assert.equal(requests,0);
});
test('file menu includes all operations and replaces redundant row download',()=>{
  const source=fs.readFileSync(path.join(assets,'features/files/panel.js'),'utf8');
  const css=fs.readFileSync(path.join(assets,'features/files/panel.css'),'utf8');
  for(const action of ['download','rename','copy','move','details','delete','open'])assert.ok(source.includes("filesItemAction('"+action+"')"));
  assert.match(source,/files-more/);assert.doesNotMatch(source,/files-desktop-download/);
  assert.match(css,/@media \(max-width: 860px\)[\s\S]*\.files-more/);
});

test('row selection toggles locally and ordinary file row opens actions',async()=>{
  const s=fixture();const f=item('101');s.filesItems=[f];let requests=0;s.requestJSON=async()=>{requests++};
  s.filesToggleSelection();await s.filesRowAction(f);assert.equal(s.filesSelected[0],'101');assert.equal(s.filesItemMenu,null);
  await s.filesRowAction(f);assert.equal(s.filesSelected.length,0);s.filesToggleSelection();await s.filesRowAction(f);
  assert.equal(s.filesItemMenu.file_id_text,'101');assert.equal(requests,0);
});

test('target chooser seeds the current page locally, keeps origin and rejects same directory',async()=>{
  const s=fixture();s.filesScope='a';s.filesCrumbs.push({id:'10',name:'源'});s.filesItems=[item('11'),{...item('12','目标'),type:'dir'}];s.filesTotal=2;s.filesSelected=['11'];
  let requests=0;s.requestJSON=async()=>{requests++};await s.filesChooseTarget('move');
  assert.equal(s.dirPicker.scope,'files');assert.equal(s.dirPicker.currentId,'10');assert.equal(s.dirPicker.items.length,1);assert.equal(s.filesTargetBlocked(),true);assert.equal(requests,0);assert.equal(s.filesCID,'10');
});

test('target chooser pages once on explicit navigation and never lists every child',async()=>{
  const s=fixture();s.filesScope='a';s.filesItems=[item('11')];s.filesSelected=['11'];await s.filesChooseTarget('copy');let calls=0;
  s.requestJSON=async url=>{calls++;const q=new URL('http://f'+url).searchParams;assert.equal(q.get('limit'),'100');assert.equal(q.get('cid'),'20');return {code:200,data:{scope:'a',items:[{...item('21','子目录'),type:'dir'}],total:500}}};
  await s.filesLoadPicker('/目标',{cid:'20'});assert.equal(calls,1);assert.equal(s.dirPicker.filesTotal,500);assert.equal(s.dirPicker.filesOffset,1);assert.equal(s.filesCID,'0');
});

test('selected folder cannot be entered as its own destination, without requests',async()=>{
  const s=fixture();s.filesScope='a';s.filesItems=[{...item('12','目录'),type:'dir'}];s.filesSelected=['12'];await s.filesChooseTarget('move');let calls=0;s.requestJSON=async()=>{calls++};
  await s.filesLoadPicker('/目录',{cid:'12'});assert.match(s.dirPicker.error,/目标目录/);assert.equal(calls,0);
});

test('target move sends one write, updates the origin in place and retains error for retry',async()=>{
  const s=fixture();s.filesScope='a';s.filesItems=[item('11'),item('12')];s.filesTotal=2;s.filesSelected=['11'];await s.filesChooseTarget('move');
  s.dirPicker.currentId='20';s.dirPicker.current='/目标';s.dirPicker.filesCrumbs=[{id:'0',name:'根'},{id:'20',name:'目标'}];let writes=0;
  s.closeDirPicker=()=>{s.dirPicker.visible=false};s.requestJSON=async(url,opts)=>{writes++;assert.equal(url,'/api/files/action');const b=JSON.parse(opts.body);assert.equal(b.parent,'20');assert.equal(b.source,'0');return {code:400,msg:'短暂失败'}};
  await s.filesUseTarget('/目标');assert.equal(s.dirPicker.error,'短暂失败');assert.ok(s.filesClipboard);assert.equal(s.filesItems.length,2);
  s.requestJSON=async()=>{writes++;return {code:200,data:{}}};await s.filesUseTarget('/目标');assert.equal(writes,2);assert.equal(s.filesItems.length,1);assert.equal(s.filesItems[0].file_id_text,'12');assert.equal(s.filesTotal,1);assert.equal(s.filesCID,'0');assert.equal(s.filesRecent[0].id_text,'20');
});

test('navigation restores ancestor page, query and scroll without client-side stale data cache',async()=>{
  const s=fixture();s.filesPage=2;s.filesQuery='搜索';s.filesSearch='搜索';s.filesOrder='file_size';s.filesAsc=false;let scroll=300;
  s.filesScroll=value=>{if(value!=null)scroll=value;return scroll};s.requestJSON=async()=>({code:200,data:{scope:'a',items:[],total:100}});
  await s.filesNavigate({...item('12','目录'),type:'dir'});assert.equal(scroll,0);await s.filesNavigate(null,0);
  assert.equal(s.filesPage,2);assert.equal(s.filesQuery,'搜索');assert.equal(s.filesOrder,'file_size');assert.equal(s.filesAsc,false);assert.equal(scroll,300);
});

test('rename and delete update only loaded rows after confirmed success without an extra listing',async()=>{
  const s=fixture();s.filesItems=[item('1'),item('2')];s.filesTotal=2;s.filesSelected=['1'];let calls=0;s.requestJSON=async()=>{calls++;return {code:200,data:{}}};
  await s.filesOpenDialog('rename');s.filesName='新名称';await s.filesConfirm();assert.equal(s.filesItems[0].name,'新名称');assert.equal(calls,1);
  s.filesSelected=['1'];await s.filesOpenDialog('delete');await s.filesConfirm();assert.equal(calls,2);assert.equal(s.filesItems.length,1);assert.equal(s.filesTotal,1);
});


test('failed destination listing prevents writes until a successful explicit refresh',async()=>{
  const s=fixture();s.filesScope='a';s.filesItems=[item('1')];s.filesSelected=['1'];await s.filesChooseTarget('copy');let writes=0;
  s.requestJSON=async(url,opts)=>{if(opts)writes++;return {code:400,msg:'读取失败'}};
  await s.filesLoadPicker('/目标',{cid:'20'});assert.equal(s.dirPicker.filesReady,false);await s.filesUseTarget('/目标');assert.equal(writes,0);
  s.requestJSON=async()=>({code:200,data:{scope:'a',items:[],total:0}});await s.filesLoadPicker('/目标',{cid:'20'});assert.equal(s.dirPicker.filesReady,true);
});

test('recent descendant is rejected without changing visible destination breadcrumbs',async()=>{
  const s=fixture();s.filesScope='a';s.filesItems=[{...item('12','目录'),type:'dir'}];s.filesSelected=['12'];await s.filesChooseTarget('move');let calls=0;s.requestJSON=async()=>{calls++};
  await s.filesOpenRecent({id_text:'13',path:'/目录/下级',crumbs:[{id:'0',name:'根'},{id:'12',name:'目录'},{id:'13',name:'下级'}]});
  assert.equal(s.dirPicker.filesCrumbs.length,1);assert.equal(calls,0);assert.match(s.dirPicker.error,/目标目录/);
});

test('target account switch and double-submit never repeat or cross account writes',async()=>{
  const s=fixture();s.filesScope='a';s.filesItems=[item('1')];s.filesSelected=['1'];await s.filesChooseTarget('copy');s.dirPicker.currentId='20';let calls=0,release;
  s.filesScope='b';s.requestJSON=async()=>{calls++};await s.filesUseTarget('/目标');assert.equal(calls,0);
  s.filesScope='a';s.requestJSON=()=>{calls++;return new Promise(r=>release=r)};s.closeDirPicker=()=>{};
  const pending=s.filesUseTarget('/目标');await s.filesUseTarget('/目标');assert.equal(calls,1);release({code:200,data:{}});await pending;
});

test('task badge counts a retained upload once and ignores successful browser jobs',()=>{
  const s=fixture();s.filesUploadQueue=[{id:'1',phase:'未完成'},{id:'2',phase:'已完成'},{phase:'等待上传'}];s.filesStaged=[{id:'1'}];assert.equal(s.filesTaskCount,2);
});

test('transfer dialog combines upload/copy and collapses successful history without changing page',async()=>{
 const s=fixture();s.filesStaged=[{id:'1',phase:'complete'},{id:'2',phase:'pending'}];s.filesCopyTasks=[{id:'3',phase:'complete'},{id:'4',phase:'check'}];
 assert.equal(s.filesShowCompleted,false);assert.equal(s.filesTaskCount,2);assert.equal(s.filesCompletedCount,2);assert.equal(s.filesVisibleTasks.length,2);
 assert.equal(s.filesVisibleTasks[0].label,'上传');assert.equal(s.filesVisibleTasks[1].label,'复制');s.filesShowCompleted=true;assert.equal(s.filesVisibleTasks.length,4);
 s.initFileUploads=async()=>{};s.setActiveNav=()=>{throw Error('must not navigate')};await s.filesOpenQueue();assert.equal(s.filesQueueOpen,true);await s.filesCloseQueue();assert.equal(s.filesQueueOpen,false);assert.equal(s.activeNav,'files');
 const template=fs.readFileSync(path.join(assets,'features/files/panel.js'),'utf8');assert.match(template,/aria-labelledby="files-transfers-title"/);assert.doesNotMatch(template,/role="tablist"|activeNav === 'uploads'/);
});

test('upload buttons synchronously launch native file/folder pickers without a chooser modal, including root',()=>{
 const s=fixture();let file=0,folder=0;s.$refs={filesFileInput:{click(){file++}},filesFolderInput:{click(){folder++}}};s.filesScope='scope';s.filesOpenQueue=()=>{throw Error('duplicate history action')};
 s.filesShowUploads(false);assert.equal(file,1);assert.equal(folder,0);assert.equal(s.filesQueueOpen,false);assert.equal(s.filesUploadDestination.parent,'0');s.filesShowUploads(true);assert.equal(folder,1);
 const js=fs.readFileSync(path.join(assets,'features/files/panel.js'),'utf8');assert.doesNotMatch(js,/v-if="filesUploadOpen"/);assert.match(js,/上传文件夹/);
});

test('upload progress displays measured speed and cloud copy never fabricates a percentage',()=>{
 const s=fixture();assert.equal(s.filesTaskPercent({kind:'copy',phase:'receiving'}),'');assert.equal(s.filesTaskPercent({kind:'upload',phase:'pending',progress:45}),'45%');
 assert.equal(s.filesTaskSpeed({phase:'pending',speed:1024}),'1.0 KiB/s');assert.equal(s.filesTaskSpeed({phase:'pending',speed:null}),'');assert.equal(s.filesTaskSpeed({phase:'complete',speed:1024}),'');
});

test('server upload speed derives from bytes over time and ignores a stale account response',async()=>{
 const s=fixture();s.filesUploadSamples={'main:1':{bytes:100,time:Date.now()-1000}};s.requestJSON=async()=>({code:200,data:[{id:'1',phase:'pending',uploaded:1100,size:2000}]});await s.filesLoadStaged();assert.ok(s.filesStaged[0].speed>0);assert.equal(s.filesJobProgress(s.filesStaged[0]),55);
 let release;s.requestJSON=()=>new Promise(r=>release=r);const pending=s.filesLoadStaged();s.filesUploadViewAccount='sub';release({code:200,data:[{id:'old'}]});await pending;assert.equal(s.filesStaged[0].id,'1');
});

test('action SVG has intrinsic small size and outline attributes even before external styles load',()=>{
 const source=fs.readFileSync(path.join(assets,'features/files/panel.js'),'utf8');const css=fs.readFileSync(path.join(assets,'features/files/panel.css'),'utf8');
 assert.match(source,/width="16" height="16"[^>]*fill="none" stroke="currentColor"/);assert.match(css,/\.files-item-menu \.files-action-icon[^}]*height: 16px !important/);
});

test('desktop context actions reuse the menu without requests and reset its position on close',async()=>{
  const s=fixture();let calls=0;s.requestJSON=async()=>{calls++};const file=item('101');
  await s.filesOpenItemMenu(file,{clientX:900,clientY:500});assert.equal(s.filesItemMenu.file_id_text,'101');assert.equal(calls,0);
  s.filesMenuPosition={x:5,y:8};s.filesCloseItemMenu();assert.equal(s.filesMenuPosition,null);assert.equal(calls,0);
});

test('files compact layout limits density rules to its own page and preserves mobile tap targets',()=>{
  const css=fs.readFileSync(path.join(assets,'features/files/panel.css'),'utf8');const js=fs.readFileSync(path.join(assets,'features/files/panel.js'),'utf8');
  assert.match(css,/\.files-panel[^}]*align-content: start/);assert.match(css,/\.main > section\.files-panel[^}]*flex: 1 1 0/);assert.match(css,/\.main > \.workspace-head-files/);
  assert.match(css,/\.files-context-mask[^}]*background: transparent/);assert.match(js,/@contextmenu\.prevent\.stop="filesOpenItemMenu\(item, \$event\)"/);
  assert.match(css,/\.files-item-menu \.files-item-actions \.button \{ min-height: 44px/);
});


test('files empty description remains empty instead of rendering the generic fallback',()=>{
 const app=fs.readFileSync(path.join(assets,'app.js'),'utf8');const nav=fs.readFileSync(path.join(assets,'navigation.js'),'utf8');
 assert.match(nav,/files: ""/);assert.match(app,/moduleDescriptions\[this.activePanelKey\] \?\?/);
 assert.doesNotMatch(nav,/浏览与管理主号网盘文件/);
});

test('desktop context menu uses flat icon actions with a separate delete group',()=>{
 const css=fs.readFileSync(path.join(assets,'features/files/panel.css'),'utf8');
 assert.match(css,/\.files-context-mask \.files-item-actions \.button[^}]*border: 0 !important[^}]*background: transparent !important/);
 assert.match(css,/\.files-context-mask \.files-action-icon[^}]*width: 16px/);
 assert.match(css,/\.files-context-mask \.files-item-delete::before[^}]*border-top/);
});

test('folder uploads preserve relative paths and account without changing main selection',async()=>{
 const s=fixture();s.filesUploadDestination={account:'sub-a',parent:'123',scope:'sub-scope'};s.filesStageUpload=async j=>{assert.equal(j.relative,'音乐/专辑/歌曲.flac');assert.equal(j.account,'sub-a');assert.equal(j.parent,'123');assert.match(j.batch,/^[a-f0-9]{32}$/);return {id:'staged'}};s.filesCommitUpload=async()=>({phase:'queued'});s.filesLoadStaged=async()=>{};s.loadFiles=async()=>{};
 await s.filesQueueFiles({target:{files:[{name:'歌曲.flac',webkitRelativePath:'音乐/专辑/歌曲.flac',size:100}],value:''}});
 assert.equal(s.filesUploadQueue[0].phase,'后台执行');assert.equal(s.filesAccount,'main');assert.equal(s.filesUploadQueue[0].file,null);
});
test('cross-account task is submitted once with a stable id and string file ids',async()=>{
 const s=fixture();s.filesAccounts=[{id:'main',scope:'main-scope',copy:true},{id:'sub-a',scope:'sub-scope',copy:true}];s.filesScope='main-scope';s.filesItems=[item('346948501234567891')];s.filesSelected=['346948501234567891'];let n=0,body;
 s.requestJSON=async(url,opt)=>{assert.equal(url,'/api/files/copies');n++;body=JSON.parse(opt.body);return {code:200,data:{phase:'queued'}}};
 await s.filesStartCrossCopy();const id=s.filesCopyID;await s.filesConfirm();assert.equal(n,1);assert.equal(body.id,id);assert.equal(body.ids[0],'346948501234567891');assert.equal(body.target,'sub-a');assert.equal(body.target_scope,'sub-scope');assert.equal(body.parent,'0');assert.equal(s.filesDialog,null);
});
test('account selector resets directory and clipboard before listing selected account',async()=>{
 const s=fixture();s.filesAccount='sub-a';s.filesScope='old';s.filesClipboard={};s.filesCrumbs.push({id:'9',name:'old'});s.filesAccounts=[{id:'sub-a',name:'小号'}];let n=0;
 s.requestJSON=async url=>{n++;assert.equal(new URLSearchParams(url.split('?')[1]).get('account'),'sub-a');return {code:200,data:{scope:'new',items:[],total:0}}};await s.filesSwitchAccount();assert.equal(n,1);assert.equal(s.filesClipboard,null);assert.equal(s.filesCID,'0');assert.equal(s.filesScope,'new');
});

test('mapped copies enter the durable server queue without browser file objects',async()=>{
 const s=fixture();s.filesLocalPath='/mapped/music';s.filesLocalSelected=['专辑','歌曲.flac'];s.filesScope='main-scope';let posted;
 s.requestJSON=async(url,opts)=>{assert.equal(url,'/api/files/local-tasks');posted=JSON.parse(opts.body);return {code:200,data:{phase:'queued'}}};s.filesOpenQueue=async()=>{};
 await s.filesSubmitLocal();assert.equal(posted.direction,'to-cloud');assert.equal(posted.root,'/mapped/music');assert.equal(posted.paths.length,2);assert.equal(posted.parent,'0');assert.equal(s.filesLocalOpen,false);assert.equal(s.filesUploadQueue.length,0);
 s.filesLocalDownload={account:'sub',scope:'sub-scope',parent:'10',ids:['1234567890123456789']};await s.filesSubmitLocal();assert.equal(posted.direction,'to-local');assert.equal(posted.ids[0],'1234567890123456789');assert.equal(posted.account,'sub');assert.equal(posted.scope,'sub-scope');assert.equal(s.filesAccount,'main');
});
test('mapped task counts and measured download progress share the transfer dialog',()=>{
 const s=fixture();s.filesLocalTasks=[{id:'1',direction:'to-local',phase:'pending',uploaded:100,size:200,speed:1024},{id:'2',direction:'to-cloud',phase:'complete',uploaded:200,size:200}];
 assert.equal(s.filesTaskCount,1);assert.equal(s.filesCompletedCount,1);assert.equal(s.filesVisibleTasks.length,1);const j=s.filesVisibleTasks[0];assert.equal(j.label,'复制');assert.equal(j.status,'下载到本机');assert.equal(j.progress,50);assert.equal(s.filesTaskPercent(j),'50%');assert.equal(s.filesTaskSpeed(j),'1.0 KiB/s');
});
test('local path navigation only lists the chosen host path and issues no cloud call',async()=>{
 const s=fixture();let calls=0;s.requestJSON=async url=>{calls++;assert.equal(url,'/api/local/dirs?path=%2Fmapped');return {code:200,data:{current:'/mapped',parent:'/',items:[{name:'a',path:'/mapped/a',is_dir:true}]}}};
 await s.filesLoadLocal('/mapped');assert.equal(calls,1);assert.equal(s.filesLocalPath,'/mapped');assert.equal(s.filesLocalItems[0].name,'a');assert.equal(s.filesLocalBusy,false);
});

test('local read dialog can close while loading and ignores the late response',async()=>{
 const s=fixture();let release;s.filesLocalOpen=true;s.requestJSON=()=>new Promise(r=>release=r);const read=s.filesLoadLocal('/slow');assert.equal(s.filesLocalBusy,true);s.filesCloseLocal();assert.equal(s.filesLocalOpen,false);assert.equal(s.filesLocalBusy,false);release({code:200,data:{current:'/stale',items:[]}});await read;assert.equal(s.filesLocalPath,'');
});


test('non-root upload pins selected directory, account and display path before picker returns',async()=>{
 const s=fixture();s.filesCrumbs=[{id:'0',name:'主号网盘'},{id:'3493836743256311186',name:'音乐'}];s.filesScope='scope';s.$refs={filesFileInput:{click(){}}};s.filesShowUploads(false);
 assert.equal(s.filesUploadDestination.parent,'3493836743256311186');assert.equal(s.filesUploadDestination.destination,'主号网盘 / 音乐');
 s.filesCrumbs=[{id:'0',name:'主号网盘'}];s.filesStageUpload=async job=>{assert.equal(job.parent,'3493836743256311186');assert.equal(job.destination,'主号网盘 / 音乐');return {id:'stage'}};
 s.filesCommitUpload=async()=>({phase:'queued'});s.filesLoadStaged=async()=>{};s.loadFiles=async()=>{};
 await s.filesQueueFiles({target:{files:[{name:'歌曲.flac',size:10}],value:'x'}});
 assert.equal(s.filesUploadQueue[0].parent,'3493836743256311186');
});
test('retained retry labels original target rather than current browsing folder',()=>{
 const s=fixture();s.filesAccounts=[{id:'main',name:'主号网盘'}];s.filesCrumbs=[{id:'0',name:'主号网盘'},{id:'123',name:'视频'}];
 assert.equal(s.filesUploadTarget({parent:'0',account:'main'}),'主号网盘 / 根目录');
 assert.equal(s.filesUploadTarget({parent:'123',account:'main'}),'主号网盘 / 视频');
 assert.equal(s.filesUploadTarget({parent:'456',account:'main'}),'主号网盘 / 目录 ID：456');
 assert.equal(s.filesUploadTarget({parent:'456',destination:'主号网盘 / 音乐'}),'主号网盘 / 音乐');
 const source=fs.readFileSync(path.join(assets,'features/files/panel.js'),'utf8');assert.match(source,/重试沿用原目标，不跟随当前目录/);assert.doesNotMatch(source,/目标：{{ filesUploadTarget\(job\) }}/);
});


test('background upload completion refreshes the matching directory once, not each task poll',async()=>{
 const s=fixture();s.filesCrumbs.push({id:'123',name:'test'});s.filesStaged=[{id:'job',parent:'123',phase:'pending'}];let refreshes=0;
 s.loadFiles=async force=>{assert.equal(force,true);refreshes++};s.requestJSON=async()=>({code:200,data:[{id:'job',parent:'123',account:'main',phase:'complete',uploaded:10,size:10}]});
 await s.filesLoadStaged();assert.equal(refreshes,1);await s.filesLoadStaged();assert.equal(refreshes,1);
});
test('history and uploads to another directory do not refresh the current listing',async()=>{
 const s=fixture();s.filesCrumbs.push({id:'123',name:'test'});let refreshes=0;s.loadFiles=async()=>refreshes++;
 s.requestJSON=async()=>({code:200,data:[{id:'history',parent:'123',phase:'complete'}]});await s.filesLoadStaged();assert.equal(refreshes,0);
 s.filesStaged=[{id:'other',parent:'456',phase:'pending'}];s.requestJSON=async()=>({code:200,data:[{id:'other',parent:'456',phase:'complete'}]});await s.filesLoadStaged();assert.equal(refreshes,0);
});
test('first poll can observe an already completed newly queued upload and refresh, without losing selection',async()=>{
 const s=fixture();s.filesCrumbs.push({id:'123',name:'test'});s.filesUploadQueue=[{id:'job',account:'main',parent:'123',phase:'后台执行'}];s.filesSelected=['chosen'];let refreshes=0;s.loadFiles=async()=>refreshes++;
 s.requestJSON=async()=>({code:200,data:[{id:'job',account:'main',parent:'123',phase:'complete'}]});await s.filesLoadStaged();assert.equal(refreshes,0);assert.equal(s.filesSelected[0],'chosen');
 s.filesSelected=[];await s.filesLoadStaged();assert.equal(refreshes,1);await s.filesLoadStaged();assert.equal(refreshes,1);
});
test('upload completion defers a busy or failed refresh and retries listing without reuploading',async()=>{
 const s=fixture();s.filesCrumbs.push({id:'123',name:'test'});s.filesStaged=[{id:'job',parent:'123',phase:'pending'}];s.filesBusy=true;let refreshes=0;
 s.loadFiles=async()=>{refreshes++;s.filesError=refreshes===1?'temporary list failure':''};s.requestJSON=async()=>({code:200,data:[{id:'job',parent:'123',phase:'complete'}]});
 await s.filesLoadStaged();assert.equal(refreshes,0);s.filesBusy=false;await s.filesLoadStaged();assert.equal(refreshes,1);await s.filesLoadStaged();assert.equal(refreshes,2);await s.filesLoadStaged();assert.equal(refreshes,2);
});


test('closed task dialog only watches current-directory uploads until final refresh, not other queues',async()=>{
 const s=fixture();s.filesCrumbs.push({id:'123',name:'test'});s.filesQueueOpen=false;s.filesStaged=[{id:'job',parent:'123',phase:'pending'}];assert.equal(s.filesWatchUpload(),true);
 s.filesStaged=[{id:'job',parent:'456',phase:'pending'}];assert.equal(s.filesWatchUpload(),false);
 s.filesUploadDirty['main:123']=true;assert.equal(s.filesWatchUpload(),true);delete s.filesUploadDirty['main:123'];assert.equal(s.filesWatchUpload(),false);
 s.filesStaged=[{id:'job',parent:'123',phase:'pending'}];s.filesUploadViewAccount='sub';assert.equal(s.filesWatchUpload(),false);
});
test('batch completion coalesces to one final directory refresh',async()=>{
 const s=fixture();s.filesCrumbs.push({id:'123',name:'test'});s.filesStaged=[{id:'a',parent:'123',phase:'pending'},{id:'b',parent:'123',phase:'queued'}];let refreshes=0;s.loadFiles=async()=>refreshes++;
 s.requestJSON=async()=>({code:200,data:[{id:'a',parent:'123',phase:'complete'},{id:'b',parent:'123',phase:'pending'}]});await s.filesLoadStaged();assert.equal(refreshes,0);
 s.requestJSON=async()=>({code:200,data:[{id:'a',parent:'123',phase:'complete'},{id:'b',parent:'123',phase:'complete'}]});await s.filesLoadStaged();assert.equal(refreshes,1);await s.filesLoadStaged();assert.equal(refreshes,1);
});


test('file list owns bounded scrolling with visible pagination and resets on navigation',()=>{
 const css=fs.readFileSync(path.join(assets,'features/files/panel.css'),'utf8');
 const js=fs.readFileSync(path.join(assets,'features/files/panel.js'),'utf8');
 assert.match(css,/grid-template-rows: auto auto auto auto minmax\(0, 1fr\) auto/);
 assert.match(css,/\.files-panel > \.files-list[^}]*min-height: 0; overflow-y: auto/);
 assert.match(css,/\.files-panel > \.files-pagination[^}]*grid-row: 6/);
 assert.match(css,/\.files-list-head[^}]*position: sticky; top: 0/);
 assert.match(js,/:key="JSON.stringify\(\[filesSource, filesAccount, filesCID, filesLocalPath, filesPage, filesQuery, filesOrder, filesAsc\]\)"/);
 assert.match(js,/tabindex="0" role="region" aria-label="文件列表"/);
});

test('navigation and operation scroll restoration targets the file list, not the document',()=>{
 const document={scrollingElement:{scrollTop:9}},window={};
 vm.runInNewContext(fs.readFileSync(path.join(assets,'panel-utils.js'),'utf8'),{window});
 vm.runInNewContext(fs.readFileSync(path.join(assets,'features/files/panel.js'),'utf8'),{window,document});
 const list={scrollTop:300},s={$refs:{filesList:list}};
 const scroll=window.FlowpanFilesPanel.methods.filesScroll;
 assert.equal(scroll.call(s),300);assert.equal(scroll.call(s,120),120);
 assert.equal(list.scrollTop,120);assert.equal(document.scrollingElement.scrollTop,9);
});

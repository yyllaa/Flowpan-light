const { readSource } = require('../helpers/source');
const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),vm=require('node:vm');
const root=path.resolve(__dirname,'../..');
function panel(){const window={};const context=vm.createContext({window,URLSearchParams,console});for(const f of ['panel-utils.js','features/audiobook/panel.js'])vm.runInContext(readSource(path.join(root,'web/assets',f),'utf8'),context);const p=window.FlowpanAudiobookPanel;return Object.assign(p.data(),p.methods);}
test('cloud catalog scan log uses a readable scope without mistaking ordinary local paths',()=>{
 const s=panel();for(const root_path of ['D:\\config\\audiobook-cloud\\account-12\\abcd\\catalog','/config/audiobook-cloud/account-12/abcd/catalog'])assert.equal(s.audiobookLogTitle({root_path}),'网盘音频入库');
 assert.equal(s.audiobookLogTitle({root_path:'D:\\有声书\\三体'}),'三体');assert.equal(s.audiobookLogTitle({root_path:'/media/audio/三体/'}),'三体');
 assert.equal(s.audiobookLogTitle({root_path:'/media/catalog'}),'catalog');assert.equal(s.audiobookLogTitle({root_path:'/media/audio',title:'书名'}),'书名');
 assert.equal(s.audiobookLogTitle({root_path:'/'}),'/');assert.equal(s.audiobookLogTitle(null),'-');
});
test('log change summary preserves real counts and never invents reuse',()=>{
 const s=panel();assert.equal(s.audiobookLogChanges({added_tracks:2,updated_tracks:1,renamed_tracks:3,unchanged_tracks:7,missing_tracks:4}),'新增 2 · 更新 1 · 改名 3 · 复用 7 · 缺失 4');
 assert.equal(s.audiobookLogChanges({added_tracks:0,unchanged_tracks:0}),'');assert.equal(s.audiobookLogChanges(null),'');assert.equal(s.audiobookLogProcessed({files_seen:1,books_seen:1}),'1 文件 · 1 本');
});
test('compact logs retain full path and errors, omit blank message column and single-page pager',()=>{
 const js=readSource(path.join(root,'web/assets/features/audiobook/panel.js'),'utf8');const start=js.indexOf('<article v-else-if="audiobookModule === \'logs\'"');const section=js.slice(start,js.indexOf('</article>',start));
 assert.match(section,/:title="item.path \|\| item.root_path"/);assert.match(section,/v-if="item.error \|\| item.message"/);assert.match(section,/v-if="audiobookLogTotalPages\(\) > 1"/);assert.match(section,/colspan="4"/);assert.doesNotMatch(section,/<th>消息<\/th>/);
 const css=readSource(path.join(root,'web/assets/features/audiobook/panel.css'),'utf8');assert.match(css,/\.audiobook-log-table \.audiobook-log-state \{ width: auto; justify-self: end;/);assert.match(css,/\.audiobook-log-message\.is-error/);
});

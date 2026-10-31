const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const root = path.resolve(__dirname, '../..');
const read = f => readSource(path.join(root, f), 'utf8');
function app() {
  let options;
  const context = vm.createContext({window:{location:{hostname:'127.0.0.1',pathname:'/dashboard',search:'',hash:''},localStorage:{getItem:()=>null},addEventListener(){},console},console,URLSearchParams,Set,navigator:{},document:{getElementById:()=>null},Vue:{createApp(v){options=v;return {config:{},mount:()=>({})};}}});
  for (const f of ['panel-utils.js','navigation.js','app.js']) vm.runInContext(read('web/assets/'+f), context);
  return options;
}
function rows(data) { const o=app(); return JSON.parse(JSON.stringify(o.computed.apiCallFunctionRows.call({dashboardStats:{api_calls:data}, get apiCallBreakdownRows(){ return o.computed.apiCallBreakdownRows.call(this); }}))); }

test('API breakdown groups endpoints into functional labels per account', () => {
  const got = rows({total:23,by_account_path:{A:{
    'POST https://uplb.115.com/3.0/resumeupload.php':3,
    'POST https://uplb.115.com/3.0/initupload.php?file=1':2,
    'GET https://webapi.115.com/files?cid&offset':4,
    'POST https://webapi.115.com/files/copy?upload=true':1,
  },B:{'GET https://webapi.115.com/files?cid':5}}});
  assert.deepEqual(got.map(x=>[x.account,x.label,x.count]), [['A','上传',5],['B','目录读取',5],['A','目录读取',4],['A','复制',1]]);
  assert.ok(got.every(x => !/https?:\/\//.test(x.label)));
});

test('query strings cannot change the function classification', () => {
  const got=rows({by_path:{
    'GET https://webapi.115.com/files?name=upload.mp3':2,
    'GET https://webapi.115.com/files/downfiles?pickcode=x':3,
    'POST https://webapi.115.com/rb/delete?name=upload':4,
    'GET https://unknown.example/anything':1,
  }});
  assert.deepEqual(got.map(x=>[x.label,x.count]), [['删除',4],['下载/播放',3],['目录读取',2],['其他请求',1]]);
});

test('invalid and zero counters are ignored without hiding by_path fallback', () => {
  const got=rows({by_account_path:{A:{'/files':0,'/files/copy':NaN}},by_path:{'GET https://webapi.115.com/files':2}});
  assert.deepEqual(got.map(x=>[x.label,x.count]), [['目录读取',2]]);
});

test('modal presents categories rather than raw endpoint fields', () => {
  const source=read('web/assets/ui/global-feedback.js');
  const o={template:source.slice(source.indexOf('template: `'))};
  assert.match(o.template,/按功能汇总/);
  assert.match(o.template,/item\.label/);
  const modal = o.template.slice(o.template.indexOf('api-breakdown-modal'), o.template.indexOf('restartConfirmVisible'));
  assert.match(modal,/api-breakdown-desktop/);
  assert.match(modal,/api-breakdown-mobile/);
  assert.match(modal,/item\.path/);
  assert.match(o.template,/aria-labelledby="api-breakdown-title"/);
});


test('known Cookie and OpenAPI operations receive honest functional categories', () => {
  const samples = {
    '上传':['POST https://proapi.115.com/open/upload/init','GET https://proapi.115.com/open/upload/get_token','POST https://proapi.115.com/open/upload/resume','GET https://proapi.115.com/app/uploadinfo','GET https://uplb.115.com/3.0/gettoken.php'],
    '下载/播放':['POST https://proapi.115.com/os_windows/2.0/ufile/downurl','POST https://proapi.115.com/android/2.0/ufile/download','POST https://proapi.115.com/open/ufile/downurl'],
    '目录读取':['GET https://proapi.115.com/open/ufile/files','GET https://proapi.115.com/android/files'],
    '事件增量':['GET https://proapi.115.com/ios/behavior/detail'],
    '账号信息':['GET https://webapi.115.com/files/index_info','GET https://proapi.115.com/open/user/info'],
    '文件信息':['GET https://proapi.115.com/open/folder/get_info','GET https://webapi.115.com/files/getid','GET https://webapi.115.com/category/get','POST https://webapi.115.com/files/file'],
    '新建目录':['POST https://webapi.115.com/files/add','POST https://proapi.115.com/open/folder/add'],
    '重命名':['POST https://webapi.115.com/files/batch_rename'],
    '文件属性修改':['POST https://proapi.115.com/open/ufile/update'],
    '复制':['POST https://proapi.115.com/open/ufile/copy'],
    '移动':['POST https://webapi.115.com/files/move'],
    '删除':['POST https://proapi.115.com/open/ufile/delete','POST https://proapi.115.com/android/rb/delete'],
    '回收站':['GET https://webapi.115.com/rb','POST https://webapi.115.com/rb/clean','GET https://proapi.115.com/open/rb/list','POST https://proapi.115.com/open/rb/del','POST https://proapi.115.com/open/rb/revert'],
    '分享转存':['POST https://webapi.115.com/share/receive'],
    '分享':['GET https://webapi.115.com/share/snap'],
    '离线下载':['POST https://clouddownload.115.com/lixianssp/?ac&ct'],
    '视频/字幕':['GET https://proapi.115.com/open/video/play','GET https://webapi.115.com/movies/subtitle'],
    '搜索':['GET https://proapi.115.com/open/ufile/search'],
    '登录/授权':['POST https://passportapi.115.com/app/1.0/web/1.0/login/qrcode'],
  };
  for (const [label,endpoints] of Object.entries(samples)) {
    for (const endpoint of endpoints) assert.equal(rows({by_path:{[endpoint]:1}})[0].label,label,endpoint);
  }
});

test('account-specific data is not double-counted against aggregate data', () => {
  const stats={total:10,by_path:{'/files':10},by_account_path:{A:{'/files':4},B:{'/files':6}}};
  assert.equal(rows(stats).reduce((n,row)=>n+row.count,0),10);
  assert.equal(stats.total,10);
  assert.equal(rows({}).length,0);
  assert.equal(rows({by_path:{'/files':-1,'/other':'invalid'}}).length,0);
});


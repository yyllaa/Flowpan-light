const { readSource } = require('../helpers/source');
const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),vm=require('node:vm');
const root=path.resolve(__dirname,'../..');
function fixture(){const window={},context={window,Uint8Array,URLSearchParams,setTimeout,Date,crypto:require('node:crypto').webcrypto};for(const file of ['panel-utils.js','features/files/uploads.js','features/files/panel.js'])vm.runInNewContext(readSource(path.join(root,'web/assets',file),'utf8'),context);const p=window.FlowpanFilesPanel,s={...p.data(),...p.methods};for(const [k,get]of Object.entries(p.computed))Object.defineProperty(s,k,{get:()=>get.call(s)});s.filesSyncPolling=()=>{};s.filesLoadStaged=async()=>{};return {upload:window.FlowpanFileUploads,s};}
function file(text='abcdefghijklmnopqrstuvwxyz'){const b=new Blob([text]);return {name:'音频.m4b',size:b.size,lastModified:12345,slice:(...args)=>b.slice(...args)};}
function receiver(f){let offset=0,received=[];const attempts=[],inits=[];return {attempts,inits,get offset(){return offset},get bytes(){return Buffer.concat(received)},receipt(){return {id:'test-receipt',size:f.size,offset,phase:offset===f.size?'staged':'receiving_file',chunk_size:8}},async request(url,options){if(options){inits.push(JSON.parse(options.body));}return {code:200,data:this.receipt()}},async send(url,bytes,checksum,progress){const start=Number(new URL(url,'http://fixture').searchParams.get('offset'));attempts.push(start);assert.equal(start,offset);assert.equal(checksum,fixture().upload.crc32(bytes));offset+=bytes.length;received.push(Buffer.from(bytes));progress(bytes.length);return this.receipt()}};}

test('CRC uses the standard vector; fingerprint reads only file edges',async()=>{const {upload}=fixture();assert.equal(upload.crc32(new TextEncoder().encode('123456789')),'cbf43926');let slices=[];const f={size:3*1024**3,slice(a,b){slices.push([a,b]);return new Blob(['edge'])}};assert.match(await upload.fingerprint(f),/^[0-9a-f]{8}$/);assert.deepEqual(slices,[[0,65536],[f.size-65536,undefined]]);});

test('reload resumes from durable offset and sends only missing bytes',async()=>{const {upload}=fixture(),f=file(),server=receiver(f);let first=true;
 const request=server.request.bind(server),send=server.send.bind(server);
 await assert.rejects(upload.stage({file:f,target:{parent:'987654321012345678',scope:'main-scope',account:'main'},request,wait:async()=>{},send:async(...args)=>{if(first){first=false;return send(...args)}throw Object.assign(Error('offline'),{retryable:true})}}),/offline/);
 assert.equal(server.offset,8);
 const result=await fixture().upload.stage({file:file(),target:{parent:'987654321012345678',scope:'main-scope',account:'main'},request,send,wait:async()=>{}});
 assert.equal(result.phase,'staged');assert.deepEqual(server.attempts,[0,8,16,24]);assert.equal(server.bytes.toString(),'abcdefghijklmnopqrstuvwxyz');
 assert.equal(server.inits[0].parent,'987654321012345678');assert.equal(server.inits[0].fingerprint,server.inits[1].fingerprint);
});

test('lost successful chunk response is checked without sending bytes twice',async()=>{const {upload}=fixture(),f=file(),server=receiver(f);let lost=true;
 await upload.stage({file:f,target:{parent:'0',scope:'scope'},request:server.request.bind(server),wait:async()=>{},send:async(...args)=>{const result=await server.send(...args);if(lost){lost=false;throw Object.assign(Error('response lost'),{retryable:true})}return result}});
 assert.deepEqual(server.attempts,[0,8,16,24]);assert.equal(server.bytes.toString(),'abcdefghijklmnopqrstuvwxyz');
});

test('network retries are bounded; invalid chunk response never commits a file',async()=>{const {upload}=fixture(),f=file(),server=receiver(f);let calls=0;
 await assert.rejects(upload.stage({file:f,target:{parent:'0',scope:'scope'},request:server.request.bind(server),wait:async()=>{},send:async()=>{calls++;throw Object.assign(Error('offline'),{retryable:true})}}),/offline/);assert.equal(calls,3);assert.equal(server.offset,0);
 await assert.rejects(upload.stage({file:f,target:{parent:'0',scope:'scope'},request:server.request.bind(server),send:async()=>({...server.receipt(),offset:25})}),/位置异常/);
});

test('failed staging keeps its File even after it receives a durable ID',async()=>{const {s}=fixture(),f=file();s.filesUploadQueue=[{file:f,name:f.name,phase:'等待上传',size:f.size,account:'main'}];let commits=0;
 s.filesStageUpload=async job=>{job.id='durable-id';throw Error('offline')};s.filesCommitUpload=async()=>commits++;
 await s.filesRunQueue();assert.equal(commits,0);assert.equal(s.filesUploadQueue[0].file,f);assert.equal(s.filesUploadQueue[0].phase,'未完成');
 s.filesStaged=[{id:'durable-id',phase:'receiving_file',resumable:true}];assert.equal(s.filesTasks.length,1);assert.equal(s.filesTasks[0].kind,'local');
});

test('resume reuses the original account and directory after navigation changes',async()=>{const {s}=fixture(),f=file();s.filesAccount='sub-now';s.filesScope='wrong-scope';s.filesCrumbs=[{id:'0'}];s.filesResumeTarget={id:'old-upload',account:'main',parent:'123',size:f.size,name:f.name};s.requestJSON=async url=>{assert.match(url,/account=main/);return {code:200,data:{scope:'original-scope',parent:'123',relative:'书籍/音频.m4b',batch:'original-batch'}}};
 s.filesStageUpload=async job=>{assert.equal(job.account,'main');assert.equal(job.parent,'123');assert.equal(job.scope,'original-scope');assert.equal(job.upload_id,'old-upload');assert.equal(job.relative,'书籍/音频.m4b');return{id:'old-upload'}};
 s.filesCommitUpload=async(id,action,account)=>{assert.equal(account,'main');assert.equal(id,'old-upload')};
 await s.filesQueueFiles({target:{files:[f],value:'chosen'}});assert.equal(s.filesUploadQueue[0].received,true);assert.equal(s.filesUploadQueue[0].file,null);
});

test('large browser files are handed to backend validation without the former 2 GiB refusal',async()=>{const {s}=fixture();s.filesUploadDestination={account:'main',parent:'0',scope:'scope'};s.filesStageUpload=async job=>{assert.equal(job.size,3*1024**3);return{id:'large'}};s.filesCommitUpload=async()=>({});await s.filesQueueFiles({target:{files:[{...file(),size:3*1024**3}],value:''}});assert.equal(s.filesUploadQueue[0].phase,'后台执行');});

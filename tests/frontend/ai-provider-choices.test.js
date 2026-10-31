const { readSource } = require('../helpers/source');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const root = path.resolve(__dirname, '../..');
function state() {
 let options;
 const window = {location:{hostname:'127.0.0.1',pathname:'/core',search:'',hash:''},localStorage:{getItem:()=>null},addEventListener(){},console};
 const context = vm.createContext({window,console,URL,URLSearchParams,Set,navigator:{},document:{getElementById:()=>null},Vue:{createApp(v){options=v;return {config:{},mount:()=>({})}}}});
 for (const f of ['panel-utils.js','navigation.js','app.js']) vm.runInContext(readSource(path.join(root,'web/assets',f),'utf8'),context);
 return Object.assign(options.data(),options.methods);
}
test('provider directory filters legacy backend choices and uses Chinese custom label',async()=>{
 const s=state();s.aiForm.provider='opencode';s.aiForm.openai_base_url='https://fixture.example/v1';s.aiForm.openai_model='keep-model';s.aiForm.openai_api_key='fixture-key';
 s.requestJSON=async()=>({data:{providers:['deepseek','openai','opencode','custom'].map(id=>({id,name:id}))}});
 await s.loadAIProviderDirectory();
 assert.deepEqual(Array.from(s.aiProviders,x=>x.id),['deepseek','custom']);
 assert.equal(s.aiProviders[1].name,'自定义 API');assert.equal(s.aiForm.provider,'custom');
 assert.equal(s.aiForm.openai_base_url,'https://fixture.example/v1');assert.equal(s.aiForm.openai_model,'keep-model');assert.equal(s.aiForm.openai_api_key,'fixture-key');
});
test('legacy primary and fallback connection settings survive as custom API',()=>{
 const s=state(),old={provider:'openai',base_url:'https://fixture.example/v1',model:'saved-model',api_key:'fixture-key',wire_api:'responses',use_proxy:true};
 const form=s.buildAIFormFromPayload({primary:old,fallbacks:[{...old,provider:'opencode'}]});
 assert.equal(form.provider,'custom');assert.equal(form.primary.provider,'custom');assert.equal(form.fallbacks[0].provider,'custom');
 for(const row of [form.primary,form.fallbacks[0]]) for(const field of ['base_url','model','api_key','wire_api','use_proxy']) assert.equal(row[field],old[field]);
});
test('only official DeepSeek hosts infer DeepSeek; all other hosts use custom API',()=>{
 const s=state();
 for(const [url,want] of [['https://api.deepseek.com/v1','deepseek'],['https://opencode.ai/zen/v1','custom'],['http://127.0.0.1:11434/v1','custom'],['https://deepseek.example/v1','custom'],['','']]) assert.equal(s.inferAIProviderFromBaseURL(url),want);
});

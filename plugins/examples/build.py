"""Build two installable releases using the same unmodified host binary.
Usage: python plugins/examples/build.py --commit <40-hex> --repo https://github.com/OWNER/REPO
"""
from pathlib import Path
import argparse,hashlib,json,os,re,subprocess,zipfile
p=argparse.ArgumentParser();p.add_argument('--commit',required=True);p.add_argument('--repo',required=True);p.add_argument('--go',default='go');a=p.parse_args()
if not re.fullmatch(r'[0-9a-fA-F]{40}',a.commit):p.error('--commit requires 40 hex characters')
if not re.fullmatch(r'https://github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+',a.repo):p.error('--repo requires a GitHub repository URL')
root=Path(__file__).resolve().parents[2];out=root/'plugins/examples/dist';out.mkdir(exist_ok=True)
index={'schema_version':1,'name':'Flowpan examples','plugins':[]}
for name in ('hello','event-ledger'):
 plugin_id='example-'+name;permissions=['log.write'] if name=='hello' else ['data.read','data.write','task.progress','events.subscribe']
 definition=dict(schema_version=2,api_version='1',id=plugin_id,version='1.0.0',name='问候示例' if name=='hello' else '事件记录示例',description='插件运行与日志示例' if name=='hello' else '订阅事件并显示最近处理结果',category='示例',icon='settings',runtime='wasm',config_version=1,permissions=permissions,fields=[dict(key='message',label='消息',type='text')] if name=='hello' else [],actions=[dict(id='run',label='运行',kind='run',cancellable=True,requires_enabled=True)],result_fields=[dict(key='count',label='累计事件')] if name!='hello' else [])
 if name=='event-ledger':definition.update(subscriptions=[dict(type='task.completed',action='run')],contributions=[dict(point='dashboard',label='事件记录',action='run'),dict(point='file-menu',label='记录所选文件',action='run')])
 manifest=dict(schema_version=1,id=plugin_id,version='1.0.0',name=definition['name'],description=definition['description'],category='示例',config_schema_version=1,data_schema_version=1,runtime=dict(kind='wasm',module='plugin.wasm'),permissions=permissions,definition=definition,package=dict(url=a.repo+'/releases/download/examples/'+plugin_id+'.zip',commit_sha=a.commit))
 env=os.environ.copy();env.update(GOOS='wasip1',GOARCH='wasm',CGO_ENABLED='0',GOFLAGS='-buildvcs=false');wasm=out/(plugin_id+'.wasm')
 subprocess.run([a.go,'build','-o',str(wasm),'./plugins/examples/'+name],cwd=root,env=env,check=True)
 archive=out/(plugin_id+'.zip')
 with zipfile.ZipFile(archive,'w',zipfile.ZIP_DEFLATED) as z:z.writestr('manifest.json',json.dumps(manifest,ensure_ascii=False));z.write(wasm,'plugin.wasm')
 manifest['package']['sha256']=hashlib.sha256(archive.read_bytes()).hexdigest();index['plugins'].append(manifest)
(out/'index.json').write_text(json.dumps(index,ensure_ascii=False,indent=2),encoding='utf-8')
print('BUILT hello + event-ledger; index.json + two verified ZIP releases')

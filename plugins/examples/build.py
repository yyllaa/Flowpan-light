"""Build two candidates against the pinned host; publish after workflow verification.
Usage: python plugins/examples/build.py --commit <40-hex> --repo https://github.com/OWNER/REPO
"""
from pathlib import Path
import argparse,json,os,re,shutil,sys,tempfile
p=argparse.ArgumentParser();p.add_argument('--commit',required=True);p.add_argument('--repo',required=True);p.add_argument('--go',default=os.environ.get('FLOWPAN_GO','go'));a,options=p.parse_known_args()
if not re.fullmatch(r'[0-9a-fA-F]{40}',a.commit):p.error('--commit requires 40 hex characters')
if not re.fullmatch(r'https://github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+',a.repo):p.error('--repo requires a GitHub repository URL')
root=Path(__file__).resolve().parents[2];out=root/'plugins/examples/dist';out.mkdir(exist_ok=True)
sys.path.insert(0,str(root/'tools'))
import plugin_release as release
base=release.baseline()
for name in ('hello','event-ledger'):
 plugin_id='example-'+name;permissions=['log.write'] if name=='hello' else ['data.read','data.write','task.progress','events.subscribe']
 definition=dict(schema_version=2,api_version='1',id=plugin_id,version='1.0.0',name='问候示例' if name=='hello' else '事件记录示例',description='插件运行与日志示例' if name=='hello' else '订阅事件并显示最近处理结果',category='示例',icon='settings',runtime='wasm',config_version=1,permissions=permissions,fields=[dict(key='message',label='消息',type='text')] if name=='hello' else [],actions=[dict(id='run',label='运行',kind='run',cancellable=True,requires_enabled=True)],result_fields=[dict(key='count',label='累计事件')] if name!='hello' else [])
 if name=='event-ledger':definition.update(subscriptions=[dict(type='task.completed',action='run')],contributions=[dict(point='dashboard',label='事件记录',action='run'),dict(point='file-menu',label='记录所选文件',action='run')])
 manifest=dict(schema_version=1,id=plugin_id,version='1.0.0',name=definition['name'],description=definition['description'],category='示例',config_schema_version=1,data_schema_version=1,runtime=dict(kind='wasm',module='plugin.wasm'),permissions=permissions,definition=definition,package=dict(local=True))
 manifest['requires']=dict(api_version=base['capabilities']['contract']['api_version'],features=release.required_features(manifest),tools=release.source_report(root/'plugins/examples'/name,go=a.go)['tools'])
 manifest['release']=dict(title=plugin_id+' 1.0.0',notes=definition['description'])
 # Keep sources inside the root Go module; only the candidate escapes staging.
 with tempfile.TemporaryDirectory(prefix='candidate-source-',dir=out) as temp:
  stage=Path(temp)
  shutil.copy2(root/'plugins/examples'/name/'main.go',stage/'main.go')
  release.write_json(stage/'manifest.json',manifest)
  release.main(['build','--plugin',str(stage),'--out',str(out/(plugin_id+'.zip')),'--go',a.go,*options])
print('BUILT hello + event-ledger candidates; runtime_verified=false; verify before catalog publication')

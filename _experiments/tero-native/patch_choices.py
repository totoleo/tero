"""Standalone encoder changes and complete review alternatives for the offline simulator."""
from hashlib import sha256
from pathlib import Path
import json,shutil,subprocess
from summary import need

lab=Path(__file__).resolve().parent
patches={'width':['append-width'],'deep':['append-width','append-wrappers'],'payload':['list-payload']}
labels={'width':'按外层长度预测容量','deep':'按首个分叉预测容量','payload':'共用列表写入函数'}
patches['empty']=['empty-append']
labels['empty']='仅对零容量追加预测长度'
patches['adaptive']=['append-adaptive']
labels['adaptive']='零容量追加，连续八次明显用不满后降低容量'
encoder_only=frozenset(patches)
review={
    'ready':['review-ready'],
    'guarded':['review-ready','performance-guarded'],
    'counted':['review-ready','performance-counted'],
    'combined':['review-ready','performance-guarded','empty-append'],
}
labels.update(ready='五项存储修复',guarded='修复和按包长回收',counted='修复和按行数回收',
              combined='修复、按包长回收和零容量追加')
patches.update(review)
hint_keys=('width','deep','empty','adaptive','combined')
versions={key:(key,'append'+key.title()) for key in patches}

def ids(key):
    data='review-builds' if key in review else {'empty':'empty-head','adaptive':'decay-head'}.get(key,'encoder-patches')
    manifest=json.loads((lab/(data+'.json')).read_text())
    base=json.loads((lab/'guard-proof.json').read_text())['release8']
    need(manifest['base']==base['commit'],'expected PR #8')
    for name in patches[key]:
        need(sha256((lab/(name+'.patch')).read_bytes()).hexdigest()==manifest['diffs'][name],name)
    return base,manifest['sources'][key if key in review else patches[key][-1]]

def install(folder,key):
    ids(key)
    child=folder/key
    shutil.copytree(folder/'release8',child)
    for name in patches[key]:
        # The simulator already supplies its copy of the benchmark files.
        args=['--include=internal/jit/codec/*'] if key in review else []
        subprocess.run(['git','apply','--whitespace=error',*args,lab/(name+'.patch')],cwd=child,check=True)

def verify(key,heads,identities):
    base,candidate=ids(key)
    need(heads['PR8']==base['commit'] and heads[key]==candidate['tree'],'candidate tree')
    for alias,record in identities.items():
        before=alias in ('release8','append8')
        source='release8' if before else key
        need(alias in ('release8','append8',*versions[key]) and record['snapshot']==source and
             record['library']==(base if before else candidate)['library'],(alias,'candidate sources'))

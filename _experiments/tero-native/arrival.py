"""Sensitivity of append gains to message order with the actual reviewed changes applied together."""
import argparse,json,os,shutil,subprocess
from pathlib import Path
from summary import need,read,write
from run import COST
import cold_append,patch_choices,row_permutation,seed_rates

lab=Path(__file__).resolve().parent
versions=['append8','emptyOnly','combined']
groups=('Plan10','PlanWide','NestedVar','NestedWide')
seeds=[1704011,1711903,1737001,1758629,1764953,1783703,1800329,1817297,1835009,1851601,1870403,1891013]
modes=row_permutation.modes
profiles=[g+m.title() for g in groups for m in modes]
ops=['Encode','Reuse','ReuseEdit']
settings=dict(scale=4,tail=0)

def config():
    cfg=cold_append.capacity.config()
    base=cfg['profiles']['Plan10']
    for g in groups:
        for mode in modes:
            p=dict(base,row_order=mode)
            if g.endswith('Wide'):p['geometry']='wide'
            if g.startswith('Nested'):p['weights']={'Nested10':100}
            key=g+mode.title()
            cfg['profiles'][key]=p
            COST[key]=COST['Nested' if g.startswith('Nested') else 'Plus20']
    return cfg

def prepare(root):
    from snapshot import files,digest
    from harness import inputs
    ident=cold_append.prepare(root,'empty')
    # Install library changes only. Each version runs the same append harness.
    patch_choices.install(root,'combined')
    import buffers
    buffers.patch(root/'combined',0,True)
    proof={}
    for name in versions:
        dest=root/name
        row_permutation.install(dest)
        tree=files(dest)
        code={k:v for k,v in tree.items() if not k.startswith(('tests/','docs/'))}
        proof[name]=dict(complete=digest(tree),library=digest(code),harness=digest(inputs(tree)))
        if name!='combined':need(proof[name]['library']==ident[name]['library'],name)
    verify_sources(proof)
    return proof

def verify_sources(spec):
    base,empty=patch_choices.ids('empty')
    combo=patch_choices.ids('combined')[1]
    for name,expected in zip(versions,(base,empty,combo)):
        need(spec[name]['library']==expected['library'],name)
    need(len({x['harness'] for x in spec.values()})==1 and set(spec)==set(versions),'workload')

def inspect(root,folder,plan):
    cmd=['go','test','-mod=readonly','-count=1','-gcflags=all=-d=checkptr=2','-v',
         '-run','^Test(EmptyHint|ReuseRejectedStringRows|ReuseLeafRowsAlias|ReuseRowsRetireShrunkTables)','./internal/jit/codec']
    with (folder/'combined-checkptr.log').open('w') as f:
        p=subprocess.run(cmd,cwd=root/'combined',stdout=f,stderr=subprocess.STDOUT)
    if p.returncode:raise RuntimeError((folder/'combined-checkptr.log').read_text()[-1024:])

def validate(root,folder,plan):
    for name in versions:
        log=root/(name+'-check.log')
        verify_build(log)
        shutil.copyfile(log,folder/(name+'-build.log'))

def verify_build(path):
    cold_append.empty_review.summary(path,('SyntheticRowPermutation','SyntheticOutputBuffers','APIContract_AppendObjectApacheRead'))

def match_order(data,p):
    flows=row_permutation.verify(p,data)
    tree={(r['profile'],r['seed']):r for r in flows}
    need(len(tree)==len(flows)==len(data)*len(next(iter(data.values()))),'one flow per input')
    for group in groups[:1] if p['smoke'] else groups:
        for seed in seeds[:1] if p['smoke'] else seeds:
            a,b,c=[tree[group+mode.title(),seed] for mode in modes]
            for key in ('original','other','members','nested'):
                need(a[key]==b[key]==c[key],(group,seed,key))
            need((a['larger'],a['smaller'],a['equal'])==(b['smaller'],b['larger'],b['equal']),'cyclic reversal')
            need(a['nested']==(160 if group.startswith('Plan') else 1600),'row count')
            need(len({x['ordered'] for x in (a,b,c)})==3 and a['ordered']==a['original'],'expected 3 distinct orders')
            def metadata(r):
                info=data[r['profile']][seed][0]['info']
                return {k:v for k,v in info.items() if k not in ('Flows','Digests')}
            need(metadata(a)==metadata(b)==metadata(c),(group,seed,'work changed'))
    return flows

def calculate(folder):
    p,data=read(folder)
    need(p['versions'].split(',')==versions and p['ops']==ops and p['config']==config() and p['workers']==1,folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==profiles and p['rounds']==6 and list(map(int,p['seeds'].split(',')))==seeds and
             all(p[k]==v for k,v in settings.items()),folder)
    spec=json.loads((folder/'builds.json').read_text())
    verify_sources(spec['sources'])
    cold_append.empty_review.summary(folder/'combined-checkptr.log',
        ('EmptyHintBoundaries','EmptyHintOutput','EmptyHintConcurrent','ReuseRejectedStringRows',
         'ReuseLeafRowsAlias','ReuseRowsRetireShrunkTables'))
    for name in versions:verify_build(folder/(name+'-build.log'))
    flows=match_order(data,p)
    return dict(seed_rates.calculate(p,data,not p['smoke']),ordering=flows)

if __name__=='__main__':
    from guard_parts import bench
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out',type=Path)
    parser.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    parser.add_argument('--smoke',action='store_true')
    parser.add_argument('--resume',action='store_true')
    parser.add_argument('--check-only',action='store_true')
    a=parser.parse_args()
    need(a.cpu in os.sched_getaffinity(0),'CPU')
    if not a.check_only:
        bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,shapes=profiles,seeds=seeds,ops=ops,
              config=config,prepare=prepare,inspect=inspect,on_ready=validate,smoke_count=3,**settings)
    for name,rows in calculate(a.out).items():
        write(a.out/(name+'.csv'),rows)
        print('PASS',name,len(rows))

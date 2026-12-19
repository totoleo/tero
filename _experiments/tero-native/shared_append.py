"""Measure shared size hints under two concurrent request streams. No tracing in the timed path."""
from pathlib import Path
import argparse,json,os,shutil,subprocess
import arrival,holdout,patch_choices,schema_views,row_permutation,seed_rates
from summary import read,write,need
from run import COST,OPS
from encoder_review import summary as check_tests

lab=Path(__file__).resolve().parent
versions=arrival.versions
modes=('empty','hot')
toolchains={'go126':'go version go1.26.12 linux/amd64','go127':'go version go1.27.5 linux/amd64'}
# First trace uses the explicit seed. The second worker adds 104729, as in TestSyntheticLab.
seeds=[2255981,2297057,2334763,2373587,2411441,2453279,2491957,2537417,2579633,2616517,2655119,2698001]
profiles=['Service10','Service0','Service20Wide','TenRPCWide']
nested=dict(zip(profiles,[160,0,320,1600]))
percentages=dict(zip(profiles,[(51,28,11,10),(60,30,10,0),(48,24,8,20),(0,0,0,100)]))
ops=list(OPS)
settings={'scale':4,'tail':0,'workers':2}

def config():
    c=holdout.config()
    base=c['profiles']['Plan10']
    need(c['batch']==1600 and base['keys']=='mixed' and base['evolve']==10 and base['burst']==8,base)
    for name,parts in percentages.items():
        weights={k:v for k,v in zip(('Gateway','Feed','Batch','Nested10'),parts) if v}
        if name=='TenRPCWide':weights={'Ten':100}
        c['profiles'][name]=dict(base,weights=weights,view='rpc',row_order='shuffle',
                                geometry='wide' if name.endswith('Wide') else 'varied')
        COST[name]=COST['Ten' if name=='TenRPCWide' else 'Plus20']
    return c

def prepare(root,mode):
    from snapshot import files,digest
    from harness import inputs
    import buffers,append_lab
    holdout.restore(root,lab/'row-guard.patch')
    for candidate in ('empty','combined'):patch_choices.install(root,candidate)
    (root/'empty').rename(root/'emptyOnly')
    shutil.copytree(root/'release8',root/'append8')
    proof={}
    for name in versions:
        dest=root/name
        schema_views.install(dest)
        row_permutation.install(dest)
        if mode=='empty':buffers.patch(dest,0,True)
        else:append_lab.patch(dest)
        tree=files(dest)
        codec={k:v for k,v in tree.items() if not k.startswith(('docs/','tests/'))}
        proof[name]=dict(complete=digest(tree),library=digest(codec),harness=digest(inputs(tree)))
    arrival.verify_sources(proof)
    return proof

def check_build(log,mode):
    check_tests(log,('APIContract_Backend','APIContract_AppendObjectApacheRead','SyntheticRowPermutation'))
    need(('--- PASS: TestSyntheticOutputBuffers ' in log.read_text())==(mode=='empty'),log)

def validate(root,folder,mode):
    for name in versions:
        log=root/(name+'-check.log')
        check_build(log,mode)
        shutil.copyfile(log,folder/(name+'-build.log'))

def inspect(root,folder,p,mode,tool):
    options=dict(buffer=mode,compiler=tool)
    f=folder/'runner.json'
    if f.exists():need(json.loads(f.read_text())==options,'runner drift')
    f.write_text(json.dumps(options)+'\n')
    arrival.inspect(root,folder,p)

def calculate(folder,mode,tool):
    p,data=read(folder)
    need(p['config']==config() and p['versions'].split(',')==versions and p['ops']==ops and
         p['workers']==2 and len(set(p['cpu'].split(',')))==2 and not p['tail'],folder)
    need(json.loads((folder/'runner.json').read_text())==dict(buffer=mode,compiler=tool),folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==profiles and p['rounds']==6 and list(map(int,p['seeds'].split(',')))==seeds and
             all(p[k]==v for k,v in settings.items()),folder)
    spec=json.loads((folder/'builds.json').read_text())
    need(spec['compiler']==toolchains[tool],spec['compiler'])
    arrival.verify_sources(spec['sources'])
    check_tests(folder/'combined-checkptr.log',('EmptyHintBoundaries','EmptyHintOutput','EmptyHintConcurrent',
                'ReuseRejectedStringRows','ReuseLeafRowsAlias','ReuseRowsRetireShrunkTables'))
    for name in versions:check_build(folder/(name+'-build.log'),mode)
    flows=row_permutation.verify(p,data)
    for r in flows:
        n=nested[r['profile']]
        need(r['nested']==n and r['mode']=='shuffle',r)
        if n>0:need(r['original']!=r['ordered'],r)
    for profile,group in data.items():
        for seed,(meta,obs,_) in group.items():
            info=meta['info']
            need(info['Count']==3200 and info['Evolved']==320 and len(set(info['Digests']))==2,(profile,seed))
            counts=[info['ByType'].get(k,[0])[0] for k in row_permutation.kinds]
            n=2*nested[profile]
            expected=[0,0,n] if profile=='TenRPCWide' else [n//2,3*n//10,n//5]
            need(counts==expected,(profile,seed,counts))
            need(all(r['n']%3200==0 for r in obs.values()),'complete worker batches')
    return dict(seed_rates.calculate(p,data,not p['smoke']),ordering=flows)

def match(root):
    ref=None
    harnesses={}
    need(len(set(seeds+[s+104729 for s in seeds]))==24,'separate workers')
    for tool in toolchains:
        for mode in modes:
            folder=root/(tool+'-'+mode)
            p,data=read(folder)
            spec=json.loads((folder/'builds.json').read_text())
            need(not p['smoke'] and spec['compiler']==toolchains[tool],folder)
            incoming={k:[data[k][s][0] for s in seeds] for k in profiles}
            harness=spec['sources']['combined']['harness']
            need(harnesses.setdefault(mode,harness)==harness,'workload drift')
            sig=p,incoming,[spec['sources'][k]['library'] for k in versions]
            if ref is None:ref=sig
            else:need(ref==sig,'mismatched workloads')
    need(len(set(harnesses.values()))==2,'two writer modes')
    return len(profiles)*len(seeds)*2

if __name__=='__main__':
    from guard_parts import bench
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument('out',type=Path)
    ap.add_argument('--mode',choices=modes,required=True)
    ap.add_argument('--tool',choices=toolchains,required=True)
    ap.add_argument('--cpu',default='1,2')
    ap.add_argument('--smoke',action='store_true')
    ap.add_argument('--resume',action='store_true')
    ap.add_argument('--check-only',action='store_true')
    a=ap.parse_args()
    if not a.check_only:
        cpus=list(map(int,a.cpu.split(',')))
        need(len(cpus)==len(set(cpus))==2 and set(cpus)<=os.sched_getaffinity(0),'two available CPUs')
        need(subprocess.check_output(['go','version'],text=True).strip()==toolchains[a.tool],'compiler')
        bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,shapes=profiles,seeds=seeds,ops=ops,
              config=config,prepare=lambda root:prepare(root,a.mode),inspect=lambda root,folder,plan:inspect(root,folder,plan,a.mode,a.tool),
              on_ready=lambda root,folder,plan:validate(root,folder,a.mode),smoke_count=len(profiles),**settings)
    for sheet,values in calculate(a.out,a.mode,a.tool).items():
        write(a.out/(sheet+'.csv'),values)
        print('PASS',sheet,len(values))

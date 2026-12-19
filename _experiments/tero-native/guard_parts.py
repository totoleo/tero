"""Separate skipping recovery from direct allocation after a missing leaf row."""
from hashlib import sha256
from pathlib import Path
from statistics import median
from types import SimpleNamespace
import argparse,json,os,shutil,subprocess,sys,tempfile,time
import holdout
from summary import need,write,tables,read,interval

lab=Path(__file__).resolve().parent
versions=['accepted','shrinkOnly','missOnly','revised']
shapes=['OneI32Varied','OneI32Wide','OneI32','OneI32Even','Plus20Varied','Plus20Wide','GroupsWide']
seeds=[21929,24001,26017,28447]
def split(d):
    from harness import inputs
    from snapshot import files,digest
    proof=holdout.restore(d,lab/'row-guard.patch')
    module='internal/jit/codec/dec_runtime.go'
    for name,src,other in [('shrinkOnly','revised','accepted'),('missOnly','accepted','revised')]:
        shutil.copytree(d/src,d/name)
        shutil.copyfile(d/other/module,d/name/module)
        tree=files(d/name)
        expected=files(d/src)
        expected[module]=(d/other/module).read_bytes()
        need(tree==expected,name)
        code={k:v for k,v in tree.items() if not k.startswith(('docs/','tests/'))}
        proof[name]=dict(complete=digest(tree),library=digest(code),harness=digest(inputs(tree)))
    need(len({r['harness'] for r in proof.values()})==1,'test harness')
    need(len({r['library'] for r in proof.values()})==5,'library variants')
    return proof

def effects(out):
    plan,obs=read(out)
    need(plan['versions'].split(',')==versions and plan['config']==holdout.config(),out)
    if not plan.get('smoke'):
        need(plan['profiles'].split(',')==shapes and plan['rounds']==6 and plan['scale']==6 and
             plan['seeds']==','.join(map(str,seeds)),out)
    effects=[]
    for p,cohorts in obs.items():
        for op in plan['ops']:
            for label,pairs in [('shrink',[(0,1),(2,3)]),('fresh',[(0,2),(1,3)])]:
                gains=[]
                diffs=[]
                for m,times,_ in cohorts.values():
                    for r in range(plan['rounds']):
                        work=[times[v,op,r] for v in versions]
                        def factor(k):
                            x,y=(work[i][k]/work[j][k] for i,j in pairs)
                            return (x*y)**.5
                        gains.append(factor('wall'))
                        diffs.append(sum(work[j]['bytes']/work[j]['n']-work[i]['bytes']/work[i]['n'] for i,j in pairs)/2)
                low,high=interval(gains)
                effects.append(dict(profile=p,op=op,change=label,windows=len(gains),gain=median(gains),
                                  low=low,high=high,wins=sum(v>1 for v in gains),delta_alloc_B=median(diffs)))
    return effects

def bench(folder,cpu,smoke,resume,*,versions=versions,shapes=shapes,seeds=seeds,
          config=holdout.config,prepare=split,inspect=None,smoke_count=1,scale=6,ops=None,tail=0,shared=None,on_ready=None,workers=1):
    from run import execute
    from compress_records import compress
    for k in ('GOFLAGS','TERO_MIX_CONFIG','TERO_MIX_PROFILES','TERO_MIX_SEED','TERO_SIMLAB','TERO_SIM_WORKERS','GOMEMLIMIT'):
        os.environ.pop(k,None)
    os.environ.update(GOTOOLCHAIN='local',FRUGAL_CONTRACT_BACKEND='jit',FRUGAL_NO_JIT='0')
    profiles=shapes[:smoke_count] if smoke else shapes
    sequence=seeds[:1] if smoke else seeds
    plan=dict(cpu=str(cpu),workers=workers,seeds=','.join(map(str,sequence)),rounds=2 if smoke else 6,
              scale=.2 if smoke else scale,tail=0 if smoke else tail,rpc=False,smoke=smoke,profiles=','.join(profiles),
              ops=ops or ['Reuse','ReuseEdit'],versions=','.join(versions),config=config())
    if not resume:
        folder.mkdir(parents=True,exist_ok=False)
        (folder/'plan.json').write_text(json.dumps(plan,indent=2)+'\n')
    else:
        need(plan==json.loads((folder/'plan.json').read_text()) and not (folder/'gains.csv').exists(),folder)
    with tempfile.TemporaryDirectory() as temp:
        os.environ['D']=temp
        from create import d,build
        trees=prepare(d)
        spec=dict(sources=trees,compiler=subprocess.check_output(['go','version'],text=True).strip())
        dst=folder/'builds.json'
        if dst.exists():need(spec==json.loads(dst.read_text()),'source drift')
        dst.write_text(json.dumps(spec,indent=2)+'\n')
        if inspect is not None:inspect(d,folder,plan)
        (d/'bin').mkdir()
        for name in versions:
            with (folder/(name+'-unit.log')).open('w') as output:
                cmd=['go','test','-mod=readonly','-v','-count=1','-run','^Test(Reus|MapList)','./internal/jit/codec']
                subprocess.run(cmd,cwd=d/name,stdout=output,stderr=subprocess.STDOUT,check=True)
            if shared and name in shared:
                need(trees[name]==trees[shared[name]],'binary alias')
                os.link(d/'bin'/(shared[name]+'.test'),d/'bin'/(name+'.test'))
            else:
                build(name)
        cfg=d/'mix.json'
        cfg.write_text(json.dumps(plan['config'])+'\n')
        os.environ['TERO_MIX_CONFIG']=str(cfg)
        if on_ready:on_ready(d,folder,plan)
        for idx,seed in enumerate(sequence):
            start=idx%len(profiles)
            order=profiles[start:]+profiles[:start]
            if idx%2:order.reverse()
            for prof in order:
                out=folder/f'{prof}-{seed}.jsonl'
                if out.is_file() or Path(str(out)+'.gz').is_file():continue
                part=out.with_suffix('.part')
                if part.exists():part.rename(out.with_suffix('.interrupted-'+str(time.time_ns())))
                print('start',seed,prof,flush=True)
                with part.open('x') as fd:execute(SimpleNamespace(root=d,**plan),prof,seed,idx,versions,fd)
                part.rename(out)
    for name,rows in tables(*read(folder)).items():write(folder/(name+'.csv'),rows)
    if inspect is None:write(folder/'effects.csv',effects(folder))
    compress(folder)
    print('PASS',len(versions),'versions and equal timed inputs',flush=True)

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--smoke',action='store_true')
    p.add_argument('--resume',action='store_true')
    p.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    a=p.parse_args()
    if a.cpu not in os.sched_getaffinity(0):p.error('invalid CPU')
    bench(a.out.resolve(),a.cpu,a.smoke,a.resume)

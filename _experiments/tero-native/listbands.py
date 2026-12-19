"""Measure size-based routing for just one common Go type and compare it with blanket policies."""
from pathlib import Path
from hashlib import sha256
from types import SimpleNamespace
from statistics import median
import argparse,json,os,subprocess,sys,shutil,tempfile,time
import holdout,slots
from summary import need,read,write,tables
lab=Path(__file__).resolve().parent
aliases=['oneTarget','twoLists','twoEach','sixEach']
profiles=['Fleet','Plus20Even','Plan10','Plus20Wide','Plus20Drift','Plus20','Feed','Long']
seeds=[29203,30971,32183,34457]

def prepare(root):
    from snapshot import files,digest
    from rightsize import sub
    spec=holdout.restore(root,lab/'row-guard.patch')
    target=root/'revised'
    slots.patch(target)
    p=target/'tests/synthetic_target_bands_test.go'
    s=p.read_text()
    s=s[:s.index('var useBands')]+(lab/'extra/target_picker.go.txt').read_text()+'\n'+s[s.index('func bandFor'):]
    s=sub(s,'ix := bandFor(len(f.wire))','ix := chooseIndex(len(f.wire), r.v)')
    s=sub(s,'ix = bandFor(len(f.wire))','ix = chooseIndex(len(f.wire),v)')
    s=sub(s,'2389, 5741, 8389',', '.join(map(str,seeds[:3])))
    s=sub(s,'w := simNewWorker(tr, "ReuseEdit")','listChanges(name,seed,tr)\n            w := simNewWorker(tr, "ReuseEdit")')
    p.write_text(s)
    subprocess.run(['gofmt','-w',p],check=True)
    tree=files(target)
    lib=digest({k:v for k,v in tree.items() if not k.startswith(('tests/','docs/'))})
    need(lib==spec['revised']['library'],'library changed')
    return dict(source=digest(tree),library=lib)

def summarize(folder):
    p,data=read(folder)
    need(p['versions'].split(',')==aliases and p['ops']==['Reuse','ReuseEdit'],'list study variants')
    if not p['smoke']:
        need(p['profiles'].split(',')==profiles and p['seeds']==','.join(map(str,seeds)) and
             p['scale']==6 and p['rounds']==6 and p['tail']==0,p)
    builds=json.loads((folder/'builds.json').read_text())
    proof=json.loads((lab/'guard-proof.json').read_text())
    need(builds['library']==proof['revised']['library'] and len(set(builds['binaries'].values()))==1 and
         set(builds['binaries'])==set(aliases),builds)
    records={}
    traces={}
    for alias in aliases:
        lines=(folder/(alias+'.log')).read_text().splitlines()
        for name in ['TestAPIContract_Backend','TestTargetBands']:
            need(any(x.startswith('--- PASS: '+name+' ') for x in lines),alias)
        for r in lines:
            if r.startswith('BANDS '):
                _,k,seed,flag,dec,num,memory,dig=r.split()
                key=(k,int(seed),alias)
                need(key not in records and k in data and int(seed) in seeds[:3],key)
                need(flag==str(alias!=aliases[0]).lower(),alias)
                if int(seed) in data[k]:need(dig==data[k][int(seed)][0]['info']['Digests'][0],key)
                dec,num=int(dec),int(num)
                need(0<dec<=num<=dict(oneTarget=dec,twoLists=dec+1,twoEach=2*dec,sixEach=6*dec)[alias],r)
                records[key]=(dec,num,int(memory),dig)
            if r.startswith('HISTORY '):
                _,k,seed,*values=r.split()
                key=(k,int(seed))
                need(len(values)==7 and traces.setdefault(key,list(map(int,values)))==list(map(int,values)),r)
    need(len(records)==len(data)*3*4 and len(traces)==len(data)*3,'history counts')
    summary=[]
    for k in data:
        def aggregate(j,fn=sum):return fn(traces[k,s][j] for s in seeds[:3])
        if k=='Long':need(not aggregate(2) and not aggregate(0),'fixed long negative control')
        for s in seeds[:3]:
            need(len({(records[k,s,v][0],records[k,s,v][3]) for v in aliases})==1,(k,s))
            if s in data[k]:
                types=data[k][s][0]['info']['ByType']
                for j,n in enumerate([8,64]):
                    need(types.get('ListOfPtrStructs_'+str(n),[0])[0]==traces[k,s][j],k)
        for alias in aliases:
            seen=[records[k,s,alias] for s in seeds[:3]]
            summary.append(dict(profile=k,mode=alias,short=aggregate(0),long=aggregate(1),switches=aggregate(2),
                             largest_short=aggregate(3,max),smallest_long=aggregate(4,min),
                             over=aggregate(5),under=aggregate(6),decoders=median(r[0] for r in seen),
                             targets=median(r[1] for r in seen),live_B=median(r[2] for r in seen),
                             min_B=min(r[2] for r in seen),max_B=max(r[2] for r in seen)))
    return summary

def bench(out,core,smoke,resume):
    from run import execute,COST
    from compress_records import compress
    for k in ('GOFLAGS','TERO_MIX_CONFIG','TERO_MIX_PROFILES','TERO_MIX_SEED','TERO_SIMLAB','TERO_SIM_WORKERS','GOMEMLIMIT'):
        os.environ.pop(k,None)
    os.environ.update(GOTOOLCHAIN='local',FRUGAL_CONTRACT_BACKEND='jit',FRUGAL_NO_JIT='0')
    cfg=holdout.config()
    baseline=json.loads((lab/'bench/binding.json').read_text())
    for k in ('Feed','Long'):cfg['profiles'][k]=baseline['profiles'][k]
    for k in ('Plan10','Plus20Drift'):COST[k]=COST['Plus20']
    active=profiles[:1] if smoke else profiles
    nums=seeds[:1] if smoke else seeds
    plan=dict(cpu=str(core),workers=1,seeds=','.join(map(str,nums)),versions=','.join(aliases),
             profiles=','.join(active),config=cfg,ops=['Reuse','ReuseEdit'],rounds=2 if smoke else 6,
             scale=.2 if smoke else 6,rpc=False,tail=0,smoke=smoke)
    if not resume:
        out.mkdir(parents=True,exist_ok=False)
        (out/'plan.json').write_text(json.dumps(plan,indent=2)+'\n')
    else:need(not (out/'gains.csv').exists() and plan==json.loads((out/'plan.json').read_text()),'resume plan')
    with tempfile.TemporaryDirectory() as tmp:
        os.environ['D']=tmp
        from create import build,d
        spec=prepare(d)
        spec['toolchain']=subprocess.check_output(['go','version'],text=True).strip()
        spec['binaries']={}
        (d/'bin').mkdir()
        build('revised')
        path=d/'mix.json'
        path.write_text(json.dumps(cfg))
        os.environ['TERO_MIX_CONFIG']=str(path)
        for tag in aliases:
            (d/tag).symlink_to(d/'revised',target_is_directory=True)
            exe=d/'bin'/(tag+'.test')
            exe.symlink_to(d/'bin/revised.test')
            spec['binaries'][tag]=sha256(exe.read_bytes()).hexdigest()
            log=out/(tag+'.log')
            if resume and log.is_file() and log.read_text().endswith('PASS\n'):continue
            print('profile heap',tag,flush=True)
            cmd=['taskset','-c',str(core),exe,'-test.v','-test.run','^Test(APIContract_Backend|TargetBands)$']
            with log.open('w') as f:
                env=dict(os.environ,GOMAXPROCS='1',GOGC='100',TERO_SIMLAB='1',TERO_MIX_PROFILES=plan['profiles'])
                result=subprocess.run(cmd,env=env,cwd=d/tag/'tests',stdout=f,stderr=subprocess.STDOUT)
            if result.returncode:print(log.read_text()[-1400:],flush=True)
            result.check_returncode()
        record=out/'builds.json'
        if record.exists():
            orig=json.loads(record.read_text())
            for k in ('source','library','toolchain'):need(orig[k]==spec[k],k)
            if orig['binaries']!=spec['binaries']:record=out/f'builds-resume-{time.time_ns()}.json'
        need(len(set(spec['binaries'].values()))==1,'identical builds')
        record.write_text(json.dumps(spec,indent=2)+'\n')
        for j,seed in enumerate(nums):
            order=active[j:]+active[:j]
            if j%2:order.reverse()
            for prof in order:
                file=out/f'{prof}-{seed}.jsonl'
                if file.is_file() or Path(str(file)+'.gz').is_file():continue
                part=file.with_suffix('.part')
                if part.exists():part.rename(file.with_suffix('.interrupted-'+str(time.time_ns())))
                print('start',seed,prof,flush=True)
                start=time.monotonic()
                with part.open('x') as f:execute(SimpleNamespace(root=d,**plan),prof,seed,j,aliases,f)
                part.rename(file)
                print('done',seed,prof,round(time.monotonic()-start,1),flush=True)
    for k,rows in tables(*read(out)).items():write(out/(k+'.csv'),rows)
    write(out/'heap.csv',summarize(out))
    compress(out)
    print('PASS identical binaries and payloads in all four cases')

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    p.add_argument('--smoke',action='store_true')
    p.add_argument('--resume',action='store_true')
    a=p.parse_args()
    if a.cpu not in os.sched_getaffinity(0):p.error('invalid CPU')
    bench(a.out.resolve(),a.cpu,a.smoke,a.resume)

"""Three-way confirmation on unused input seeds, including identical multisets in two orders."""
from hashlib import sha256
from pathlib import Path
from types import SimpleNamespace
import argparse, json, os, shutil, subprocess, sys, tempfile, time
from summary import need,read,write,tables
from run import execute,COST

lab=Path(__file__).resolve().parent
refs=['release8','accepted','revised']
fixed=['Fleet','Plus5','Plus20','Groups','Ten','OneI32']
families=['GroupsWide','TenWide','Plus20Wide']
tests=['GroupsWide','TenWide','OneI32Varied','Plus20Skew','OneI32Wide',
       'GroupsSkew','TenSkew','Plus20Wide','Plus20Varied','GroupsVaried','TenVaried',
       'GroupsEven','TenEven','OneI32Even','OneI32Skew','Plus5Wide','Plus5Varied','Plan10',*fixed,*[k+'Block' for k in families],'Plus20Drift']
seeds=[11027,13043,15413,17257]
def config():
    c=json.loads((lab/'bench/geometry.json').read_text())
    additions=json.loads((lab/'bench/binding.json').read_text())['profiles']
    for name in fixed:
        c['profiles'][name]=additions[name]
    for name in families:
        c['profiles'][name+'Block']=dict(c['profiles'][name],burst=16)
    c['profiles']['Plus20Drift']=dict(c['profiles']['Plus20Wide'],burst=8,evolve=20,keys='churn',spread_attrs=True)
    c['services']['Nested10']=dict(ShortI32=50,GroupedMaps=30,TenLists=20)
    c['profiles']['Plan10']=dict(weights=dict(Gateway=51,Feed=28,Batch=11,Nested10=10),
                                 geometry='varied',keys='mixed',burst=8,spread_attrs=True,evolve=10)
    need(all(k in c['profiles'] for k in tests),tests)
    return c

def check_order(file):
    lines=file.read_text().splitlines()
    need('PASS' in lines and any(x.startswith('--- PASS: TestHeldoutOrder ') for x in lines),file)
    result={}
    for row in lines:
        if row.startswith('ORDER '):
            _,name,seed,a,b,combined=row.split()
            k=(name,int(seed))
            need(k not in result and name in families and int(seed) in seeds and a!=b and
                 all(len(x)==64 for x in [a,b,combined]),row)
            result[k]=a,b,combined
    need(len(result)==len(seeds)*len(families),file)
    return result

def verify_order(folder):
    p,data=read(folder)
    expected=check_order(folder/'order.log')
    for (name,seed),(a,b,_) in expected.items():
        other=name+'Block'
        if name not in data or other not in data or seed not in data[name]:continue
        x,y=[data[n][seed][0]['info'] for n in (name,other)]
        need(x['Digests']==[a] and y['Digests']==[b],(name,seed))
        for field in ['Count','ByType','ByService','Encoded','Edited','Input','Keys','InputP50','InputP95','InputP99','Evolved']:
            need(x[field]==y[field],(name,seed,field))
    need(p['config']==config() and p['versions'].split(',')==refs,'holdout settings')
    return p,data

def restore(root,patch):
    from snapshot import files,digest
    from harness import align,inputs
    subprocess.run([sys.executable,'-B',lab/'rebuild.py','--sources','release8','accepted'],check=True)
    align(root)
    for name in refs[:2]:
        subprocess.run(['git','apply','--whitespace=error',lab/'geometry.patch'],cwd=root/name,check=True)
    shutil.copytree(root/'accepted',root/'revised')
    subprocess.run(['git','apply','--whitespace=error',patch],cwd=root/'revised',check=True)
    sources={}
    for name in refs:
        tree=files(root/name)
        code={k:v for k,v in tree.items() if not k.startswith(('tests/','docs/'))}
        sources[name]=dict(complete=digest(tree),library=digest(code),harness=digest(inputs(tree)))
    need(len({r['harness'] for r in sources.values()})==1,'mismatched test harness')
    need(len({r['library'] for r in sources.values()})==3,'missing code changes')
    return sources

def operate(out,core,workload,patch,resume):
    for k in ('GOFLAGS','TERO_MIX_CONFIG','TERO_MIX_PROFILES','TERO_MIX_SEED','TERO_SIMLAB','TERO_SIM_WORKERS','GOMEMLIMIT'):
        os.environ.pop(k,None)
    os.environ.update(GOTOOLCHAIN='local',FRUGAL_CONTRACT_BACKEND='jit',FRUGAL_NO_JIT='0')
    for name in families:COST[name+'Block']=COST[name]
    COST['Plus20Drift']=COST['Plus20']
    COST['Plan10']=COST['Plus20']
    profiles,sequence,rounds,scale,tail,ops=tests,seeds,6,12,4,['Reuse','ReuseEdit']
    if workload=='ordinary':
        profiles=['Fleet','Plus5','Plus20','GroupsWide','TenWide','OneI32Varied','Plus20Drift','Plan10']
        ops=['Encode','Decode','EditWrite']
        scale,tail=8,0
    elif workload=='smoke':
        profiles=['GroupsWide','GroupsWideBlock']
        sequence,rounds,scale,tail=seeds[:1],2,.2,0
    plan=dict(cpu=str(core),workers=1,seeds=','.join(map(str,sequence)),rounds=rounds,scale=scale,tail=tail,rpc=False,
              profiles=','.join(profiles),ops=ops,versions=','.join(refs),config=config())
    if resume:
        need(not (out/'gains.csv').exists() and plan==json.loads((out/'plan.json').read_text()),'cannot resume this plan')
    else:
        out.mkdir(exist_ok=False,parents=True)
        (out/'plan.json').write_text(json.dumps(plan,indent=2)+'\n')
    with tempfile.TemporaryDirectory() as tmp:
        os.environ['D']=tmp
        from create import d,build
        from compress_records import compress
        sources=restore(d,patch)
        settings=json.loads(subprocess.check_output(['go','env','-json','GOVERSION','GOOS','GOARCH','GOAMD64','GOEXPERIMENT','CGO_ENABLED'],cwd=d))
        spec=dict(trees=sources,toolchain=settings,patch=sha256(patch.read_bytes()).hexdigest(),workload=workload)
        record=out/'builds.json'
        if resume and record.exists():need(spec==json.loads(record.read_text()),'rebuild inputs changed')
        record.write_text(json.dumps(spec,indent=2)+'\n')
        (d/'bin').mkdir()
        for name in refs:build(name)
        path=d/'config.json'
        path.write_text(json.dumps(plan['config'],indent=2)+'\n')
        os.environ['TERO_MIX_CONFIG']=str(path)
        where=d/'revised/tests'
        shutil.copyfile(lab/'extra/heldout_order_test.go',where/'heldout_order_test.go')
        cmd=['go','test','-v','-count=1','-mod=readonly','-run','^TestHeldoutOrder$',
             'archetypes_test.go','api_contract_test.go','synthetic_data_test.go','synthetic_mix_test.go','heldout_order_test.go']
        with (d/'order.log').open('w') as f:
            ret=subprocess.run(cmd,cwd=where,stdout=f,stderr=subprocess.STDOUT)
        if ret.returncode:print((d/'order.log').read_text()[-1200:],flush=True)
        ret.check_returncode()
        test=check_order(d/'order.log')
        if (out/'order.log').exists():need(check_order(out/'order.log')==test,'order changed')
        else:shutil.copyfile(d/'order.log',out/'order.log')
        params=SimpleNamespace(root=d,**plan)
        for i,seed in enumerate(sequence):
            order=profiles[i%len(profiles):]+profiles[:i%len(profiles)]
            if i%2:order.reverse()
            for name in order:
                dest=out/f'{name}-{seed}.jsonl'
                if dest.is_file() or Path(str(dest)+'.gz').is_file():continue
                part=dest.with_suffix('.part')
                if part.exists():part.rename(dest.with_suffix('.interrupted-'+str(time.time_ns())))
                print('start',seed,name,flush=True)
                start=time.monotonic()
                with part.open('x') as f:execute(params,name,seed,i,refs,f)
                part.rename(dest)
                print('done',seed,name,round(time.monotonic()-start,1),'s',flush=True)
        for k,rows in tables(*verify_order(out)).items():
            write(out/(k+'.csv'),rows)
        compress(out)
        print('PASS three code identities, completed work and frame multiset checks',flush=True)
if __name__=='__main__':
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument('output',type=Path)
    ap.add_argument('--cpu',type=int)
    ap.add_argument('--set',choices=['long','ordinary','smoke'],default='long')
    ap.add_argument('--patch',type=Path,default=lab/'row-guard.patch')
    ap.add_argument('--resume',action='store_true')
    a=ap.parse_args()
    cpus=sorted(os.sched_getaffinity(0))
    cpu=cpus[0] if a.cpu is None else a.cpu
    if cpu not in cpus:ap.error('choose an available logical CPU')
    if not a.patch.is_file():ap.error('missing candidate patch')
    operate(a.output.resolve(),cpu,a.set,a.patch.resolve(),a.resume)

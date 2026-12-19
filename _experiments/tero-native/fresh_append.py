"""Isolate type-hint history. Run each (version, profile, seed) in a fresh diagnostic process."""
import argparse,json,os,subprocess,tempfile
from pathlib import Path
import cold_append,arrival,append_account,decay_study
from summary import write,need
from rightsize import sub
lab=Path(__file__).resolve().parent

def launch(folder,order,cpu,resume,decay=False):
    study=decay_study if decay else arrival if order else cold_append
    versions=study.versions[:2] if order else study.versions
    if not resume:folder.mkdir(parents=True,exist_ok=False)
    with tempfile.TemporaryDirectory() as tmp:
        t=Path(tmp)
        os.environ['D']=tmp
        cfg=study.config() if order or decay else cold_append.capacity.config()
        trees=study.prepare(t) if order else study.prepare(t,'empty')
        saved=folder/'sources.json'
        if resume:need(trees==json.loads(saved.read_text()),'library changed')
        saved.write_text(json.dumps(trees,indent=2)+'\n')
        config=t/'input.json'
        config.write_text(json.dumps(cfg))
        for name in versions:
            repo=t/name
            append_account.instrument(repo)
            file=repo/'tests/append_account_test.go'
            source=sub(file.read_text(),', '.join(map(str,cold_append.seeds)),'int64(simInt("TERO_MIX_SEED",0))')
            if order or decay:
                source=sub(source,'[]string{"Encode", "ReuseEdit"}','[]string{"Encode"}')
                # Only original values are appended here. Validation and edits are
                # covered in the timed harness, which must have the same input digest.
                begin=source.index('if e = trace.validate()')
                end=source.index('for _, op := range',begin)
                source=source[:begin]+source[end:]
            file.write_text(source)
            files=['archetypes_test.go','api_contract_test.go','synthetic_data_test.go','synthetic_mix_test.go','append_account_test.go']
            if order:files.append('synthetic_permutation_test.go')
            binfile=t/(name+'.test')
            env=dict(os.environ,GOMAXPROCS='1',GOGC='100',GOTOOLCHAIN='local',FRUGAL_NO_JIT='0',
                     FRUGAL_CONTRACT_BACKEND='jit',TERO_MIX_CONFIG=str(config))
            for k in ('GOFLAGS','GOMEMLIMIT','TERO_SIMLAB','TERO_SIM_WORKERS'):env.pop(k,None)
            cmd=['go','test','-c','-mod=readonly','-o',binfile,*files]
            subprocess.run(cmd,cwd=repo/'tests',env=env,check=True)
            out=folder/(name+'.log')
            expected=[(p,seed) for p in study.profiles for seed in study.seeds]
            cache={}
            if resume and out.exists():
                for block in out.read_text().split('TRACE ')[1:]:
                    lines=block.splitlines()
                    if lines and lines[-1]=='PASS':
                        profile,number=lines[0].split()
                        cache[profile,int(number)]='TRACE '+block
                need(list(cache)==expected[:len(cache)],'unexpected sequence')
            with out.open('w') as log:
                for profile,seed in expected:
                    if (profile,seed) in cache:
                        log.write(cache[profile,seed])
                        continue
                    if seed==study.seeds[0]:print('counting',name,profile,flush=True)
                    args={'TERO_MIX_PROFILES':profile,'TERO_MIX_SEED':str(seed)}
                    resp=subprocess.run(['taskset','-c',str(cpu),binfile,'-test.v','-test.run','^Test(APIContract_Backend|AppendAccount)$'],
                         cwd=repo/'tests',env=dict(env,**args),text=True,stdout=subprocess.PIPE,stderr=subprocess.STDOUT)
                    if resp.returncode:raise RuntimeError((name,profile,seed,resp.stdout[-1700:]))
                    log.write(f'TRACE {profile} {seed}\n'+resp.stdout)
                    log.flush()

def calculate(folder,official=None,order=False,decay=False):
    study=decay_study if decay else arrival if order else cold_append
    for version in (study.versions[:2] if order else study.versions):
        blocks=(folder/(version+'.log')).read_text().split('TRACE ')
        need(not blocks[0] and len(blocks)==1+len(study.profiles)*len(study.seeds),'fresh process count')
        runs=[]
        for block in blocks[1:]:
            prof,seed=block.splitlines()[0].split()
            lines=block.splitlines()
            need(lines[-1]=='PASS' and sum(s.startswith('--- PASS: TestAPIContract_Backend ') for s in lines)==1,(version,prof,seed))
            points=[s.split()[1:3] for s in lines if s.startswith('APPEND ')]
            need(points and all(k==[prof,seed] for k in points),points[:2])
            if decay and prof in study.levels:
                # The warm-up ends with a small message. The initial large
                # message of every following block is the only possible retry.
                n=study.levels[prof]
                expected=(1 if n==-1 else 800//n if n>=8 else 0) if version=='adaptive' else 0
                values=[s.split() for s in lines if s.startswith('APPEND ')]
                need(len(values)==1 and values[0][4]=='TenLists' and int(values[0][7])==expected,
                     (version,prof,seed,expected,values))
            runs.append((prof,int(seed)))
        need(runs==[(p,s) for p in study.profiles for s in study.seeds],version)
    return append_account.calculate(folder,official,study if order or decay else None)

if __name__=='__main__':
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument('folder',type=Path)
    group=ap.add_mutually_exclusive_group()
    group.add_argument('--order',action='store_true')
    group.add_argument('--decay',action='store_true')
    ap.add_argument('--resume',action='store_true')
    ap.add_argument('--check-only',action='store_true')
    ap.add_argument('--official',type=Path)
    ap.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    p=ap.parse_args()
    if not p.check_only:launch(p.folder,p.order,p.cpu,p.resume,p.decay)
    rows=calculate(p.folder,p.official,p.order,p.decay)
    if not p.check_only:write(p.folder/'summary.csv',rows)
    print('PASS fresh samples',len(rows))

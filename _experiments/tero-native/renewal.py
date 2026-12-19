"""Report atypical decode calls separately from the steady state."""
from pathlib import Path
from statistics import median
import os,csv,shutil,subprocess,tempfile,random,sys
from summary import write

e=Path(__file__).resolve().parent
seeds=[2441,4987,7433,8669,9277]
def calculate(out):
    records={}
    for f in sorted(out.glob('*.log')):
        v,sd=f.stem.rsplit('-',1)
        text=f.read_text()
        if '--- PASS: TestRenewalLatency ' not in text or '--- PASS: TestAPIContract_Backend ' not in text:raise ValueError(f)
        rows=[x for x in csv.reader(text.splitlines()) if x and x[0]=='RENEW']
        assert len(rows)==12 and int(sd) in seeds
        for _,kind,seed,phase,n,p50,p95,p99 in rows:
            assert sd==seed and int(n)==(61 if phase=='normal' else 1)*512
            assert 0<int(p50)<=int(p95)<=int(p99)
            row=records.setdefault((v,kind,phase),{})
            assert seed not in row
            row[seed]=list(map(int,[n,p50,p95,p99]))
    result=[]
    for (v,k,p),rows in sorted(records.items()):
        assert len(rows)==len(seeds)
        n,med,q95,q99=zip(*rows.values())
        result.append(dict(version=v,profile=k,phase=p,seeds=len(rows),samples=sum(n),p50_ns=median(med),p95_ns=median(q95),p99_ns=median(q99),min_p50=min(med),max_p50=max(med)))
    return result

def run(out,versions):
    from create import d
    out.mkdir(parents=True,exist_ok=False)
    with tempfile.TemporaryDirectory(dir=d) as tmp:
        procs={}
        for v in versions:
            tree=Path(tmp)/v
            shutil.copytree(d/v,tree,ignore=shutil.ignore_patterns('.git'))
            shutil.copyfile(e/'extra/renewal_test.go',tree/'tests/renewal_test.go')
            exe=tree/'measure.test'
            files=['archetypes_test.go','api_contract_test.go','renewal_test.go']+[p.name for p in sorted((tree/'tests').glob('synthetic_*test.go'))]
            subprocess.run(['go','test','-mod=readonly','-c','-o',exe,*files],cwd=tree/'tests',check=True)
            procs[v]=(exe,tree/'tests')
        for seed in seeds:
            order=versions[:]
            random.Random(seed).shuffle(order)
            for v in order:
                exe,tests=procs[v]
                env=dict(os.environ,FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit',GOMAXPROCS='1',GOGC='100',TERO_RENEW_SEED=str(seed))
                cmd=['taskset','-c',os.getenv('CPU',str(min(os.sched_getaffinity(0)))),exe,'-test.v','-test.run','^Test(APIContract_Backend|RenewalLatency)$']
                with (out/(v+'-'+str(seed)+'.log')).open('w') as f:
                    subprocess.run(cmd,cwd=tests,env=env,stdout=f,stderr=subprocess.STDOUT,check=True)
                print(seed,v,flush=True)
    write(out/'summary.csv',calculate(out))

if __name__=='__main__':run(Path(sys.argv[1]).resolve(),sys.argv[2:])

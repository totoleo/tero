"""Measure the change after a transient large or caller-preallocated map."""
from pathlib import Path
from statistics import median
import csv,os,shutil,subprocess,sys,tempfile,random

e=Path(__file__).resolve().parent
def calculate(out):
    vals={}
    for log in sorted(out.glob('*.log')):
        v,ix=log.stem.rsplit('-',1)
        text=log.read_text()
        if '--- PASS: TestRowHeap ' not in text or '--- PASS: TestAPIContract_Backend ' not in text:raise ValueError(log)
        rows=[x for x in csv.reader(text.splitlines()) if x and x[0] in ('ROWLATE','ROWHEAP')]
        if len(rows)!=(16 if "ROWLATE," in text else 7):raise ValueError(log)
        for when,case,*cells in rows:
            if when=="ROWLATE":case+="-late"
            slots,before,after,reset,took,ops=map(int,cells)
            assert slots==32 and ops==slots*64
            vals.setdefault((v,case),[]).append(((after-before)/slots,(reset-before)/slots if reset else 0,took/ops))
    from summary import write
    result=[]
    for (v,case),measurements in sorted(vals.items()):
        assert len(measurements)==5
        live,reset,ns=zip(*measurements)
        result.append(dict(version=v,case=case,runs=len(live),live_change_B=median(live),
                     after_reset_change_B=median(reset) if not case.endswith("-late") else "",next_small_ns=median(ns),min_ns=min(ns),max_ns=max(ns)))
    return result

def run(out,variants):
    from create import d
    from summary import write
    out.mkdir(parents=True,exist_ok=False)
    with tempfile.TemporaryDirectory(dir=d) as tmp:
        procs={}
        for v in variants:
            root=Path(tmp)/v
            shutil.copytree(d/v,root,ignore=shutil.ignore_patterns('.git'))
            shutil.copyfile(e/'extra'/os.getenv('ROWHEAP_FILE','rowheap_test.go'),root/'tests/rowheap_test.go')
            env=dict(os.environ,FRUGAL_NO_JIT="0",FRUGAL_CONTRACT_BACKEND="jit",GOMAXPROCS="2")
            exe=root/'heap.test'
            subprocess.run(['go','test','-mod=readonly','-c','-o',exe,'archetypes_test.go','api_contract_test.go','rowheap_test.go'],
                           cwd=root/'tests',env=env,check=True)
            procs[v]=(root,exe)
        for j in range(5):
            order=variants.copy()
            random.Random(169+j).shuffle(order)
            for v in order:
                root,exe=procs[v]
                env=dict(os.environ,FRUGAL_NO_JIT="0",FRUGAL_CONTRACT_BACKEND="jit",GOMAXPROCS="1",GOGC="100")
                cmd=['taskset','-c',os.getenv('CPU',str(min(os.sched_getaffinity(0)))),exe,'-test.v','-test.run','^Test(APIContract_Backend|RowHeap)$']
                with (out/(v+'-'+str(j)+'.log')).open("w") as f:
                    subprocess.run(cmd,cwd=root/'tests',env=env,check=True,stdout=f,stderr=subprocess.STDOUT)
    rows=calculate(out)
    write(out/'summary.csv',rows)
    for x in rows:
        if x['case'] in ('n8192','prealloc','duplicates'):print(x['version'],x['case'],round(x['live_change_B']),round(x['next_small_ns']),flush=True)

if __name__=='__main__':run(Path(sys.argv[1]).resolve(),sys.argv[2:])


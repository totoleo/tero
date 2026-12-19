"""Exercise small views of large objects and reuse cadence, in separate processes."""
from pathlib import Path
from statistics import median
import csv,os,shutil,tempfile,subprocess,sys,random
from summary import write,need
e=Path(__file__).resolve().parent

def calculate(out):
    memory={}
    cadence={}
    for f in sorted(out.glob("*.log")):
        v,ix=f.stem.rsplit('-',1)
        text=f.read_text()
        for test in ('TestAPIContract_Backend','TestHiddenRetention','TestRenewalCadence'):
            need('--- PASS: '+test+' ' in text,f)
        rows=[line for line in csv.reader(text.splitlines()) if line and line[0]=='HIDDEN']
        need(len(rows)==6,f)
        for _,case,n,base,*rest in rows:
            need(int(n)==32 and len(rest)==4,case)
            memory.setdefault((v,case),[]).append([(int(x)-int(base))/int(n) for x in rest])
        rows=[line for line in csv.reader(text.splitlines()) if line and line[0]=='CADENCE']
        need(len(rows)==8,f)
        for _,width,held in rows:
            need(0<=int(held)<=int(width),width)
            cadence.setdefault((v,int(width)),[]).append(int(held))
    mr,cr=[],[]
    for (v,k),runs in sorted(memory.items()):
        need(len(runs)==5,(v,k))
        a,b,c,z=map(median,zip(*runs))
        mr.append(dict(version=v,case=k,runs=len(runs),after_1_B=a,after_68_B=b,after_1024_B=c,dropped_B=z))
    for (v,n),runs in sorted(cadence.items()):
        need(len(runs)==5,(v,n))
        cr.append(dict(version=v,targets=n,runs=len(runs),calls_each=268,kept=median(runs),min_kept=min(runs),max_kept=max(runs)))
    return mr,cr

def run(out,versions):
    from create import d
    out.mkdir(exist_ok=False,parents=True)
    with tempfile.TemporaryDirectory(dir=d) as td:
        tests={}
        for v in versions:
            target=Path(td)/v
            shutil.copytree(d/v,target,ignore=shutil.ignore_patterns(".git"))
            shutil.copyfile(e/'extra/hidden_heap_test.go',target/'tests/hidden_heap_test.go')
            exe=target/'hidden.test'
            subprocess.run(['go','test','-mod=readonly','-c','-o',exe,'archetypes_test.go','api_contract_test.go','hidden_heap_test.go'],
                       cwd=target/'tests',check=True)
            tests[v]=(target/'tests',exe)
        for j in range(5):
            order=versions[:]
            random.Random(j+487).shuffle(order)
            for v in order:
                cwd,exe=tests[v]
                env=dict(os.environ,FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit',GOMAXPROCS='1',GOGC='100')
                cmd=['taskset','-c',os.getenv('CPU',str(min(os.sched_getaffinity(0)))),exe,'-test.v','-test.run','^Test(APIContract_Backend|HiddenRetention|RenewalCadence)$']
                with (out/f"{v}-{j}.log").open("w") as f:
                    subprocess.run(cmd,cwd=cwd,env=env,stdout=f,stderr=subprocess.STDOUT,check=True)
    mr,cr=calculate(out)
    write(out/'summary.csv',mr)
    write(out/'cadence.csv',cr)
    for item in mr:print(item["version"],item["case"],round(item["after_1_B"]),round(item["after_1024_B"]),flush=True)
    for item in cr:print(item["version"],item["targets"],item["kept"],flush=True)
if __name__=='__main__':run(Path(sys.argv[1]).resolve(),sys.argv[2:])

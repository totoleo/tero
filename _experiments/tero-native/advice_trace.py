"""Count short-buffer retries and unused output capacity, separately from timing."""
from pathlib import Path
import csv, os, subprocess, tempfile, shutil
from statistics import median
from summary import write, need

e=Path(__file__).resolve().parent
modes={'current':(False,False),'width':(True,False),'preflight':(False,True),'combined':(True,True)}

def summary(out):
    groups={}
    reference={}
    for name in modes:
        lines=(out/(name+'.log')).read_text().splitlines()
        for test in ['APIContract_Backend','SyntheticSizingTrace']:
            need(any(s.startswith('--- PASS: Test'+test+' ') for s in lines),name)
        logged=[x for x in csv.reader(lines) if x and x[0]=='ADVICE']
        need(len(logged)==56,(name,len(logged)))
        for row in logged:
            _,k,*values=row
            seed,cap,total,vol,bigger,miss,early,required,alloc,waste,held=map(int,values)
            meta=(seed,cap,k)
            need((total,vol,bigger)==reference.setdefault(meta,(total,vol,bigger)),meta)
            need(alloc-waste+held==vol and miss<=total and total==1000,(name,row))
            if cap and name in ('current','width'):need(miss==bigger,(name,row))
            groups.setdefault((name,k,cap),[]).append((100*bigger/total,100*miss/total,100*early/total,required/total,alloc/total,waste/total,vol/total))
    result=[]
    fields=['larger_pct','retry_pct','checked_pct','offered_B','returned_new_cap_B','unused_new_cap_B','wire_B']
    for (name,k,cap),rows in groups.items():
        need(len(rows)==4,name)
        result.append(dict(policy=name,profile=k,scratch=cap,seeds=4,**dict(zip(fields,map(median,zip(*rows))))))
    return result

def main():
    import buffer_advice
    d=Path(os.environ['D'])
    out=e/'raw/advice'
    out.mkdir(exist_ok=False)
    env=dict(os.environ,GOMAXPROCS='1',TERO_MIX_CONFIG=str(e/'bench/binding.json'),FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit')
    for v,(a,b) in modes.items():
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp)/'instrument'
            shutil.copytree(d/'accepted',root)
            buffer_advice.amend(root,a,b,probe=True)
            shutil.copyfile(e/'extra/sizing_trace_test.go',root/'tests/sizing_trace_test.go')
            cmd=['go','test','-mod=readonly','-count=1','-v','-run','^Test(APIContract_Backend|SyntheticSizingTrace)$',
                 'archetypes_test.go','api_contract_test.go']+[x.name for x in sorted((root/'tests').glob('synthetic_*test.go'))]+['sizing_trace_test.go']
            with (out/(v+'.log')).open('w') as f:
                subprocess.run(cmd,env=env,cwd=root/'tests',stdout=f,stderr=subprocess.STDOUT,check=True)
    write(out/'summary.csv',summary(out))

if __name__=='__main__':main()

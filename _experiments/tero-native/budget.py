"""Time exact known-value controls next to complete codecs. Control ratios are not speedups."""
from summary import open_data
from pathlib import Path
import argparse, os, json, tempfile, shutil, sys, subprocess
from statistics import median
from summary import write,need,interval
e=Path(__file__).resolve().parent
out=e/'raw/budget'
profiles=['Fleet','Plus5','Plus20','Long']
seeds=[7301,9137,123457,87119]
def execute(d,affinity):
    out.mkdir()
    bins={}
    with tempfile.TemporaryDirectory(dir=d) as tmp:
        for v,kind in (('base','std'),('finalprobe','probe')):
            dest=Path(tmp)/v
            shutil.copytree(d/v,dest)
            tests=dest/'tests'
            shutil.copyfile(e/'extra/budget_test.go',tests/'budget_test.go')
            shutil.copyfile(e/'extra'/('budget_'+kind+'.go.txt'),tests/'group_budget_test.go')
            env=dict(os.environ,FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit',GOGC='100',TERO_MIX_CONFIG=str(e/'bench/synthetic_mix.json'))
            if kind=='probe':
                sys.path.insert(0,str(e/'opt-in'))
                from overlay import overlay
                env['GOFLAGS']='-overlay='+str(overlay(dest,Path(tmp)/'redirect'))
            binary=dest/'budget.test'
            files=['archetypes_test.go','api_contract_test.go','synthetic_data_test.go','synthetic_mix_test.go','simlab_linux_test.go','budget_test.go','group_budget_test.go']
            subprocess.run(['go','test','-mod=readonly','-c','-o',binary]+files,cwd=tests,check=True,env=env)
            bins[v]=(binary,env,tests)
        for i,seed in enumerate(seeds):
            for j,p in enumerate(profiles):
                for v in list(bins)[::1 if (i+j)%2==0 else -1]:
                    binary,env,tests=bins[v]
                    with (out/f'{v}-{p}-{seed}.log').open('w') as fd:
                        flags=dict(env,TERO_MIX_PROFILES=p,TERO_MIX_SEED=str(seed),TERO_BUDGET_ROUNDS='6',GOMAXPROCS='1')
                        subprocess.run(['taskset','-c',affinity,binary,'-test.run','^Test(APIContract_Backend|MapBudget)$','-test.v'],env=flags,cwd=tests,stdout=fd,stderr=subprocess.STDOUT,check=True)
                print('done',seed,p,flush=True)
def summarize(where):
    result=[]
    for p in profiles:
        for v in ('base','finalprobe'):
            data={}
            sizes=[]
            for seed in seeds:
                path=out/f'{v}-{p}-{seed}.log'
                s=path.read_text()
                need('--- PASS: TestAPIContract_Backend' in s and '--- PASS: TestMapBudget' in s,path)
                m,=[json.loads(x[11:]) for x in s.splitlines() if x.startswith('SIM budget ')]
                with open_data(e/f'raw/main/{p}-{seed}.jsonl') as ref:expected=json.loads(next(ref))['info']
                need(m['batch']==expected,path)
                sizes.append(m['pairs']/expected['Count'])
                cost={'Encode':expected['Encoded'],'Decode':expected['Input'],'Copy':expected['Input'],'Lookup':2*m['chars'],'Build':m['pairs'],'Group':2*m['chars']}
                for row in [json.loads(x[10:]) for x in s.splitlines() if x.startswith('SIM trial ')]:
                    key=(seed,row['round'],row['op'])
                    need(row['units']*expected['Count']==cost[row['op']]*row['n'],key)
                    need(row['n']>0 and row['wall']>0 and key not in data,key)
                    data[key]=row
            ops=['Encode','Decode','Copy','Lookup','Build']
            if v=='finalprobe':ops.append('Group')
            need(len(data)==len(seeds)*6*len(ops),v)
            for op in ops:
                items=[data[seed,k,op] for seed in seeds for k in range(6)]
                def per(name):
                    return median(row[name]/row['n'] for row in items)
                ref='Decode' if op in ('Decode','Build') else 'Encode'
                def ratio(s,k):
                    a,b=data[s,k,op],data[s,k,ref]
                    return 10*(a['wall']/a['n'])/(b['wall']/b['n'])
                ratios=[ratio(seed,k) for seed in seeds for k in range(6)]
                lo,hi=interval(ratios)
                result.append(dict(profile=p,version=v,operation=op,reference=ref,maps_per_frame=median(sizes),
                                   ns=per('wall'),cpu_ns=per('cpu'),bytes=per('B'),allocs=per('allocs'),
                                   times_10x_budget=median(ratios),low=lo,high=hi))
    write(where/'summary.csv',result)
if __name__=='__main__':
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument('--root',type=Path)
    ap.add_argument('--cpu',default='2')
    ap.add_argument('--summary',type=Path,default=out)
    args=ap.parse_args()
    if args.root:execute(args.root,args.cpu)
    summarize(args.summary)

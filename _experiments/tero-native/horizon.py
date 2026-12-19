"""Interleave different window lengths on identical live inputs with balanced measurement order."""
from pathlib import Path
from statistics import median
import argparse, contextlib, json, os, random, subprocess, sys, tempfile, time
from summary import read,tables,need,write,interval

lab=Path(__file__).resolve().parent
variants=['release8','accepted']
durations=['brief','long']
seeds=[1993,3209,4729,5801,7237,9859]
profiles=['Groups','Ten','Plus20','Fleet']
ops=['Decode','Reuse','ReuseEdit']

def checkpoint(file,data,resume):
    if resume and file.is_file():
        need(data==json.loads(file.read_text()),('refusing drift',file))
    else:
        file.write_text(json.dumps(data,indent=2)+'\n')

def measure(root,folder,affinity,smoke,resume):
    from run import Client,OPS,COST,emit
    from compress_records import compress
    chosen=seeds[:1] if smoke else seeds
    tests=profiles[:1] if smoke else profiles
    factors=(1,2) if smoke else (1,48)
    config=lab/'bench/binding.json'
    os.environ['TERO_MIX_CONFIG']=str(config)
    for label,factor in zip(durations,factors):
        path=folder/label
        path.mkdir(exist_ok=resume)
        plan=dict(workers=1,cpu=affinity,seeds=','.join(map(str,chosen)),rounds=4,tail=0,scale=factor,
                  rpc=False,ops=ops,profiles=','.join(tests),versions=','.join(variants),config=json.loads(config.read_text()))
        checkpoint(path/'plan.json',plan,resume)
        if resume:read(path,allow_partial=True)
    for si,seed in enumerate(chosen):
        order=tests[si%len(tests):]+tests[:si%len(tests)]
        if si%2:order.reverse()
        for profile in order:
            if resume:
                files=[folder/k/f"{profile}-{seed}.jsonl" for k in durations]
                if all(f.exists() or Path(str(f)+'.gz').exists() for f in files):
                    print('keep',seed,profile,flush=True)
                    continue
                for f in files:
                    for old in [f,f.with_suffix('.part')]:
                        if old.exists():old.rename(f.with_suffix('.interrupted-'+str(time.time_ns())))
            print('start',seed,profile,flush=True)
            rng=random.Random(seed)
            permutation=[tuple(variants),tuple(variants[::-1])]
            random.Random(7409).shuffle(permutation)
            with contextlib.ExitStack() as stack:
                clients={}
                info=None
                for v in variants:
                    c=Client(root,v,profile,seed,1,affinity)
                    stack.callback(c.cleanup)
                    clients[v]=c
                    actual=c.get("ready")
                    if info is None:info=actual
                    need(info==actual,(profile,seed,v))
                streams={}
                for name in durations:
                    f=stack.enter_context((folder/name/f"{profile}-{seed}.part").open("x"))
                    streams[name]=f
                    emit(f,kind="input",profile=profile,seed=seed,versions=variants,workers=1,cpu=affinity,info=info)
                counts=dict(zip(OPS,COST[profile]))
                counts['ReuseEdit']=counts['EditWrite']
                run_id=0
                for j in range(4):
                    actions=ops[:]
                    rng.shuffle(actions)
                    for op in actions:
                        seq=permutation[(j+OPS.index(op))%2]
                        # Each of four (version first, length first) combinations occurs once per seed and operation.
                        first=(j//2+si+OPS.index(op))%2
                        for position,ix in enumerate((first,1-first)):
                            passes=counts[op]*factors[ix]
                            size=info['Input']+(info['Edited'] if op=='ReuseEdit' else 0)
                            for slot,v in enumerate(seq):
                                b=clients[v].call("time",op,passes)
                                need(b['wire']==passes*size and b['n']==passes*info['Count'],(profile,op,v))
                                emit(streams[durations[ix]],kind='time',op=op,profile=profile,seed=seed,round=j,
                                     slot=slot,version=v,position=position,run_id=run_id,**b)
                                run_id+=1
                for c in clients.values():c.close()
            for name in durations:
                file=folder/name/f"{profile}-{seed}.part"
                file.rename(file.with_suffix(".jsonl"))
            print('done',seed,profile,flush=True)
    for name in durations:
        dest=folder/name
        for key,values in tables(*read(dest)).items():write(dest/(key+'.csv'),values)
        compress(dest)
    write(folder/'summary.csv',calculate(folder))

def calculate(folder):
    (p,b),(q,l)=[read(folder/k) for k in durations]
    need({k:v for k,v in p.items() if k!='scale'}=={k:v for k,v in q.items() if k!='scale'},folder)
    need(p['rounds']==4 and p['versions']==','.join(variants) and p['ops']==ops and p['scale']==1 and q['scale']>1,folder)
    rows=[]
    for name,cohorts in b.items():
        buf={op:[] for op in ops}
        for seed,(info,brief,_) in cohorts.items():
            meta,long,_=l[name][seed]
            need(info==meta,(name,seed))
            runs=sorted(x['run_id'] for mode in [brief,long] for x in mode.values())
            need(runs==list(range(4*len(ops)*4)),(name,seed,'interleave'))
            for op in ops:
                order=set()
                for j in range(4):
                    row=[mode[v,op,j] for mode in (brief,long) for v in variants]
                    a,c,x,y=row
                    start=min(w['run_id'] for w in row)
                    for w in row:
                        need(w['run_id']==start+2*w['position']+w['slot'],(name,seed,j,op))
                    need(a['position']==c['position']!=x['position']==y['position'] and a['slot']==x['slot'],row)
                    need(a['n']*q['scale']==x['n'] and a['wire']*q['scale']==x['wire'],row)
                    order.add((a['position'],a['slot']))
                    buf[op].append(row)
                need(order=={(0,0),(0,1),(1,0),(1,1)},(name,seed,op,order))
        for op,pairs in buf.items():
            gains=[[r[i]['wall']/r[i+1]['wall'] for r in pairs] for i in [0,2]]
            change=[long/short for short,long in zip(*gains)]
            lo,hi=interval(change)
            row=dict(profile=name,op=op,pairs=len(pairs),brief_gain=median(gains[0]),long_gain=median(gains[1]),
                     long_over_brief=median(change),low=lo,high=hi,
                     brief_first=median(g for r,g in zip(pairs,change) if r[0]['position']==0),
                     long_first=median(g for r,g in zip(pairs,change) if r[0]['position']==1))
            for label,values in zip(durations,gains):
                row[label+'_low'],row[label+'_high']=interval(values)
                per_seed=[median(values[i:i+4]) for i in range(0,len(values),4)]
                row[label+'_seed_min']=min(per_seed)
                row[label+'_seed_max']=max(per_seed)
                for slot in [0,1]:
                    row[label+('_base_first' if slot==0 else '_candidate_first')]=median(
                        value for pair,value in zip(pairs,values) if pair[0]['slot']==slot)
            for i,label in enumerate(('brief_base','brief_candidate','long_base','long_candidate')):
                col=[r[i] for r in pairs]
                row[label+'_gc']=median(r['gc'] for r in col)
                row[label+'_no_gc']=sum(r['gc']==0 for r in col)
                row[label+'_ns']=median(r['wall']/r['n'] for r in col)
            rows.append(row)
    return rows

if __name__=='__main__':
    par=argparse.ArgumentParser(description=__doc__)
    par.add_argument('output',type=Path)
    par.add_argument('--cpu',type=int)
    par.add_argument('--smoke',action='store_true')
    par.add_argument('--resume',action='store_true')
    args=par.parse_args()
    cpus=sorted(os.sched_getaffinity(0))
    core=cpus[0] if args.cpu is None else args.cpu
    if core not in cpus:par.error('choose an available logical CPU')
    if args.resume:need((args.output/'environment.json').is_file() and not (args.output/'summary.csv').exists(),args.output)
    args.output.mkdir(parents=True,exist_ok=args.resume)
    for env in ('GOFLAGS','TERO_SIMLAB','TERO_MIX_PROFILES','TERO_MIX_SEED','TERO_MIX_CONFIG','TERO_SIM_WORKERS','GOMEMLIMIT'):
        os.environ.pop(env,None)
    os.environ.update(GOTOOLCHAIN='local',FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit')
    with tempfile.TemporaryDirectory() as temp:
        os.environ['D']=temp
        env=json.loads(subprocess.check_output(['go','env','-json','GOVERSION','GOOS','GOARCH','GOAMD64','CGO_ENABLED','GOEXPERIMENT'],cwd=temp))
        checkpoint(args.output/'environment.json',env,args.resume)
        subprocess.run([sys.executable,'-B',lab/'rebuild.py','--sources',*variants],check=True)
        from harness import align
        from create import build
        info=align(temp)
        checkpoint(args.output/'identities.json',info,args.resume)
        (Path(temp)/'bin').mkdir()
        for v in variants:build(v)
        measure(Path(temp),args.output,str(core),args.smoke,args.resume)
    print('Validated balanced order, equal inputs and completed work.')


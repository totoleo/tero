"""CPU diagnosis in a separate process. Never substitute these samples for throughput comparisons."""
from pathlib import Path
import argparse, csv, gzip, json, os, random, re, shutil, subprocess, sys, tempfile
from collections import Counter
from summary import need, write

L=Path(__file__).resolve().parent
V=('release8','accepted')

def group(fn):
    f=fn.split(' ')[0]
    if f in ('runtime._ExternalCode','runtime._VDSO','runtime._LostExternalCode','runtime._System','runtime._GC') or f.startswith('0x'):
        return 'external'
    if f.startswith(('internal/runtime/maps.','runtime.map','runtime.(*map','runtime.makemap','runtime.reflect_map','reflect.map',
                     'aeshash','runtime.memhash','runtime.strhash','runtime.typehash','runtime.f64hash')):
        return 'tables'
    if f.startswith(('runtime.malloc','runtime.newobject','runtime.(*mcache)','runtime.alloc','runtime.nextFree',
                     'runtime.largeAlloc','runtime.makeslice','runtime.growslice','runtime.deductAssist')):
        return 'allocator'
    if f.startswith(('runtime.gc','runtime.(*gc','runtime.(*mspan)','runtime.mark','runtime.scan','runtime.wb',
                     'runtime.bulkBarrier','runtime.grey','runtime.tryDefer','runtime.findObject','runtime.writeBarrier',
                     'runtime.typePointers','runtime.sweep','runtime.(*sweep','internal/runtime/gc/')):
        return 'collector'
    if f.startswith(('runtime.mem','memeq','internal/bytealg.')):return 'copy_compare'
    if '/internal/jit/codec.' in f:
        if any(s in f for s in ('reuse','Reuse','harvest','reserve','markSeen','clearMap','clearSlice')):
            return 'reuse_helpers'
        return 'other_codec'
    if f.startswith('github.com/cloudwego/frugal/'):return 'other_tero'
    return 'other'

def data(folder):
    plan=json.loads((folder/'config.json').read_text())
    pairs={}
    details=[]
    for k in plan['profiles']:
        for o in plan['ops']:
            for s in plan['seeds']:
                for v in V:
                    base=folder/f'{k}-{o}-{s}-{v}'
                    lines=base.with_suffix('.log').read_text().splitlines()
                    need('PASS' in lines and all(any(x.startswith('--- PASS: Test'+case+' ') for x in lines)
                                              for case in ('ActiveCPUCost','APIContract_Backend')),base)
                    rows=[r for r in csv.reader(lines) if r and r[0]=='CAPTURE']
                    need(len(rows)==1,base)
                    _,profile,op,seed,sha,batch,amount,count,elapsed=rows[0]
                    need((profile,op,int(seed))==(k,o,s) and len(sha)==64,base)
                    need((sha,batch,amount)==pairs.setdefault((k,o,s),(sha,batch,amount)),base)
                    n=int(batch)*int(count)
                    need(int(elapsed)>=plan['duration']*10**9 and n>0,base)
                    sums=Counter()
                    with gzip.open(str(base)+'.top.gz','rt') as f:text=f.read()
                    with gzip.open(str(base)+'.cum.gz','rt') as f:cumulative=f.read()
                    for textview in (text,cumulative):
                        need('Type: cpu' in textview and 'Total samples' in textview and 'TestActiveCPUCost' in textview,base)
                    for line in text.splitlines():
                        fields=line.split(None,5)
                        if len(fields)<6 or not fields[1].endswith('%') or not fields[4].endswith('%'):continue
                        ms=fields[0]
                        if ms=='0':continue
                        need(ms.endswith('ms'),line)
                        sums[group(fields[5])]+=float(ms[:-2])
                    total=sum(sums.values())
                    need(.6*int(elapsed)/1e6<=total<=1.30*int(elapsed)/1e6,(base,total,elapsed))
                    details.append((k,o,v,n,sums))
    result=[]
    for k in plan['profiles']:
        for o in plan['ops']:
            for v in V:
                n=0
                sums=Counter()
                for p,op,alias,count,cost in details:
                    if (p,op,alias)==(k,o,v):
                        n+=count
                        sums.update(cost)
                cpu=sum(sums.values())
                need(n>0 and cpu>0,(k,o,v))
                line=dict(profile=k,op=o,version=v,messages=n,cpu_ms=cpu,estimated_ns=cpu*1e6/n)
                for name in ['tables','allocator','collector','reuse_helpers','other_codec','copy_compare','other_tero','external','other']:
                    line[name+'_pct']=100*sums[name]/cpu
                result.append(line)
    return result

def capture(out,core,smoke,geometry=False):
    env=os.environ
    for k in ('TERO_MIX_PROFILES','TERO_MIX_CONFIG','TERO_SIMLAB','TERO_MIX_SEED','GOFLAGS','GOMEMLIMIT'):
        env.pop(k,None)
    env.update(FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit',GOTOOLCHAIN='local',GOGC='100')
    out.mkdir(parents=True,exist_ok=False)
    with tempfile.TemporaryDirectory() as tmp:
        env['D']=tmp
        from create import build,d
        from harness import align
        subprocess.run([sys.executable,'-B',L/'rebuild.py','--sources',*V],check=True)
        plan=dict(harness=align(d),cpu=core,profiles=['Groups'] if smoke else ['Plus20','Groups','Ten'],
                  ops=['Reuse'] if smoke else ['Encode','Decode','Reuse','ReuseEdit'],seeds=[1229] if smoke else [1229,5503],
                  duration=1 if smoke else 4)
        if geometry:
            for v in V:
                subprocess.run(['git','apply','--whitespace=error',L/'geometry.patch'],cwd=d/v,check=True)
            # Recheck the two harnesses after applying exactly the same generator.
            plan.update(harness=align(d),profiles=['GroupsWide'] if smoke else ['GroupsWide','TenWide','OneI32Varied','GroupsEven','OneI32Even'],ops=['Reuse'])
        (out/'config.json').write_text(json.dumps(plan,indent=2)+'\n')
        (d/'bin').mkdir()
        for v in V:
            shutil.copyfile(L/'extra/cpu_scope_test.go',d/v/'tests/synthetic_cpu_scope_test.go')
            build(v)
        for i,s in enumerate(plan['seeds']):
            seq=[(k,o) for k in plan['profiles'] for o in plan['ops']]
            random.Random(s).shuffle(seq)
            for j,(k,o) in enumerate(seq):
                for v in (V if (i+plan['profiles'].index(k)+plan['ops'].index(o))%2==0 else V[::-1]):
                    root=out/f'{k}-{o}-{s}-{v}'
                    print('sampling',root.name,flush=True)
                    trace=d/'capture.pprof'
                    opts=dict(env,GOMAXPROCS='1',TERO_CPU_FILE=str(trace),TERO_MIX_PROFILES=k,TERO_CPU_OP=o,
                              TERO_CPU_SECONDS=str(plan['duration']),TERO_MIX_CONFIG=str(L/('bench/geometry.json' if geometry else 'bench/binding.json')),TERO_MIX_SEED=str(s))
                    exe=d/'bin'/(v+'.test')
                    with root.with_suffix('.log').open('w') as f:
                        subprocess.run(['taskset','-c',str(core),exe,'-test.v','-test.run','^Test(APIContract_Backend|ActiveCPUCost)$'],
                                       cwd=d/v/'tests',env=opts,stdout=f,stderr=subprocess.STDOUT,check=True)
                    for name,flag in [('top',[]),('cum',['-cum'])]:
                        text=subprocess.check_output(['go','tool','pprof','-top',*flag,'-unit=ms','-nodecount=0','-nodefraction=0',exe,trace],env=opts)
                        Path(str(root)+'.'+name+'.gz').write_bytes(gzip.compress(text,mtime=0))
        write(out/'summary.csv',data(out))

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--cpu',type=int)
    p.add_argument('--smoke',action='store_true')
    p.add_argument('--geometry',action='store_true',help='compare skewed and regular row sizes')
    args=p.parse_args()
    cpus=sorted(os.sched_getaffinity(0))
    core=args.cpu if args.cpu is not None else cpus[0]
    if core not in cpus:p.error('CPU unavailable')
    capture(args.out.resolve(),core,args.smoke,args.geometry)

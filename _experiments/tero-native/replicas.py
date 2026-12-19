"""Run two independent processes of each binary. Exhaustively balance four slots."""
import argparse, hashlib, itertools, json, math, os, subprocess, sys, tempfile, time
from pathlib import Path
from statistics import median
from summary import read, write, need, interval

lab=Path(__file__).resolve().parent
cases=('release8','copy8','accepted','copyAccepted')

def ratios(data):
    plan,pairs=read(data)
    meta=json.loads((data/'builds.json').read_text())
    ids=meta['executable']
    need(meta['harness']['aligned'] and len(set(ids.values()))==2,meta)
    for a,b in (cases[:2],cases[2:]):
        need(ids[a]==ids[b] and len(ids[a])==64,(a,b))
    for f in data.glob('builds-resume-*.json'):
        resumed=json.loads(f.read_text())
        for key in ('toolchain','harness','libraries'):need(meta[key]==resumed[key],f)
        ids=resumed['executable']
        need(len(set(ids.values()))==2 and ids[cases[0]]==ids[cases[1]] and ids[cases[2]]==ids[cases[3]],f)
    rows=[]
    for name,batches in pairs.items():
        for op in plan['ops']:
            windows=[]
            order=set()
            for seed,(_,obs,_) in batches.items():
                for i in range(plan['rounds']):
                    row=[obs[x,op,i] for x in cases]
                    need(len({(r['wire'],r['n']) for r in row})==1,(name,op,seed,i))
                    order.add(tuple(x['slot'] for x in row))
                    windows.append([x['wall'] for x in row])
            if plan['rounds']*len(batches)==24:
                need(order==set(itertools.permutations(range(4))),(name,op,"unbalanced"))
            record=dict(profile=name,op=op,groups=len(windows),orders=len(order))
            for label,rat in [
                    ('control8',[a/b for a,b,c,d in windows]),
                    ('controlCandidate',[c/d for a,b,c,d in windows]),
                    ('pooled',[(a+b)/(c+d) for a,b,c,d in windows])]:
                lo,hi=interval(rat)
                record[label]=median(rat)
                record[label+'_low']=lo
                record[label+'_high']=hi
                # Time ratios become symmetric after taking the absolute logarithm.
                record[label+'_typical_gap_pct']=100*math.expm1(median(abs(math.log(x)) for x in rat))
            rows.append(record)
    return rows

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('output',type=Path)
    p.add_argument('--cpu',type=int)
    p.add_argument('--smoke',action='store_true')
    p.add_argument('--resume',action='store_true')
    a=p.parse_args()
    cpu=sorted(os.sched_getaffinity(0))
    if a.cpu is not None and a.cpu not in cpu:p.error('choose an available logical CPU')
    if a.resume:
        need((a.output/'plan.json').is_file() and not (a.output/'replicas.csv').exists(),a.output)
    elif a.output.exists():p.error('use a fresh output directory')
    for k in ('GOFLAGS','TERO_SIMLAB','TERO_MIX_PROFILES','TERO_MIX_SEED','TERO_MIX_CONFIG','TERO_SIM_WORKERS','GOMEMLIMIT'):
        os.environ.pop(k,None)
    os.environ.update(GOTOOLCHAIN='local',FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit')
    with tempfile.TemporaryDirectory() as td:
        os.environ['D']=td
        from create import build,d
        from harness import align
        from compress_records import compress
        subprocess.run([sys.executable,'-B',lab/'rebuild.py','--sources','release8','accepted'],check=True)
        from snapshot import files,digest
        meta=dict(harness=align(d),executable={},libraries={},toolchain=subprocess.check_output(['go','version'],text=True).strip())
        target=d/'bin'
        target.mkdir()
        for v,rep in (cases[:2],cases[2:]):
            meta['libraries'][v]=digest(files(d/v))
            build(v)
            binary=target/(v+'.test')
            link=target/(rep+'.test')
            link.symlink_to(binary)
            (d/rep).symlink_to(d/v,target_is_directory=True)
            need(binary.samefile(link),v)
            for name in (v,rep):
                meta['executable'][name]=hashlib.sha256((target/(name+'.test')).read_bytes()).hexdigest()
        os.environ['TERO_MIX_CONFIG']=str(lab/'bench/binding.json')
        proof={k:v for k,v in meta.items() if k!='executable'}
        stamp=hashlib.sha256(json.dumps(proof,sort_keys=True).encode()).hexdigest()
        if a.resume:
            backup=a.output/f'builds-resume-{time.time_ns()}.json'
            backup.write_text(json.dumps(meta,indent=2)+'\n')
        (d/'build.json').write_text(json.dumps(meta,indent=2)+'\n')
        extra=['--resume'] if a.resume else ['--build-log',d/'build.json']
        subprocess.run([sys.executable,'-B',lab/'run.py','--identity',stamp,*extra,'--out',a.output,'--cpu',str(a.cpu if a.cpu is not None else cpu[0]),
                        '--versions',','.join(cases),'--profiles','Fleet' if a.smoke else 'Fleet,Plus20,Groups,Ten',
                        '--seeds','1753' if a.smoke else '1753,3863,5939,8353','--rounds','2' if a.smoke else '6',
                        '--ops','Encode,Decode,Reuse,ReuseEdit','--scale','0.25' if a.smoke else '8','--tail','0'],check=True)
        subprocess.run([sys.executable,'-B',lab/'summary.py',a.output],check=True)
        write(a.output/'replicas.csv',ratios(a.output))
        compress(a.output)
        print('Verified same-file replicas, timing slots, inputs and work.')

if __name__=='__main__':main()

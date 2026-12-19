#!/usr/bin/env python3
"""Rebuild a recorded experiment from frozen sources and validate its message digests."""
import argparse,json,os,shutil,subprocess,sys,tempfile
from summary import open_data
from pathlib import Path
from summary import read,need
lab=Path(__file__).resolve().parent
p=argparse.ArgumentParser(description=__doc__)
p.add_argument('experiment',choices=sorted(x.parent.name for x in (lab/'raw').glob('*/plan.json')))
p.add_argument('output',type=Path,help='new directory for the results')
p.add_argument('--cpu',help='Linux taskset CPU list. Defaults to the first allowed logical CPUs.')
p.add_argument('--smoke',action='store_true',help='only the first profile and first seed with a short measurement')
p.add_argument('--allow-probe',action='store_true',help='allow experimental Go source overlays in this run')
args=p.parse_args()
old=lab/'raw'/args.experiment
plan=json.loads((old/'plan.json').read_text())
versions=plan['versions'].split(',')
index=json.loads((lab/'sources/index.json').read_text())
if any(index[v]['overlay']!='std' for v in versions) and not args.allow_probe:
    p.error('One of these builds needs a private Go overlay. Select --allow-probe to opt in.')
available=sorted(os.sched_getaffinity(0))
if not args.cpu and len(available)<plan['workers']:p.error('insufficient logical CPUs')
cpus=args.cpu or ','.join(map(str,available[:plan['workers']]))
out=args.output.resolve()
if out.exists():p.error('select a new output directory')
profiles=plan['profiles'].split(',')
seeds=plan['seeds'].split(',')
if args.smoke:profiles=profiles[:1];seeds=seeds[:1]
env=dict(os.environ)
for key in ('GOFLAGS','TERO_SIMLAB','TERO_MIX_PROFILES','TERO_MIX_SEED','TERO_MIX_CONFIG','TERO_SIM_WORKERS'):
    env.pop(key,None)
env.update(GOTOOLCHAIN='local',FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit')
python=sys.executable
with tempfile.TemporaryDirectory(prefix='replay-') as work:
    actual=json.loads(subprocess.check_output(['go','env','-json','GOOS','GOARCH','GOVERSION','GOAMD64','GOEXPERIMENT','CGO_ENABLED'],env=env,cwd=work,text=True))
    wanted='go1.27.5' if any(v.endswith('g127') for v in versions) else 'go1.26.12'
    if actual['GOOS']!='linux' or actual['GOARCH'] not in ('amd64','arm64'):
        p.error('This runner requires Linux amd64 or arm64')
    if actual['GOVERSION']!=wanted or actual['GOARCH']!='amd64':
        print('Different toolchain or architecture. Compare inputs and relative metrics, not absolute times.',flush=True)
    env['D']=work
    cfg=Path(work)/'profile.json'
    cfg.write_text(json.dumps(plan['config']))
    subprocess.run([python,lab/'rebuild.py',*(['--allow-probe'] if args.allow_probe else []),*versions],env=env,check=True)
    env['TERO_MIX_CONFIG']=str(cfg)
    cmd=[python,lab/'run.py','--root',work,'--versions',plan['versions'],'--cpu',cpus,'--workers',str(plan['workers']),
         '--profiles',','.join(profiles),'--seeds',','.join(seeds),'--ops',','.join(plan['ops']),
         '--rounds','2' if args.smoke else str(plan['rounds']),'--scale','0.25' if args.smoke else str(plan['scale']),
         '--tail','0' if args.smoke else str(plan['tail']),'--out',out]
    if plan['rpc']:cmd.append('--rpc')
    subprocess.run(cmd,env=env,check=True)
    subprocess.run([python,lab/'summary.py',out],check=True)
    _,data=read(out)
    for profile in profiles:
        for seed in seeds:
            with open_data(old/f'{profile}-{seed}.jsonl') as f:original=json.loads(next(f))['info']
            need(data[profile][int(seed)][0]['info']==original,(profile,seed,'input differs'))
    (out/'environment.json').write_text(json.dumps(actual,indent=2)+'\n')
    for v in ('pr6','pr6g127','legacy6'):
        if v in versions:shutil.copyfile(Path(work)/(v+'-incompatible.log'),out/(v+'-incompatible.log'))
    print('Verified inputs for',len(profiles)*len(seeds),'batches.',flush=True)
    if args.smoke:print('Smoke run only. Do not use these timings to claim a speedup.')

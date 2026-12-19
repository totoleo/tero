"""Restore and validate the two measured skew mitigations without changing a checkout."""
from pathlib import Path
import argparse, json, os, shutil, subprocess, sys, tempfile
from summary import read, need
lab=Path(__file__).resolve().parent

def restore(root,label):
    # D is set before importing snapshot. The caller has already rebuilt both
    # unmodified reference trees in an isolated temporary directory.
    from snapshot import files,digest
    from harness import equal
    import rightsize,decision
    folder=lab/'raw/controls'/label
    spec=json.loads((folder/'builds.json').read_text())
    original=files(root/'geometryAccepted')
    for name,expected in spec.items():
        p=root/name
        if name not in ('geometry8','geometryAccepted') and not p.exists():
            shutil.copytree(root/'geometryAccepted',p)
            fn=rightsize.patch if name in ('admit','proportional') else decision.patch
            fn(p,name)
        content=files(p)
        bench,_=equal(content,original)
        library=digest({k:v for k,v in content.items() if not k.startswith(('tests/','docs/'))})
        need(dict(tree=digest(content),aligned=digest(bench),library=library)==expected,(label,name,'source'))
    print('PASS',label,'workload and codec source identities',','.join(spec),flush=True)

def main():
    par=argparse.ArgumentParser(description=__doc__)
    par.add_argument('study',choices=['screen','decision'])
    par.add_argument('output',type=Path)
    par.add_argument('--smoke',action='store_true')
    par.add_argument('--cpu',type=int)
    args=par.parse_args()
    if args.output.exists():par.error('choose a fresh output path')
    allowed=sorted(os.sched_getaffinity(0))
    core=allowed[0] if args.cpu is None else args.cpu
    if core not in allowed:par.error('choose an allowed CPU')
    for k in ('GOFLAGS','TERO_MIX_CONFIG','TERO_MIX_PROFILES','TERO_MIX_SEED','TERO_SIMLAB','TERO_SIM_WORKERS','GOMEMLIMIT'):
        os.environ.pop(k,None)
    os.environ.update(GOTOOLCHAIN='local',FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit')
    plan,before=read(lab/'raw/controls'/args.study)
    def call(*argv):subprocess.run([sys.executable,'-B',*argv],check=True)
    with tempfile.TemporaryDirectory() as tmp:
        os.environ['D']=tmp
        from create import build,d
        call(lab/'rebuild.py','--sources','geometry8','geometryAccepted')
        restore(d,args.study)
        (d/'bin').mkdir()
        for v in plan['versions'].split(','):build(v)
        config=d/'control.json'
        config.write_text(json.dumps(plan['config'],indent=2)+'\n')
        os.environ['TERO_MIX_CONFIG']=str(config)
        profiles=plan['profiles'].split(',')[0] if args.smoke else plan['profiles']
        seeds=plan['seeds'].split(',')[0] if args.smoke else plan['seeds']
        call(lab/'run.py','--cpu',str(core),'--out',args.output,'--versions',plan['versions'],'--profiles',profiles,
             '--ops',','.join(plan['ops']),'--seeds',seeds,'--rounds',str(2 if args.smoke else plan['rounds']),
             '--scale',str(.15 if args.smoke else plan['scale']),'--tail','0')
        call(lab/'summary.py',args.output)
        current,after=read(args.output)
        for name,cohorts in after.items():
            for seed,(m,_,_) in cohorts.items():
                need(m['info']==before[name][seed][0]['info'],(name,seed,'input'))
        print('PASS paired input digests and completed work')
        if args.smoke:print('Preflight only, timings are not representative.')
if __name__=='__main__':main()

"""Measure the two review stages applied directly to archived PR #8, in three balanced slots."""
import argparse, hashlib, json, os, shutil, subprocess, sys, tempfile
from pathlib import Path

lab=Path(__file__).resolve().parent
def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('repository',type=Path,help='checkout that contains the PR #8 base')
    parser.add_argument('out',type=Path)
    parser.add_argument('--cpu',type=int)
    parser.add_argument('--smoke',action='store_true')
    parser.add_argument('--resume',action='store_true')
    args=parser.parse_args()
    if args.resume:
        if not (args.out/'plan.json').is_file() or (args.out/'gains.csv').is_file():parser.error('missing partial study')
    elif args.out.exists():parser.error('use a fresh directory')
    cpus=sorted(os.sched_getaffinity(0))
    core=cpus[0] if args.cpu is None else args.cpu
    if core not in cpus:parser.error('choose a permitted CPU')
    for k in ('TERO_MIX_CONFIG','TERO_MIX_PROFILES','TERO_MIX_SEED','TERO_SIMLAB','TERO_SIM_WORKERS','GOMEMLIMIT','GOFLAGS'):
        os.environ.pop(k,None)
    os.environ.update(GOTOOLCHAIN='local',FRUGAL_CONTRACT_BACKEND='jit',FRUGAL_NO_JIT='0')
    with tempfile.TemporaryDirectory() as td:
        os.environ['D']=td
        from create import d,build
        from snapshot import files,digest
        from summary import need
        from compress_records import compress
        from harness import inputs
        base=json.loads((lab/'heads.json').read_text())['PR8']
        source=subprocess.check_output(['git','archive',base],cwd=args.repository)
        variants={'test8':['synthetic-only'],'safe8':['review-first'],'full8':['review-first','performance-after']}
        records={}
        (d/'bin').mkdir()
        for name,patches in variants.items():
            repo=d/name
            repo.mkdir()
            subprocess.run(['tar','-xf','-','-C',repo],input=source,check=True)
            for patch in patches:
                subprocess.run(['git','apply','--whitespace=error',lab/(patch+'.patch')],cwd=repo,check=True)
            tree=files(repo)
            for extra in ('simlab_linux_test.go','rpclab_linux_test.go'):
                shutil.copyfile(lab/'bench'/extra,repo/'tests'/extra)
            capture=files(repo)
            records[name]=dict(patches=patches,source=digest(tree),timed=digest(capture),harness=digest(inputs(capture)),
                               documentation_and_tests=digest({k:v for k,v in tree.items() if k.startswith(('docs/','tests/'))}),
                               library=digest({k:v for k,v in tree.items() if not k.startswith(('docs/','tests/'))}))
            build(name)
        for key in ('harness','documentation_and_tests'):need(len(set(m[key] for m in records.values()))==1,key)
        need(len(set(m['library'] for m in records.values()))==3,'library')
        opts=dict(os.environ,TERO_MIX_CONFIG=str(lab/'bench/binding.json'))
        go=subprocess.check_output(['go','version'],text=True).strip()
        stamp=hashlib.sha256(json.dumps([records,go],sort_keys=True).encode()).hexdigest()
        extra=['--resume'] if args.resume else []
        subprocess.run([sys.executable,'-B',lab/'run.py','--identity',stamp,*extra,'--cpu',str(core),'--out',args.out,'--versions',','.join(variants),
                        '--ops','Encode,Decode,Reuse,EditWrite,ReuseEdit','--rounds','2' if args.smoke else '6',
                        '--profiles','Plus20' if args.smoke else 'Fleet,Plus20,Groups,Ten,OneI32',
                        '--seeds','1657' if args.smoke else '1657,3727,6709,9041','--scale','0.25' if args.smoke else '6',
                        '--tail','0'],env=opts,check=True)
        (args.out/'builds.json').write_text(json.dumps(records,indent=2)+'\n')
        subprocess.run([sys.executable,'-B',lab/'summary.py',args.out],check=True)
        compress(args.out)
        print('Measured three patch scopes with identical benchmark sources and controls.')

if __name__=='__main__':main()

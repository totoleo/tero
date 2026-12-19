"""Check the immediately preceding input length at four points, using identical values."""
from pathlib import Path
from summary import need
import argparse,os,shutil,subprocess,tempfile

lab=Path(__file__).resolve().parent
def result(f):
    lines=f.read_text().splitlines()
    for name in ('TestAPIContract_Backend','TestGuardBoundary'):
        need(any(x.startswith('--- PASS: '+name+' ') for x in lines),f)
    actual=[r for r in lines if r.startswith('BOUNDARY ')]
    need(len(actual)==4 and 'PASS' in lines,f)
    for i,line in enumerate(actual):
        need(line.startswith(f'BOUNDARY shape={i} success=8192 failures=4096 sha256=') and len(line.split('=')[-1])==64,line)
    return actual

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('sources',nargs='+',type=Path)
    args=p.parse_args()
    args.out.mkdir(parents=True,exist_ok=False)
    first=None
    for src in args.sources:
        logfile=args.out/(src.name+'.log')
        with tempfile.TemporaryDirectory() as tmp:
            repo=Path(tmp)/'t'
            shutil.copytree(src,repo,ignore=shutil.ignore_patterns('.git'))
            for n in ('states_test.go','guard_boundary_test.go'):shutil.copy(lab/'extra'/n,repo/'tests')
            cmd=['go','test','-mod=readonly','-count=1','-gcflags=all=-d=checkptr=2','-v','-run',
                 '^Test(APIContract_Backend|GuardBoundary)$','archetypes_test.go','api_contract_test.go',
                 'states_test.go','guard_boundary_test.go']
            env=dict(os.environ,FRUGAL_CONTRACT_BACKEND='jit',FRUGAL_NO_JIT='0',GOTOOLCHAIN='local')
            with logfile.open('x') as output:
                rc=subprocess.run(cmd,cwd=repo/'tests',env=env,stdout=output,stderr=subprocess.STDOUT)
            if rc.returncode:print(logfile.read_text()[-1700:],flush=True)
            rc.check_returncode()
            observed=result(logfile)
            if first is None:first=observed
            need(observed==first,logfile)
            print('PASS',src.name,32768,'successes',16384,'rejections',flush=True)

if __name__=='__main__':main()

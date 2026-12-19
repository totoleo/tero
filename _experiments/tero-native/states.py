"""Run a continuous mixed stream through two frozen source trees on one host."""
import argparse,os,shutil,subprocess,tempfile
from pathlib import Path
from summary import need

here=Path(__file__).resolve().parent

def result(f):
    lines=f.read_text().splitlines()
    for case in ('APIContract_Backend','ContinuousRows'):
        need(any(x.startswith('--- PASS: Test'+case+' ') for x in lines),f)
    hashes=[x for x in lines if x.startswith("STATE ")]
    need('PASS' in lines and len(hashes)==7 and all(" count=4096 " in x for x in hashes),f)
    return hashes

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('logs', type=Path)
    p.add_argument('sources', type=Path, nargs='+')
    p.add_argument('--checkptr',action='store_true')
    a=p.parse_args()
    a.logs.mkdir(parents=True,exist_ok=False)
    ref=None
    for src in a.sources:
        dest=a.logs/(src.name+'.log')
        with tempfile.TemporaryDirectory() as td:
            base=Path(td)/'repo'
            shutil.copytree(src, base, ignore=shutil.ignore_patterns('.git'))
            shutil.copyfile(here/'extra/states_test.go',base/'tests/states_test.go')
            env=dict(os.environ,FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit',GOTOOLCHAIN='local')
            cmd=['go','test','-mod=readonly','-count=1','-v','-run','^Test(APIContract_Backend|ContinuousRows)$']
            if a.checkptr:cmd.append('-gcflags=all=-d=checkptr=2')
            cmd+=['archetypes_test.go','api_contract_test.go','states_test.go']
            with dest.open('w') as f:
                t=subprocess.run(cmd, cwd=base/'tests', env=env,stdout=f,stderr=subprocess.STDOUT)
            if t.returncode:
                print(dest.read_text()[-1250:])
                t.check_returncode()
        hashes=result(dest)
        if ref is None:ref=hashes
        need(hashes==ref,(src,'continuous stream mismatch'))
        print('PASS',src.name,len(hashes)*4096,flush=True)
if __name__=='__main__':main()

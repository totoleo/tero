"""Run the public cross-codec test on an already rebuilt set of lab trees."""
from pathlib import Path
import argparse,os,subprocess,shutil,sys,tempfile
from create import d,e
sys.path.insert(0,str(e/'opt-in'))

def run(name,backend,logs):
    with tempfile.TemporaryDirectory(dir=d) as td:
        src=Path(td)/'repo'
        shutil.copytree(d/name,src)
        tests=src/'tests'
        shutil.copyfile(e/'extra/apache_containers_test.go',tests/'apache_containers_test.go')
        env=dict(os.environ,FRUGAL_NO_JIT='1' if backend=='reflect' else '0',FRUGAL_CONTRACT_BACKEND=backend,GOTOOLCHAIN='local')
        env.pop('GOFLAGS',None)
        if name in ('finalprobe','foldprobe','probeg127','foldprobeg127','joinedRead','joinedAppend'):
            if name.startswith(('foldprobe','joined')):from fold import view as overlay
            else:from overlay import overlay
            env['GOFLAGS']='-overlay='+str(overlay(src,Path(td)/'view'))
        log=logs/(name+'-'+backend+'.log')
        args=['go','test','-v','-mod=readonly','-count=1','-run','^Test(APIContract_Backend|ApacheContainerInterop)$',
              'archetypes_test.go','api_contract_test.go','apache_containers_test.go']
        with log.open('w') as fd:
            ret=subprocess.run(args,cwd=tests,env=env,stdout=fd,stderr=subprocess.STDOUT)
        text=log.read_text()
        if ret.returncode or '--- PASS: TestAPIContract_Backend' not in text or text.count('--- PASS: TestApacheContainerInterop/')!=17:
            print('FAILED',log,text[-1250:])
            return False
        print('PASS',name,backend,flush=True)
        return True
if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('logs',type=Path)
    p.add_argument('versions',nargs='+')
    p.add_argument('--reflect',action='store_true')
    args=p.parse_args()
    args.logs.mkdir(exist_ok=True,parents=True)
    ok=True
    for v in args.versions:
        ok=run(v,'reflect' if args.reflect else 'jit',args.logs) and ok
    if not ok:raise SystemExit(1)


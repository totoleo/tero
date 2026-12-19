"""Test complete and interrupted lists. Exercise the original errors at the first bad item."""
from create import *
import tempfile
root=e/'raw'/'streamdiff'
root.mkdir(exist_ok=True)
def check(v):
    with tempfile.TemporaryDirectory(dir=d) as tmp:
        dest=Path(tmp)/v
        shutil.copytree(d/v,dest)
        shutil.copyfile(e/'extra/streamdiff_test.go',dest/'tests/streamdiff_test.go')
        exe=dest/'wire.test'
        env=dict(os.environ,GOMAXPROCS='2',FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit')
        subprocess.run(['go','test','-mod=readonly','-c','-o',exe,'archetypes_test.go','api_contract_test.go','streamdiff_test.go'],cwd=dest/'tests',env=env,check=True)
        out=root/(v+'.log')
        with out.open('w') as fd:
            proc=subprocess.run([exe,'-test.run','^Test(APIContract_Backend|StringStreamDiff)$','-test.v'],cwd=dest/'tests',env=env,stdout=fd,stderr=subprocess.STDOUT)
        if proc.returncode:
            print(out.read_text()[-1600:])
            raise SystemExit(proc.returncode)
        report=out.read_text()
        assert '--- PASS: TestAPIContract_Backend' in report and '--- PASS: TestStringStreamDiff' in report
        return [line for line in report.splitlines() if line.startswith('STREAM ')]
if __name__=='__main__':
    for v in sys.argv[1:]:
        result=check(v)
        print(v,result,flush=True)
        original=[line for line in (root/'base.log').read_text().splitlines() if line.startswith('STREAM ')]
        if len(result)!=2 or result!=original:raise ValueError(v)

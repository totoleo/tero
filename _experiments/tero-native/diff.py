"""Cross-build deterministic error and partial-result checks."""
from create import *
from runtime import overlay
import json
import tempfile
out=e/'raw/differential'
out.mkdir(exist_ok=True)

def verify(v):
    with tempfile.TemporaryDirectory(dir=d) as tmp:
        root=Path(tmp)/v
        shutil.copytree(d/v,root)
        outbin=root/'compare.test'
        shutil.copyfile(e/'extra/differential_test.go',root/'tests/differential_test.go')
        env=dict(os.environ,GOMAXPROCS="2",FRUGAL_NO_JIT="0",FRUGAL_CONTRACT_BACKEND="jit")
        if (d/(v+'-overlay-path')).exists():
            old=Path((d/(v+'-overlay-path')).read_text())
            data=json.loads(old.read_text())
            data['Replace']={key.replace(str(d/v)+'/',str(root)+'/'):val for key,val in data['Replace'].items()}
            path=root/'overlay.json'
            path.write_text(json.dumps(data))
            env['GOFLAGS']='-overlay='+str(path)
        elif v.startswith('stock'):
            env['GOFLAGS']='-overlay='+str(overlay())
            os.environ.pop('GOFLAGS',None)
        args=['go','test','-mod=readonly','-c','-o',outbin,'archetypes_test.go','api_contract_test.go','differential_test.go']
        subprocess.run(args,cwd=root/'tests',env=env,check=True)
        with (out/(v+'.log')).open('w') as w:
            subprocess.run([outbin,'-test.run','^Test(APIContract_Backend|DifferentialWire)$','-test.v'],cwd=root/'tests',env=env,check=True,stdout=w,stderr=subprocess.STDOUT)
        return lines(v)

def lines(v):
    text=(out/(v+'.log')).read_text()
    assert '--- PASS: TestAPIContract_Backend' in text and '--- PASS: TestDifferentialWire' in text
    data=[x for x in text.splitlines() if x.startswith('DIFF ')]
    if len(data)!=2:raise RuntimeError(data)
    return data
if __name__=='__main__':
    for v in sys.argv[1:]:
        result=verify(v)
        print(v,result,flush=True)
        if result!=lines('base'):raise RuntimeError('different result at '+v)

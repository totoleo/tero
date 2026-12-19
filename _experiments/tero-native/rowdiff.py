"""Compare actual partially decoded rows, cursor positions and errors, not only valid messages."""
from collections import Counter
from create import *
import tempfile

results = e / "raw/rowdiff"
results.mkdir(exist_ok=True)

def collect(v,typed=False):
    with tempfile.TemporaryDirectory(dir=d) as tmp:
        root = Path(tmp)/v
        shutil.copytree(d/v, root, ignore=shutil.ignore_patterns('.git'))
        shutil.copyfile(e/'extra/rowdiff_test.go', root/'tests/rowdiff_test.go')
        env = dict(os.environ, GOMAXPROCS="2", FRUGAL_NO_JIT="0", FRUGAL_CONTRACT_BACKEND="jit")
        args = ['go','test','-mod=readonly','-count=1','-v','-run','^Test(APIContract_Backend|RowDifferential)$',
                'archetypes_test.go','api_contract_test.go','rowdiff_test.go']
        if typed:
            shutil.copyfile(e/'extra/typed_diff_test.go', root/'tests/typed_diff_test.go')
            args[6]='^Test(APIContract_Backend|TypedRowDiff)$'
            args.append('typed_diff_test.go')
        full = d / (('typed-' if typed else 'rows-')+v+'.log')
        with full.open("w") as f:
            status = subprocess.run(args, cwd=root/'tests',env=env, stdout=f, stderr=subprocess.STDOUT)
        lines = full.read_text().splitlines()
        compact = [x for x in lines if not x.startswith("OUT ")]
        (results/(v+'.log')).write_text('\n'.join(compact)+'\n')
        if status.returncode:
            print('\n'.join(compact[-28:]),flush=True)
            status.check_returncode()
        for name in ['APIContract_Backend', 'TypedRowDiff' if typed else 'RowDifferential']:
            assert any(x.startswith('--- PASS: Test'+name) for x in compact), (name,compact)
        print(v,*[x for x in compact if x.startswith("ROWS ")], flush=True)
        return [x for x in lines if x.startswith("OUT ")]

def split(x):
    s = x.split(" ",7)
    err, obj = s[7].rsplit(' {"',1)
    return (tuple(s[1:6]),int(s[6]),err,obj)

def compare(base, v, other):
    assert len(base)==len(other) and base
    counts = Counter()
    messages = []
    for x,y in zip(base,other):
        if x==y: continue
        key, cursor, error, obj = split(x)
        key2, c2, e2, o2 = split(y)
        assert key==key2
        issue = (key[0],key[1],key[2],key[3], 'cursor' if c2!=cursor else '-', 'err' if error!=e2 else '-', 'obj' if obj!=o2 else '-', 'success' if '<nil>' in (error,e2) else 'failure')
        if not counts[issue] and len(messages)<18:
            messages += ['base '+x[:1000],v+' '+y[:1000]]
        counts[issue] += 1
    detail = results/(v+'.diff')
    if counts:
        digest = '\n'.join(' '.join(k)+' '+str(n) for k,n in sorted(counts.items()))
        detail.write_text(digest+'\n\n'+'\n'.join(messages)+'\n')
        print(v, 'DIFFERENT', sum(counts.values()), len(counts),'patterns', flush=True)
    elif detail.exists(): detail.unlink()
    return not counts

if __name__=='__main__':
    version=subprocess.check_output(['go','env','GOVERSION'],text=True).strip()
    control='baseg127' if version=='go1.27.5' else 'base'
    base=collect(control)
    for v in sys.argv[1:]:
        if v != control:
            ok = compare(base,v,collect(v))
            if not ok and v not in {'allback','slicesback','editfull','edittall','unsafeRows'}: raise SystemExit('Mismatch: '+v)


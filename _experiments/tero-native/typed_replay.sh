#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
mkdir -p raw/typed-unit
python3 - <<'PY'
from typed_rows import *
for v,a,b in [('wideGo',True,False),('leafStorage',False,True),('leafWide',True,True)]:
    dest=d/v
    if not dest.exists():make(v,a,b)
    if a:shutil.copyfile(e/'extra/wideleaf_test.go',dest/'internal/jit/codec/wideleaf_test.go')
    log=e/'raw/typed-unit'/(v+'.log')
    with log.open('w') as f:
        r=subprocess.run(['go','test','-mod=readonly','-count=1','-gcflags=all=-d=checkptr=2','-run','^Test(WideLeafProbe|Reuse|MapList|SingleStringLeaf|ScalarLeaf|WriteLeaf)','-v','./internal/jit/codec'],cwd=dest,stdout=f,stderr=subprocess.STDOUT)
    if r.returncode:print(log.read_text()[-1250:]);r.check_returncode()
    if a:assert '--- PASS: TestWideLeafProbe ' in log.read_text()
    build(v)
PY
python3 typed_diff.py reviewed wideGo leafStorage leafWide
python3 rowdiff.py leafStorage leafWide
python3 interop.py raw/interop leafWide
python3 diff.py leafWide
python3 sizes.py reviewed leafWide
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 2 --versions reviewed,wideGo,leafStorage,leafWide --profiles OneI32,Matrix,Fleet,Plus5,Plus20 --ops Encode,Decode,Reuse,EditWrite,ReuseEdit --rounds 6 --seeds 2081,4831,6571,8713 --scale 1.25 --tail 4 --out raw/typed >"$D/typed.log"
python3 summary.py raw/typed

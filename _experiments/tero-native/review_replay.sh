#!/usr/bin/env bash
# Historical regeneration from the review commit and the archived comparison trees.
# Use rerun.py for an independent replay without a source checkout.
set -euo pipefail
cd "$E"
echo "review $$"
unset TERO_MIX_CONFIG GOFLAGS
python3 - <<'PY'
from reuse_edit import *
import tempfile
shutil.copytree(d/'base', d/'release8')
instrument(d/'release8')
build('release8')
root=d/'reviewed'
root.mkdir()
with tempfile.TemporaryDirectory(dir=d) as t:
    tar=Path(t)/'src.tar'
    subprocess.run(['git','archive','--format=tar','--output',tar,'906a001'],cwd=os.environ['R'],check=True)
    subprocess.run(['tar','-xf',tar,'-C',root],check=True)
for f in ['simlab_linux_test.go','rpclab_linux_test.go']:
    shutil.copyfile(e/'bench'/f,root/'tests'/f)
control=(root/'tests/synthetic_mix_test.go').read_text().replace('"EditWrite", "ReuseEdit"}','"EditWrite"}')
for v in ['release8','editnative']:
    assert control==(d/v/'tests/synthetic_mix_test.go').read_text()
build('reviewed')
PY
python3 diff.py reviewed
python3 streamdiff.py reviewed
python3 rowdiff.py reviewed
python3 interop.py raw/interop reviewed
python3 interop.py --reflect raw/interop reviewed
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 2 --versions release8,editnative,reviewed --profiles Groups,Ten,OneI32,Fleet,Plus5,Plus20,Long,Matrix --ops Encode,Decode,Reuse,EditWrite,ReuseEdit --rounds 6 --seeds 2309,5779,7651,9239 --scale 1.1 --tail 8 --out raw/final >"$D/final.log"
python3 summary.py raw/final
python3 run.py --cpu 1,2 --workers 2 --versions release8,reviewed --profiles Groups,Ten,Fleet,Plus5,Plus20 --ops Reuse,ReuseEdit --rounds 8 --seeds 5351,6011,7841,9311 --scale 1.25 --tail 0 --out raw/parallel >"$D/parallel.log"
python3 summary.py raw/parallel
unset TERO_MIX_CONFIG
if [[ -n ${GO127BIN:-} ]]; then
  export PATH="$GO127BIN:$PATH" GOCACHE="$D/g127-cache" GOTOOLCHAIN=local
  [[ $(go env GOVERSION) = go1.27.5 ]]
  python3 - <<'PY'
from create import *
for v in ['release8','reviewed']:
    shutil.copytree(d/v,d/(v+'g127'))
    build(v+'g127')
PY
  python3 interop.py raw/interop reviewedg127
  python3 rowdiff.py reviewedg127
  export TERO_MIX_CONFIG="$E/bench/binding.json"
  python3 run.py --cpu 2 --versions release8g127,reviewedg127 --profiles Groups,Ten,Fleet,Plus5,Plus20,OneI32,Long --ops Encode,Decode,Reuse,EditWrite,ReuseEdit --rounds 6 --seeds 2143,6761,5869,9973 --scale 1.1 --tail 6 --out raw/final127 >"$D/final127.log"
  python3 summary.py raw/final127
fi

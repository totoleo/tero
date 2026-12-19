#!/usr/bin/env bash
set -euo pipefail
cd "$E"
python3 reuse_edit.py editnative:native editmaps:mapsback editfull:allback >"$D/edit-build.log" 2>&1 || { tail -14 "$D/edit-build.log";exit 1; }
python3 - <<'PY'
from create import *
shutil.copytree(d/'editfull',d/'edittall')
p=d/'edittall/internal/jit/vm/ctx.go'
s=p.read_text()
assert s.count('InlineStackCap = 8')==2
p.write_text(s.replace('InlineStackCap = 8','InlineStackCap = 16'))
subprocess.run(['gofmt','-w',p],check=True)
build('edittall')
PY
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 2 --versions editnative,editmaps,editfull,edittall --profiles Groups,Ten,Fleet,Plus5,Plus20,OneI32,Matrix --ops Reuse,ReuseEdit --rounds 6 --seeds 12547,6949,5851,4049 --scale 1.35 --tail 6 --out raw/edit >"$D/edit.log"
python3 summary.py raw/edit
python3 run.py --cpu 2 --versions editfull,edittall --profiles Ten,Small,Long,Fleet,Plus5 --ops Encode,Decode --rounds 6 --seeds 10069,3191,8167,4153 --scale 1.5 --tail 0 --out raw/stack >"$D/stack.log"
python3 summary.py raw/stack
python3 run.py --cpu 1,2 --workers 2 --versions editnative,editfull --profiles Ten,Groups,Fleet,Plus5,Plus20 --ops Reuse,ReuseEdit --rounds 6 --seeds 9011,7817,6287 --scale 1.1 --tail 0 --out raw/dualedit >"$D/dualedit.log"
python3 summary.py raw/dualedit

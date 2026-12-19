#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset GOFLAGS TERO_MIX_CONFIG
# These test executables are disposable. Rebuild all controls below.
python3 -B - <<'PY'
from create import d
for file in (d/'bin').glob('*.test'):file.unlink()
PY
python3 -B stock.py
python3 -B interop.py raw/interop loopRows loopFold loopPacked
export TERO_MIX_CONFIG="$E/bench/binding.json"
common=(--cpu 2 --profiles Groups,GroupsStable,GroupsChurn,Ten,Long,Fleet,Plus20 --ops Encode,EditWrite,ReuseEdit --rounds 6 --seeds 1223,3451,6521,7691 --scale 2.4 --tail 0)
python3 -B run.py --versions accepted,loopFold,loopPacked,loopRows "${common[@]}" --out raw/stock >"$D/stock.log"
python3 -B summary.py raw/stock
python3 -B run.py --versions longAccepted,longLoopFold,longLoopPacked,longLoopRows "${common[@]}" --out raw/stock-key >"$D/stock-key.log"
python3 -B summary.py raw/stock-key
python3 -B - <<'PY'
from stock import matching,e
from summary import write
f=e/'raw/stock-key'
write(f/'equal.csv',matching(e/'raw/stock',f))
PY
export TERO_MIX_CONFIG="$E/bench/geometry.json"
python3 -B run.py --cpu 2 --versions volumeAccepted,volumeLoopFold,volumeLoopPacked,volumeLoopRows --profiles GroupsEven,GroupsVaried,GroupsWide,GroupsSkew,TenEven,TenSkew,Plus20Even,Plus20Skew --ops Encode,EditWrite,ReuseEdit --rounds 6 --seeds 1109,3373,5573,8783 --scale 1.65 --tail 0 --out raw/stock-shape >"$D/stock-shape.log"
python3 -B summary.py raw/stock-shape
unset TERO_MIX_CONFIG
python3 -B snapshot.py
python3 -B compress_records.py
python3 -B verify_sources.py "$R" >raw/source-check.log 2>&1
python3 -B rerun.py stock-key "$D/rerun-stock-key" --smoke >raw/reruns/stock-key.log 2>&1

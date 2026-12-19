#!/usr/bin/env bash
# Isolate single-row table reuse from single-element map dispatch.
set -euo pipefail
cd "$E"
unset GOFLAGS TERO_MIX_CONFIG
python3 -B attached.py
versions=(linkedRows directRows pairedRows)
python3 -B diff.py "${versions[@]}"
python3 -B rowdiff.py "${versions[@]}"
python3 -B typed_diff.py "${versions[@]}"
python3 -B interop.py raw/interop "${versions[@]}"
python3 -B states.py --checkptr raw/continuous-attached "$D/accepted" "$D/linkedRows" "$D/directRows" "$D/pairedRows"
python3 -B sizes.py "${versions[@]}"
CPU=2 ROWHEAP_FILE=rowheap_late_test.go python3 -B rowheap.py raw/attached-heap linkedRows pairedRows
CPU=2 python3 -B retention.py raw/attached-hidden linkedRows pairedRows
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 -B run.py --cpu 2 --versions accepted,linkedRows,directRows,pairedRows --profiles Groups,Ten,Plus20,Long,Fleet --ops Decode,Reuse,ReuseEdit --rounds 6 --seeds 1531,4211,6637,9421 --scale 1.6 --tail 5 --out raw/attached >"$D/attached.log"
python3 -B summary.py raw/attached
unset TERO_MIX_CONFIG
python3 -B - <<'PY'
from create import *
for v in ('linkedRows','directRows','pairedRows'):
    name='shape'+v[0].upper()+v[1:]
    if not (d/name).exists():
        shutil.copytree(d/v,d/name)
        subprocess.run(['git','apply','--whitespace=error',e/'geometry.patch'],cwd=d/name,check=True)
    build(name)
PY
export TERO_MIX_CONFIG="$E/bench/geometry.json"
python3 -B run.py --cpu 2 --versions geometryAccepted,shapeLinkedRows,shapeDirectRows,shapePairedRows --profiles GroupsEven,GroupsVaried,GroupsWide,GroupsSkew,TenEven,TenVaried,TenSkew,Plus20Skew --ops Reuse,ReuseEdit --rounds 6 --seeds 1279,4107,6479,9371 --scale 1.18 --tail 0 --out raw/attached-shape >"$D/attached-shape.log"
python3 -B summary.py raw/attached-shape
unset TERO_MIX_CONFIG
python3 -B snapshot.py
python3 -B compress_records.py

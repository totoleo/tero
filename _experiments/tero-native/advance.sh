#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
python3 advance.py
python3 typed_diff.py eager staggerRows
python3 rowdiff.py eager rotateRows staggerRows
python3 diff.py eager
python3 streamdiff.py eager
python3 interop.py raw/interop eager staggerRows
python3 sizes.py eager
CPU=2 ROWHEAP_FILE=rowheap_late_test.go python3 rowheap.py raw/rotation-heap eager rotateRows staggerRows
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 2 --versions release8,eager,rotateRows,staggerRows --profiles Groups,Ten,OneI32,Fleet,Plus5,Plus20 --ops Reuse,ReuseEdit --rounds 6 --seeds 2377,3893,6197,8461 --scale 1.15 --tail 10 --out raw/rotation >"$D/rotation.log"
python3 summary.py raw/rotation

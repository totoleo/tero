#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
python3 guard_rows.py
CPU=2 python3 rowheap.py raw/rowheap release8 reviewed capRows cycleRows
python3 rowdiff.py capRows cycleRows
python3 interop.py raw/interop capRows cycleRows
export TERO_MIX_CONFIG="$E/bench/curve.json"
python3 run.py --cpu 2 --versions curveReview,curvePrefix,capRows,cycleRows --profiles Width64,Width257,Width512,Jitter,Keys0,Keys16,Ragged,Row64 --ops Reuse,ReuseEdit --rounds 6 --seeds 4013,7793,1381,9419 --scale 1.55 --tail 24 --out raw/guard >"$D/guard.log"
python3 summary.py raw/guard

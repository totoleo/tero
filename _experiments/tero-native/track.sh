#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
python3 row_guard_ids.py
CPU=2 ROWHEAP_FILE=rowheap_late_test.go python3 rowheap.py raw/lateheap release8 capRows cycleRows trackRows littleRows periodRows
python3 rowdiff.py trackRows littleRows periodRows
python3 interop.py raw/interop trackRows
export TERO_MIX_CONFIG="$E/bench/curve.json"
python3 run.py --cpu 2 --versions capRows,littleRows,trackRows,periodRows --profiles Width1,Width64,Width128,Width257,Jitter,Ragged,Row64 --ops Reuse,ReuseEdit --rounds 6 --seeds 5023,8719,1847,7867 --scale 1.10 --tail 24 --out raw/track >"$D/track.log"
python3 summary.py raw/track

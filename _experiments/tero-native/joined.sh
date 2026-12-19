#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
python3 joined.py
python3 interop.py raw/interop joinedRead joinedAppend
python3 diff.py joinedRead
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 2 --versions accepted,appendAccepted,joinedRead,joinedAppend --profiles Groups,Ten,Long,Fleet,Plus5,Plus20 --ops Encode,EditWrite,ReuseEdit --rounds 6 --seeds 1951,3593,5503,8317 --scale 2.5 --tail 4 --out raw/joined >"$D/joined.log"
python3 summary.py raw/joined

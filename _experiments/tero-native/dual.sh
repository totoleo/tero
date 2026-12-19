#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 1,2 --workers 2 --versions release8,delivery --profiles Groups,Ten,OneI32,Fleet,Plus5,Plus20 --ops Encode,Decode,Reuse,ReuseEdit --rounds 6 --seeds 1811,4229,6311,9833 --scale 1.05 --tail 0 --out raw/dualDelivery >"$D/dualDelivery.log"
python3 summary.py raw/dualDelivery

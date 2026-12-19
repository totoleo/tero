#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
python3 append_lab.py append8:release8 appendDelivery:delivery
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 2 --versions release8,delivery,append8,appendDelivery --profiles Groups,Ten,OneI32,Fleet,Plus5,Plus20,Long,Matrix --ops Encode,EditWrite,ReuseEdit --rounds 6 --seeds 2137,4217,6199,8209 --scale 1.05 --tail 6 --out raw/append >"$D/append.log"
python3 summary.py raw/append

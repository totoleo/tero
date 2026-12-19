#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
export PATH=/tmp/tero-pr6/stable/go/bin:$PATH GOCACHE="$D/g127-cache" GOTOOLCHAIN=local
python3 deliver_setup.py deliveryg127
python3 interop.py raw/interop deliveryg127
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 2 --versions release8g127,deliveryg127 --profiles Groups,Ten,OneI32,Fleet,Plus5,Plus20,Long,Matrix --ops Encode,Decode,Reuse,EditWrite,ReuseEdit --rounds 6 --seeds 2539,3719,5243,6011,7457,9241 --scale 1.2 --tail 6 --out raw/delivery127 >"$D/delivery127.log"
python3 summary.py raw/delivery127

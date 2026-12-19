#!/usr/bin/env bash
# Serial reference rerun after all other tests and overlapping builds have exited.
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
python3 -B states.py --checkptr raw/continuous-checkptr "$D/release8" "$D/accepted"
(
    export PATH=/tmp/tero-pr6/stable/go/bin:$PATH GOCACHE="$D/g127-cache" GOTOOLCHAIN=local
    python3 -B states.py --checkptr raw/continuous127 "$D/release8" "$D/accepted"
    python3 -B -c 'from create import build;build("release8g127");build("acceptedg127")'
    export TERO_MIX_CONFIG="$E/bench/binding.json"
    python3 -B run.py --cpu 2 --profiles Groups,Ten,OneI32,Fleet,Plus5,Plus20,Long,Matrix --ops Encode,Decode,Reuse,EditWrite,ReuseEdit --rounds 6 --seeds 2423,3947,5219,6481,7727,8929 --scale 1.4 --tail 8 --versions release8g127,acceptedg127 --out raw/clean127 >"$D/clean127.log"
    python3 -B summary.py raw/clean127
)
python3 -B geometry.py
export TERO_MIX_CONFIG="$E/bench/geometry.json"
python3 -B run.py --cpu 2 --profiles "$(python3 -B -c 'import json;print(",".join(json.load(open("bench/geometry.json"))["profiles"]))')" --ops Encode,Decode,Reuse,EditWrite,ReuseEdit --rounds 6 --seeds 1543,3847,5923,8543 --scale 1.3 --tail 3 --versions geometry8,geometryAccepted --out raw/geometry >"$D/geometry.log"
python3 -B summary.py raw/geometry
python3 -B geometry.py raw/geometry
unset TERO_MIX_CONFIG
python3 -B -c 'from create import build;[build(v) for v in ("release8","accepted","append8","appendAccepted")]'
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 -B run.py --cpu 2 --rpc --profiles Fleet,Plus5,Plus20,Groups,Ten,Long --rounds 6 --seeds 2357,4289,6659,9043 --scale 2.25 --tail 0 --versions release8,accepted,append8,appendAccepted --out raw/exchange >"$D/exchange.log"
python3 -B summary.py raw/exchange
unset TERO_MIX_CONFIG
python3 -B snapshot.py
python3 -B simulate.py "$D/custom-skew" --geometry skew --weights 48,24,8,20 --batch 1600 --keys churn --seeds 7251,8403 --cpu 2 --reuse 0,35,100,OnlyNested,OnlyGroups,EscapeNested --smoke
python3 -B compress_records.py

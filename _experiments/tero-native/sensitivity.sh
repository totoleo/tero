#!/usr/bin/env bash
set -euo pipefail
cd "$E"
python3 vary.py varbase:base varnative:native 
python3 run.py --cpu 1 --versions varbase,varnative --profiles Fleet,Long,SpreadLong,Short --ops Decode,Reuse,EditWrite --rounds 6 --seeds 8221,4429,17389 --scale 1 --tail 0 --out raw/varied >"$D/varied.log"
python3 summary.py raw/varied
python3 bind.py rowbind:bind rowsmall:small rowsingle:single
TERO_MIX_CONFIG="$E/bench/binding.json" python3 run.py --cpu 1 --versions native,rowbind,rowsmall,rowsingle --profiles OneI32,Plus20,Plus5 --ops Decode,EditWrite --rounds 8 --seeds 4319,2851,9973 --scale 1.1 --tail 0 --out raw/binding >"$D/binding.log"
python3 summary.py raw/binding
python3 probe.py finalprobe:clean
python3 diff.py finalprobe
python3 run.py --cpu 1 --versions base,native,finalprobe --profiles Fleet,Plus5,Plus20,Long,SpreadLong,LongChurn,Small --ops Encode,EditWrite --rounds 6 --seeds 9941,8737,9389,3179 --scale 1.2 --tail 8 --out raw/encoding >"$D/encoding.log"
python3 summary.py raw/encoding


#!/usr/bin/env bash
set -euo pipefail
cd "$E"
python3 bind_live.py native rowbind rowsmall rowsingle
python3 ablate.py maponly:tags tagonly:map
python3 run.py --cpu 2 --versions clean,maponly,tagonly,native --profiles Long,SpreadLong,Fleet,Plus20,Groups,Ten --ops Decode,Reuse --rounds 6 --seeds 4327,6257,10861,22937 --scale 1.1 --tail 0 --out raw/isolate >"$D/isolate.log"
python3 summary.py raw/isolate
python3 run.py --cpu 1,2 --workers 2 --versions base,native,finalprobe --profiles Fleet,Plus5,Plus20,Long --ops Encode,Decode,Reuse,EditWrite --rounds 6 --seeds 827,6229,4481 --scale 1 --tail 0 --out raw/dual >"$D/dual.log"
python3 summary.py raw/dual
python3 run.py --cpu 1 --rpc --versions base,native,finalprobe --profiles Fleet,Plus5,Plus20 --rounds 6 --seeds 6343,1181,9133,3049 --scale 1.3 --tail 0 --out raw/rpc >"$D/rpc.log"
python3 summary.py raw/rpc


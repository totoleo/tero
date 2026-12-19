#!/usr/bin/env bash
set -euo pipefail
cd "$E"
python3 rowsize.py columns:columns rowsize:generic rowfast:fast >"$D/columns-build.log" 2>&1 || { tail -24 "$D/columns-build.log"; exit 1; }
python3 run.py --cpu 2 --versions native,columns,rowsize,rowfast --profiles Long,SpreadLong,Short,Fleet,Plus20 --ops Encode,EditWrite --rounds 6 --seeds 7841,4297,10837,13633 --scale 1.25 --tail 0 --out raw/sizing >"$D/sizing.log"
python3 summary.py raw/sizing

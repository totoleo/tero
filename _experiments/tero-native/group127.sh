#!/usr/bin/env bash
set -euo pipefail
cd "$E"
export PATH="${GO127BIN:-/tmp/tero-pr6/stable/go/bin}:$PATH" GOTOOLCHAIN=local
export GOCACHE="$D/g127-cache"
python3 groups127.py >"$D/g127fold-build.log" 2>&1 || { tail -22 "$D/g127fold-build.log";exit 1; }
python3 interop.py raw/interop baseg127 nativeg127 probeg127 foldprobeg127
python3 run.py --cpu 2 --versions pr6g127,baseg127,foldgog127,foldprobeg127 --profiles Groups,GroupsChurn,Fleet --ops Encode,EditWrite --rounds 6 --seeds 9539,5563,3571,7583 --scale 1.2 --tail 0 --out raw/group127 >"$D/group127.log"
python3 summary.py raw/group127

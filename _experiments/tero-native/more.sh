#!/usr/bin/env bash
set -euo pipefail
cd "$E"
PROFILES=Fleet,Small,Plus5
python3 run.py --cpu 2 --versions native,names --profiles "$PROFILES" --ops Encode,EditWrite --rounds 6 --seeds 7177,5273,9421,2027 --scale 1.6 --tail 0 --out raw/names >"$D/names.log"
python3 summary.py raw/names
python3 run.py --cpu 2 --versions keynorm,keyhint --profiles "$PROFILES" --ops Encode,EditWrite --rounds 6 --seeds 7177,5273,9421,2027 --scale 1.6 --tail 0 --out raw/namechange >"$D/namechange.log"
python3 summary.py raw/namechange
TERO_MIX_CONFIG="$E/bench/binding.json" python3 run.py --cpu 2 --versions native,leafguard --profiles OneI32,Matrix,Plus20,Fleet --ops Decode,Reuse,EditWrite --rounds 6 --seeds 7907,2591,1637,5233 --scale 1.4 --tail 0 --out raw/leaf >"$D/leaf.log"
python3 summary.py raw/leaf
export PATH="${GO127BIN:-/tmp/tero-pr6/stable/go/bin}:$PATH" GOTOOLCHAIN=local
export GOCACHE="$D/g127-cache"
python3 go127.py >"$D/g127.log" 2>&1 || { tail -20 "$D/g127.log"; exit 1; }
python3 run.py --cpu 2 --versions baseg127,nativeg127,probeg127 --profiles Fleet,Plus5,Plus20,Long --ops Encode,Decode,Reuse,EditWrite --rounds 6 --seeds 4621,7297,3343 --scale 1.1 --tail 0 --out raw/release >"$D/release.log"
python3 summary.py raw/release


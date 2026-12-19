#!/usr/bin/env bash
set -euo pipefail
cd "$E"
if [[ ! -x "$D/bin/pr6.test" ]] || [[ ! -f raw/pr6-incompatible.log ]]; then python3 history.py; fi
python3 run.py --cpu 2 --versions pr6,base,native,finalprobe --profiles Fleet,Long,Ten,Groups --ops Encode,Decode,EditWrite --rounds 6 --seeds 7301,9137,123457,87119 --scale 1 --tail 0 --out raw/history >"$D/history.log"
python3 summary.py raw/history
python3 copy_strings.py f64:64 fbound:bounded fexact:exact
python3 streamdiff.py f64 fbound fexact
TERO_MIX_CONFIG="$E/bench/strings.json" python3 run.py --cpu 1 --versions native,f64,fbound,fexact --profiles Words256,Words32,Fleet,Long --ops Decode --rounds 6 --seeds 6203,6451,7331,94711 --scale 1.5 --tail 0 --out raw/fastcopy >"$D/fastcopy.log"
python3 summary.py raw/fastcopy


#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
python3 fresh_rows.py
python3 typed_diff.py headerRow freshRow freshLeaf
python3 rowdiff.py freshRow
python3 interop.py raw/interop freshRow
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 2 --versions eager,headerRow,freshRow,freshLeaf --profiles OneI32,Plus20,Fleet --ops Decode,EditWrite,Reuse --rounds 6 --seeds 1229,3011,9199,4787 --scale 1.4 --tail 0 --out raw/fresh >"$D/fresh.log"
python3 summary.py raw/fresh

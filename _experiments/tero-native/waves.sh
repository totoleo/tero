#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
python3 waves.py
CPU=2 python3 renewal.py raw/wave-delay rotateRows wave4 wave8 wave16
CPU=2 ROWHEAP_FILE=rowheap_late_test.go python3 rowheap.py raw/wave-heap wave4 wave8 wave16
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 2 --versions rotateRows,wave4,wave8,wave16 --profiles Groups,Ten,Plus20 --ops Reuse,ReuseEdit --rounds 6 --seeds 2917,4099,5839,7121 --scale 1.2 --tail 12 --out raw/waves >"$D/waves.log"
python3 summary.py raw/waves

#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset GOFLAGS TERO_MIX_CONFIG
python3 -B arena.py
python3 -B sizes.py arenaAdaptive arena64 arena256
python3 -B states.py --checkptr raw/continuous-arena "$D/accepted" "$D/arenaAdaptive" "$D/arena64" "$D/arena256"
CPU=2 ROWHEAP_FILE=rowheap_late_test.go python3 -B rowheap.py raw/arena-heap arena64 arenaAdaptive
python3 -B interop.py raw/interop arenaAdaptive arena64
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 -B run.py --cpu 2 --versions accepted,arena64,arena256,arenaAdaptive --profiles Fleet,Plus20,Groups,Ten --ops Reuse,ReuseEdit --rounds 6 --seeds 1361,3607,5671,8009 --scale 1.4 --tail 0 --out raw/arena >"$D/arena.log"
python3 -B summary.py raw/arena
unset TERO_MIX_CONFIG
python3 -B snapshot.py
python3 -B compress_records.py

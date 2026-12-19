#!/usr/bin/env bash
set -euo pipefail
cd "$E"
python3 stream.py seq:all wide:long span:span
python3 streamdiff.py base native seq wide span
python3 diff.py seq wide span
TERO_MIX_CONFIG="$E/bench/strings.json" python3 run.py --cpu 1 --versions native,seq,wide,span --profiles Fleet,Words32,Words256,Long,SpreadLong --ops Decode --rounds 6 --seeds 8653,9479,68113,2411 --scale 1.2 --tail 0 --out raw/stream >"$D/stream.log"
python3 summary.py raw/stream


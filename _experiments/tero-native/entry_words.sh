#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
python3 entry_words.py
python3 interop.py raw/interop byteWords cachedWords groupPrefix
python3 diff.py byteWords cachedWords groupPrefix
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 2 --versions delivery,byteWords,cachedWords,groupPrefix --profiles Groups,GroupsChurn,GroupsStable,Ten,Long,Fleet,Plus20 --ops Encode,ReuseEdit --rounds 6 --seeds 2321,3473,6187,9701 --scale 1.3 --tail 0 --out raw/words >"$D/words.log"
python3 summary.py raw/words

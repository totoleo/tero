#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset GOFLAGS TERO_MIX_CONFIG
python3 -B baseline.py
python3 -B -c 'from create import build;build("release8");build("accepted")'
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 -B run.py --cpu 2 --profiles Fleet,Long,Groups,Ten --ops Encode,Decode,Reuse,EditWrite,ReuseEdit --seeds 1559,4219,6269,9491 --rounds 6 --scale 1.2 --tail 3 --versions legacy6,release8,accepted --out raw/samecalls >"$D/samecalls.log"
python3 -B summary.py raw/samecalls
unset TERO_MIX_CONFIG
python3 -B snapshot.py
python3 -B compress_records.py

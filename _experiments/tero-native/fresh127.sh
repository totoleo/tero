#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
export PATH=/tmp/tero-pr6/stable/go/bin:$PATH GOCACHE="$D/g127-cache" GOTOOLCHAIN=local
python3 - <<'PY'
from create import *
assert 'go1.27.5'==subprocess.check_output(['go','env','GOVERSION'],text=True).strip()
for v in ['eager','freshRow','freshLeaf']:
    name=v+'g127'
    if not (d/name).exists(): shutil.copytree(d/v,d/name)
    build(name)
PY
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 2 --versions release8g127,eagerg127,freshRowg127,freshLeafg127 --profiles OneI32 --ops Decode,EditWrite,Reuse --rounds 6 --seeds 2339,3257,5897,7103,8171,9043 --scale 1.25 --tail 0 --out raw/fresh127 >"$D/fresh127.log"
python3 summary.py raw/fresh127

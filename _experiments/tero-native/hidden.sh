#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
python3 retire_guard.py
CPU=2 python3 retention.py raw/hidden release8 delivery primeGuard pulseGuard longGuard
python3 - <<'PY'
from create import build
for name in ['primeGuard','pulseGuard','longGuard']:build(name)
PY
python3 typed_diff.py primeGuard pulseGuard longGuard
python3 rowdiff.py primeGuard pulseGuard longGuard
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 2 --versions delivery,primeGuard,pulseGuard,longGuard --profiles Groups,Ten,OneI32,Fleet,Plus20 --ops Reuse,ReuseEdit --rounds 6 --seeds 2267,3571,6337,8117 --scale 1.4 --tail 6 --out raw/guarded >"$D/guarded.log"
python3 summary.py raw/guarded

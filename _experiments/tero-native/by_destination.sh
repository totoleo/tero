#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
python3 root_age.py
CPU=2 python3 retention.py raw/hidden-root rootGuard rowPulse epochGuard
mkdir raw/root-unit
for v in rootGuard rowPulse; do
    (
        td=$(mktemp -d)
        cp -r "$D/$v"/. "$td/"
        cp extra/root_guard_test.go "$td/internal/jit/codec/"
        cd "$td"
        go test -mod=readonly -count=4 -gcflags=all=-d=checkptr=2 -run '^Test(Reus|MapList)' -v ./internal/jit/codec >"$E/raw/root-unit/$v.log" 2>&1 || { tail -18 "$E/raw/root-unit/$v.log";exit 1; }
    )
done
python3 - <<'PY'
from create import build
for v in ['rootGuard','rowPulse','epochGuard']: build(v)
PY
python3 typed_diff.py rootGuard rowPulse epochGuard
python3 rowdiff.py rootGuard rowPulse epochGuard
CPU=2 python3 renewal.py raw/root-delay delivery rootGuard rowPulse
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 2 --versions delivery,rootGuard,rowPulse,epochGuard --profiles Groups,Ten,OneI32,Fleet,Plus20 --ops Reuse,ReuseEdit --rounds 6 --seeds 2851,4799,6779,9901 --scale 1.3 --tail 8 --out raw/rootage >"$D/rootage.log"
python3 summary.py raw/rootage

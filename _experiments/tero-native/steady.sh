#!/usr/bin/env bash
# Independent holdout. Give automatic collection many more opportunities to run.
set -euo pipefail
cd "$E"
unset GOFLAGS
export TERO_MIX_CONFIG="$E/bench/policy.json"
python3 run.py --cpu 2 --versions policy8,policyAccepted --profiles FleetR0,FleetR100,Plus5R0,Plus5R100,Plus20R0,Plus20R25,Plus20R50,Plus20R75,Plus20R100,Plus20OnlyNested,Plus20OnlyGroups,Plus20EscapeNested --ops Reuse,ReuseEdit --rounds 4 --seeds 3023,4567,5653,6659,7853,9787 --scale 16 --tail 0 --out raw/steady >"$D/steady.log"
python3 summary.py raw/steady
python3 -B - <<'PY'
from policy_summary import compute,write,E
root=E/'raw/steady'
write(root/'ownership.csv',compute(root))
PY
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 2 --versions release8,accepted --profiles Groups,Ten,OneI32,Fleet,Plus5,Plus20 --ops Encode,Decode,Reuse,EditWrite,ReuseEdit --rounds 4 --seeds 1321,2399,4003,5759,7651,9497 --scale 12 --tail 0 --out raw/sustained >"$D/sustained.log"
python3 summary.py raw/sustained

#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
python3 policy.py policy8:release8 policyFinal:delivery
export TERO_MIX_CONFIG="$E/bench/policy.json"
python3 run.py --cpu 2 --versions policy8,policyFinal --profiles "$(python3 -c 'from policy import profiles;print(",".join(profiles))')" --ops Reuse,ReuseEdit --rounds 6 --seeds 4201,6301,3457,9173 --scale 1.2 --tail 4 --out raw/policy >"$D/policy.log"
python3 summary.py raw/policy
python3 policy_summary.py

#!/usr/bin/env bash
# Fresh checkout of the final branch with the common two test-only timing files.
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
sha=$(git -C "$R" rev-parse perf/tero-eager-rows)
test "${sha:0:7}" != c807b20
python3 -B deliver_setup.py accepted "$sha"
python3 -B diff.py accepted
python3 -B streamdiff.py accepted
python3 -B typed_diff.py accepted
python3 -B rowdiff.py accepted
python3 -B interop.py raw/interop accepted
python3 -B interop.py --reflect raw/interop accepted
python3 -B sizes.py accepted
CPU=2 ROWHEAP_FILE=rowheap_late_test.go python3 -B rowheap.py raw/expiry-heap accepted
CPU=2 python3 -B retention.py raw/expiry-hidden accepted
CPU=2 python3 -B renewal.py raw/expiry-delay release8 accepted
export TERO_MIX_CONFIG="$E/bench/binding.json"
cfg=(--cpu 2 --profiles Groups,Ten,OneI32,Fleet,Plus5,Plus20,Long,Matrix --ops Encode,Decode,Reuse,EditWrite,ReuseEdit --rounds 6 --seeds 2423,3947,5219,6481,7727,8929 --scale 1.4 --tail 8)
python3 -B run.py "${cfg[@]}" --versions release8,accepted --out raw/accept >"$D/accept.log"
python3 -B summary.py raw/accept
(
    unset TERO_MIX_CONFIG
    export PATH=/tmp/tero-pr6/stable/go/bin:$PATH GOCACHE="$D/g127-cache" GOTOOLCHAIN=local
    python3 -B -c 'from create import build;build("release8g127")'
    python3 -B deliver_setup.py acceptedg127
    python3 -B interop.py raw/interop acceptedg127
    export TERO_MIX_CONFIG="$E/bench/binding.json"
    python3 -B run.py "${cfg[@]}" --versions release8g127,acceptedg127 --out raw/accept127 >"$D/accept127.log"
    python3 -B summary.py raw/accept127
)
python3 -B run.py --cpu 1,2 --workers 2 --versions release8,accepted --profiles Groups,Ten,OneI32,Fleet,Plus5,Plus20 --ops Encode,Decode,Reuse,ReuseEdit --rounds 6 --seeds 1433,4327,6551,9839 --scale 1.1 --tail 0 --out raw/concurrent >"$D/concurrent.log"
python3 -B summary.py raw/concurrent
unset TERO_MIX_CONFIG
python3 -B policy.py policyAccepted:accepted
export TERO_MIX_CONFIG="$E/bench/policy.json"
python3 -B run.py --cpu 2 --versions policy8,policyAccepted --profiles "$(python3 -B -c 'from policy import profiles; print(",".join(profiles))')" --ops Reuse,ReuseEdit --rounds 6 --seeds 4201,6301,3457,9173 --scale 1.2 --tail 4 --out raw/mixed >"$D/mixed.log"
python3 -B summary.py raw/mixed
python3 -B - <<'PY'
from policy_summary import compute,write,E
root=E/'raw/mixed'
write(root/'ownership.csv',compute(root))
PY
unset TERO_MIX_CONFIG
python3 -B append_lab.py appendAccepted:accepted
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 -B run.py --cpu 2 --versions release8,accepted,append8,appendAccepted --profiles Groups,Ten,OneI32,Fleet,Plus5,Plus20,Long --ops Encode,EditWrite,ReuseEdit --rounds 6 --seeds 1637,3847,5101,7559 --scale 1.1 --tail 4 --out raw/write >"$D/write.log"
python3 -B summary.py raw/write

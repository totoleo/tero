#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
# Any previous experiment must already have finished. Only lab binaries
# are discarded. The frozen sources are kept for replay and verification.
python3 -B - <<'PY'
from create import d
for f in (d/'bin').glob('*.test'):f.unlink()
PY
python3 -B buffers.py
python3 -B buffer_advice.py
python3 -B advice_trace.py
python3 -B interop.py raw/interop splitNil both1K
python3 -B states.py --checkptr raw/continuous-buffers "$D/accepted" "$D/splitNil" "$D/both1K"
export TERO_MIX_CONFIG="$E/bench/binding.json"
cfg=(--cpu 2 --profiles Fleet,Plus5,Plus20,Long,Groups,Ten,OneI32 --rounds 6 --seeds 1031,3787,6703,9677 --tail 4)
python3 -B run.py "${cfg[@]}" --ops Encode,ReuseEdit --scale 1.45 --versions sizeNil,appendNil,size1K,append1K --out raw/buffers >"$D/buffers.log"
python3 -B summary.py raw/buffers
python3 -B run.py "${cfg[@]}" --ops Encode --scale 1.75 --versions appendNil,splitNil --out raw/nil-hints >"$D/nil-hints.log"
python3 -B summary.py raw/nil-hints
python3 -B run.py "${cfg[@]}" --ops Encode --scale 1.75 --versions append1K,split1K,check1K,both1K --out raw/cap-hints >"$D/cap-hints.log"
python3 -B summary.py raw/cap-hints
unset TERO_MIX_CONFIG
python3 -B snapshot.py
python3 -B compress_records.py

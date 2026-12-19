#!/usr/bin/env bash
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
python3 deliver_setup.py delivery "$1"
python3 diff.py delivery
python3 streamdiff.py delivery
python3 typed_diff.py delivery
python3 rowdiff.py delivery
python3 interop.py raw/interop delivery
python3 interop.py --reflect raw/interop delivery
python3 sizes.py delivery
CPU=2 ROWHEAP_FILE=rowheap_late_test.go python3 rowheap.py raw/accepted-heap release8 delivery
export TERO_MIX_CONFIG="$E/bench/binding.json"
python3 run.py --cpu 2 --versions release8,delivery --profiles Groups,Ten,OneI32,Fleet,Plus5,Plus20,Long,Matrix --ops Encode,Decode,Reuse,EditWrite,ReuseEdit --rounds 6 --seeds 3727,4463,6143,8377,9551,2341 --scale 1.25 --tail 8 --out raw/delivery >"$D/delivery.log"
python3 summary.py raw/delivery

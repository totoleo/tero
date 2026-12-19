#!/usr/bin/env bash
# Exercise the small archive as a user would, independent of any checkout.
set -euo pipefail
cd "$E"
unset GOFLAGS TERO_MIX_CONFIG
output=${1:-"$E/example"}
core=${2:-2}
temp=$(mktemp -d)
discard_work() { python3 -c 'import shutil,sys;shutil.rmtree(sys.argv[1])' "$temp"; }
trap discard_work EXIT
python3 -B package_simulator.py "$temp/test.zip"
python3 -m zipfile -e "$temp/test.zip" "$temp"
(
    unset E R D
    cd "$temp/tero-simulator"
    sha256sum --quiet -c SHA256SUMS
    opts=()
    if [[ -f "$output/plan.json" && ! -e "$output/result.html" ]];then opts+=(--resume);fi
    if [[ ! -f "$output/result.html" ]];then
    python3 -B simulate.py "$output" "${opts[@]}" \
        --candidate guard --weights 51,28,11,10 --shapes 50,30,20 --batch 1600 \
        --geometry varied --keys mixed --burst 8 --spread --evolve 10 \
        --reuse 0,50,100,OnlyNested,OnlyGroups,EscapeNested \
        --writer both --scale 8 --seeds 2063,4091,6131,8191 --rounds 6 --cpu "$core"
    fi
    python3 -B check_cli.py "$output"
)
python3 -B - "$output" <<'PY'
from compress_records import compress
from pathlib import Path
import sys
print("compressed",compress(Path(sys.argv[1])))
PY
python3 -B check_cli.py "$output"

#!/usr/bin/env bash
# Run order and adaptive smoke checks from the portable zip with no working repository.
set -euo pipefail
cd "$(dirname "$0")"
root="$PWD"
core=$1
dest=$2
mkdir -p "$dest"
dest=$(cd "$dest" && pwd)
temp=$(mktemp -d)
discard_comparison(){ python3 -c 'import shutil,sys;shutil.rmtree(sys.argv[1])' "$temp"; }
trap discard_comparison EXIT
python3 -B package_simulator.py "$temp/example.zip"
python3 -m zipfile -e "$temp/example.zip" "$temp"
cd "$temp/tero-simulator"
unset R D E GOFLAGS
sha256sum --quiet -c SHA256SUMS
for mode in original reverse shuffle;do
  opts=()
  if [[ -f "$dest/$mode/result.html" ]];then continue;fi
  if [[ -f "$dest/$mode/plan.json" ]];then opts+=(--resume);fi
  python3 -B simulate.py "$dest/$mode" --candidate combined --row-order "$mode" \
    --geometry varied --weights 51,28,11,10 --shapes 50,30,20 --batch 1600 \
    --burst 8 --spread --evolve 10 --unknown front --schema rpc --buffer 0 \
    --reuse 0,50,100 --list-run 8 --cpu "$core" --smoke "${opts[@]}"
done
python3 -B check_cli.py "$dest/"{original,reverse,shuffle}
python3 -B row_permutation.py "$dest/"{original,reverse,shuffle}
if [[ ! -f "$dest/adaptive/result.html" ]];then
  opts=()
  if [[ -f "$dest/adaptive/plan.json" ]];then opts+=(--resume);fi
  python3 -B simulate.py "$dest/adaptive" --candidate adaptive --row-order reverse --writer both \
    --geometry varied --weights 51,28,11,10 --shapes 50,30,20 --batch 1600 \
    --burst 8 --spread --evolve 10 --unknown front --schema rpc --buffer 0 \
    --reuse 0,50,100 --list-run 8 --cpu "$core" --smoke "${opts[@]}"
fi
python3 -B check_cli.py "$dest/adaptive"

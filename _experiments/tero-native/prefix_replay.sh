#!/usr/bin/env bash
set -euo pipefail
cd "$E"
python3 prefix.py >"$D/prefix-build.log" 2>&1 || { tail -23 "$D/prefix-build.log";exit 1; }
python3 streamdiff.py wipe32 wipe64
mkdir -p raw/prefix-check
for name in wipe32 wipe64; do
  (
  dir=$(mktemp -d)
  cp -r "$D/$name"/. "$dir/"
  cp extra/prefix_test.go "$dir/internal/jit/codec/"
  cd "$dir"
  go test -v -mod=readonly -gcflags=all=-d=checkptr=2 -count=1 -run "^Test(StringPrefixSafety|ShortStrings|LargeString|Reus)" ./internal/jit/codec > "$E/raw/prefix-check/$name.log" 2>&1 || { tail -22 "$E/raw/prefix-check/$name.log";exit 1; }
  )
done
TERO_MIX_CONFIG="$E/bench/strings.json" python3 run.py --cpu 2 --versions native,f64,wipe64,wipe32 --profiles Words256,Words32,Fleet,Plus20 --ops Decode,EditWrite --rounds 6 --seeds 4751,5039,6367,14503 --scale 1.15 --tail 4 --out raw/prefix >"$D/prefix.log"
python3 summary.py raw/prefix
TERO_MIX_CONFIG="$E/bench/variable_strings.json" python3 run.py --cpu 2 --versions altbase,alt64,alt32 --profiles Words256,WordsSparse,WordsEdge,WordsSpill,WordsTiny --ops Decode --rounds 6 --seeds 2713,5693,7541,6581 --scale 1.2 --tail 0 --out raw/distribution >"$D/distribution.log"
python3 summary.py raw/distribution

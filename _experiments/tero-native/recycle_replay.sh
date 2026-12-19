#!/usr/bin/env bash
set -euo pipefail
cd "$E"
python3 recycle.py mapsback:maps slicesback:slices allback:all >"$D/recycle-build.log" 2>&1 || { tail -13 "$D/recycle-build.log";exit 1; }
mkdir -p raw/reuse-check
for name in mapsback slicesback allback;do
 (
  clone=$(mktemp -d)
  cp -r "$D/$name"/. "$clone/"
  cp extra/reuse_rows_test.go "$clone/internal/jit/codec/"
  cd "$clone"
  go test -v -mod=readonly -gcflags=all=-d=checkptr=2 -count=1 -run "^Test(Reus|MapList|LargeString|ShortStrings)" ./internal/jit/codec > "$E/raw/reuse-check/$name.log" 2>&1 || { tail -18 "$E/raw/reuse-check/$name.log";exit 1; }
 )
done
python3 interop.py raw/interop mapsback slicesback allback
python3 diff.py allback
TERO_MIX_CONFIG="$E/bench/binding.json" python3 run.py --cpu 2 --versions native,mapsback,slicesback,allback --profiles OneI32,Groups,Ten,Matrix,Fleet,Plus5,Plus20 --ops Reuse --rounds 6 --seeds 2087,6841,6719,1559 --scale 1.25 --tail 6 --out raw/recycling >"$D/recycle.log"
python3 summary.py raw/recycling


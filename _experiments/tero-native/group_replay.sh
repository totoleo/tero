#!/usr/bin/env bash
set -euo pipefail
cd "$E"
python3 fold.py > "$D/fold-build.log" 2>&1 || { tail -25 "$D/fold-build.log";exit 1; }
mkdir -p raw/fold-check
for build in native foldgo foldprobe; do
  (
    if test "$build" = foldprobe; then export GOFLAGS="-overlay=$(cat "$D/foldprobe-overlay-path")"; fi
    td=$(mktemp -d)
    cp -r "$D/$build"/. "$td/"
    cp extra/group_fold_test.go "$td/internal/jit/codec/"
    if test "$build" = foldprobe; then
      unset GOFLAGS
      path=$(python3 -c 'import fold,sys;from pathlib import Path;print(fold.view(Path(sys.argv[1]),Path(sys.argv[2])/"view",True))' "$td" "$(mktemp -d)")
      export GOFLAGS="-overlay=$path"
    fi
    cd "$td"
    go test -v -mod=readonly -gcflags=all=-d=checkptr=2 -count=1 -run "^Test(GroupFold|Tero|MapList)" ./internal/jit/codec > "$E/raw/fold-check/$build.log" 2>&1 || { tail -16 "$E/raw/fold-check/$build.log";exit 1; }
  )
done
python3 run.py --cpu 2 --versions pr6,native,finalprobe,foldprobe --profiles Groups,GroupsStable,GroupsChurn,GroupsAlternate,GroupsPhase --ops Encode,EditWrite --rounds 6 --seeds 65537,9007,6361,4623 --scale 1.25 --tail 0 --out raw/grouped >"$D/grouped.log"
python3 summary.py raw/grouped
python3 run.py --cpu 2 --versions native,foldgo,finalprobe,foldprobe --profiles Groups,Fleet,Plus5,Plus20 --ops Encode,EditWrite --rounds 6 --seeds 9817,2503,1783,6311 --scale 1.3 --tail 0 --out raw/groupmix >"$D/groupmix.log"
python3 summary.py raw/groupmix

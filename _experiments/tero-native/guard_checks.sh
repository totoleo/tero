#!/usr/bin/env bash
# Run in scratch. $1 is a clean checkout, $3 optionally selects the count branch.
set -euo pipefail
cd "$(dirname "$0")"
export E="$PWD" FRUGAL_NO_JIT=0 FRUGAL_CONTRACT_BACKEND=jit GOTOOLCHAIN=local
unset GOFLAGS TERO_MIX_CONFIG TERO_SIMLAB TERO_MIX_PROFILES TERO_MIX_SEED
source_repo=$(cd "$1" && pwd)
study=${3:-guard}
case "$study" in
    guard) candidate=revised ;;
    count) candidate=countRows ;;
    *) echo "expected guard or count" >&2; exit 2 ;;
esac
expected=$(python3 -B -c 'import json,sys;k=sys.argv[1];print(json.load(open(k+"-head.json"))["perf/tero-row-"+k])' "$study")
test "$(git -C "$source_repo" rev-parse HEAD)" = "$expected"
test -z "$(git -C "$source_repo" status --porcelain)"
export D=$(mktemp -d)
discard_checks() { python3 -c 'import shutil,sys;shutil.rmtree(sys.argv[1])' "$D"; }
trap discard_checks EXIT
case "${2:-verify}" in
    verify)
        python3 -B "verify_$study.py" "$source_repo" >"raw/$study-verify.log" 2>&1
        python3 -B rebuild.py --sources base release8 accepted
        mkdir "$D/$candidate"
        git -C "$source_repo" archive "$expected" | tar -xf - -C "$D/$candidate"
        for script in diff rowdiff typed_diff streamdiff;do python3 -B "$script.py" "$candidate";done
        python3 -B interop.py raw/interop "$candidate"
        python3 -B interop.py --reflect raw/interop "$candidate"
        python3 -B states.py --checkptr "raw/continuous-$study" "$D/release8" "$D/$candidate"
        out=raw/boundary
        if [[ "$study" == count ]];then out=raw/boundary-count;fi
        python3 -B boundary.py "$out" "$D/release8" "$D/accepted" "$D/$candidate"
        python3 -B sizes.py "$candidate"
        CPU="${CPU:-2}" ROWHEAP_FILE=rowheap_late_test.go python3 -B rowheap.py "raw/$study-heap" release8 accepted "$candidate"
        CPU="${CPU:-2}" python3 -B retention.py "raw/$study-hidden" release8 accepted "$candidate"
        if [[ "$study" == guard ]];then python3 -B account.py raw/controls/guard-account --guard;fi
        ;;
    matrix)
        : "${GO120:?path to Go 1.20}" "${GO127:?path to Go 1.27}"
        extra=()
        if [[ "$study" == guard ]];then extra+=(--ready raw/ready-matrix --encoders raw/encoder-matrix)
        else extra+=(--empty raw/empty-matrix --decay raw/decay-matrix);fi
        python3 -B matrix.py "${extra[@]}" "$source_repo" "raw/$study-matrix" \
            go:vet,reflect,jit,race,optional,arm64,arm64-probe \
            "$GO120":jit,race "$GO127":jit,race,optional,cross
        ;;
    *) echo "expected verify or matrix" >&2; exit 2 ;;
esac

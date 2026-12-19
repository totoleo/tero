#!/usr/bin/env bash
# R points at a checkout with the PR #8 history. D and the log directory must have space available.
set -euo pipefail
cd "$(dirname "$0")"
unset GOFLAGS TERO_MIX_CONFIG TERO_SIMLAB TERO_MIX_PROFILES TERO_MIX_SEED
export GOTOOLCHAIN=local FRUGAL_NO_JIT=0 FRUGAL_CONTRACT_BACKEND=jit
output=${1:-raw}
mkdir -p "$output"
out=$(cd "$output" && pwd)
temp=$(mktemp -d)
discard_work() { python3 -c 'import shutil,sys;shutil.rmtree(sys.argv[1])' "$temp"; }
trap discard_work EXIT
python3 -B verify_delivery.py "$R" >"$out/git-verify.log" 2>&1
python3 -B verify_sources.py "$R" >"$out/source-check.log" 2>&1
mkdir "$out/direct" "$out/reruns"
base=64e56ed263431dbca9890ab63ac633bf843f7ed8
for patch in synthetic-only review-first complete safety; do
    echo "Validating $patch"
    root="$temp/$patch"
    mkdir "$root"
    git -C "$R" archive "$base" | tar -xf - -C "$root"
    git -C "$root" apply --check "$PWD/$patch.patch"
    git -C "$root" apply "$PWD/$patch.patch"
    if [[ $patch == safety ]]; then
        bash safety.sh "$root" "$out/safety-only"
    else
        if [[ $patch == review-first ]]; then
            bash safety.sh "$root" "$out/safety-bench"
        fi
        (
            cd "$root/tests"
            export TERO_MIX_PROFILES=Fleet,Plus5,Plus20 TERO_MIX_SEED=7301 GOMAXPROCS=1
            go test -mod=readonly -count=1 -v -run '^Test(APIContract|Synthetic|ApacheContainerInterop)' \
                -bench '^BenchmarkSynthetic(Mix|RPC)$' -benchmem -benchtime=1x \
                archetypes_test.go api_contract_test.go synthetic_*test.go apache_containers_test.go
        ) >"$out/direct/$patch.log" 2>&1
    fi
done
for study in accept mixed geometry buffers samecalls grouped joined arena; do
    echo "Checking replay inputs for $study"
    args=()
    if [[ $study == grouped || $study == joined ]]; then args+=(--allow-probe); fi
    python3 -B rerun.py "$study" "$temp/$study" --smoke "${args[@]}" >"$out/reruns/$study.log" 2>&1
done
for study in screen decision; do
    echo "Checking nested row inputs for $study"
    python3 -B replay_rows.py "$study" "$temp/$study" --cpu 2 --smoke >"$out/reruns/$study.log" 2>&1
done
if python3 -B rerun.py joined "$temp/blocked" --smoke >"$out/reruns/probe-guard.log" 2>&1; then
    echo "Overlay not explicitly approved" >&2
    exit 1
fi
grep -q 'needs a private Go overlay' "$out/reruns/probe-guard.log"
echo "Verified deliverables, public benchmarks and replay inputs."

#!/usr/bin/env bash
# The current PATH selects the Go compiler. The source and log directories must differ.
set -euo pipefail
if (( $# < 3 )); then
    echo 'bash validate.sh REPO NEW_LOG_DIR suite [suite...]' >&2
    exit 2
fi
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$1" && pwd)
mkdir "$2"
out=$(cd "$2" && pwd)
shift 2
cd "$root"
unset TERO_MIX_CONFIG TERO_MIX_PROFILES TERO_MIX_SEED TERO_SIMLAB GOFLAGS
export FRUGAL_NO_JIT=0 FRUGAL_CONTRACT_BACKEND=jit GOTOOLCHAIN=local
work=$(mktemp -d)
cleanup_work() { python3 -c 'import shutil,sys;shutil.rmtree(sys.argv[1])' "$work"; }
trap cleanup_work EXIT
if git rev-parse --verify HEAD > "$out/head.txt" 2>/dev/null; then
    git status --porcelain > "$out/status.txt"
fi
go version |tee "$out/version.txt"
go env -json GOARCH GOOS GOAMD64 GOEXPERIMENT CGO_ENABLED >> "$out/version.txt"
flags=(-mod=readonly -count=1 -timeout=5m -gcflags=all=-d=checkptr=2)
logtest() {
    local label=$1
    shift
    echo "Running $label"
    "$@" >"$out/$label.log" 2>&1 || { tail -30 "$out/$label.log"; return 1; }
    echo "$label" >>"$out/passed.txt"
}
modules() {
    local mode=$1
    shift
    for mod in root tests; do
        ( if [[ $mod == tests ]]; then cd tests; fi
          logtest "$mode-$mod" go test "${flags[@]}" "$@" ./...
        )
    done
}
probe() {
    local build=$work/"$1"
    local path
    path=$(python3 "$here/opt-in/overlay.py" --tests "$root" "$build")
    export GOFLAGS="-overlay=$path"
}
extra=()
if [[ -e tests/apache_containers_test.go ]]; then extra=(apache_containers_test.go); fi
tests='^Test(Tero|ShortStrings|LargeStringSlotOwnership|Reus|MapList)'
if [[ ! -e internal/jit/codec/short_strings_test.go ]]; then echo "Missing short string tests" >&2; exit 1; fi
for suite in "$@"; do
    case "$suite" in
    vet)
        test -z "$(gofmt -l internal/jit/codec/{dec_runtime,dec_reuse,reuse_overlap_test,short_strings_test,string_slot_test}.go)"
        if [[ -e internal/jit/codec/dec_reuse_rows.go ]]; then
            test -z "$(gofmt -l internal/jit/codec/{dec_reuse_rows,reuse_rows_test}.go tests/{apache_containers_test,synthetic_mix_test}.go)"
        fi
        if [[ -e internal/jit/codec/dec_reuse_leaf_rows.go ]]; then
            test -z "$(gofmt -l internal/jit/codec/{dec_reuse_leaf_rows,reuse_leaf_rows_test,reuse_unmapped_test}.go)"
        fi
        logtest vet-codec go vet -mod=readonly ./internal/jit/codec
        ( cd tests; logtest vet-load go vet -mod=readonly archetypes_test.go api_contract_test.go synthetic_*test.go "${extra[@]}" )
        ;;
    reflect)
        ( cd tests
          export FRUGAL_NO_JIT=1 FRUGAL_CONTRACT_BACKEND=reflect
          logtest reflect go test -count=1 -v -mod=readonly -run '^Test(APIContract|Synthetic|ApacheContainerInterop)' archetypes_test.go api_contract_test.go synthetic_*test.go "${extra[@]}"
        )
        ;;
    jit)
        modules jit
        logtest focused go test "${flags[@]}" -v -run "$tests" ./internal/jit/codec
        grep -q '^--- PASS: TestShortStringsCommit' "$out/focused.log"
        if [[ -e internal/jit/codec/dec_reuse_rows.go ]]; then
          grep -q '^--- PASS: TestReuseRowsPartial' "$out/focused.log"
          grep -q '^--- PASS: TestReuseRowsNestedStorage' "$out/focused.log"
        fi
        if [[ -e internal/jit/codec/dec_reuse_leaf_rows.go ]]; then
          for name in TestMapListFreshRows TestReuseRowsDropHiddenStorage TestReuseRowsInterleave TestReuseRowsRootSlot TestReuseRowsRetireShrunkTables TestReuseLeafRowsReplace TestReuseLeafRowsAlias TestReuseLeafRowsSparse TestReuseLeafRowsRecovery; do
            grep -q "^--- PASS: $name " "$out/focused.log"
          done
        fi
        ;;
    race)
        ( export FRUGAL_CONTRACT_BACKEND=reflect; modules race -race )
        ;;
    optional)
        ( probe optional
          logtest optional-unit go test "${flags[@]}" -v -run "$tests" ./internal/jit/codec
          grep -q '^--- PASS: TestTeroReadOnlyGroups' "$out/optional-unit.log"
          modules optional
        )
        ;;
    cross)
        for target in linux/amd64 linux/arm64 windows/amd64 linux/386; do
            (export CGO_ENABLED=0 GOOS=${target%/*} GOARCH=${target#*/}
             logtest cross-$GOOS-$GOARCH go build -mod=readonly ./...)
        done
        ;;
    arm64|arm64-probe)
        ( export GOOS=linux GOARCH=arm64 CGO_ENABLED=0
          if [[ $suite == arm64-probe ]]; then probe arm-opt; fi
          qemu=${QEMU:-qemu-aarch64}
          logtest "$suite-build" go test "${flags[@]}" -c -o "$work/unit" ./internal/jit/codec
          logtest "$suite-unit" "$qemu" "$work/unit" -test.v -test.run "$tests" -test.timeout=8m
          grep -q '^--- PASS: TestShortStringsCommit' "$out/$suite-unit.log"
          if [[ $suite == arm64-probe ]]; then grep -q '^--- PASS: TestTeroReadOnlyGroups' "$out/$suite-unit.log"; fi
          cd tests
          logtest "$suite-build-load" go test "${flags[@]}" -c -o "$work/contracts" archetypes_test.go api_contract_test.go synthetic_*test.go "${extra[@]}"
          logtest "$suite-load" "$qemu" "$work/contracts" -test.v -test.run '^Test(APIContract|Synthetic|ApacheContainerInterop)' -test.timeout=10m
          grep -q '^--- PASS: TestAPIContract_Backend' "$out/$suite-load.log"
        )
        ;;
    *) echo "Unknown suite $suite" >&2; exit 1;;
    esac
done
echo "Passed $*"

#!/usr/bin/env bash
set -eo pipefail
export GOMAXPROCS=1 FRUGAL_NO_JIT=0 FRUGAL_CONTRACT_BACKEND=jit
cd "$E"
mkdir -p raw/strings
printf '%s\n' 'version,round,len,keep,rows,live_B,total_B,allocs' >raw/strings/heap.csv
for v in base isolated;do
    side=$(mktemp -d "$D"/verify-XXXXXX)
    cp -a "$D/$v" "$side/$v"; r="$side/$v"
    cp extra/pointers_test.go "$r/tests/"
    cp "$D/dev/internal/jit/codec/string_slot_test.go" "$r/internal/jit/codec/"
    if (cd "$r";go test -mod=readonly -run '^TestLargeStringSlotOwnership$' ./internal/jit/codec) >"raw/strings/$v-regression.log" 2>&1;then
        test "$v" != base
    else
        if [[ $v != base ]] || ! grep -q '^--- FAIL: TestLargeStringSlotOwnership' "raw/strings/$v-regression.log";then
            tail -20 "raw/strings/$v-regression.log"
            exit 1
        fi
    fi
    (cd "$r/tests";go test -mod=readonly -c -o "$D/bin/$v.pt.test" archetypes_test.go api_contract_test.go pointers_test.go)
done
for round in 1 2 3 4;do
    vs="base isolated"; if (( round%2==0 ));then vs="isolated base";fi
    for v in $vs;do
        (cd "$D/$v/tests";taskset -c 2 "$D/bin/$v.pt.test" -test.v -test.run '^Test(APIContract_Backend|PointerLive)$' -test.bench '^BenchmarkPointerText$' -test.benchtime=180ms -test.count=1) > "raw/strings/$v-$round.log"
        grep -q 'PASS: TestAPIContract_Backend' "raw/strings/$v-$round.log"
        sed -n "s/^HEADER,/$v,$round,/p" "raw/strings/$v-$round.log" >>raw/strings/heap.csv
    done
done
awk -F, '$2==1 && $3==65536' raw/strings/heap.csv

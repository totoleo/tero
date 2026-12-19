#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$1" && pwd)
mkdir "$2"
out=$(cd "$2" && pwd)
cd "$root"
unset TERO_MIX_CONFIG GOFLAGS
export FRUGAL_NO_JIT=0 FRUGAL_CONTRACT_BACKEND=jit
flags=(-count=1 -mod=readonly -gcflags=all=-d=checkptr=2)
go version >"$out/version.txt"
go test "${flags[@]}" -run '^Test(Reus|LargeString)' -v ./internal/jit/codec >"$out/storage.log" 2>&1
go test "${flags[@]}" ./... >"$out/root.log" 2>&1
(cd tests && go test "${flags[@]}" ./... >"$out/tests.log" 2>&1)
echo "storage, root, tests" >"$out/passed.txt"

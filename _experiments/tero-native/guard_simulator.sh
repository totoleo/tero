#!/usr/bin/env bash
# Run all writer modes on the compact archive without the development checkout.
set -euo pipefail
cd "$(dirname "$0")"
: "${CPU:=2}"
temp=$(mktemp -d)
cleanup_guard_sim() { python3 -c 'import shutil,sys;shutil.rmtree(sys.argv[1])' "$temp"; }
trap cleanup_guard_sim EXIT
python3 -B package_simulator.py "$temp/run.zip"
python3 -m zipfile -e "$temp/run.zip" "$temp"
(
    cd "$temp/tero-simulator"
    unset GOFLAGS TERO_MIX_CONFIG E R D
    sha256sum --quiet -c SHA256SUMS
    for mode in sized append both;do
        args=(--candidate guard --writer "$mode" --cpu "$CPU" --smoke)
        case "$mode" in
            sized) args+=(--batch 57 --weights 40,30,15,15 --reuse 0,70,100 --keys mixed);;
            append) args+=(--batch 63 --weights 0,0,0,1 --geometry wide --burst 12 --keys churn --reuse 0,OnlyNested,OnlyGroups);;
            both) args+=(--batch 103 --weights 41,24,8,27 --geometry skew --shapes 3,4,3 --reuse 0,33,70,100,OnlyNested,OnlyGroups,EscapeNested --burst 3 --evolve 24 --spread --keys alternate);;
        esac
        python3 -B simulate.py "$temp/guard-$mode" "${args[@]}"
    done
    python3 -B simulate.py "$temp/guard-sample" --batch 96 --weights 51,28,11,10 --candidate guard --writer both \
        --geometry varied --burst 8 --evolve 10 --reuse 0,100 --cpu "$CPU" --scale .08 --seeds 7673 --rounds 2
    test -s "$temp/guard-sample/leverage.csv"
    grep -Fq '情景估算' "$temp/guard-sample/result.html"
    python3 -B check_cli.py "$temp"/guard-*
    python3 -B "$OLDPWD/check_resume.py" "$temp/guard-sized"
)

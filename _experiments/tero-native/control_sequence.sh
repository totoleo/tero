#!/usr/bin/env bash
# Local lab driver for the second-stage controls. Run only the listed phases in a dedicated scratch tree.
set -euo pipefail
cd "$(dirname "$0")"
export E="$PWD"
: "${D:?dedicated temp directory}" "${R:?Tero checkout}"
test -d "$D/bin"
test -s "$E/sources/index.json"
unset GOFLAGS TERO_MIX_CONFIG TERO_MIX_PROFILES TERO_MIX_SEED
function custom_runs() {
    python3 -B simulate.py "$D/one-custom" --batch 103 --weights 41,24,8,27 --shapes 3,4,3 --reuse 0,33,70,100,OnlyNested,OnlyGroups,EscapeNested --burst 3 --evolve 24 --spread --keys alternate --cpu 2 --smoke
    python3 -B simulate.py "$D/two-custom" --batch 97 --workers 2 --cpu 1,2 --weights 80,10,0,10 --reuse 0,57,100,OnlyGroups --keys churn --writer append --smoke
    python3 -B simulate.py "$D/both-custom" --batch 48 --weights 0,0,0,1 --shapes 1,1,1 --geometry varied --reuse 33,OnlyGroups --writer both --cpu 2 --smoke
    python3 -B simulate.py "$D/mini-nontrivial" --weights 51,28,11,10 --shapes 50,30,20 --batch 1600 --geometry varied --keys mixed --burst 8 --spread --evolve 10 --reuse 0,50,100,OnlyNested,OnlyGroups,EscapeNested --writer both --scale 8 --seeds 2063,4091,6131,8191 --rounds 6 --cpu 2 --smoke
}
function phase() {
    case "$1" in
        replicate|attached|buffers|baseline|arena|stock) bash -euo pipefail "$1.sh";;
        stockcheck)
            python3 -B verify_sources.py "$R" >raw/source-check.log 2>&1
            if [[ ! -f raw/reruns/stock-key.log ]] || ! grep -q '^Verified inputs for' raw/reruns/stock-key.log;then
                python3 -B rerun.py stock-key "$D/rerun-stock-key" --smoke >raw/reruns/stock-key.log 2>&1
            fi ;;
        customs) custom_runs;;
        releasechecks)
            python3 -B stability.py
            python3 -B check_cli.py "$D/one-custom" "$D/two-custom" "$D/both-custom" "$D/custom-skew" "$D/mini-nontrivial" >raw/cli-check.log
            bash release_checks.sh ;;
        skewcpu)
            python3 -B sample_cpu.py "$D/cpu-skew-smoke" --geometry --smoke --cpu 2
            python3 -B sample_cpu.py raw/skew-cpu --geometry --cpu 2 ;;
        decision) python3 -B decision.py raw/controls/decision ;;
        guardcli) bash guard_simulator.sh >raw/guard-cli.log 2>&1 ;;
        resumecli)
            if [[ ! -e raw/resume-cli.log ]];then
                bash guard_simulator.sh >"$D/guard-resume.log" 2>&1
                grep -Fq 'PASS resume' "$D/guard-resume.log"
                cp "$D/guard-resume.log" raw/resume-cli.log
            fi ;;
        demandaccount)
            if [[ ! -f raw/controls/demand-account/summary.csv ]];then
                python3 -B demand_account.py raw/controls/demand-account
            fi ;;
        schema|flat|cleanup|listorder|payload|roothint)
            local module=schema_effect
            if [[ "$1" == flat ]];then module=flat_write;fi
            if [[ "$1" == cleanup ]];then module=list_cleanup;fi
            if [[ "$1" == listorder ]];then module=list_order;fi
            if [[ "$1" == payload ]];then module=row_payload;fi
            if [[ "$1" == roothint ]];then module=root_hint;fi
            for folder in "$D/$1-smoke" "raw/controls/$1";do
                local opts=()
                if [[ "$folder" == "$D/$1-smoke" ]];then opts+=(--smoke);fi
                if [[ -f "$folder/gains.csv" ]];then opts+=(--check-only)
                elif [[ -f "$folder/plan.json" ]];then opts+=(--resume);fi
                python3 -B "$module.py" "$folder" --cpu 2 "${opts[@]}"
            done ;;
        seriescli)
            local flags=()
            if [[ -f raw/controls/list-cli/resume.log ]];then flags+=(--check-only);fi
            python3 -B series_checks.py raw/controls/list-cli --cpu 2 --pair 1,2 "${flags[@]}" ;;
        buffercli)
            local opts=()
            if [[ -f raw/controls/output-buffers/resume.log ]];then opts+=(--check-only);fi
            python3 -B buffer_checks.py raw/controls/output-buffers "${opts[@]}" ;;
        fieldcli)
            if [[ -f raw/controls/fields/resume.log ]];then
                python3 -B field_checks.py raw/controls/fields --check-only
            else
                python3 -B field_checks.py raw/controls/fields
            fi ;;
        guardchecks) bash guard_checks.sh "$D/review-guard" verify ;;
        countchecks) bash guard_checks.sh "$D/review-count" verify count ;;
        encodercli)
            local flags=()
            if [[ -f raw/controls/encoder-cli/resume.log ]];then flags+=(--check-only);fi
            python3 -B encoder_checks.py raw/controls/encoder-cli --cpu 2 "${flags[@]}" ;;
        arrivalcli) bash arrival_cli.sh 2 raw/controls/arrival-cli ;;
        shared-go126-empty|shared-go126-hot|shared-go127-empty|shared-go127-hot)
            local suffix=${1#shared-}
            local tool=${suffix%-*}
            local mode=${suffix#*-}
            for folder in "$D/$1-smoke" "raw/shared/$suffix";do
                local opts=(--tool "$tool" --mode "$mode" --cpu 1,2)
                if [[ "$folder" == "$D/$1-smoke" ]];then opts+=(--smoke);fi
                if [[ -f "$folder/gains.csv" ]];then opts+=(--check-only)
                elif [[ -f "$folder/plan.json" ]];then opts+=(--resume);fi
                ( if [[ "$tool" == go127 ]];then
                      export PATH=/tmp/tero-pr6/stable/go/bin:$PATH GOCACHE="$D/g127-cache" GOTOOLCHAIN=local
                  fi
                  python3 -B shared_append.py "$folder" "${opts[@]}" )
            done
            if [[ "$suffix" == go127-empty ]];then
                python3 -B -c 'import shared_append;from pathlib import Path;print("PASS matched worker traces",shared_append.match(Path("raw/shared")))'
            fi ;;
        arrival)
            for folder in "$D/arrival-smoke" raw/controls/arrival;do
                local opts=()
                if [[ "$folder" == "$D/arrival-smoke" ]];then opts+=(--smoke);fi
                if [[ -f "$folder/gains.csv" ]];then opts+=(--check-only)
                elif [[ -f "$folder/plan.json" ]];then opts+=(--resume);fi
                python3 -B arrival.py "$folder" --cpu 2 "${opts[@]}"
            done ;;
        fresh-append|fresh-order|fresh-decay)
            local opts=()
            local folder=raw/controls/$1
            local reference=raw/controls/cold-empty
            if [[ "$1" == fresh-decay ]];then opts+=(--decay);reference=raw/controls/decay-empty;fi
            if [[ "$1" == fresh-order ]];then opts+=(--order);reference=raw/controls/arrival;fi
            if [[ -f "$folder/summary.csv" ]];then opts+=(--check-only)
            elif [[ -f "$folder/sources.json" ]];then opts+=(--resume);fi
            if [[ -f "$reference/seed-summary.csv" ]];then opts+=(--official "$reference");fi
            python3 -B fresh_append.py "$folder" --cpu 2 "${opts[@]}" ;;
        reviewcli)
            local opts=()
            if [[ -f raw/controls/review-cli/resume.log ]];then opts+=(--check-only);fi
            python3 -B encoder_checks.py raw/controls/review-cli --review --cpu 2 "${opts[@]}" ;;
        appendaccount)
            local opts=()
            if [[ -f raw/controls/append-account/summary.csv ]];then opts+=(--check-only);fi
            if [[ -f raw/controls/cold-empty/seed-summary.csv ]];then opts+=(--official raw/controls/cold-empty);fi
            python3 -B append_account.py raw/controls/append-account "${opts[@]}" ;;
        archetypes126|archetypes127)
            local result="raw/archetypes/${1/archetypes/go}"
            if [[ "$1" == archetypes126 && ! -f "$D/archetypes-smoke/summary.csv" ]];then
                local smoke=(--smoke)
                if [[ -f "$D/archetypes-smoke/settings.json" ]];then smoke+=(--resume);fi
                python3 -B archetypes.py "$R" "$D/archetypes-smoke" --cpu 2 "${smoke[@]}"
            fi
            local opts=()
            if [[ -f "$result/summary.csv" ]];then opts+=(--check-only)
            elif [[ -f "$result/settings.json" ]];then opts+=(--resume);fi
            ( if [[ "$1" == archetypes127 ]];then
                export PATH=/tmp/tero-pr6/stable/go/bin:$PATH GOCACHE="$D/g127-cache" GOTOOLCHAIN=local
              fi
              python3 -B archetypes.py "$R" "$result" --cpu 2 "${opts[@]}" )
            if [[ "$1" == archetypes127 ]];then
                python3 -B archetypes.py "$R" raw/archetypes --verify-both
            fi ;;
        encoderpatch)
            python3 -B encoder_review.py "$R" >raw/encoder-check.log 2>&1 ;;
        guardmatrix|countmatrix)
            local study=${1%matrix}
            GO120="${GO120:-/tmp/tero-pr6/go/bin/go}" GO127="${GO127:-/tmp/tero-pr6/stable/go/bin/go}" \
                GOMEMLIMIT=3000MiB QEMU="${QEMU:-/tmp/tero2/usr/bin/qemu-aarch64}" bash guard_checks.sh "$D/review-$study" matrix "$study" ;;
        guard126|guard127|ordinary)
            local folder="raw/confirm/${1/guard/go}"
            local options=()
            if [[ -e "$folder/gains.csv" ]]; then
                python3 -B -c 'import holdout,sys;from pathlib import Path;holdout.verify_order(Path(sys.argv[1]))' "$folder"
                return
            fi
            if [[ -e "$folder/plan.json" ]]; then options+=(--resume); fi
            if [[ "$1" == ordinary ]]; then options+=(--set ordinary); fi
            ( if [[ "$1" == guard127 ]]; then
                export PATH=/tmp/tero-pr6/stable/go/bin:$PATH GOCACHE="$D/g127-cache" GOTOOLCHAIN=local
              fi
              python3 -B holdout.py "$folder" --cpu 2 "${options[@]}" );;
        guardparts)
            if [[ ! -e "$D/guardparts-smoke/gains.csv" ]]; then
                python3 -B guard_parts.py "$D/guardparts-smoke" --smoke --cpu 2
            fi
            if [[ ! -e raw/controls/guardparts/gains.csv ]]; then
                local options=()
                if [[ -e raw/controls/guardparts/plan.json ]]; then options+=(--resume);fi
                python3 -B guard_parts.py raw/controls/guardparts --cpu 2 "${options[@]}"
            fi ;;
        listbands)
            if [[ ! -e "$D/listbands-smoke/gains.csv" ]]; then
                python3 -B listbands.py "$D/listbands-smoke" --cpu 2 --smoke
            fi
            if [[ ! -e raw/controls/listbands/gains.csv ]]; then
                local options=()
                if [[ -e raw/controls/listbands/plan.json ]]; then options+=(--resume);fi
                python3 -B listbands.py raw/controls/listbands --cpu 2 "${options[@]}"
            fi ;;
        route|routejoin)
            for folder in "$D/$1-smoke" "raw/controls/$1";do
                local opts=()
                if [[ "$folder" == "$D/$1-smoke" ]];then opts+=(--smoke);fi
                if [[ "$1" == routejoin ]];then opts+=(--join);fi
                if [[ -f "$folder/gains.csv" ]];then opts+=(--check-only)
                elif [[ -f "$folder/plan.json" ]];then opts+=(--resume);fi
                python3 -B route.py "$folder" --cpu 2 "${opts[@]}"
            done ;;
        signal|items|linear|itemcap|demand|challenge|static|staticappend)
            local module=signal_rows
            if [[ "$1" == items ]]; then module=item_batch;fi
            if [[ "$1" == linear ]]; then module=linear_items;fi
            if [[ "$1" == itemcap ]]; then module=item_cap;fi
            if [[ "$1" == demand ]]; then module=row_demand;fi
            if [[ "$1" == challenge ]]; then module=size_challenge;fi
            if [[ "$1" == static || "$1" == staticappend ]]; then module=static_write;fi
            for folder in "$D/$1-smoke" "raw/controls/$1"; do
                local opts=()
                if [[ "$folder" == "$D/$1-smoke" ]]; then opts+=(--smoke);fi
                if [[ "$1" == staticappend ]];then opts+=(--append);fi
                if [[ -f "$folder/gains.csv" ]]; then
                    python3 -B -c 'import importlib,sys;from pathlib import Path;print("PASS",sys.argv[1],importlib.import_module(sys.argv[1]).verify(Path(sys.argv[2])))' "$module" "$folder"
                    continue
                fi
                if [[ -f "$folder/plan.json" ]]; then opts+=(--resume);fi
                python3 -B "$module.py" "$folder" --cpu 2 "${opts[@]}"
            done ;;
        capacity-empty|capacity-fixed|capacity-hot|deep-empty|deep-fixed|deep-hot|cold-empty|cold-fixed|cold-hot|decay-empty|decay-hot)
            local tag=${1#*-}
            local writer=capacity
            if [[ "$1" == deep-* ]];then writer=wrapper_width;fi
            if [[ "$1" == decay-* ]];then writer=decay_study;fi
            if [[ "$1" == cold-* ]];then writer=cold_append;fi
            for folder in "$D/$1-smoke" "raw/controls/$1";do
                local options=(--mode "$tag")
                if [[ "$folder" == "$D/$1-smoke" ]];then options+=(--smoke);fi
                if [[ -f "$folder/gains.csv" ]];then options+=(--check-only)
                elif [[ -f "$folder/plan.json" ]];then options+=(--resume);fi
                python3 -B "$writer.py" "$folder" --cpu 2 "${options[@]}"
            done
            if [[ "$tag" == hot ]];then
                python3 -B -c 'import sys,importlib;from pathlib import Path;print("PASS equal buffer inputs",importlib.import_module(sys.argv[1]).match(Path("raw/controls")))' "$writer"
            fi ;;
        replication126|replication127)
            local folder="raw/replication/${1/replication/go}"
            if [[ "$1" == replication126 && ! -e "$D/replication-smoke/seed-summary.csv" ]]; then
                local smoke=(--smoke)
                if [[ -f "$D/replication-smoke/gains.csv" ]]; then smoke+=(--check-only)
                elif [[ -f "$D/replication-smoke/plan.json" ]];then smoke+=(--resume);fi
                python3 -B replication.py "$D/replication-smoke" --cpu 2 "${smoke[@]}"
            fi
            local opts=()
            if [[ -f "$folder/gains.csv" ]];then opts+=(--check-only)
            elif [[ -f "$folder/plan.json" ]];then opts+=(--resume);fi
            ( if [[ "$1" == replication127 ]];then
                export PATH=/tmp/tero-pr6/stable/go/bin:$PATH GOCACHE="$D/g127-cache" GOTOOLCHAIN=local
              fi
              python3 -B replication.py "$folder" --cpu 2 "${opts[@]}" )
            if [[ "$1" == replication127 ]]; then
                python3 -B -c 'import replication;from pathlib import Path;print("PASS matched",replication.same_inputs(Path("raw/replication")))'
            fi ;;
        guardsummary)
            python3 -B confirm.py
            phase guardparts
            phase listbands
            phase signal
            phase demand
            phase items
            phase resumecli
            python3 -B verify_guard.py "$R" --full >raw/guard-verify.log 2>&1 ;;
        slots)
            (export PATH=/tmp/tero-pr6/go/bin:$PATH GOTOOLCHAIN=local
             python3 -B states.py --checkptr raw/continuous120 "$D/release8" "$D/accepted")
            python3 -B slots.py "$D/slots-smoke" --smoke --cpu 2
            python3 -B slots.py raw/controls/slots --cpu 2 ;;
        horizon|horizon127)
            local opts=()
            if [[ -f "raw/$1/summary.csv" ]]; then
                python3 -B -c 'import horizon,sys;from pathlib import Path;print(len(horizon.calculate(Path(sys.argv[1]))))' "raw/$1"
                return
            fi
            if [[ -f "raw/$1/environment.json" ]];then opts+=(--resume);fi
            ( if [[ "$1" == horizon127 ]];then
                export PATH=/tmp/tero-pr6/stable/go/bin:$PATH GOCACHE="$D/g127-cache" GOTOOLCHAIN=local
              fi
              python3 -B horizon.py "raw/$1" --cpu 2 "${opts[@]}" );;
        lifetime)
            if [[ ! -e "$D/lifetime-smoke/summary.csv" ]];then python3 -B lifetime.py "$D/lifetime-smoke" --cpu 2 --smoke;fi
            local opts=()
            if [[ -e raw/controls/lifetime/builds.json ]];then opts+=(--resume);fi
            python3 -B lifetime.py raw/controls/lifetime --cpu 2 "${opts[@]}" ;;
        example) bash example.sh "$E/example" 2;;
        replicas)
            local opts=()
            if [[ -e raw/controls/replicas/plan.json ]];then opts+=(--resume);fi
            python3 -B replicas.py raw/controls/replicas --cpu 2 "${opts[@]}" ;;
        cpuprof)
            python3 -B sample_cpu.py "$D/cpu-smoke" --smoke --cpu 2
            python3 -B sample_cpu.py raw/cpu --cpu 2 ;;
        stages)
            local opts=()
            if [[ -e raw/controls/stages/plan.json ]];then opts+=(--resume);fi
            if [[ ! -e raw/controls/stages/gains.csv ]];then
                python3 -B stages.py "$R" raw/controls/stages --cpu 2 "${opts[@]}"
            fi
            python3 -B verify_sources.py "$R" >raw/source-check.log 2>&1 ;;
        *) echo "unknown phase $1" >&2;exit 1;;
    esac
}
for work in "$@"; do
    echo START "$work" "$(date -u)"
    phase "$work" >"$D/$work-run.log" 2>&1
    echo DONE "$work" "$(date -u)"
    df -h "$D" "$E"
done

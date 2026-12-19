#!/usr/bin/env bash
# Hold out service mixes, field order, key counts, and working set size.
set -euo pipefail
cd "$E"
unset TERO_MIX_CONFIG GOFLAGS
python3 - <<'PY'
import json
from pathlib import Path
c=json.load(open('bench/binding.json'))
p=c['profiles']
p['Plus20Burst']=dict(p['Plus20'],burst=16)
p['Plus20Evolved']=dict(p['Plus20'],evolve=20)
p['Plus20Changed']=dict(p['Plus20'],burst=16,evolve=20,spread_attrs=True,keys="churn")
p['GroupEvolved']=dict(p['Groups'],evolve=100)
p['TenEvolved']=dict(p['Ten'],evolve=100)
for n,file in [(1000,'stress'),(16000,'larger')]:
    c['batch']=n
    Path('bench/'+file+'.json').write_text(json.dumps(c,indent=2)+'\n')
PY
export TERO_MIX_CONFIG="$E/bench/stress.json"
python3 run.py --cpu 2 --versions release8,accepted --profiles Gateway,Feed,Batch,Fleet,Burst,Evolved,Plus20,Plus20Burst,Plus20Evolved,VariedPlus20,Plus20Changed,GroupEvolved,TenEvolved --ops Encode,Decode,Reuse,ReuseEdit --rounds 6 --seeds 2503,4861,7417,9677 --scale 1.05 --tail 4 --out raw/stress >"$D/stress.log"
python3 summary.py raw/stress
export TERO_MIX_CONFIG="$E/bench/larger.json"
python3 run.py --cpu 2 --versions release8,accepted --profiles Fleet,Plus20,Plus20Changed --ops Encode,Decode,Reuse,ReuseEdit --rounds 6 --seeds 2503,4861,7417,9677 --scale 1.05 --tail 1 --out raw/larger >"$D/larger.log"
python3 summary.py raw/larger

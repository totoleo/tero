"""Negative controls using temporary copies of one archive batch, no benchmark."""
from pathlib import Path
import sys, gzip, json, subprocess, tempfile
skills = Path(__file__).resolve().parents[2]/'.agents'/'skills'
root = Path(sys.argv[1])/'tero-native'
source = root/'raw/replication/go126'

def check(name, command, *args, ok=False):
    result = subprocess.run([sys.executable,skills/command,*args],capture_output=True)
    if (result.returncode==0)!=ok:
        raise RuntimeError((name,result.stderr))
    print('PASS',name)

with tempfile.TemporaryDirectory() as d:
    p=Path(d)
    plan=json.loads((source/'plan.json').read_text())
    plan.update(profiles='Plan10',seeds='102847')
    (p/'plan.json').write_text(json.dumps(plan))
    batch=p/'Plan10-102847.jsonl'
    rows=gzip.open(source/(batch.name+'.gz'),'rt').readlines()
    def run(label,data,ok=False):
        batch.write_text(''.join(data))
        check(label,'paired-benchmark/scripts/review.py',p,p/'out',ok=ok)
    run('intact',rows,True)
    run('duplicate',rows+[rows[1]])
    run('truncated',rows[:-1])
    changed = rows.copy()
    i=next(i for i,x in enumerate(rows) if json.loads(x)['kind']=='time')
    row=json.loads(rows[i])
    row['wire']+=1
    changed[i]=json.dumps(row)+'\n'
    run('wrong wire count',changed)
    plan.update(seeds='102847,102847')
    (p/'plan.json').write_text(json.dumps(plan))
    run('duplicate seed',rows)
    check('mixed profiles','workload-design/scripts/leverage.py',root/'example/leverage.csv')
    invalid=p/'summary.csv'
    lines=(root/'raw/controls/fresh-append/summary.csv').read_text().splitlines()
    lines[1]=lines[1].rsplit(',',1)[0]+',0'
    invalid.write_text('\n'.join(lines))
    check('broken accounting','append-capacity/scripts/capacity.py',invalid)

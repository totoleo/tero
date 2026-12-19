"""Run after review.py. Argument is the _experiments directory at f596ba9."""
import sys, csv, hashlib, re, collections
from pathlib import Path
archive = Path(sys.argv[1])
lab = archive / 'tero-native'
out = Path(__file__).resolve().parent / 'evidence'

def read(path, sep=','):
    with path.open(newline='') as f:
        return list(csv.DictReader(f, delimiter=sep))

def save(name, rows):
    with (out / name).open('w', newline='') as f:
        writer = csv.DictWriter(f, fieldnames=rows[0])
        writer.writeheader()
        writer.writerows(rows)

def require(value, msg):
    if not value:
        raise ValueError(msg)

records = read(archive / 'records.tsv', '\t')
totals = collections.Counter()
for r in records:
    path = lab / r['path']
    data = path.read_bytes()
    require(len(data)==int(r['bytes']) and hashlib.sha256(data).hexdigest()==r['sha256'], path)
    r['log_signal'] = ''
    if path.suffix == '.log':
        flags = [tag for tag,pattern in [('pass',rb'^PASS\b'),('fail',rb'^(--- FAIL|FAIL\b|panic:|fatal error:)')] if re.search(pattern,data,re.M)]
        r['log_signal'] = '+'.join(flags) or 'other'
        totals[r['log_signal']] += 1
print(len(records),totals)
save('inventory.csv',records)
rates = read(out/'rates.csv')
batches = read(out/'batches.csv')
print('plans',collections.Counter(r['status'] for r in read(out/'plans.csv')))
print('batches',len(set(r['input_digest'] for r in batches)),*[sum(int(r[k]) for r in batches) for k in ['windows','tails']])
keys = ['profile','op','base','candidate']
def key(r):
    return tuple(r[k] for k in keys)
groups = []
for study in ['replication/go126','replication/go127','controls/cold-empty']:
    calc = {key(r):r for r in rates if r['study']==study}
    ref = read(lab/'raw'/study/'seed-summary.csv')
    require(len(ref)==len(calc),study)
    for r in ref:
        for field in 'lo hi wall cpu faster'.split():
            require(abs(float(r[field])-float(calc[key(r)][field]))<=1e-6,(study,key(r),field))
    print(study,len(ref))
    groups.append(calc)
def inputs(study):
    return {(b['profile'],b['seed']): b['input_digest'] for b in batches if b['study']==study}
i = inputs('replication/go126')
require(len(i)==120 and i==inputs('replication/go127'),'replication inputs')
def sign(r):
    return '+' if float(r['lo'])>1 else '-' if float(r['hi'])<1 else '?'
pairs=[]
for k,a in groups[0].items():
    b=groups[1][k]
    row=dict(zip(keys,k))
    row['direction']=sign(a)+sign(b)
    row['flip']=int((float(a['wall'])-1)*(float(b['wall'])-1)<0)
    for label,r in [('126',a),('127',b)]:
        for field in ['wall','lo','hi','faster','cpu']:
            row[label+'_'+field]=r[field]
        row[label+'_delta_B']=round(float(r['candidate_B'])-float(r['base_B']),6)
    pairs.append(row)
save('cross-go.csv',pairs)
for tag in ['all','reuse','edit']:
    subset=[r for r in pairs if tag=='all' or (r['op']==dict(reuse='Reuse',edit='ReuseEdit')[tag] and r['candidate']=='revised')]
    for cut in [None,100]:
        rows=[r for r in subset if cut is None or max(r['126_delta_B'],r['127_delta_B'])<=-cut]
        print(tag,cut,len(rows),collections.Counter(r['direction'] for r in rows),sum(r['flip'] for r in rows))

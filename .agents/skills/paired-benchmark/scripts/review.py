"""Read Tero plan directories offline. No benchmark or archived code is executed."""
import argparse,csv,gzip,json,math,statistics,hashlib,itertools
from pathlib import Path
from collections import defaultdict,Counter
med=statistics.median

def need(ok,msg):
    if not ok: raise ValueError(msg)

def bounds(xs):
    x=sorted(xs)
    n=len(x)
    for i in reversed(range(n//2)):
        alpha=2*sum(math.comb(n,j) for j in range(i+1))/2**n
        if alpha<=.05:return x[i],x[n-1-i],round(1-alpha,6)
    return '','',''

def save(path,rows):
    with path.open('w',newline='') as out:
        w=csv.DictWriter(out,fieldnames=list(rows[0]))
        w.writeheader()
        for r in rows:w.writerow({k:round(v,6) if isinstance(v,float) else v for k,v in r.items()})

def check(file,p,profile,seed):
    with (gzip.open if file.suffix=='.gz' else open)(file,'rt') as f:
        meta,*rows=map(json.loads,f)
    vs=p['versions'].split(',')
    m=meta['info']
    need(meta['kind']=='input' and meta['profile']==profile and meta['seed']==seed and meta['versions']==vs,file)
    need(m['Count']==p['workers']*p['config']['batch'] and len(m['Digests'])==p['workers'],file)
    for group in ['ByType','ByService']:
        need(list(map(sum,zip(*m[group].values())))==[m['Count'],m['Input']],file)
    per=dict(Encode=m['Encoded'],Decode=m['Input'],Reuse=m['Input'],EditWrite=m['Edited']+m['Input'],ReuseEdit=m['Edited']+m['Input'],Server=m['Encoded']+m.get('Request',0),Client=m['Input']+m.get('Request',0))
    seen={};tails=set()
    for r in rows:
        op,v=r['op'],r['version']
        need((r['profile'],r['seed'])==(profile,seed) and op in p['ops'] and v in vs,file)
        if r['kind']=='tail':
            need((op,v) not in tails and r['n']>0,file)
            tails.add((op,v));continue
        k=op,r['round'],v
        need(r['kind']=='time' and k not in seen and 0<=r['round']<p['rounds'],file)
        need(min(r['n'],r['cpu'],r['wall'])>0 and r['full']>=r['cpu'] and r['n']%m['Count']==0 and r['wire']*m['Count']==r['n']*per[op],file)
        seen[k]=r
    need(len(tails)==(len(vs)*len(p['ops']) if p['workers']==1 and p.get('tail') else 0),file)
    for op in p['ops']:
        for i in range(p['rounds']):
            rr=[seen[op,i,v] for v in vs]
            need(sorted(t['slot'] for t in rr)==list(range(len(vs))) and len({t['n'] for t in rr})==1,file)
    return m,seen,len(tails)

def study(plan,root,allrows,batches):
    d=plan.parent
    name=str(d.relative_to(root)) if d!=root else d.name
    p=json.loads(plan.read_text())
    vs=p['versions'].split(',')
    for items in (vs,p['ops'],p['profiles'].split(','),list(map(int,p['seeds'].split(',')))):
        need(items and len(set(items))==len(items),f"empty or duplicate plan entries: {plan}")
    need(p['rounds']>0 and len(vs)>=2 and p['workers']>0 and p['config']['batch']>0,plan)
    group=defaultdict(list)
    missing=[];n=nt=tail=0
    for profile,seed in itertools.product(p['profiles'].split(','),map(int,p['seeds'].split(','))):
        file=d/f'{profile}-{seed}.jsonl'
        gz=Path(str(file)+'.gz')
        need(not(file.exists() and gz.exists()),file)
        if not file.exists():file=gz
        if not file.exists():missing.append(file.stem);continue
        info,r,t=check(file,p,profile,seed)
        n+=1;nt+=len(r);tail+=t
        batches.append(dict(study=name,profile=profile,seed=seed,count=info['Count'],wire=info['Input'],evolved=info.get('Evolved',0),windows=len(r),tails=t,input_digest='|'.join(info['Digests'])))
        for op in p['ops']:
            for a,b in itertools.combinations(vs,2):
                rr=[(r[op,i,a],r[op,i,b]) for i in range(p['rounds'])]
                rat=lambda k:med(x[k]/y[k] for x,y in rr)
                vals=[rat(k) for k in ('wall','cpu','full')]
                for k in ('bytes','alloc','gc','wall'):
                    vals.extend(med(pair[j][k]/pair[j]['n'] for pair in rr) for j in (0,1))
                group[profile,op,a,b].append(vals)
    need(n==len(list(d.glob('*.jsonl')))+len(list(d.glob('*.jsonl.gz'))),name)
    status='partial' if missing else 'smoke' if p.get('smoke') else 'complete'
    if not missing:
        for (profile,op,a,b),rows in group.items():
            cols=list(zip(*rows));x=cols[0]
            lo,hi,coverage=bounds(x)
            allrows.append(dict(study=name,status=status,profile=profile,op=op,base=a,candidate=b,seeds=len(x),faster=sum(t>1 for t in x),lo=lo,hi=hi,coverage=coverage,**dict(zip('wall cpu full base_B candidate_B base_allocs candidate_allocs base_gc_op candidate_gc_op base_ns candidate_ns'.split(),map(med,cols)))))
    return dict(study=name,status=status,batches=n,windows=nt,tails=tail,missing=len(missing),absent='|'.join(missing))

def main():
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument('root',type=Path)
    ap.add_argument('out',type=Path)
    args=ap.parse_args()
    rates=[];batches=[]
    plans=[study(p,args.root,rates,batches) for p in sorted(args.root.rglob('plan.json'))]
    need(plans,'no plans')
    args.out.mkdir(exist_ok=True,parents=True)
    for k,v in [('plans',plans),('batches',batches),('rates',rates)]:
        if v:save(args.out/(k+'.csv'),v)
        else:(args.out/(k+'.csv')).unlink(missing_ok=True)
    print(Counter(r['status'] for r in plans))
    print(len(batches),sum(r['windows'] for r in plans),sum(r['tails'] for r in plans),len(rates))
    print('distinct ordered digest tuples',len(set(r['input_digest'] for r in batches)))
if __name__=='__main__': main()

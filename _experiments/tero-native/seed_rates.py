"""Compare candidate pairs with one equally weighted observation per input seed."""
import itertools
from statistics import median
from summary import interval, need

def calculate(p,data,balanced=False):
    versions=p['versions'].split(',')
    facts=[]
    summary=[]
    for prof,byseed in data.items():
        for op in p['ops']:
            for base,other in itertools.combinations(versions,2):
                clusters=[]
                for seed,(meta,obs,tail) in byseed.items():
                    order=[tuple(sorted(versions,key=lambda v:obs[v,op,i]['slot'])) for i in range(p['rounds'])]
                    if balanced:need(len(set(order))==p['rounds'],(prof,op,seed))
                    compare=[(obs[base,op,i],obs[other,op,i]) for i in range(p['rounds'])]
                    ratio=lambda k:median(a[k]/b[k] for a,b in compare)
                    per=lambda j,k:median(pair[j][k]/pair[j]['n'] for pair in compare)
                    def placement(first):
                        arr=[a['wall']/b['wall'] for a,b in compare if (a['slot']<b['slot'])==first]
                        if balanced:need(len(arr)==3,'order balance')
                        return median(arr) if arr else None
                    factors=[a['wall']/b['wall'] for a,b in compare]
                    row=dict(profile=prof,op=op,base=base,candidate=other,seed=seed,rounds=p['rounds'],
                        wall=median(factors),cpu=ratio('cpu'),full=ratio('full'),base_first=placement(True),
                        candidate_first=placement(False),wins=sum(x>1 for x in factors),
                        base_allocs=per(0,'alloc'),candidate_allocs=per(1,'alloc'),
                        base_B=per(0,'bytes'),candidate_B=per(1,'bytes'),base_ns=per(0,'wall'),candidate_ns=per(1,'wall'),
                        base_no_gc=sum(a['gc']==0 for a,b in compare),candidate_no_gc=sum(b['gc']==0 for a,b in compare),
                        p99=(tail[base,op]['p99']/tail[other,op]['p99']) if tail else None)
                    clusters.append(row)
                facts.extend(clusters)
                groups=[r['wall'] for r in clusters]
                lo,hi=interval(groups)
                vals={k:median(r[k] for r in clusters) if all(r[k] is not None for r in clusters) else None for k in
                      ('wall','cpu','full','base_first','candidate_first','base_B','candidate_B','base_allocs','candidate_allocs',
                       'base_ns','candidate_ns','p99')}
                summary.append(dict(profile=prof,op=op,base=base,candidate=other,seeds=len(groups),lo=lo,hi=hi,
                    min_gain=min(groups),max_gain=max(groups),faster=sum(x>1 for x in groups),
                    base_no_gc=sum(r['base_no_gc'] for r in clusters),
                    candidate_no_gc=sum(r['candidate_no_gc'] for r in clusters),**vals))
    return {'by-seed':facts,'seed-summary':summary}

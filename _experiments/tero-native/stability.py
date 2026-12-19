"""Separate effects of input seed, timing order and automatic collections in measured windows."""
from statistics import median
from pathlib import Path
from itertools import combinations
import sys
from summary import need,read,write

e=Path(__file__).resolve().parent
studies=('accept','clean127','concurrent','mixed','steady','sustained','write','exchange','geometry','stress','larger','buffers')
def calculate(experiments=studies):
    rows=[]
    for name in experiments:
        plan,data=read(e/'raw'/name)
        for profile,seeds in data.items():
            for op in plan['ops']:
                for base,candidate in combinations(plan['versions'].split(','),2):
                    pairs=[]
                    for seed,(_m,observations,_t) in seeds.items():
                        for i in range(plan['rounds']):
                            left,right=(observations[v,op,i] for v in (base,candidate))
                            need(left['n']==right['n'] and left['wire']==right['wire'],name)
                            pairs.append((seed,left,right))
                    def rate(pts,field='wall'):
                        return median(a[field]/b[field] for _,a,b in pts)
                    included=[rate(x for x in pairs if x[0]==k) for k in seeds]
                    omitted=[rate(x for x in pairs if x[0]!=k) for k in seeds]
                    left=[p for p in pairs if p[1]['slot']<p[2]['slot']]
                    right=[p for p in pairs if p[1]['slot']>p[2]['slot']]
                    need(len(left)==len(right),(name,base,candidate,len(left),len(right)))
                    row=dict(study=name, profile=profile, op=op, base=base, candidate=candidate, windows=len(pairs), seeds=len(seeds),
                             gain=rate(pairs),cpu_gain=rate(pairs,'cpu'),cpu_including_gc=rate(pairs,'full'),
                             seed_wins=sum(x>1 for x in included), seed_min=min(included), seed_median=median(included), seed_max=max(included),
                             omit_min=min(omitted), omit_max=max(omitted), base_first=rate(left), candidate_first=rate(right))
                    for ix,group in [(1,'base'),(2,'candidate')]:
                        points=[x[ix] for x in pairs]
                        row[group+'_n']=sum(p['n'] for p in points)
                        row[group+'_no_gc']=sum(p['gc']==0 for p in points)
                        row[group+'_gc_median']=median(p['gc'] for p in points)
                        row[group+'_gc_all']=sum(p['gc'] for p in points)
                        row[group+'_mean_ns']=sum(p['wall'] for p in points)/row[group+'_n']
                        row[group+'_alloc_B']=median(p['bytes']/p['n'] for p in points)
                    row['total_gain']=row['base_mean_ns']/row['candidate_mean_ns']
                    rows.append(row)
    return rows

if __name__=='__main__':
    if len(sys.argv)==1:write(e/'raw/stability.csv',calculate())
    else:
        for r in calculate(sys.argv[1:]):
            if r['profile'].startswith('Plus20') and r['op'] in ('ReuseEdit','Reuse'):
                print(r['profile'],r['op'],*(round(r[k],3) for k in ('gain','cpu_including_gc','seed_min','seed_max','base_first','candidate_first','base_no_gc','candidate_no_gc','base_alloc_B','candidate_alloc_B')))

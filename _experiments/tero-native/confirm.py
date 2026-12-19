"""Cross-check fixed workloads, order effects and paired throughput on previously unused inputs."""
from pathlib import Path
from statistics import median
import json
import holdout,stability
from summary import need,write,tables

here=Path(__file__).resolve().parent
root=here/'raw/confirm'
names=['go126','go127','ordinary']
def across():
    studies=['confirm/'+k for k in names]
    stable=stability.calculate(studies)
    bykey={(r['study'],r['profile'],r['op'],r['base'],r['candidate']):r for r in stable}
    status=[]
    meta={}
    for k,label in zip(names,studies):
        folder=root/k
        p,obs=holdout.verify_order(folder)
        n=len(holdout.tests) if k!='ordinary' else 8
        need(len(obs)==n and list(map(int,p['seeds'].split(',')))==holdout.seeds and
             p['rounds']==6 and p['scale']==(12 if k!='ordinary' else 8) and
             p['tail']==(4 if k!='ordinary' else 0),k)
        for profile,cohorts in obs.items():
            for seed,(m,times,_) in cohorts.items():
                key=(profile,seed)
                need(meta.setdefault(key,m['info'])==m['info'],('different inputs',k,key))
                need(m['info']['Count']==1600,key)
                if profile=='Plan10':
                    info=m['info']
                    need(info['Evolved']==160 and [info['ByService'][s][0] for s in
                          ('Gateway','Feed','Batch','Nested10')]==[816,448,176,160],key)
                    need([info['ByType'][s][0] for s in ('ShortI32','GroupedMaps','TenLists')]==[80,48,32],key)
        if k!='ordinary':
            for seed in holdout.seeds:
                need(meta['OneI32Wide',seed]==meta['OneI32Skew',seed],('same inputs',k,seed))
        gold=tables(p,obs)
        detail={(r['profile'],r['op'],r['version']):r for r in gold['stats']}
        for r in gold['gains']:
            key=(r['profile'],r['op'],r['base'],r['candidate'])
            a=bykey[(label,*key)]
            need(r['pairs']==24==a['windows'] and a['seeds']==4 and abs(r['wall_gain']-a['gain'])<1e-5,key)
            base,new=[detail[(*key[:2],target)] for target in key[2:]]
            support=[a[x] for x in ('seed_min','seed_max','base_first','candidate_first','total_gain','cpu_gain')]
            support.extend([r['wall_low'],r['wall_high']])
            direction='faster' if min(support)>1 else 'slower' if max(support)<1 else 'unclear'
            status.append(dict(compiler=k,profile=key[0],op=key[1],base=key[2],candidate=key[3],
                  gain=r['wall_gain'],lo=r['wall_low'],hi=r['wall_high'],direction=direction,
                  seed_min=a['seed_min'],seed_max=a['seed_max'],first=a['candidate_first'],last=a['base_first'],
                  total_gain=a['total_gain'],cpu_gain=a['cpu_gain'],cpu_gc_gain=a['cpu_including_gc'],
                  no_gc_base=a['base_no_gc'],no_gc_candidate=a['candidate_no_gc'],from_ns=base['wall_ns'],
                  to_ns=new['wall_ns'],from_B=base['B'],to_B=new['B'],from_alloc=base['allocs'],to_alloc=new['allocs'],
                  p99_ratio=r['p99_gain']))
    need(len(status)==len(stable)==(len(holdout.tests)*2*2+8*3)*3,'missing confirmation comparisons')
    need(len(meta)==len(holdout.tests)*len(holdout.seeds),'ordinary inputs not present in long runs')
    return dict(directions=status,stability=stable)

if __name__=='__main__':
    output=across()
    for name,results in output.items():write(root/(name+'.csv'),results)
    print('PASS shared inputs, exact plan and row counts',len(output['directions']))

"""Group separate per-message latency probes to estimate a local speedup's reach."""
from statistics import median
from summary import need

labels={'Nested':'额外嵌套','Lists':'结构体列表','Matrix':'多种 Map',
        'Primitives':'基础类型与字符串列表','Others':'其余消息合计'}
families={'Nested':{'ShortI32','GroupedMaps','TenLists'},
          'Lists':{'ListOfPtrStructs_8','ListOfPtrStructs_64'},
          'Matrix':{'ProdMapMatrix'},
          'Primitives':{'PrimAndStringSlices_32','PrimAndStringSlices_256'}}

def estimate(plan,data):
    if plan['workers']!=1 or not plan['tail']:return []
    result=[]
    for profile,experiments in data.items():
        sample=next(iter(experiments.values()))[0]['info']['ByType']
        groups={g:set(sample)&kinds for g,kinds in families.items()}
        groups['Others']=set(sample)-set.union(*groups.values())
        need(sum(map(len,groups.values()))==len(sample),profile)
        for op in plan['ops']:
            for version in plan['versions'].split(','):
                observations=[]
                total_n=volume=0
                for m,_,measures in experiments.values():
                    info=m['info']
                    costs=measures[version,op]
                    wall=costs['byType']
                    need(sample.keys()==info['ByType'].keys()==wall.keys() and sum(wall.values())>0
                         and costs['n']==plan['tail']*info['Count'],(profile,version,op))
                    observations.append((wall,sum(wall.values()),info['ByType']))
                    total_n+=info['Count']
                    volume+=info['Input']
                for label,group in groups.items():
                    if not group:continue
                    # Sum within the seed first. Summing medians would
                    # combine incompatible traces and can exceed 100%.
                    timed=[sum(w[k] for k in group)/total for w,total,_ in observations]
                    fraction=median(timed)
                    need(0<=min(timed)<=max(timed)<=1,profile)
                    def portion(i):return sum(batch[k][i] for _,_,batch in observations for k in group)
                    result.append(dict(profile=profile,op=op,version=version,family=label,
                        seeds=len(timed),message_pct=100*portion(0)/total_n,byte_pct=100*portion(1)/volume,
                        time_pct=100*fraction,min_pct=100*min(timed),max_pct=100*max(timed),
                        gain_2=1/(1-.5*fraction),gain_10=1/(1-.9*fraction)))
    return result

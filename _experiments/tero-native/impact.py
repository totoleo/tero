"""Sensitivity of whole-message timings to hypothetical speedups in selected message families."""
from statistics import median
from pathlib import Path
from summary import read,need,write
lab=Path(__file__).resolve().parent
lists=['ListOfPtrStructs_8','ListOfPtrStructs_64']
words=['PrimAndStringSlices_32','PrimAndStringSlices_256']
nested=['GroupedMaps','ShortI32','TenLists']
groups={
    'Long':['ListOfPtrStructs_64'],
    'Lists':lists,
    'Matrix':['ProdMapMatrix'],
    'Words':words,
    'Small':['SmallRPCEnvelope'],
    'Groups':['GroupedMaps'],
    'Extra':nested,
    'Containers':lists+words+['ProdMapMatrix','NestedContainersAndSets']+nested,
}
def simulate():
    plan,raw=read(lab/'raw/main')
    rows=[]
    for profile in ('Fleet','Plus5','Plus20'):
        for op in plan['ops']:
            for key,kinds in groups.items():
                times=[];requests=[];sizes=[]
                for meta,_,tail in raw[profile].values():
                    info=meta['info']
                    wall=tail['base',op]['byType']
                    active=set(kinds)&set(wall)
                    req=sum(info['ByType'][t][0] for t in active)
                    size=sum(info['ByType'][t][1] for t in active)
                    cost=sum(wall[k] for k in active)/sum(wall.values())
                    need(0<=cost<1 and req<info['Count'],key)
                    times.append(cost)
                    requests.append(req/info['Count'])
                    sizes.append(size/info['Input'])
                f=median(times)
                def gain(mult):return 1/(1-f+f/mult)
                rows.append(dict(profile=profile,op=op,subset=key,request_pct=100*median(requests),
                    bytes_pct=100*median(sizes),time_pct=100*f,min_pct=100*min(times),max_pct=100*max(times),
                    gain_2=gain(2),gain_5=gain(5),gain_10=gain(10),gain_20=gain(20),ideal=1/(1-f)))
    return rows
if __name__=='__main__':
    write(lab/'raw/impact.csv',simulate())

